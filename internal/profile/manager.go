package profile

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode"

	"clashctl/internal/autonomy"
	"clashctl/internal/config"
	"clashctl/internal/enhance"
)

// ProfileSummary describes a configured profile along with its live node count.
type ProfileSummary struct {
	Name                 string
	Type                 string
	URL                  string
	File                 string
	Updated              int64
	Nodes                int
	IsCurrent            bool
	OptionIntervalMin    int
	EffectiveIntervalMin int
	IntervalSource       string
	Extra                config.ProfileExtra
}

// UpdateOptions configures remote subscription updates.
type UpdateOptions struct {
	ProxyMode       string
	IgnoreScript    bool
	SkipIfUnchanged bool
	DirectClient    *http.Client
	ProxyClient     *http.Client
}

// UpdateResult summarizes the outcome of updating a remote subscription profile.
type UpdateResult struct {
	Name       string
	OldNodes   int
	NewNodes   int
	Reloaded   bool
	Unchanged  bool
	UsedProxy  bool
	BackupName string
	Warnings   []string
}

// Manager coordinates profile CRUD, enhancement compilation, backup/rollback,
// and mihomo hot-reload operations.
type Manager struct {
	cfg       *config.Config
	paths     config.Paths
	reloader  Reloader
	validator func(tmpPath string) error
}

// NewManager creates a profile Manager.
func NewManager(cfg *config.Config, paths config.Paths, reloader Reloader, validator func(tmpPath string) error) *Manager {
	if cfg == nil {
		cfg = config.DefaultConfigWithPaths(paths)
	}
	if strings.TrimSpace(cfg.Core.Workdir) != "" {
		paths.RuntimeDir = cfg.Core.Workdir
	}
	if strings.TrimSpace(cfg.Core.Config) != "" {
		paths.RuntimeConfig = cfg.Core.Config
	}
	return &Manager{
		cfg:       cfg,
		paths:     paths,
		reloader:  reloader,
		validator: validator,
	}
}

