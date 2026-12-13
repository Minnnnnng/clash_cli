package autonomy

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"clashctl/internal/config"
)

func newTestPaths(t *testing.T) config.Paths {
	t.Helper()
	home, err := os.MkdirTemp("/tmp", "cc-auto-*")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(home) })
	paths := config.PathsFromHome(home)
	if err := config.EnsureDirs(paths); err != nil {
		t.Fatal(err)
	}
	return paths
}

func TestConfigCacheStatGatingAndErrorRetention(t *testing.T) {
	paths := newTestPaths(t)
	cfg := config.DefaultConfigWithPaths(paths)
	if err := config.SaveConfig(paths.ConfigFile, cfg); err != nil {
		t.Fatal(err)
	}
	pf := &config.ProfilesFile{
		Current: "main",
		Profiles: []config.Profile{
			{Name: "main", Type: "remote", URL: "https://example.com/sub", File: "main.yaml"},
		},
	}
	if err := config.SaveProfiles(paths.ProfilesFile, pf); err != nil {
		t.Fatal(err)
	}
	if err := SetDesiredProxy(paths.AutonomyStateFile, true); err != nil {
		t.Fatal(err)
	}

	logger := NewLogger(paths.AutonomyLog)
	cache := NewConfigCache(paths, nil, logger)

	for i := 0; i < 10; i++ {
		gotCfg, gotPf, gotSt := cache.Refresh()
		if gotCfg.Core.MixedPort != 7897 || len(gotPf.Profiles) != 1 || gotSt.DesiredProxy != DesiredProxyOn {
			t.Fatalf("unexpected cached values on iter %d", i)
		}
	}
	if cache.ConfigLoads != 1 || cache.ProfilesLoads != 1 || cache.StateLoads != 1 {
		t.Fatalf("expected 1 parse per unchanged file, got cfg=%d prof=%d state=%d",
			cache.ConfigLoads, cache.ProfilesLoads, cache.StateLoads)
	}

	// Corrupt config.yaml: cache must log once and retain previous valid snapshot.
	if err := os.WriteFile(paths.ConfigFile, []byte(":::invalid"), 0o600); err != nil {
		t.Fatal(err)
	}
	now := time.Now().Add(2 * time.Second)
	_ = os.Chtimes(paths.ConfigFile, now, now)

	gotCfg, _, _ := cache.Refresh()
	if gotCfg.Core.MixedPort != 7897 {
		t.Fatalf("expected retained mixed_port=7897 on corrupt YAML, got %d", gotCfg.Core.MixedPort)
	}
	if cache.ConfigLoads != 2 {
		t.Fatalf("expected ConfigLoads=2 after file change, got %d", cache.ConfigLoads)
	}

	// Subsequent refresh without changes must not re-parse or spam log.
	cache.Refresh()
	if cache.ConfigLoads != 2 {
		t.Fatalf("expected ConfigLoads to remain 2, got %d", cache.ConfigLoads)
	}
}

