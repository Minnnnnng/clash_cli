package tui

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"clashctl/internal/autonomy"
	"clashctl/internal/config"
	"clashctl/internal/profile"
	"clashctl/internal/service"
)

func (m Model) autoSaveSettingsCmd(section string) tea.Cmd {
	cfgPath := m.deps.Paths.ConfigFile
	working := cloneConfig(m.settings.working)
	needsRestart := section == "core" || m.settings.needsRestart
	depsCfg := m.deps.Config
	return func() tea.Msg {
		if working == nil || cfgPath == "" {
			return actionResultMsg{toast: "Config path empty; cannot save", kind: toastErr, settingsSaveFailed: true}
		}
		if err := config.SaveConfig(cfgPath, working); err != nil {
			return actionResultMsg{toast: "Save config failed: " + err.Error(), kind: toastErr, settingsSaveFailed: true}
		}
		if depsCfg != nil {
			*depsCfg = *working
		}
		msg := "Saved config.yaml"
		if needsRestart {
			msg = "Saved config.yaml (restart core to apply)"
		}
		return actionResultMsg{
			toast:               msg,
			kind:                toastSuccess,
			settingsSaved:       true,
			coreRestartRequired: needsRestart,
		}
	}
}

func (m Model) saveSettingsCmd() tea.Cmd {
	cfgPath := m.deps.Paths.ConfigFile
	working := cloneConfig(m.settings.working)
	needsRestart := m.settings.needsRestart
	depsCfg := m.deps.Config
	return func() tea.Msg {
		if working == nil || cfgPath == "" {
			return actionResultMsg{toast: "Config path empty; cannot save", kind: toastErr}
		}
		if err := config.SaveConfig(cfgPath, working); err != nil {
			return actionResultMsg{toast: "Save config failed: " + err.Error(), kind: toastErr}
		}
		if depsCfg != nil {
			*depsCfg = *working
		}
		msg := "Saved config.yaml"
		if needsRestart {
			msg = "Saved config.yaml (press Ctrl+R to restart core)"
		}
		return actionResultMsg{toast: msg, kind: toastSuccess, settingsSaved: true}
	}
}

func (m Model) reapplySysProxyCmd() tea.Cmd {
	sys := m.deps.SysProxy
	statePath := m.deps.Paths.AutonomyStateFile
	ctx := m.ctx
	return func() tea.Msg {
		if sys == nil {
			return actionResultMsg{toast: "SysProxy manager unavailable", kind: toastErr}
		}
		callCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		_, _ = sys.Off(callCtx)
		svcs, err := sys.On(callCtx)
		if err != nil {
			return actionResultMsg{toast: "Re-apply SysProxy failed: " + err.Error(), kind: toastErr}
		}
		_ = autonomy.SetDesiredProxy(statePath, true)
		return actionResultMsg{toast: fmt.Sprintf("Re-applied SysProxy (%s)", strings.Join(svcs, ", ")), kind: toastSuccess, refreshFast: true}
	}
}

func (m Model) loadServiceStatusCmd() tea.Cmd {
	svc := m.deps.Service
	ctx := m.ctx
	return func() tea.Msg {
		if svc == nil {
			return serviceStatusMsg{err: fmt.Errorf("service manager unavailable")}
		}
		callCtx, cancel := context.WithTimeout(ctx, 4*time.Second)
		defer cancel()
		info, err := svc.Status(callCtx)
		return serviceStatusMsg{info: info, err: err}
	}
}

func (m Model) handleServiceStatus(msg serviceStatusMsg) (Model, tea.Cmd) {
	if msg.err == nil && msg.info != nil {
		m.settings.svcStatus = msg.info
	}
	return m, nil
}

func (m Model) loadAvailServicesCmd() tea.Cmd {
	sys := m.deps.SysProxy
	ctx := m.ctx
	return func() tea.Msg {
		if sys == nil {
			return availServicesMsg{}
		}
		callCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
		defer cancel()
		svcs, _ := sys.Services(callCtx)
		return availServicesMsg{services: svcs}
	}
}