// Add imports a remote subscription URL or local YAML file as a named profile.
// If setCurrent is true or this is the first profile, it becomes current and
// builds/validates the runtime configuration.
func (m *Manager) Add(ctx context.Context, name, source string, setCurrent bool, dlOpts DownloadOptions) (*config.Profile, error) {
	name = strings.TrimSpace(name)
	source = strings.TrimSpace(source)
	if name == "" {
		return nil, fmt.Errorf("profile name must not be empty")
	}
	if source == "" {
		return nil, fmt.Errorf("profile source must not be empty")
	}

	pf, err := config.LoadProfiles(m.paths.ProfilesFile)
	if err != nil {
		return nil, fmt.Errorf("load profiles: %w", err)
	}
	if _, idx := pf.Find(name); idx >= 0 {
		return nil, fmt.Errorf("profile %q already exists", name)
	}

	var (
		data     []byte
		extra    config.ProfileExtra
		profType string
		profURL  string
	)

	if isHTTPURL(source) {
		effOpts := m.mergeDownloadOptions(ctx, dlOpts)
		data, extra, _, err = Download(ctx, source, effOpts)
		if err != nil {
			return nil, fmt.Errorf("download subscription %q: %w", name, err)
		}
		profType = "remote"
		profURL = source
	} else {
		expanded, err := config.ExpandPath(source)
		if err != nil {
			return nil, fmt.Errorf("expand profile source path %q: %w", source, err)
		}
		data, err = os.ReadFile(expanded)
		if err != nil {
			return nil, fmt.Errorf("read local profile %s: %w", expanded, err)
		}
		if err := ValidateClashYAML(data); err != nil {
			return nil, fmt.Errorf("validate local profile %s: %w", expanded, err)
		}
		profType = "local"
	}

	filename := uniqueProfileFilename(name, pf.Profiles)
	profilePath := filepath.Join(m.paths.ProfilesDir, filename)
	if err := writeFileAtomic(profilePath, data, 0o600); err != nil {
		return nil, fmt.Errorf("write profile %s: %w", profilePath, err)
	}

	prof := config.Profile{
		Name:    name,
		Type:    profType,
		URL:     profURL,
		File:    filename,
		Updated: time.Now().Unix(),
		Extra:   extra,
	}

	shouldActivate := setCurrent || len(pf.Profiles) == 0 || pf.Current == ""
	var (
		rtBytes       []byte
		backup        *BackupInfo
		targetRuntime = m.targetRuntimeConfig()
	)
	if shouldActivate {
		rtBytes, _, err = enhance.BuildRuntimeConfig(m.cfg, &prof, enhance.Options{
			ProfilesDir: m.paths.ProfilesDir,
		})
		if err != nil {
			_ = os.Remove(profilePath)
			return nil, fmt.Errorf("build runtime config for %q: %w", prof.Name, err)
		}
		if err := validateDataWithTemp(filepath.Dir(targetRuntime), rtBytes, m.validator); err != nil {
			_ = os.Remove(profilePath)
			return nil, fmt.Errorf("validate runtime config for %q: %w", prof.Name, err)
		}

		oldActiveFile := ""
		if cur, curErr := pf.CurrentProfile(); curErr == nil {
			oldActiveFile = cur.File
		}
		if m.hasExistingConfigs(oldActiveFile) {
			backup, err = CreateBackup(m.paths, oldActiveFile)
			if err != nil {
				_ = os.Remove(profilePath)
				return nil, fmt.Errorf("create backup before activating %q: %w", prof.Name, err)
			}
		}

		if err := enhance.WriteRuntimeConfigAtomic(targetRuntime, rtBytes, nil); err != nil {
			_ = os.Remove(profilePath)
			return nil, fmt.Errorf("write runtime config for %q: %w", prof.Name, err)
		}
		pf.Current = prof.Name
	}

	pf.Profiles = append(pf.Profiles, prof)
	if err := config.SaveProfiles(m.paths.ProfilesFile, pf); err != nil {
		_ = os.Remove(profilePath)
		if backup != nil {
			_ = RestoreBackup(ctx, m.paths, backup.Name, nil, nil)
		}
		return nil, fmt.Errorf("save profiles.yaml: %w", err)
	}

	if shouldActivate && m.reloader != nil && m.reloader.IsRunning(ctx) {
		if err := m.reloader.PutConfigs(ctx, targetRuntime, true); err != nil {
			_ = os.Remove(profilePath)
			if backup != nil {
				if rbErr := RestoreBackup(ctx, m.paths, backup.Name, nil, nil); rbErr != nil {
					return nil, fmt.Errorf("reload config for %q (%w); rollback failed: %v", prof.Name, err, rbErr)
				}
			}
			return nil, fmt.Errorf("reload config for %q: %w", prof.Name, err)
		}
	}

	return &prof, nil
}