func TestLoggerRotationAndPermissions(t *testing.T) {
	paths := newTestPaths(t)
	now := time.Date(2026, 12, 13, 10, 0, 0, 0, time.UTC)
	logger := NewLoggerWithLimit(paths.AutonomyLog, 120, func() time.Time { return now })

	for i := 0; i < 6; i++ {
		logger.Infof("event number %d with enough payload to rotate log", i)
	}

	info, err := os.Stat(paths.AutonomyLog)
	if err != nil {
		t.Fatalf("stat autonomy.log: %v", err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("autonomy.log perm = %o, want 0600", info.Mode().Perm())
	}
	if _, err := os.Stat(paths.AutonomyLog + ".1"); err != nil {
		t.Fatalf("expected rotated autonomy.log.1: %v", err)
	}
}

func TestSchedulerGuardDesiredProxyAndAntiClobber(t *testing.T) {
	paths := newTestPaths(t)
	cfg := config.DefaultConfigWithPaths(paths)
	cfg.Proxy.Guard = true
	cfg.Proxy.GuardIntervalSec = 30
	if err := config.SaveConfig(paths.ConfigFile, cfg); err != nil {
		t.Fatal(err)
	}

	now := time.Unix(1_700_000_000, 0)
	logger := NewLogger(paths.AutonomyLog)
	cache := NewConfigCache(paths, cfg, logger)

	guardCalls := 0
	var healedOut []string
	var conflictsOut map[string]string

	sched := &Scheduler{
		Paths:       paths,
		Cache:       cache,
		Logger:      logger,
		Clock:       func() time.Time { return now },
		IsCoreReady: func(context.Context) bool { return true },
		GuardFn: func(_ context.Context, _ config.ProxyConfig, _ int) ([]string, map[string]string, error) {
			guardCalls++
			return healedOut, conflictsOut, nil
		},
	}

	// 1. desired_proxy=off suppresses Guard completely.
	if err := SetDesiredProxy(paths.AutonomyStateFile, false); err != nil {
		t.Fatal(err)
	}
	sched.Step(context.Background())
	if guardCalls != 0 {
		t.Fatalf("expected 0 guard calls when desired_proxy=off, got %d", guardCalls)
	}

	// 2. desired_proxy=on triggers Guard heal and writes state/log.
	if err := SetDesiredProxy(paths.AutonomyStateFile, true); err != nil {
		t.Fatal(err)
	}
	healedOut = []string{"Wi-Fi"}
	sched.Step(context.Background())
	if guardCalls != 1 {
		t.Fatalf("expected 1 guard call, got %d", guardCalls)
	}
	st, err := LoadState(paths.AutonomyStateFile)
	if err != nil {
		t.Fatal(err)
	}
	if len(st.Guard.HealedServices) != 1 || st.Guard.HealedServices[0] != "Wi-Fi" {
		t.Fatalf("unexpected healed services: %+v", st.Guard)
	}

	// 3. Before 30s interval elapses, Guard does not re-run.
	now = now.Add(15 * time.Second)
	sched.Step(context.Background())
	if guardCalls != 1 {
		t.Fatalf("expected guard throttled before 30s, got %d", guardCalls)
	}

	// 4. After 30s, third-party conflict is recorded once without log spam on repeat.
	now = now.Add(20 * time.Second)
	healedOut = nil
	conflictsOut = map[string]string{"Wi-Fi": "HTTP=127.0.0.1:8888"}
	sched.Step(context.Background())

	now = now.Add(35 * time.Second)
	sched.Step(context.Background())

	logBytes, err := os.ReadFile(paths.AutonomyLog)
	if err != nil {
		t.Fatal(err)
	}
	if cnt := strings.Count(string(logBytes), "skipped third-party proxy"); cnt != 1 {
		t.Fatalf("expected conflict warning logged once (deduped), got %d:\n%s", cnt, string(logBytes))
	}
}

func TestSchedulerSubscriptionsAndExponentialBackoff(t *testing.T) {
	paths := newTestPaths(t)
	cfg := config.DefaultConfigWithPaths(paths)
	cfg.Proxy.Guard = false
	cfg.Subscription.AutoUpdate = true
	cfg.Subscription.UpdateIntervalMin = 60
	if err := config.SaveConfig(paths.ConfigFile, cfg); err != nil {
		t.Fatal(err)
	}

	now := time.Unix(1_700_000_000, 0)
	pf := &config.ProfilesFile{
		Current: "sub1",
		Profiles: []config.Profile{
			{Name: "sub1", Type: "remote", URL: "https://example.com/1", File: "sub1.yaml", Updated: now.Add(-65 * time.Minute).Unix()},
			{Name: "sub-off", Type: "remote", URL: "https://example.com/2", File: "sub2.yaml", Updated: now.Add(-65 * time.Minute).Unix(), Option: config.ProfileOption{UpdateInterval: -1}},
			{Name: "loc", Type: "local", File: "loc.yaml"},
		},
	}
	if err := config.SaveProfiles(paths.ProfilesFile, pf); err != nil {
		t.Fatal(err)
	}

	logger := NewLogger(paths.AutonomyLog)
	cache := NewConfigCache(paths, cfg, logger)

	var subCalls []string
	var subErr error
	subOutcome := "reloaded"

	sched := &Scheduler{
		Paths:       paths,
		Cache:       cache,
		Logger:      logger,
		Clock:       func() time.Time { return now },
		IsCoreReady: func(context.Context) bool { return true },
		SubUpdater: func(_ context.Context, name string) (string, error) {
			subCalls = append(subCalls, name)
			return subOutcome, subErr
		},
	}

	// Failure 1 -> backoff 5m
	subErr = errors.New("network unreachable")
	sched.Step(context.Background())
	if len(subCalls) != 1 || subCalls[0] != "sub1" {
		t.Fatalf("expected only sub1 called, got %v", subCalls)
	}
	st, _ := LoadState(paths.AutonomyStateFile)
	if st.Subscriptions["sub1"].FailureCount != 1 || st.Subscriptions["sub1"].NextRetryAt != now.Add(5*time.Minute).Unix() {
		t.Fatalf("unexpected backoff after failure 1: %+v", st.Subscriptions["sub1"])
	}

	// At +4m, still in backoff
	now = now.Add(4 * time.Minute)
	sched.Step(context.Background())
	if len(subCalls) != 1 {
		t.Fatalf("expected backoff suppression at +4m, calls=%v", subCalls)
	}

	// At +5m, failure 2 -> backoff 15m
	now = now.Add(1 * time.Minute)
	sched.Step(context.Background())
	if len(subCalls) != 2 {
		t.Fatalf("expected retry at +5m, calls=%v", subCalls)
	}
	st, _ = LoadState(paths.AutonomyStateFile)
	if st.Subscriptions["sub1"].FailureCount != 2 || st.Subscriptions["sub1"].NextRetryAt != now.Add(15*time.Minute).Unix() {
		t.Fatalf("unexpected backoff after failure 2: %+v", st.Subscriptions["sub1"])
	}

	// At +15m, failure 3 -> backoff 60m
	now = now.Add(15 * time.Minute)
	sched.Step(context.Background())
	st, _ = LoadState(paths.AutonomyStateFile)
	if st.Subscriptions["sub1"].FailureCount != 3 || st.Subscriptions["sub1"].NextRetryAt != now.Add(60*time.Minute).Unix() {
		t.Fatalf("unexpected backoff after failure 3: %+v", st.Subscriptions["sub1"])
	}

	// At +60m, success resets failure count & backoff
	now = now.Add(60 * time.Minute)
	subErr = nil
	subOutcome = "unchanged"
	sched.Step(context.Background())
	st, _ = LoadState(paths.AutonomyStateFile)
	if st.Subscriptions["sub1"].FailureCount != 0 || st.Subscriptions["sub1"].NextRetryAt != 0 || st.Subscriptions["sub1"].LastOutcome != "unchanged" {
		t.Fatalf("expected reset after success, got %+v", st.Subscriptions["sub1"])
	}
}

func TestSchedulerGeoDataBaselineFromDiskAndBackoff(t *testing.T) {
	paths := newTestPaths(t)
	cfg := config.DefaultConfigWithPaths(paths)
	cfg.Proxy.Guard = false
	cfg.Subscription.AutoUpdate = false
	cfg.Subscription.GeoAutoUpdate = true
	cfg.Subscription.GeoUpdateIntervalHours = 24
	if err := config.SaveConfig(paths.ConfigFile, cfg); err != nil {
		t.Fatal(err)
	}

	now := time.Unix(1_700_000_000, 0)
	geoPath := filepath.Join(paths.RuntimeDir, "geosite.dat")
	if err := os.WriteFile(geoPath, []byte("geo"), 0o644); err != nil {
		t.Fatal(err)
	}
	recent := now.Add(-2 * time.Hour)
	_ = os.Chtimes(geoPath, recent, recent)

	cache := NewConfigCache(paths, cfg, nil)
	geoCalls := 0
	sched := &Scheduler{
		Paths:       paths,
		Cache:       cache,
		Clock:       func() time.Time { return now },
		IsCoreReady: func(context.Context) bool { return true },
		GeoUpdater: func(context.Context) error {
			geoCalls++
			return nil
		},
	}

	// geosite.dat is only 2h old, interval is 24h -> must NOT run immediately on boot
	sched.Step(context.Background())
	if geoCalls != 0 {
		t.Fatalf("expected 0 geoCalls when geosite.dat is fresh, got %d", geoCalls)
	}

	// Advance +22h -> now 24h elapsed -> triggers once
	now = now.Add(22 * time.Hour)
	sched.Step(context.Background())
	if geoCalls != 1 {
		t.Fatalf("expected 1 geoCall after 24h, got %d", geoCalls)
	}
}