func (m Model) serviceEnableCmd() tea.Cmd {
	svc := m.deps.Service
	coreMgr := m.deps.Core
	resolveSelf := m.deps.ResolveSelfBinary
	cfg := m.settings.working
	paths := m.deps.Paths
	ctx := m.ctx
	return func() tea.Msg {
		if svc == nil {
			return actionResultMsg{toast: "service manager unavailable", kind: toastErr}
		}
		if resolveSelf == nil {
			return actionResultMsg{toast: "Failed to resolve clashctl binary path", kind: toastErr}
		}
		binPath, err := resolveSelf()
		if err != nil {
			return actionResultMsg{toast: err.Error(), kind: toastErr}
		}
		callCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
		defer cancel()
		if coreMgr != nil && !svc.IsLoaded(callCtx) {
			_ = coreMgr.StopDirect(callCtx)
		}
		runAtLoad := true
		label := "local.clashctl"
		if cfg != nil {
			runAtLoad = cfg.Service.AutoStart
			if cfg.Service.Label != "" {
				label = cfg.Service.Label
			}
		}
		pc := service.PlistConfig{
			Label:      label,
			BinaryPath: binPath,
			LogPath:    filepath.Join(paths.LogsDir, "launchd.log"),
			RunAtLoad:  &runAtLoad,
		}
		if err := svc.Enable(callCtx, pc); err != nil {
			return actionResultMsg{toast: "Enable service failed: " + err.Error(), kind: toastErr}
		}
		if runAtLoad && coreMgr != nil {
			_ = coreMgr.WaitReady(callCtx)
		}
		return actionResultMsg{toast: "launchd service enabled", kind: toastSuccess, reloadService: true, refreshFast: true}
	}
}

func (m Model) serviceDisableCmd() tea.Cmd {
	svc := m.deps.Service
	ctx := m.ctx
	return func() tea.Msg {
		if svc == nil {
			return actionResultMsg{toast: "service manager unavailable", kind: toastErr}
		}
		callCtx, cancel := context.WithTimeout(ctx, 12*time.Second)
		defer cancel()
		if err := svc.Disable(callCtx); err != nil {
			return actionResultMsg{toast: "Disable service failed: " + err.Error(), kind: toastErr}
		}
		return actionResultMsg{toast: "launchd service disabled", kind: toastSuccess, reloadService: true, refreshFast: true}
	}
}

func (m Model) serviceKickstartCmd() tea.Cmd {
	svc := m.deps.Service
	coreMgr := m.deps.Core
	ctx := m.ctx
	return func() tea.Msg {
		if svc == nil {
			return actionResultMsg{toast: "service manager unavailable", kind: toastErr}
		}
		callCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
		defer cancel()
		if err := svc.Kickstart(callCtx); err != nil {
			return actionResultMsg{toast: "Restart service failed: " + err.Error(), kind: toastErr}
		}
		if coreMgr != nil {
			_ = coreMgr.WaitReady(callCtx)
		}
		return actionResultMsg{toast: "launchd service restarted", kind: toastSuccess, reloadService: true, refreshFast: true}
	}
}

func (m Model) startMihomoCheck() (Model, tea.Cmd) {
	if m.settings.checkingMihomo {
		return m, nil
	}
	m.settings.checkingMihomo = true
	m.settings.mihomoCheckErr = ""
	checkFn := m.deps.CheckMihomoLatest
	if checkFn == nil {
		checkFn = checkMihomoLatestVersion
	}
	ctx := m.ctx
	cmd := func() tea.Msg {
		callCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
		defer cancel()
		latest, source, err := checkFn(callCtx)
		return mihomoCheckResultMsg{
			latest: latest,
			source: source,
			err:    err,
			at:     time.Now(),
		}
	}
	return m, tea.Batch(cmd, m.syncSpinner())
}