// Remove deletes a profile from profiles.yaml and removes its YAML file.
// Removing the current profile is rejected unless force is true; when forced and
// other profiles remain, the new current profile is compiled and hot-reloaded.
func (m *Manager) Remove(ctx context.Context, name string, force bool) error {
	name = strings.TrimSpace(name)
	if name == "" {
		return fmt.Errorf("profile name must not be empty")
	}

	pf, err := config.LoadProfiles(m.paths.ProfilesFile)
	if err != nil {
		return fmt.Errorf("load profiles: %w", err)
	}

	p, idx := pf.Find(name)
	if idx < 0 {
		return fmt.Errorf("profile %q not found", name)
	}

	isCurrent := isCurrentProfile(pf, p)
	if isCurrent && !force {
		return fmt.Errorf("cannot remove current profile %q without force", p.Name)
	}

	removedFile := p.File
	pf.Profiles = append(pf.Profiles[:idx], pf.Profiles[idx+1:]...)

	var (
		nextRTBytes   []byte
		hasNextRT     bool
		targetRuntime = m.targetRuntimeConfig()
	)
	if isCurrent {
		if len(pf.Profiles) > 0 {
			pf.Current = pf.Profiles[0].Name
			nextRTBytes, _, err = enhance.BuildRuntimeConfig(m.cfg, &pf.Profiles[0], enhance.Options{
				ProfilesDir: m.paths.ProfilesDir,
			})
			if err != nil {
				return fmt.Errorf("build runtime config for fallback profile %q: %w", pf.Current, err)
			}
			if err := validateDataWithTemp(filepath.Dir(targetRuntime), nextRTBytes, m.validator); err != nil {
				return fmt.Errorf("validate runtime config for fallback profile %q: %w", pf.Current, err)
			}
			hasNextRT = true
		} else {
			pf.Current = ""
		}
	}

	if err := config.SaveProfiles(m.paths.ProfilesFile, pf); err != nil {
		return fmt.Errorf("save profiles.yaml: %w", err)
	}

	if hasNextRT {
		if err := enhance.WriteRuntimeConfigAtomic(targetRuntime, nextRTBytes, nil); err != nil {
			return fmt.Errorf("write runtime config for %q: %w", pf.Current, err)
		}
		if m.reloader != nil && m.reloader.IsRunning(ctx) {
			if err := m.reloader.PutConfigs(ctx, targetRuntime, true); err != nil {
				return fmt.Errorf("reload config for %q: %w", pf.Current, err)
			}
		}
	}

	if removedFile != "" {
		profilePath := filepath.Join(m.paths.ProfilesDir, removedFile)
		if err := os.Remove(profilePath); err != nil && !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("remove profile file %s: %w", profilePath, err)
		}
	}
	return nil
}

// List returns summaries of all configured profiles, including node counts.
func (m *Manager) List() ([]ProfileSummary, error) {
	pf, err := config.LoadProfiles(m.paths.ProfilesFile)
	if err != nil {
		return nil, fmt.Errorf("load profiles: %w", err)
	}

	summaries := make([]ProfileSummary, 0, len(pf.Profiles))
	for i := range pf.Profiles {
		p := &pf.Profiles[i]
		nodes := 0
		if p.File != "" {
			if data, err := os.ReadFile(filepath.Join(m.paths.ProfilesDir, p.File)); err == nil {
				if n, _, _, _, _, countErr := CountSummary(data); countErr == nil {
					nodes = n
				}
			}
		}
		effMin, effSrc, _ := p.EffectiveUpdateIntervalMin(m.cfg.Subscription)
		summaries = append(summaries, ProfileSummary{
			Name:                 p.Name,
			Type:                 p.Type,
			URL:                  p.URL,
			File:                 p.File,
			Updated:              p.Updated,
			Nodes:                nodes,
			IsCurrent:            isCurrentProfile(pf, p),
			OptionIntervalMin:    p.Option.UpdateInterval,
			EffectiveIntervalMin: effMin,
			IntervalSource:       effSrc,
			Extra:                p.Extra,
		})
	}
	return summaries, nil
}

