package autonomy

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"clashctl/internal/config"
)

// GuardFunc inspects and heals system proxy drift, returning healed service names
// and skipped third-party conflicts keyed by service name.
type GuardFunc func(ctx context.Context, proxyCfg config.ProxyConfig, mixedPort int) (healed []string, conflicts map[string]string, err error)

// SubUpdateFunc updates a single remote subscription (in production via a short-lived subprocess).
// Expected outcomes include "unchanged", "reloaded", "saved".
type SubUpdateFunc func(ctx context.Context, profileName string) (outcome string, err error)

// GeoUpdateFunc triggers a GeoData refresh on the running mihomo core.
type GeoUpdateFunc func(ctx context.Context) error

// Scheduler coordinates low-overhead Proxy Guard, subscription auto-updates,
// and optional GeoData refreshes inside the clashctl boot supervision loop.
type Scheduler struct {
	Paths       config.Paths
	Cache       *ConfigCache
	Logger      *Logger
	Clock       func() time.Time
	IsCoreReady func(context.Context) bool
	GuardFn     GuardFunc
	SubUpdater  SubUpdateFunc
	GeoUpdater  GeoUpdateFunc

	lastGuardAt   time.Time
	lastConflicts map[string]string
}

// Step performs one non-blocking scheduling pass.
func (s *Scheduler) Step(ctx context.Context) {
	if s == nil || s.Cache == nil {
		return
	}
	cfg, pf, st := s.Cache.Refresh()
	if cfg == nil {
		return
	}
	if s.IsCoreReady != nil && !s.IsCoreReady(ctx) {
		return
	}

	now := s.now()
	s.stepGuard(ctx, cfg, st, now)
	s.stepSubscriptions(ctx, cfg, pf, st, now)
	s.stepGeoData(ctx, cfg, st, now)
}

func (s *Scheduler) now() time.Time {
	if s.Clock != nil {
		return s.Clock()
	}
	return time.Now()
}

func (s *Scheduler) stepGuard(ctx context.Context, cfg *config.Config, st *State, now time.Time) {
	if !cfg.Proxy.Guard || s.GuardFn == nil {
		return
	}
	desired := ""
	if st != nil {
		desired = st.DesiredProxy
	}
	desiredOn := desired == DesiredProxyOn || (desired == "" && cfg.Proxy.Enabled)
	if !desiredOn {
		return
	}

	interval := time.Duration(cfg.Proxy.GuardIntervalSec) * time.Second
	if interval <= 0 {
		interval = 30 * time.Second
	}
	if !s.lastGuardAt.IsZero() && now.Before(s.lastGuardAt.Add(interval)) {
		return
	}
	s.lastGuardAt = now

	port := cfg.Core.MixedPort
	if port <= 0 {
		port = 7897
	}
	healed, conflicts, err := s.GuardFn(ctx, cfg.Proxy, port)

	_ = UpdateState(s.Paths.AutonomyStateFile, func(cur *State) {
		cur.Guard.LastCheckAt = now.Unix()
		if len(healed) > 0 {
			cur.Guard.LastHealAt = now.Unix()
			cur.Guard.HealedServices = append([]string(nil), healed...)
		}
		if len(conflicts) > 0 {
			cur.Guard.SkippedConflicts = cloneStringMap(conflicts)
		} else {
			cur.Guard.SkippedConflicts = nil
		}
	})
	s.Cache.InvalidateState()

	if err != nil && s.Logger != nil {
		s.Logger.Warnf("proxy guard check failed: %v", err)
	}
	if len(healed) > 0 && s.Logger != nil {
		s.Logger.Infof("proxy guard healed system proxy on: %s", strings.Join(healed, ", "))
	}
	if !mapsEqual(s.lastConflicts, conflicts) {
		if s.Logger != nil {
			if len(conflicts) > 0 {
				s.Logger.Warnf("proxy guard skipped third-party proxy: %s", formatConflicts(conflicts))
			} else if len(s.lastConflicts) > 0 {
				s.Logger.Infof("proxy guard third-party proxy conflict cleared")
			}
		}
		s.lastConflicts = cloneStringMap(conflicts)
	}
}