func (m Model) handleMihomoCheckResult(msg mihomoCheckResultMsg) (Model, tea.Cmd) {
	m.settings.checkingMihomo = false
	m.settings.mihomoCheckedAt = msg.at
	m.syncSpinner()
	if msg.err != nil {
		m.settings.mihomoCheckErr = msg.err.Error()
		return m, m.setToastCmd("mihomo version check failed: "+msg.err.Error(), toastErr)
	}
	m.settings.mihomoLatest = msg.latest
	m.settings.mihomoSource = msg.source
	m.settings.mihomoCheckErr = ""

	cur := strings.TrimSpace(m.snap.MihomoVersion)
	if cur != "" && msg.latest != "" {
		if compareSemver(cur, msg.latest) < 0 {
			return m, m.setToastCmd(fmt.Sprintf("mihomo update available: %s -> %s (%s)", cur, msg.latest, msg.source), toastWarn)
		}
		return m, m.setToastCmd(fmt.Sprintf("mihomo is up to date (%s via %s)", msg.latest, msg.source), toastSuccess)
	}
	return m, m.setToastCmd(fmt.Sprintf("Latest mihomo: %s (%s)", msg.latest, msg.source), toastInfo)
}

func (m Model) startGeoUpdate() (Model, tea.Cmd) {
	if m.settings.updatingGeo {
		return m, nil
	}
	if m.deps.Client == nil {
		return m, m.setToastCmd("mihomo client unavailable", toastErr)
	}
	m.settings.updatingGeo = true
	m.settings.geoUpdateErr = ""
	client := m.deps.Client
	ctx := m.ctx
	cmd := func() tea.Msg {
		callCtx, cancel := context.WithTimeout(ctx, 60*time.Second)
		defer cancel()
		err := client.UpdateGeoData(callCtx)
		return geoUpdateResultMsg{
			err: err,
			at:  time.Now(),
		}
	}
	return m, tea.Batch(cmd, m.syncSpinner())
}

func (m Model) handleGeoUpdateResult(msg geoUpdateResultMsg) (Model, tea.Cmd) {
	m.settings.updatingGeo = false
	m.settings.geoUpdatedAt = msg.at
	m.syncSpinner()
	if msg.err != nil {
		m.settings.geoUpdateErr = msg.err.Error()
		return m, m.setToastCmd("GeoData update failed: "+msg.err.Error(), toastErr)
	}
	m.settings.geoUpdateErr = ""
	return m, m.setToastCmd("GeoData updated successfully", toastSuccess)
}

func (m Model) isHomebrewMihomo() bool {
	if m.settings.mihomoSource == "brew" {
		return true
	}
	if m.settings.working != nil {
		bin := strings.TrimSpace(m.settings.working.Core.Binary)
		if bin == "" || strings.Contains(bin, "homebrew") || strings.Contains(bin, "/Cellar/mihomo") || strings.Contains(bin, "/opt/mihomo") {
			return true
		}
	}
	return false
}

func (m Model) promptMihomoUpgrade() (Model, tea.Cmd) {
	if m.settings.upgradingMihomo {
		return m, nil
	}
	if !m.isHomebrewMihomo() {
		return m, m.setToastCmd("Upgrade only supported for Homebrew mihomo", toastWarn)
	}
	if m.deps.UpgradeMihomo == nil && resolveBrewBinary() == "" {
		return m, m.setToastCmd("brew not found in PATH", toastErr)
	}
	lines := []string{
		"Run: brew upgrade mihomo",
	}
	if m.snap.CoreOnline && m.deps.Core != nil {
		lines = append(lines, "And restart the running mihomo core afterwards.")
	}
	m.openConfirmModal("Upgrade mihomo via Homebrew?", lines, confirmUpgradeMihomo, "")
	return m, nil
}