// Use switches the current profile, builds and validates the runtime config,
// creates a backup of existing configs, updates live files, and hot-reloads
// mihomo if running (rolling back from backup on reload failure).
func (m *Manager) Use(ctx context.Context, name string, ignoreScript bool) error {
	name = strings.TrimSpace(name)
	if name == "" {
		return fmt.Errorf("profile name must not be empty")
	}

	pf, err := config.LoadProfiles(m.paths.ProfilesFile)
	if err != nil {
		return fmt.Errorf("load profiles: %w", err)
	}

	p, idx := pf.Find(name)
	if idx < 0 {
		return fmt.Errorf("profile %q not found", name)
	}

	rtBytes, _, err := enhance.BuildRuntimeConfig(m.cfg, p, enhance.Options{
		ProfilesDir:  m.paths.ProfilesDir,
		IgnoreScript: ignoreScript,
	})
	if err != nil {
		return fmt.Errorf("build runtime config for %q: %w", p.Name, err)
	}

	targetRuntime := m.targetRuntimeConfig()
	if err := validateDataWithTemp(filepath.Dir(targetRuntime), rtBytes, m.validator); err != nil {
		return fmt.Errorf("validate runtime config for %q: %w", p.Name, err)
	}

	oldActiveFile := ""
	if cur, curErr := pf.CurrentProfile(); curErr == nil {
		oldActiveFile = cur.File
	}

	var backup *BackupInfo
	if m.hasExistingConfigs(oldActiveFile) {
		backup, err = CreateBackup(m.paths, oldActiveFile)
		if err != nil {
			return fmt.Errorf("create backup before switching profile: %w", err)
		}
	}

	pf.Current = p.Name
	if err := config.SaveProfiles(m.paths.ProfilesFile, pf); err != nil {
		return fmt.Errorf("save profiles.yaml: %w", err)
	}

	if err := enhance.WriteRuntimeConfigAtomic(targetRuntime, rtBytes, nil); err != nil {
		if backup != nil {
			_ = RestoreBackup(ctx, m.paths, backup.Name, nil, nil)
		}
		return fmt.Errorf("write runtime config: %w", err)
	}

	if m.reloader != nil && m.reloader.IsRunning(ctx) {
		if err := m.reloader.PutConfigs(ctx, targetRuntime, true); err != nil {
			if backup != nil {
				if rbErr := RestoreBackup(ctx, m.paths, backup.Name, nil, nil); rbErr != nil {
					return fmt.Errorf("reload config for %q (%w); rollback failed: %v", p.Name, err, rbErr)
				}
			}
			return fmt.Errorf("reload config for %q: %w", p.Name, err)
		}
	}
	return nil
}