func (s *Scheduler) stepSubscriptions(ctx context.Context, cfg *config.Config, pf *config.ProfilesFile, st *State, now time.Time) {
	if !cfg.Subscription.AutoUpdate || s.SubUpdater == nil || pf == nil {
		return
	}

	for i := range pf.Profiles {
		if ctx.Err() != nil {
			return
		}
		p := &pf.Profiles[i]
		intervalMin, _, enabled := p.EffectiveUpdateIntervalMin(cfg.Subscription)
		if !enabled || intervalMin <= 0 {
			continue
		}

		var subSt SubUpdateState
		if st != nil && st.Subscriptions != nil {
			subSt = st.Subscriptions[p.Name]
		}
		if subSt.NextRetryAt > 0 && now.Unix() < subSt.NextRetryAt {
			continue
		}

		lastUpdated := p.Updated
		if lastUpdated == 0 {
			lastUpdated = subSt.LastSuccessAt
		}
		interval := time.Duration(intervalMin) * time.Minute
		due := lastUpdated == 0 || !now.Before(time.Unix(lastUpdated, 0).Add(interval))
		if !due {
			continue
		}

		outcome, err := s.SubUpdater(ctx, p.Name)
		_ = UpdateState(s.Paths.AutonomyStateFile, func(cur *State) {
			if cur.Subscriptions == nil {
				cur.Subscriptions = make(map[string]SubUpdateState)
			}
			entry := cur.Subscriptions[p.Name]
			entry.LastAttemptAt = now.Unix()
			if err != nil {
				entry.FailureCount++
				entry.LastOutcome = "failed"
				entry.LastError = err.Error()
				entry.NextRetryAt = now.Add(BackoffDuration(entry.FailureCount)).Unix()
			} else {
				entry.FailureCount = 0
				entry.NextRetryAt = 0
				entry.LastError = ""
				entry.LastSuccessAt = now.Unix()
				if outcome == "" {
					outcome = "updated"
				}
				entry.LastOutcome = outcome
			}
			cur.Subscriptions[p.Name] = entry
		})
		s.Cache.InvalidateState()

		if err != nil {
			if s.Logger != nil {
				s.Logger.Errorf("subscription %q auto-update failed (retry in %s): %v",
					p.Name, BackoffDuration(subSt.FailureCount+1), err)
			}
		} else {
			s.Cache.InvalidateProfiles()
			if s.Logger != nil {
				s.Logger.Infof("subscription %q auto-update: %s", p.Name, outcome)
			}
		}
	}
}

func (s *Scheduler) stepGeoData(ctx context.Context, cfg *config.Config, st *State, now time.Time) {
	if !cfg.Subscription.GeoAutoUpdate || s.GeoUpdater == nil {
		return
	}
	var geoSt GeoUpdateState
	if st != nil {
		geoSt = st.GeoData
	}
	if geoSt.NextRetryAt > 0 && now.Unix() < geoSt.NextRetryAt {
		return
	}

	lastAt := geoSt.LastSuccessAt
	if lastAt == 0 {
		workdir := strings.TrimSpace(cfg.Core.Workdir)
		if workdir == "" {
			workdir = s.Paths.RuntimeDir
		}
		if workdir != "" {
			if info, err := os.Stat(filepath.Join(workdir, "geosite.dat")); err == nil && !info.IsDir() {
				lastAt = info.ModTime().Unix()
			}
		}
	}

	hours := cfg.Subscription.GeoUpdateIntervalHours
	if hours <= 0 {
		hours = 168
	}
	interval := time.Duration(hours) * time.Hour
	due := lastAt == 0 || !now.Before(time.Unix(lastAt, 0).Add(interval))
	if !due {
		return
	}

	err := s.GeoUpdater(ctx)
	_ = UpdateState(s.Paths.AutonomyStateFile, func(cur *State) {
		cur.GeoData.LastAttemptAt = now.Unix()
		if err != nil {
			cur.GeoData.FailureCount++
			cur.GeoData.LastOutcome = "failed"
			cur.GeoData.LastError = err.Error()
			cur.GeoData.NextRetryAt = now.Add(BackoffDuration(cur.GeoData.FailureCount)).Unix()
		} else {
			cur.GeoData.FailureCount = 0
			cur.GeoData.NextRetryAt = 0
			cur.GeoData.LastError = ""
			cur.GeoData.LastSuccessAt = now.Unix()
			cur.GeoData.LastOutcome = "updated"
		}
	})
	s.Cache.InvalidateState()

	if err != nil {
		if s.Logger != nil {
			s.Logger.Errorf("geodata auto-update failed (retry in %s): %v",
				BackoffDuration(geoSt.FailureCount+1), err)
		}
	} else if s.Logger != nil {
		s.Logger.Infof("geodata auto-update: updated")
	}
}

func cloneStringMap(in map[string]string) map[string]string {
	if len(in) == 0 {
		return nil
	}
	out := make(map[string]string, len(in))
	for k, v := range in {
		out[k] = v
	}
	return out
}

func mapsEqual(a, b map[string]string) bool {
	if len(a) != len(b) {
		return false
	}
	for k, v := range a {
		if bv, ok := b[k]; !ok || bv != v {
			return false
		}
	}
	return true
}

func formatConflicts(conflicts map[string]string) string {
	keys := make([]string, 0, len(conflicts))
	for k := range conflicts {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	parts := make([]string, 0, len(keys))
	for _, k := range keys {
		parts = append(parts, fmt.Sprintf("%s (%s)", k, conflicts[k]))
	}
	return strings.Join(parts, "; ")
}