func (m Model) startMihomoUpgrade() (Model, tea.Cmd) {
	if m.settings.upgradingMihomo {
		return m, nil
	}
	m.settings.upgradingMihomo = true
	m.settings.mihomoCheckErr = ""
	upgradeFn := m.deps.UpgradeMihomo
	if upgradeFn == nil {
		upgradeFn = upgradeMihomoViaBrew
	}
	coreMgr := m.deps.Core
	wasRunning := m.snap.CoreOnline
	ctx := m.ctx
	cmd := func() tea.Msg {
		callCtx, cancel := context.WithTimeout(ctx, 120*time.Second)
		defer cancel()
		if err := upgradeFn(callCtx); err != nil {
			return mihomoUpgradeResultMsg{err: err, at: time.Now()}
		}
		var restarted bool
		var restartErr error
		if wasRunning && coreMgr != nil {
			if err := coreMgr.Restart(callCtx); err != nil {
				restartErr = err
			} else {
				restarted = true
			}
		}
		return mihomoUpgradeResultMsg{
			restarted:  restarted,
			restartErr: restartErr,
			at:         time.Now(),
		}
	}
	return m, tea.Batch(cmd, m.syncSpinner())
}

func (m Model) handleMihomoUpgradeResult(msg mihomoUpgradeResultMsg) (Model, tea.Cmd) {
	m.settings.upgradingMihomo = false
	m.syncSpinner()
	if msg.err != nil {
		m.settings.mihomoCheckErr = msg.err.Error()
		return m, m.setToastCmd("mihomo upgrade failed: "+msg.err.Error(), toastErr)
	}
	var toastCmd tea.Cmd
	if msg.restartErr != nil {
		toastCmd = m.setToastCmd("mihomo upgraded, but restart failed: "+msg.restartErr.Error(), toastWarn)
	} else if msg.restarted {
		toastCmd = m.setToastCmd("mihomo upgraded and restarted", toastSuccess)
	} else {
		toastCmd = m.setToastCmd("mihomo upgraded via brew", toastSuccess)
	}
	m, checkCmd := m.startMihomoCheck()
	return m, tea.Batch(toastCmd, m.collectFastCmd(), checkCmd)
}

func upgradeMihomoViaBrew(ctx context.Context) error {
	brewPath := resolveBrewBinary()
	if brewPath == "" {
		return fmt.Errorf("brew not found")
	}
	cmd := exec.CommandContext(ctx, brewPath, "upgrade", "mihomo")
	out, err := cmd.CombinedOutput()
	if err != nil {
		msg := strings.TrimSpace(string(out))
		if msg != "" {
			return fmt.Errorf("%w: %s", err, msg)
		}
		return err
	}
	return nil
}

func (m Model) startProvidersUpdate() (Model, tea.Cmd) {
	if m.settings.updatingProviders {
		return m, nil
	}
	if m.deps.Client == nil {
		return m, m.setToastCmd("mihomo client unavailable", toastErr)
	}
	m.settings.updatingProviders = true
	m.settings.providersErr = ""
	client := m.deps.Client
	ctx := m.ctx
	cmd := func() tea.Msg {
		callCtx, cancel := context.WithTimeout(ctx, 90*time.Second)
		defer cancel()
		proxyProviders, err := client.ProxyProviders(callCtx)
		if err != nil {
			return providersUpdateResultMsg{err: fmt.Errorf("proxy providers: %w", err), at: time.Now()}
		}
		ruleProviders, err := client.RuleProviders(callCtx)
		if err != nil {
			return providersUpdateResultMsg{err: fmt.Errorf("rule providers: %w", err), at: time.Now()}
		}
		var proxyCount, ruleCount, errCount int
		var lastErr string
		for name, info := range proxyProviders {
			if strings.EqualFold(info.VehicleType, "File") {
				continue
			}
			if err := client.UpdateProxyProvider(callCtx, name); err != nil {
				errCount++
				lastErr = err.Error()
			} else {
				proxyCount++
			}
		}
		for name, info := range ruleProviders {
			if strings.EqualFold(info.VehicleType, "File") {
				continue
			}
			if err := client.UpdateRuleProvider(callCtx, name); err != nil {
				errCount++
				lastErr = err.Error()
			} else {
				ruleCount++
			}
		}
		return providersUpdateResultMsg{
			proxyCount: proxyCount,
			ruleCount:  ruleCount,
			errCount:   errCount,
			lastErr:    lastErr,
			at:         time.Now(),
		}
	}
	return m, tea.Batch(cmd, m.syncSpinner())
}