// Update downloads and validates the latest subscription for name (defaulting to
// the current profile when name is empty), builds and validates the runtime
// configuration before modifying live files, creates a backup, and hot-reloads
// mihomo if running and updating the current profile (rolling back on error).
func (m *Manager) Update(ctx context.Context, name string, opts UpdateOptions) (*UpdateResult, error) {
	pf, err := config.LoadProfiles(m.paths.ProfilesFile)
	if err != nil {
		return nil, fmt.Errorf("load profiles: %w", err)
	}

	var p *config.Profile
	if strings.TrimSpace(name) == "" {
		p, err = pf.CurrentProfile()
		if err != nil {
			return nil, err
		}
	} else {
		var idx int
		p, idx = pf.Find(name)
		if idx < 0 {
			return nil, fmt.Errorf("profile %q not found", name)
		}
	}

	if p.Type != "remote" || strings.TrimSpace(p.URL) == "" {
		return nil, fmt.Errorf("profile %q is not a remote subscription (type=%q)", p.Name, p.Type)
	}

	isCurrent := isCurrentProfile(pf, p)
	liveProfilePath := filepath.Join(m.paths.ProfilesDir, p.File)

	oldNodes := 0
	var existingBody []byte
	var hasExistingBody bool
	if existingData, readErr := os.ReadFile(liveProfilePath); readErr == nil {
		existingBody = existingData
		hasExistingBody = true
		if n, _, _, _, _, countErr := CountSummary(existingData); countErr == nil {
			oldNodes = n
		}
	}

	dlOpts := m.mergeDownloadOptions(ctx, DownloadOptions{
		ProxyMode:    opts.ProxyMode,
		DirectClient: opts.DirectClient,
		ProxyClient:  opts.ProxyClient,
	})

	body, _, rawUserInfo, usedProxy, err := downloadWithRawHeader(ctx, p.URL, dlOpts)
	if err != nil {
		return nil, fmt.Errorf("download subscription %q: %w", p.Name, err)
	}

	newNodes, _, _, _, _, err := CountSummary(body)
	if err != nil {
		return nil, fmt.Errorf("count nodes for %q: %w", p.Name, err)
	}

	rtBytes, warnings, err := m.buildAndValidateCandidate(p, body, opts.IgnoreScript)
	if err != nil {
		return nil, err
	}

	targetRuntime := m.targetRuntimeConfig()
	if opts.SkipIfUnchanged && hasExistingBody && bytes.Equal(existingBody, body) {
		runtimeUnchanged := !isCurrent
		if isCurrent {
			if existingRT, rtReadErr := os.ReadFile(targetRuntime); rtReadErr == nil && bytes.Equal(existingRT, rtBytes) {
				runtimeUnchanged = true
			}
		}
		if runtimeUnchanged {
			p.Updated = time.Now().Unix()
			p.Extra = mergeSubscriptionUserInfo(p.Extra, rawUserInfo)
			if err := config.SaveProfiles(m.paths.ProfilesFile, pf); err != nil {
				return nil, fmt.Errorf("save profiles.yaml: %w", err)
			}
			return &UpdateResult{
				Name:      p.Name,
				OldNodes:  oldNodes,
				NewNodes:  newNodes,
				Unchanged: true,
				UsedProxy: usedProxy,
				Warnings:  warnings,
			}, nil
		}
	}

	backup, err := CreateBackup(m.paths, p.File)
	if err != nil {
		return nil, fmt.Errorf("create backup before updating %q: %w", p.Name, err)
	}

	if err := writeFileAtomic(liveProfilePath, body, 0o600); err != nil {
		return nil, fmt.Errorf("write updated profile %s: %w", liveProfilePath, err)
	}

	p.Updated = time.Now().Unix()
	p.Extra = mergeSubscriptionUserInfo(p.Extra, rawUserInfo)
	if err := config.SaveProfiles(m.paths.ProfilesFile, pf); err != nil {
		_ = RestoreBackup(ctx, m.paths, backup.Name, nil, nil)
		return nil, fmt.Errorf("save profiles.yaml: %w", err)
	}

	if isCurrent {
		if err := enhance.WriteRuntimeConfigAtomic(targetRuntime, rtBytes, nil); err != nil {
			_ = RestoreBackup(ctx, m.paths, backup.Name, nil, nil)
			return nil, fmt.Errorf("write runtime config: %w", err)
		}
	}

	reloaded := false
	if isCurrent && m.reloader != nil && m.reloader.IsRunning(ctx) {
		if err := m.reloader.PutConfigs(ctx, targetRuntime, true); err != nil {
			if rbErr := RestoreBackup(ctx, m.paths, backup.Name, nil, nil); rbErr != nil {
				return nil, fmt.Errorf("reload config after updating %q (%w); rollback failed: %v", p.Name, err, rbErr)
			}
			return nil, fmt.Errorf("reload config after updating %q (rolled back to backup %s): %w", p.Name, backup.Name, err)
		}
		reloaded = true
	}

	return &UpdateResult{
		Name:       p.Name,
		OldNodes:   oldNodes,
		NewNodes:   newNodes,
		Reloaded:   reloaded,
		UsedProxy:  usedProxy,
		BackupName: backup.Name,
		Warnings:   warnings,
	}, nil
}

// UpdateAll updates all configured remote subscription profiles.
func (m *Manager) UpdateAll(ctx context.Context, opts UpdateOptions) ([]*UpdateResult, error) {
	pf, err := config.LoadProfiles(m.paths.ProfilesFile)
	if err != nil {
		return nil, fmt.Errorf("load profiles: %w", err)
	}

	var remoteNames []string
	for i := range pf.Profiles {
		if pf.Profiles[i].Type == "remote" {
			remoteNames = append(remoteNames, pf.Profiles[i].Name)
		}
	}

	results := make([]*UpdateResult, 0, len(remoteNames))
	var errs []error
	for _, name := range remoteNames {
		res, err := m.Update(ctx, name, opts)
		if err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", name, err))
			continue
		}
		results = append(results, res)
	}
	return results, errors.Join(errs...)
}