func (m Model) handleProvidersUpdateResult(msg providersUpdateResultMsg) (Model, tea.Cmd) {
	m.settings.updatingProviders = false
	m.settings.providersAt = msg.at
	m.syncSpinner()
	if msg.err != nil {
		m.settings.providersErr = msg.err.Error()
		m.settings.providersSummary = ""
		return m, m.setToastCmd("Providers update failed: "+msg.err.Error(), toastErr)
	}
	summary := fmt.Sprintf("%d proxy + %d rule", msg.proxyCount, msg.ruleCount)
	if msg.errCount > 0 {
		m.settings.providersErr = msg.lastErr
		m.settings.providersSummary = fmt.Sprintf("%s (%d failed)", summary, msg.errCount)
		return m, m.setToastCmd(fmt.Sprintf("Providers updated (%s, %d failed)", summary, msg.errCount), toastWarn)
	}
	m.settings.providersErr = ""
	m.settings.providersSummary = summary
	return m, tea.Batch(m.setToastCmd("Providers updated: "+summary, toastSuccess), m.loadProxiesCmd())
}

func (m Model) startSubscriptionsUpdate() (Model, tea.Cmd) {
	if m.settings.updatingSubs {
		return m, nil
	}
	if m.deps.Profile == nil {
		return m, m.setToastCmd("profile manager unavailable", toastErr)
	}
	m.settings.updatingSubs = true
	m.settings.subsErr = ""
	profMgr := m.deps.Profile
	ctx := m.ctx
	remoteCount := 0
	for _, it := range m.profiles.items {
		if it.Type == "remote" {
			remoteCount++
		}
	}
	timeout := m.profileUpdateTimeout(remoteCount)
	cmd := func() tea.Msg {
		callCtx, cancel := context.WithTimeout(ctx, timeout)
		defer cancel()
		results, err := profMgr.UpdateAll(callCtx, profile.UpdateOptions{})
		if err != nil {
			return subsUpdateResultMsg{err: err, at: time.Now()}
		}
		return subsUpdateResultMsg{
			count: len(results),
			at:    time.Now(),
		}
	}
	return m, tea.Batch(cmd, m.syncSpinner())
}

func (m Model) handleSubsUpdateResult(msg subsUpdateResultMsg) (Model, tea.Cmd) {
	m.settings.updatingSubs = false
	m.settings.subsAt = msg.at
	m.syncSpinner()
	if msg.err != nil {
		m.settings.subsErr = msg.err.Error()
		m.settings.subsSummary = ""
		return m, m.setToastCmd("Subscriptions update failed: "+msg.err.Error(), toastErr)
	}
	m.settings.subsErr = ""
	m.settings.subsSummary = fmt.Sprintf("%d remote profiles", msg.count)
	return m, tea.Batch(
		m.setToastCmd(fmt.Sprintf("Updated %d remote profiles", msg.count), toastSuccess),
		m.loadProfilesCmd(),
		m.loadProxiesCmd(),
	)
}

func checkMihomoLatestVersion(ctx context.Context) (string, string, error) {
	var brewErr error
	if brewPath := resolveBrewBinary(); brewPath != "" {
		cmd := exec.CommandContext(ctx, brewPath, "info", "--json=v2", "mihomo")
		out, err := cmd.Output()
		if err != nil {
			brewErr = fmt.Errorf("brew info: %w", err)
		} else {
			var parsed struct {
				Formulae []struct {
					Versions struct {
						Stable string `json:"stable"`
					} `json:"versions"`
				} `json:"formulae"`
			}
			if jsonErr := json.Unmarshal(out, &parsed); jsonErr != nil {
				brewErr = fmt.Errorf("parse brew info: %w", jsonErr)
			} else if len(parsed.Formulae) > 0 && strings.TrimSpace(parsed.Formulae[0].Versions.Stable) != "" {
				return normalizeVersionTag(parsed.Formulae[0].Versions.Stable), "brew", nil
			} else {
				brewErr = fmt.Errorf("brew formula version empty")
			}
		}
	} else {
		brewErr = fmt.Errorf("brew not found")
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://api.github.com/repos/MetaCubeX/mihomo/releases/latest", nil)
	if err != nil {
		return "", "", fmt.Errorf("brew: %v; github: %w", brewErr, err)
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "clashctl")

	resp, err := (&http.Client{Timeout: 10 * time.Second}).Do(req)
	if err != nil {
		return "", "", fmt.Errorf("brew: %v; github: %w", brewErr, err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 64*1024))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", "", fmt.Errorf("brew: %v; github: HTTP %d", brewErr, resp.StatusCode)
	}
	var release struct {
		TagName string `json:"tag_name"`
	}
	if err := json.Unmarshal(body, &release); err != nil {
		return "", "", fmt.Errorf("brew: %v; github parse: %w", brewErr, err)
	}
	if strings.TrimSpace(release.TagName) == "" {
		return "", "", fmt.Errorf("brew: %v; github tag empty", brewErr)
	}
	return normalizeVersionTag(release.TagName), "github", nil
}

func resolveBrewBinary() string {
	if p, err := exec.LookPath("brew"); err == nil {
		return p
	}
	for _, p := range []string{"/opt/homebrew/bin/brew", "/usr/local/bin/brew"} {
		if info, err := os.Stat(p); err == nil && !info.IsDir() {
			return p
		}
	}
	return ""
}

func normalizeVersionTag(v string) string {
	v = strings.TrimSpace(v)
	if v == "" {
		return ""
	}
	if !strings.HasPrefix(v, "v") && !strings.HasPrefix(v, "V") {
		return "v" + v
	}
	return "v" + strings.TrimPrefix(strings.TrimPrefix(v, "v"), "V")
}

func compareSemver(a, b string) int {
	parse := func(s string) [3]int {
		s = strings.TrimSpace(s)
		s = strings.TrimPrefix(strings.TrimPrefix(s, "v"), "V")
		if idx := strings.IndexAny(s, "-+"); idx >= 0 {
			s = s[:idx]
		}
		parts := strings.Split(s, ".")
		var nums [3]int
		for i := 0; i < 3 && i < len(parts); i++ {
			n, _ := strconv.Atoi(parts[i])
			nums[i] = n
		}
		return nums
	}
	pa, pb := parse(a), parse(b)
	for i := 0; i < 3; i++ {
		if pa[i] < pb[i] {
			return -1
		}
		if pa[i] > pb[i] {
			return 1
		}
	}
	return 0
}

func geoDataSummary(workdir string) (present []string, missing []string, latestMod time.Time) {
	files := []string{"Country.mmdb", "geoip.dat", "geosite.dat"}
	for _, name := range files {
		if workdir == "" {
			missing = append(missing, name)
			continue
		}
		info, err := os.Stat(filepath.Join(workdir, name))
		if err != nil || info.IsDir() {
			missing = append(missing, name)
			continue
		}
		present = append(present, name)
		if info.ModTime().After(latestMod) {
			latestMod = info.ModTime()
		}
	}
	return present, missing, latestMod
}

type settingsFileEntry struct {
	icon  string
	label string
	path  string
}

func (m Model) settingsFilesList() []settingsFileEntry {
	entries := []settingsFileEntry{
		{icon: m.icons.Files, label: "config.yaml", path: m.deps.Paths.ConfigFile},
		{icon: m.icons.Files, label: "profiles.yaml", path: m.deps.Paths.ProfilesFile},
		{icon: m.icons.Enhance, label: "Merge.yaml (global)", path: filepath.Join(m.deps.Paths.ProfilesDir, "Merge.yaml")},
	}
	if p, ok := m.selectedProfile(); ok && p.File != "" {
		entries = append(entries, settingsFileEntry{
			icon:  m.icons.Profiles,
			label: p.Name + " (" + p.File + ")",
			path:  filepath.Join(m.deps.Paths.ProfilesDir, p.File),
		})
	}
	return entries
}