// SetInterval validates and updates option.update_interval for the named remote profile.
func (m *Manager) SetInterval(name string, intervalMin int) (*config.Profile, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return nil, fmt.Errorf("profile name must not be empty")
	}
	if err := config.ValidateProfileIntervalMin(intervalMin); err != nil {
		return nil, err
	}

	pf, err := config.LoadProfiles(m.paths.ProfilesFile)
	if err != nil {
		return nil, fmt.Errorf("load profiles: %w", err)
	}
	p, idx := pf.Find(name)
	if idx < 0 {
		return nil, fmt.Errorf("profile %q not found", name)
	}
	if p.Type != "remote" {
		return nil, fmt.Errorf("cannot set auto-update interval on local profile %q", p.Name)
	}

	p.Option.UpdateInterval = intervalMin
	if err := config.SaveProfiles(m.paths.ProfilesFile, pf); err != nil {
		return nil, fmt.Errorf("save profiles.yaml: %w", err)
	}
	cp := *p
	return &cp, nil
}

// Rename changes a profile's display name in profiles.yaml (and current pointer /
// autonomy state key when present) without modifying or interrupting the live YAML file.
func (m *Manager) Rename(oldName, newName string) (*config.Profile, error) {
	oldName = strings.TrimSpace(oldName)
	newName = strings.TrimSpace(newName)
	if oldName == "" {
		return nil, fmt.Errorf("current profile name must not be empty")
	}
	if newName == "" {
		return nil, fmt.Errorf("new profile name must not be empty")
	}

	pf, err := config.LoadProfiles(m.paths.ProfilesFile)
	if err != nil {
		return nil, fmt.Errorf("load profiles: %w", err)
	}
	p, idx := pf.Find(oldName)
	if idx < 0 {
		return nil, fmt.Errorf("profile %q not found", oldName)
	}
	if p.Name == newName {
		cp := *p
		return &cp, nil
	}
	if _, dupIdx := pf.Find(newName); dupIdx >= 0 {
		return nil, fmt.Errorf("profile %q already exists", newName)
	}

	prevName := p.Name
	wasCurrent := isCurrentProfile(pf, p)
	p.Name = newName
	if wasCurrent {
		pf.Current = newName
	}
	if err := config.SaveProfiles(m.paths.ProfilesFile, pf); err != nil {
		return nil, fmt.Errorf("save profiles.yaml: %w", err)
	}

	if m.paths.AutonomyStateFile != "" {
		_ = autonomy.UpdateState(m.paths.AutonomyStateFile, func(st *autonomy.State) {
			if st.Subscriptions == nil {
				return
			}
			if sub, ok := st.Subscriptions[prevName]; ok {
				st.Subscriptions[newName] = sub
				delete(st.Subscriptions, prevName)
			}
		})
	}

	cp := *p
	return &cp, nil
}

func (m *Manager) buildAndValidateCandidate(prof *config.Profile, body []byte, ignoreScript bool) ([]byte, []string, error) {
	if err := os.MkdirAll(m.paths.ProfilesDir, 0o755); err != nil {
		return nil, nil, fmt.Errorf("create profiles directory %s: %w", m.paths.ProfilesDir, err)
	}

	tmpFile, err := os.CreateTemp(m.paths.ProfilesDir, ".tmp-profile-*.yaml")
	if err != nil {
		return nil, nil, fmt.Errorf("create temp profile file: %w", err)
	}
	tmpPath := tmpFile.Name()
	defer os.Remove(tmpPath)

	if _, err := tmpFile.Write(body); err != nil {
		_ = tmpFile.Close()
		return nil, nil, fmt.Errorf("write temp profile file: %w", err)
	}
	if err := tmpFile.Close(); err != nil {
		return nil, nil, fmt.Errorf("close temp profile file: %w", err)
	}

	candidate := *prof
	candidate.File = filepath.Base(tmpPath)

	rtBytes, warnings, err := enhance.BuildRuntimeConfig(m.cfg, &candidate, enhance.Options{
		ProfilesDir:  m.paths.ProfilesDir,
		IgnoreScript: ignoreScript,
	})
	if err != nil {
		return nil, nil, fmt.Errorf("build runtime config for %q: %w", prof.Name, err)
	}

	if err := validateDataWithTemp(filepath.Dir(m.targetRuntimeConfig()), rtBytes, m.validator); err != nil {
		return nil, nil, fmt.Errorf("validate runtime config for %q: %w", prof.Name, err)
	}
	return rtBytes, warnings, nil
}

func (m *Manager) mergeDownloadOptions(ctx context.Context, opts DownloadOptions) DownloadOptions {
	if strings.TrimSpace(opts.UserAgent) == "" {
		opts.UserAgent = m.cfg.Subscription.UserAgent
	}
	if strings.TrimSpace(opts.ProxyMode) == "" {
		opts.ProxyMode = m.cfg.Subscription.ProxyMode
	}
	if opts.Timeout <= 0 && m.cfg.Subscription.TimeoutSec > 0 {
		opts.Timeout = time.Duration(m.cfg.Subscription.TimeoutSec) * time.Second
	}
	if strings.TrimSpace(opts.LocalProxyURL) == "" && m.cfg.Core.MixedPort > 0 {
		isRunning := m.reloader != nil && m.reloader.IsRunning(ctx)
		if isRunning || strings.EqualFold(strings.TrimSpace(opts.ProxyMode), "force") {
			opts.LocalProxyURL = fmt.Sprintf("http://127.0.0.1:%d", m.cfg.Core.MixedPort)
		}
	}
	return opts
}

func (m *Manager) targetRuntimeConfig() string {
	if m.cfg != nil && strings.TrimSpace(m.cfg.Core.Config) != "" {
		return m.cfg.Core.Config
	}
	return m.paths.RuntimeConfig
}

func (m *Manager) hasExistingConfigs(activeProfileFile string) bool {
	candidates := []string{m.paths.ProfilesFile, m.targetRuntimeConfig()}
	if activeProfileFile != "" {
		candidates = append(candidates, filepath.Join(m.paths.ProfilesDir, activeProfileFile))
	}
	for _, p := range candidates {
		if p == "" {
			continue
		}
		if _, err := os.Stat(p); err == nil {
			return true
		}
	}
	return false
}

func isCurrentProfile(pf *config.ProfilesFile, p *config.Profile) bool {
	if pf == nil || p == nil || pf.Current == "" {
		return false
	}
	return pf.Current == p.Name || (p.UID != "" && pf.Current == p.UID)
}

func isHTTPURL(source string) bool {
	lower := strings.ToLower(strings.TrimSpace(source))
	return strings.HasPrefix(lower, "http://") || strings.HasPrefix(lower, "https://")
}

func uniqueProfileFilename(name string, existing []config.Profile) string {
	base := sanitizeProfileBase(name)
	used := make(map[string]struct{}, len(existing))
	for _, p := range existing {
		used[strings.ToLower(p.File)] = struct{}{}
	}

	candidate := base + ".yaml"
	if _, exists := used[strings.ToLower(candidate)]; !exists {
		return candidate
	}
	for i := 2; ; i++ {
		candidate = fmt.Sprintf("%s-%d.yaml", base, i)
		if _, exists := used[strings.ToLower(candidate)]; !exists {
			return candidate
		}
	}
}

func sanitizeProfileBase(name string) string {
	var b strings.Builder
	b.Grow(len(name))
	lastDash := false
	for _, r := range strings.TrimSpace(name) {
		switch {
		case unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_' || r == '-':
			b.WriteRune(r)
			lastDash = false
		default:
			if !lastDash && b.Len() > 0 {
				b.WriteByte('-')
				lastDash = true
			}
		}
	}
	out := strings.Trim(b.String(), "-.")
	if out == "" {
		return "profile"
	}
	return out
}
