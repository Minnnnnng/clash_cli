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
	"github.com/charmbracelet/lipgloss"

	"clashctl/internal/autonomy"
	"clashctl/internal/config"
	"clashctl/internal/profile"
	"clashctl/internal/service"
)

type settingsCategory int

const (
	catCore settingsCategory = iota
	catProxy
	catSubscription
	catTest
	catService
	catFiles
	catUI
	catUpdates
)

const settingsCategoryCount = 8

type settingsState struct {
	focus             paneFocus
	catIdx            int
	itemIdx           int
	working           *config.Config
	dirty             bool
	needsRestart      bool
	savedNeedsRestart bool

	svcStatus     *service.StatusInfo
	availServices []string

	checkingMihomo  bool
	upgradingMihomo bool
	mihomoLatest    string
	mihomoSource    string
	mihomoCheckErr  string
	mihomoCheckedAt time.Time

	updatingGeo  bool
	geoUpdateErr string
	geoUpdatedAt time.Time

	updatingProviders bool
	providersSummary  string
	providersErr      string
	providersAt       time.Time

	updatingSubs bool
	subsSummary  string
	subsErr      string
	subsAt       time.Time
}

type mihomoCheckResultMsg struct {
	latest string
	source string
	err    error
	at     time.Time
}

type mihomoUpgradeResultMsg struct {
	restarted  bool
	restartErr error
	err        error
	at         time.Time
}

type geoUpdateResultMsg struct {
	err error
	at  time.Time
}

type providersUpdateResultMsg struct {
	proxyCount int
	ruleCount  int
	errCount   int
	lastErr    string
	err        error
	at         time.Time
}

type subsUpdateResultMsg struct {
	count int
	err   error
	at    time.Time
}

type serviceStatusMsg struct {
	info *service.StatusInfo
	err  error
}

type availServicesMsg struct {
	services []string
}

func (s *settingsState) markDirty(section string) {
	s.dirty = true
	if section == "core" {
		s.needsRestart = true
	}
}

func cloneConfig(cfg *config.Config) *config.Config {
	if cfg == nil {
		return nil
	}
	cp := *cfg
	cp.Proxy.Services = append([]string(nil), cfg.Proxy.Services...)
	cp.Proxy.Bypass = append([]string(nil), cfg.Proxy.Bypass...)
	return &cp
}

func (m Model) handleSettingsKey(msg tea.KeyMsg) (Model, tea.Cmd) {
	if msg.String() == "ctrl+s" {
		return m, m.saveSettingsCmd()
	}

	if m.settings.focus == paneLeft {
		switch msg.String() {
		case "j", "down":
			if m.settings.catIdx < settingsCategoryCount-1 {
				m.settings.catIdx++
				m.settings.itemIdx = 0
			}
		case "k", "up":
			if m.settings.catIdx > 0 {
				m.settings.catIdx--
				m.settings.itemIdx = 0
			}
		case "g":
			m.settings.catIdx = 0
			m.settings.itemIdx = 0
		case "G":
			m.settings.catIdx = settingsCategoryCount - 1
			m.settings.itemIdx = 0
		case "l", "right", "enter":
			m.settings.focus = paneRight
			m.settings.itemIdx = 0
			if settingsCategory(m.settings.catIdx) == catService {
				return m, m.loadServiceStatusCmd()
			}
			if settingsCategory(m.settings.catIdx) == catUpdates && m.settings.mihomoLatest == "" && !m.settings.checkingMihomo {
				return m.startMihomoCheck()
			}
		}
		return m, nil
	}

	// paneRight
	maxItems := m.settingsItemCount(settingsCategory(m.settings.catIdx))
	switch msg.String() {
	case "h", "left", "esc":
		m.settings.focus = paneLeft
		return m, nil
	case "j", "down":
		if m.settings.itemIdx < maxItems-1 {
			m.settings.itemIdx++
		}
	case "k", "up":
		if m.settings.itemIdx > 0 {
			m.settings.itemIdx--
		}
	case "g":
		m.settings.itemIdx = 0
	case "G":
		if maxItems > 0 {
			m.settings.itemIdx = maxItems - 1
		}
	case " ":
		return m.toggleSettingsItem()
	case "l", "right", "enter":
		return m.activateSettingsItem()
	case "u":
		if settingsCategory(m.settings.catIdx) == catUpdates {
			return m.startGeoUpdate()
		}
	case "a":
		if settingsCategory(m.settings.catIdx) == catProxy {
			return m, m.reapplySysProxyCmd()
		}
	case "E":
		if settingsCategory(m.settings.catIdx) == catService {
			m.setToast("Enabling launchd service...", toastInfo)
			return m, m.serviceEnableCmd()
		}
	case "D":
		if settingsCategory(m.settings.catIdx) == catService {
			m.setToast("Disabling launchd service...", toastInfo)
			return m, m.serviceDisableCmd()
		}
	case "K":
		if settingsCategory(m.settings.catIdx) == catService {
			m.setToast("Restarting launchd service...", toastInfo)
			return m, m.serviceKickstartCmd()
		}
	case "r":
		if settingsCategory(m.settings.catIdx) == catService {
			return m, m.loadServiceStatusCmd()
		}
		if settingsCategory(m.settings.catIdx) == catUpdates {
			return m.startMihomoCheck()
		}
	case "c":
		if settingsCategory(m.settings.catIdx) == catFiles {
			return m, m.openMergeEditorCmd()
		}
		if settingsCategory(m.settings.catIdx) == catUpdates {
			return m.startMihomoCheck()
		}
	case "U":
		if settingsCategory(m.settings.catIdx) == catUpdates {
			return m.promptMihomoUpgrade()
		}
	case "p":
		if settingsCategory(m.settings.catIdx) == catUpdates {
			return m.startProvidersUpdate()
		}
	case "s":
		if settingsCategory(m.settings.catIdx) == catUpdates {
			return m.startSubscriptionsUpdate()
		}
	case "F":
		if settingsCategory(m.settings.catIdx) == catUpdates {
			m.setToast("Flushing FakeIP & DNS cache...", toastInfo)
			return m, m.flushDNSCmd()
		}
	}
	return m, nil
}

func (m Model) settingsItemCount(cat settingsCategory) int {
	switch cat {
	case catCore:
		return 9
	case catProxy:
		return 8
	case catSubscription:
		return 8
	case catTest:
		return 4
	case catService:
		return 6
	case catFiles:
		return len(m.settingsFilesList())
	case catUI:
		return 2
	case catUpdates:
		return 6
	default:
		return 0
	}
}

func (m Model) toggleSettingsItem() (Model, tea.Cmd) {
	cfg := m.settings.working
	if cfg == nil {
		return m, nil
	}
	switch settingsCategory(m.settings.catIdx) {
	case catCore:
		if m.settings.itemIdx == 1 {
			levels := []string{"debug", "info", "warning", "error", "silent"}
			cfg.Core.LogLevel = cycleString(cfg.Core.LogLevel, levels)
			m.settings.markDirty("core")
			return m, m.autoSaveSettingsCmd("core")
		}
		if m.settings.itemIdx >= 7 {
			return m.activateSettingsItem()
		}
	case catProxy:
		switch m.settings.itemIdx {
		case 0:
			cfg.Proxy.Enabled = !cfg.Proxy.Enabled
			m.settings.markDirty("proxy")
			return m, m.autoSaveSettingsCmd("proxy")
		case 1:
			cfg.Proxy.Socks = !cfg.Proxy.Socks
			m.settings.markDirty("proxy")
			return m, m.autoSaveSettingsCmd("proxy")
		case 4:
			cfg.Proxy.Guard = !cfg.Proxy.Guard
			m.settings.markDirty("proxy")
			return m, m.autoSaveSettingsCmd("proxy")
		case 6, 7:
			return m.activateSettingsItem()
		}
	case catSubscription:
		switch m.settings.itemIdx {
		case 0:
			modes := []string{"auto", "direct", "force"}
			cfg.Subscription.ProxyMode = cycleString(cfg.Subscription.ProxyMode, modes)
			m.settings.markDirty("subscription")
			return m, m.autoSaveSettingsCmd("subscription")
		case 3:
			cfg.Subscription.AutoUpdate = !cfg.Subscription.AutoUpdate
			m.settings.markDirty("subscription")
			return m, m.autoSaveSettingsCmd("subscription")
		case 5:
			cfg.Subscription.GeoAutoUpdate = !cfg.Subscription.GeoAutoUpdate
			m.settings.markDirty("subscription")
			return m, m.autoSaveSettingsCmd("subscription")
		case 7:
			return m.activateSettingsItem()
		}
	case catTest:
		if m.settings.itemIdx == 3 {
			return m.activateSettingsItem()
		}
	case catService:
		if m.settings.itemIdx == 1 {
			cfg.Service.AutoStart = !cfg.Service.AutoStart
			m.settings.markDirty("service")
			return m, m.autoSaveSettingsCmd("service")
		}
		if m.settings.itemIdx >= 2 {
			return m.activateSettingsItem()
		}
	case catUI:
		if m.settings.itemIdx == 0 {
			cfg.UI.Theme = cycleString(cfg.UI.Theme, ThemeNames)
			m.theme = NewThemeWithName(cfg.UI.Theme, m.opts.NoColor)
			m.settings.markDirty("ui")
			return m, m.autoSaveSettingsCmd("ui")
		}
		if m.settings.itemIdx == 1 {
			return m.activateSettingsItem()
		}
	case catUpdates:
		return m.activateSettingsItem()
	}
	return m, nil
}

func (m *Model) promptResetSettings(label string) {
	m.openConfirmModal(
		"Reset "+label+" Settings",
		[]string{fmt.Sprintf("Reset all %s settings to defaults and save config.yaml?", label)},
		confirmResetSettings,
		"",
	)
}

func (m Model) activateSettingsItem() (Model, tea.Cmd) {
	cfg := m.settings.working
	if cfg == nil {
		return m, nil
	}
	switch settingsCategory(m.settings.catIdx) {
	case catCore:
		switch m.settings.itemIdx {
		case 0:
			m.openTextEditModal("core.mixed_port", "Mixed Port", "Local mixed proxy port (1..65535)", strconv.Itoa(cfg.Core.MixedPort))
		case 1:
			return m.toggleSettingsItem()
		case 2:
			m.openTextEditModal("core.binary", "mihomo Binary Path", "Leave empty to auto-detect Homebrew / PATH", cfg.Core.Binary)
		case 3:
			m.openTextEditModal("core.workdir", "Runtime Workdir", "Stores runtime config and geo data", cfg.Core.Workdir)
		case 4:
			m.openTextEditModal("core.config", "Runtime Config Path", "YAML path loaded by mihomo", cfg.Core.Config)
		case 5:
			m.openTextEditModal("api.socket", "Unix Socket Path", "macOS sun_path limit < 104 bytes", cfg.API.Socket)
		case 6:
			m.openTextEditModal("api.secret", "Controller Secret", "Optional Bearer secret (leave empty for none)", cfg.API.Secret)
		case 7:
			m.openConfirmModal(
				"Rebuild & Restart Core",
				[]string{"Rebuild and validate runtime config, then safely restart mihomo core."},
				confirmRestartCore,
				"",
			)
		case 8:
			m.promptResetSettings("Core")
		}
	case catProxy:
		switch m.settings.itemIdx {
		case 0, 1, 4:
			return m.toggleSettingsItem()
		case 2:
			m.openListEditorModal("proxy.services", "macOS Network Services (empty = all)", cfg.Proxy.Services, m.settings.availServices)
		case 3:
			m.openListEditorModal("proxy.bypass", "System Proxy Bypass List", cfg.Proxy.Bypass, nil)
		case 5:
			m.openTextEditModal("proxy.guard_interval_sec", "Proxy Guard Interval (sec)", "Polling interval 5..3600 sec (default 30)", strconv.Itoa(cfg.Proxy.GuardIntervalSec))
		case 6:
			return m, m.reapplySysProxyCmd()
		case 7:
			m.promptResetSettings("Proxy")
		}
	case catSubscription:
		switch m.settings.itemIdx {
		case 0, 3, 5:
			return m.toggleSettingsItem()
		case 1:
			m.openTextEditModal("subscription.timeout_sec", "Download Timeout (sec)", "Positive integer seconds (default 60)", strconv.Itoa(cfg.Subscription.TimeoutSec))
		case 2:
			m.openTextEditModal("subscription.user_agent", "Subscription User-Agent", "e.g. clash-verge/v2.4.2", cfg.Subscription.UserAgent)
		case 4:
			m.openTextEditModal("subscription.update_interval_min", "Global Update Interval (min)", "0 (off) or 15..43200 min (default 1440 = 24h)", strconv.Itoa(cfg.Subscription.UpdateIntervalMin))
		case 6:
			m.openTextEditModal("subscription.geo_update_interval_hours", "GeoData Update Interval (hr)", "Positive hours 1..720 (default 168 = 7d)", strconv.Itoa(cfg.Subscription.GeoUpdateIntervalHours))
		case 7:
			m.promptResetSettings("Subscription")
		}
	case catTest:
		switch m.settings.itemIdx {
		case 0:
			m.openTextEditModal("test.url", "Probe URL", "e.g. http://www.gstatic.com/generate_204", cfg.Test.URL)
		case 1:
			m.openTextEditModal("test.timeout_ms", "Probe Timeout (ms)", "Per-node timeout in ms (default 5000)", strconv.Itoa(cfg.Test.TimeoutMs))
		case 2:
			m.openTextEditModal("test.concurrency", "Probe Concurrency", "Recommended 1..64 (default 8)", strconv.Itoa(cfg.Test.Concurrency))
		case 3:
			m.promptResetSettings("Test")
		}
	case catService:
		switch m.settings.itemIdx {
		case 0:
			m.openTextEditModal("service.label", "launchd Service Label", "e.g. local.clashctl", cfg.Service.Label)
		case 1:
			return m.toggleSettingsItem()
		case 2:
			m.setToast("Enabling launchd service...", toastInfo)
			return m, m.serviceEnableCmd()
		case 3:
			m.setToast("Restarting launchd service...", toastInfo)
			return m, m.serviceKickstartCmd()
		case 4:
			m.setToast("Disabling launchd service...", toastInfo)
			return m, m.serviceDisableCmd()
		case 5:
			return m, m.loadServiceStatusCmd()
		}
	case catFiles:
		files := m.settingsFilesList()
		if len(files) > 0 {
			f := files[clamp(m.settings.itemIdx, 0, len(files)-1)]
			if _, err := os.Stat(f.path); os.IsNotExist(err) && filepath.Base(f.path) == "Merge.yaml" {
				return m, m.openMergeEditorCmd()
			}
			return m, m.launchEditorCmd(f.path, filepath.Base(f.path)+" edited")
		}
	case catUI:
		switch m.settings.itemIdx {
		case 0:
			return m.toggleSettingsItem()
		case 1:
			m.promptResetSettings("UI")
		}
	case catUpdates:
		switch m.settings.itemIdx {
		case 0:
			cur := strings.TrimSpace(m.snap.MihomoVersion)
			if m.settings.mihomoLatest != "" && cur != "" && compareSemver(cur, m.settings.mihomoLatest) < 0 && m.isHomebrewMihomo() {
				return m.promptMihomoUpgrade()
			}
			return m.startMihomoCheck()
		case 1:
			return m.promptMihomoUpgrade()
		case 2:
			return m.startGeoUpdate()
		case 3:
			return m.startProvidersUpdate()
		case 4:
			return m.startSubscriptionsUpdate()
		case 5:
			m.setToast("Flushing FakeIP & DNS cache...", toastInfo)
			return m, m.flushDNSCmd()
		}
	}
	return m, nil
}

func (m Model) applySettingsEdit(fieldID, val string, listIdx int) (Model, tea.Cmd) {
	cfg := m.settings.working
	if cfg == nil {
		return m, nil
	}
	candidate := cloneConfig(cfg)

	switch fieldID {
	case "core.mixed_port":
		port, err := strconv.Atoi(val)
		if err != nil {
			m.setToast("Port must be an integer", toastErr)
			return m, nil
		}
		candidate.Core.MixedPort = port
		if err := candidate.NormalizeAndValidate(); err != nil {
			m.setToast(err.Error(), toastErr)
			return m, nil
		}
		*cfg = *candidate
		m.settings.markDirty("core")
		return m, m.autoSaveSettingsCmd("core")
	case "core.binary":
		candidate.Core.Binary = val
		if err := candidate.NormalizeAndValidate(); err != nil {
			m.setToast(err.Error(), toastErr)
			return m, nil
		}
		*cfg = *candidate
		m.settings.markDirty("core")
		return m, m.autoSaveSettingsCmd("core")
	case "core.workdir":
		candidate.Core.Workdir = val
		if err := candidate.NormalizeAndValidate(); err != nil {
			m.setToast(err.Error(), toastErr)
			return m, nil
		}
		*cfg = *candidate
		m.settings.markDirty("core")
		return m, m.autoSaveSettingsCmd("core")
	case "core.config":
		candidate.Core.Config = val
		if err := candidate.NormalizeAndValidate(); err != nil {
			m.setToast(err.Error(), toastErr)
			return m, nil
		}
		*cfg = *candidate
		m.settings.markDirty("core")
		return m, m.autoSaveSettingsCmd("core")
	case "api.socket":
		candidate.API.Socket = val
		if err := candidate.NormalizeAndValidate(); err != nil {
			m.setToast(err.Error(), toastErr)
			return m, nil
		}
		*cfg = *candidate
		m.settings.markDirty("core")
		return m, m.autoSaveSettingsCmd("core")
	case "api.secret":
		cfg.API.Secret = val
		m.settings.markDirty("core")
		return m, m.autoSaveSettingsCmd("core")
	case "subscription.timeout_sec":
		sec, err := strconv.Atoi(val)
		if err != nil || sec <= 0 {
			m.setToast("Timeout must be a positive integer", toastErr)
			return m, nil
		}
		cfg.Subscription.TimeoutSec = sec
		m.settings.markDirty("subscription")
		return m, m.autoSaveSettingsCmd("subscription")
	case "subscription.user_agent":
		if val == "" {
			m.setToast("User-Agent must not be empty", toastErr)
			return m, nil
		}
		cfg.Subscription.UserAgent = val
		m.settings.markDirty("subscription")
		return m, m.autoSaveSettingsCmd("subscription")
	case "proxy.guard_interval_sec":
		sec, err := strconv.Atoi(val)
		if err != nil || sec < 5 || sec > 3600 {
			m.setToast("Guard interval must be 5..3600 sec", toastErr)
			return m, nil
		}
		cfg.Proxy.GuardIntervalSec = sec
		m.settings.markDirty("proxy")
		return m, m.autoSaveSettingsCmd("proxy")
	case "subscription.update_interval_min":
		mins, err := strconv.Atoi(val)
		if err != nil || (mins != 0 && (mins < 15 || mins > 43200)) {
			m.setToast("Update interval must be 0 or 15..43200 min", toastErr)
			return m, nil
		}
		cfg.Subscription.UpdateIntervalMin = mins
		m.settings.markDirty("subscription")
		return m, m.autoSaveSettingsCmd("subscription")
	case "subscription.geo_update_interval_hours":
		hrs, err := strconv.Atoi(val)
		if err != nil || hrs < 1 || hrs > 720 {
			m.setToast("GeoData interval must be 1..720 hours", toastErr)
			return m, nil
		}
		cfg.Subscription.GeoUpdateIntervalHours = hrs
		m.settings.markDirty("subscription")
		return m, m.autoSaveSettingsCmd("subscription")
	case "test.url":
		if !strings.HasPrefix(val, "http://") && !strings.HasPrefix(val, "https://") {
			m.setToast("Probe URL must start with http:// or https://", toastErr)
			return m, nil
		}
		cfg.Test.URL = val
		m.settings.markDirty("test")
		return m, m.autoSaveSettingsCmd("test")
	case "test.timeout_ms":
		ms, err := strconv.Atoi(val)
		if err != nil || ms < 100 {
			m.setToast("Probe timeout must be >= 100 ms", toastErr)
			return m, nil
		}
		cfg.Test.TimeoutMs = ms
		m.settings.markDirty("test")
		return m, m.autoSaveSettingsCmd("test")
	case "test.concurrency":
		c, err := strconv.Atoi(val)
		if err != nil || c < 1 || c > 64 {
			m.setToast("Concurrency must be 1..64", toastErr)
			return m, nil
		}
		cfg.Test.Concurrency = c
		m.settings.markDirty("test")
		return m, m.autoSaveSettingsCmd("test")
	case "service.label":
		if val == "" {
			m.setToast("Service label must not be empty", toastErr)
			return m, nil
		}
		cfg.Service.Label = val
		m.settings.markDirty("service")
		return m, m.autoSaveSettingsCmd("service")
	case "proxy.bypass.item":
		if val != "" && listIdx >= 0 && listIdx < len(cfg.Proxy.Bypass) {
			cfg.Proxy.Bypass[listIdx] = val
			m.settings.markDirty("proxy")
		}
		m.openListEditorModal("proxy.bypass", "System Proxy Bypass List", cfg.Proxy.Bypass, nil)
		if listIdx >= 0 && listIdx < len(m.modal.listItems) {
			m.modal.listCursor = listIdx
		}
		return m, m.autoSaveSettingsCmd("proxy")
	}
	return m, nil
}

func (m Model) resetSettingsCategoryAndSave() (Model, tea.Cmd) {
	if m.settings.working == nil {
		return m, nil
	}
	def := config.DefaultConfigWithPaths(m.deps.Paths)
	var section string
	switch settingsCategory(m.settings.catIdx) {
	case catCore:
		m.settings.working.Core = def.Core
		m.settings.working.API = def.API
		section = "core"
	case catProxy:
		m.settings.working.Proxy = def.Proxy
		section = "proxy"
	case catSubscription:
		m.settings.working.Subscription = def.Subscription
		section = "subscription"
	case catTest:
		m.settings.working.Test = def.Test
		section = "test"
	case catService:
		m.settings.working.Service = def.Service
		section = "service"
	case catUI:
		m.settings.working.UI = def.UI
		m.theme = NewThemeWithName(def.UI.Theme, m.opts.NoColor)
		section = "ui"
	default:
		return m, nil
	}
	m.settings.markDirty(section)
	return m, m.autoSaveSettingsCmd(section)
}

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
	cmd := func() tea.Msg {
		callCtx, cancel := context.WithTimeout(ctx, 90*time.Second)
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

func (m Model) renderSettings(width, height int) string {
	if width <= 80 {
		if m.settings.focus == paneLeft {
			return m.renderSettingsLeftPane(width, height, true)
		}
		return m.renderSettingsRightPane(width, height, true)
	}
	leftW := splitPaneLeftWidth(width)
	rightW := width - leftW
	left := m.renderSettingsLeftPane(leftW, height, m.settings.focus == paneLeft)
	right := m.renderSettingsRightPane(rightW, height, m.settings.focus == paneRight)
	return lipgloss.JoinHorizontal(lipgloss.Top, left, right)
}

func (m Model) renderSettingsLeftPane(width, height int, focused bool) string {
	title := m.icons.Settings + " Settings"
	cats := []struct {
		icon string
		name string
	}{
		{m.icons.Core, "Core (Binary & API)"},
		{m.icons.Proxy, "Proxy (System Proxy)"},
		{m.icons.Sub, "Subscription"},
		{m.icons.Test, "Test (Latency)"},
		{m.icons.Service, "Service (launchd)"},
		{m.icons.Files, "Files ($EDITOR)"},
		{m.icons.Inspect, "UI (Theme)"},
		{m.icons.Sub, "Updates"},
	}
	lines := make([]string, 0, len(cats))
	for i, c := range cats {
		mark := "  "
		if i == m.settings.catIdx {
			mark = "▸ "
		}
		row := fmt.Sprintf("%s%s %s", mark, c.icon, c.name)
		if i == m.settings.catIdx {
			row = m.theme.Title.Render(row)
		}
		lines = append(lines, row)
	}
	lines = appendCardHints(lines, max(width-4, 16), height, "[↑/↓]Select  [→/Enter]Open", m.theme)
	return renderPane(title, lines, width, height, focused, m.theme)
}

func (m Model) renderSettingsRightPane(width, height int, focused bool) string {
	cfg := m.settings.working
	if cfg == nil {
		return renderPane(m.icons.Settings+" Settings", []string{"  Config not loaded"}, width, height, focused, m.theme)
	}

	innerW := max(width-4, 24)
	cat := settingsCategory(m.settings.catIdx)
	var title string
	var fixedHeader []string
	var itemRows []string
	var extraInfo []string
	var footerHint string

	rowLine := func(idx int, label, val, note string) string {
		const (
			labelWidth = 14
			noteWidth  = 24
		)
		mark := "  "
		if focused && idx == m.settings.itemIdx {
			mark = "▸ "
		}

		// Let values occupy all remaining card width. Notes are secondary, so
		// cap their column and keep roughly half of the remaining space
		// available for values on narrow cards.
		available := innerW - len(mark) - labelWidth - 1
		noteText := strings.TrimSpace(note)
		noteW := 0
		if noteText != "" && available >= 12 {
			noteW = min(lipgloss.Width(noteText), min(noteWidth, available/2))
		}
		valW := max(available-noteW, 0)
		if noteW > 0 && valW > 0 {
			valW--
		}
		val = padRightVisual(truncateVisual(val, valW), valW)
		row := fmt.Sprintf("%s%-*s %s", mark, labelWidth, label, val)
		if noteW > 0 {
			row += " " + m.theme.Dim.Render(truncateVisual(noteText, noteW))
		}
		if focused && idx == m.settings.itemIdx {
			row = m.theme.Bold.Render(row)
		}
		return row
	}

	actionRow := func(idx int, label, note string, warn bool) string {
		mark := "  "
		if focused && idx == m.settings.itemIdx {
			mark = "▸ "
		}
		txt := mark + label
		if note != "" {
			txt += "  " + m.theme.Dim.Render(note)
		}
		if focused && idx == m.settings.itemIdx {
			return m.theme.Title.Render(txt)
		}
		if warn {
			return m.theme.Yellow.Render(txt)
		}
		return m.theme.Cyan.Render(txt)
	}

	switch cat {
	case catCore:
		title = m.icons.Core + " Core & API (Auto-Saved · Restart Required)"
		binDisp := cfg.Core.Binary
		if binDisp == "" {
			binDisp = "(auto-detect)"
		}
		secretDisp := "(unset)"
		if cfg.API.Secret != "" {
			secretDisp = "******"
		}
		restartNote := ""
		if m.settings.savedNeedsRestart {
			restartNote = "(pending changes)"
		}
		itemRows = append(itemRows,
			rowLine(0, "mixed_port", fmt.Sprintf("[ %d ]", cfg.Core.MixedPort), "(1..65535)"),
			rowLine(1, "log_level", fmt.Sprintf("< %s >", cfg.Core.LogLevel), "(Space to cycle)"),
			rowLine(2, "binary", binDisp, ""),
			rowLine(3, "workdir", cfg.Core.Workdir, ""),
			rowLine(4, "config", cfg.Core.Config, ""),
			rowLine(5, "api.socket", cfg.API.Socket, "(<104 bytes)"),
			rowLine(6, "api.secret", secretDisp, ""),
			actionRow(7, "[ ↻ Rebuild & Restart Core ]", restartNote, m.settings.savedNeedsRestart),
			actionRow(8, "[ ↺ Reset Core to Defaults ]", "", false),
		)
		footerHint = "[←/Esc]Categories  [Enter/Space]Edit or Run  [Ctrl+R]Restart"

	case catProxy:
		title = m.icons.Proxy + " System Proxy (Auto-Saved)"
		svcDisp := "[] (auto-detect active)"
		if len(cfg.Proxy.Services) > 0 {
			svcDisp = strings.Join(cfg.Proxy.Services, ", ")
		}
		bypassDisp := fmt.Sprintf("%d entries [Enter]Edit", len(cfg.Proxy.Bypass))
		itemRows = append(itemRows,
			rowLine(0, "enabled", boolCheck(cfg.Proxy.Enabled), "Enable macOS system proxy"),
			rowLine(1, "socks", boolCheck(cfg.Proxy.Socks), "Also configure SOCKS5 proxy"),
			rowLine(2, "services", svcDisp, "[Enter] Select"),
			rowLine(3, "bypass", bypassDisp, "[Enter] Edit list"),
			rowLine(4, "guard", boolCheck(cfg.Proxy.Guard), "Auto-heal proxy drift (anti-clobber)"),
			rowLine(5, "guard_sec", fmt.Sprintf("[ %d ]", cfg.Proxy.GuardIntervalSec), "Guard check interval (5..3600s)"),
			actionRow(6, "[ ↻ Re-apply System Proxy (Off -> On) ]", "", false),
			actionRow(7, "[ ↺ Reset Proxy to Defaults ]", "", false),
		)
		footerHint = "[←/Esc]Categories  [Enter/Space]Edit or Run  [a]Re-apply"

	case catSubscription:
		title = m.icons.Sub + " Subscription (Auto-Saved)"
		itemRows = append(itemRows,
			rowLine(0, "proxy_mode", fmt.Sprintf("< %s >", cfg.Subscription.ProxyMode), "(auto/direct/force)"),
			rowLine(1, "timeout_sec", fmt.Sprintf("[ %d ]", cfg.Subscription.TimeoutSec), "(sec)"),
			rowLine(2, "user_agent", cfg.Subscription.UserAgent, ""),
			rowLine(3, "auto_update", boolCheck(cfg.Subscription.AutoUpdate), "Background subscription updates"),
			rowLine(4, "interval_min", fmt.Sprintf("[ %d ]", cfg.Subscription.UpdateIntervalMin), "(0=off or 15..43200m)"),
			rowLine(5, "geo_auto", boolCheck(cfg.Subscription.GeoAutoUpdate), "Low-freq GeoData refresh (off by default)"),
			rowLine(6, "geo_hours", fmt.Sprintf("[ %d ]", cfg.Subscription.GeoUpdateIntervalHours), "(1..720 hours)"),
			actionRow(7, "[ ↺ Reset Subscription to Defaults ]", "", false),
		)
		footerHint = "Note: auto tries direct first, then falls back to local proxy."

	case catTest:
		title = m.icons.Test + " Latency Test (Auto-Saved)"
		itemRows = append(itemRows,
			rowLine(0, "url", cfg.Test.URL, ""),
			rowLine(1, "timeout_ms", fmt.Sprintf("[ %d ]", cfg.Test.TimeoutMs), "(ms)"),
			rowLine(2, "concurrency", fmt.Sprintf("[ %d ]", cfg.Test.Concurrency), "(1..64)"),
			actionRow(3, "[ ↺ Reset Test to Defaults ]", "", false),
		)
		footerHint = "Note: applies to TUI Proxies tests and CLI test command."

	case catService:
		title = m.icons.Service + " Service (launchd)"
		stLine := "Status: checking..."
		plistLine := "Plist: -"
		if st := m.settings.svcStatus; st != nil {
			if st.Loaded && st.PID > 0 {
				stLine = m.theme.Green.Render(fmt.Sprintf("Status: ● Loaded & Running (PID %d)", st.PID))
			} else if st.Loaded {
				stLine = m.theme.Yellow.Render("Status: ● Loaded (no PID)")
			} else if st.PlistExists {
				stLine = m.theme.Yellow.Render("Status: ○ Plist installed, not loaded")
			} else {
				stLine = m.theme.Dim.Render("Status: ○ launchd service not installed")
			}
			plistLine = "Plist: " + truncateVisual(st.PlistPath, max(innerW-10, 14))
		}
		fixedHeader = []string{
			stLine,
			plistLine,
			m.theme.Dim.Render(strings.Repeat("─", innerW)),
		}
		itemRows = append(itemRows,
			rowLine(0, "label", cfg.Service.Label, ""),
			rowLine(1, "auto_start", boolCheck(cfg.Service.AutoStart), "Start on login"),
			actionRow(2, "[ ✓ Install & Enable Service ]", "(service enable)", false),
			actionRow(3, "[ ↻ Restart Service (Kickstart) ]", "", false),
			actionRow(4, "[ ✕ Disable & Remove Service ]", "(service disable)", false),
			actionRow(5, "[ ⟳ Refresh Service Status ]", "", false),
		)
		footerHint = "[←/Esc]Categories  [Enter/Space]Edit or Run  [E/K/D/r]Quick keys"

	case catFiles:
		title = m.icons.Files + " Files ($EDITOR)"
		files := m.settingsFilesList()
		for i, f := range files {
			mark := "  "
			if focused && i == m.settings.itemIdx {
				mark = "▸ "
			}
			existsNote := ""
			if _, err := os.Stat(f.path); os.IsNotExist(err) {
				existsNote = " (missing)"
			}
			row := fmt.Sprintf("%s%d. %s %-20s %s", mark, i+1, f.icon, truncateVisual(f.label, 20), m.theme.Dim.Render(truncateVisual(f.path, max(innerW-32, 10))+existsNote))
			if focused && i == m.settings.itemIdx {
				row = m.theme.Bold.Render(row)
			}
			itemRows = append(itemRows, row)
		}
		footerHint = "[←/Esc]Categories  [Enter]Open in $EDITOR & validate  [c]New Merge.yaml"

	case catUI:
		title = m.icons.Inspect + " UI Theme (Auto-Saved · Live Preview)"
		curTheme := cfg.UI.Theme
		if curTheme == "" {
			curTheme = ThemeTokyoNight
		}
		swatches := strings.Join([]string{
			m.theme.Title.Render("■ Title"),
			m.theme.Green.Render("■ OK"),
			m.theme.Yellow.Render("■ Warn"),
			m.theme.Red.Render("■ Crit"),
			m.theme.Cyan.Render("■ Info"),
			m.theme.Magenta.Render("■ Up"),
		}, "  ")
		itemRows = append(itemRows,
			rowLine(0, "theme", fmt.Sprintf("< %s >", curTheme), "(Space / Enter to cycle)"),
			actionRow(1, "[ ↺ Reset UI Theme to Default ]", "", false),
		)
		extraInfo = append(extraInfo,
			"",
			"  Available: tokyo-night (default) | catppuccin | one-dark",
			"  Preview:   "+swatches,
		)
		footerHint = "[←/Esc]Categories  [Enter/Space]Switch Theme or Reset"

	case catUpdates:
		title = m.icons.Sub + " Updates (Core, Geo & Providers)"
		curVer := strings.TrimSpace(m.snap.MihomoVersion)
		if curVer == "" {
			curVer = "(unknown)"
		}
		var mihomoVal, mihomoNote string
		if m.settings.upgradingMihomo {
			mihomoVal = m.spinner.View(m.theme.Cyan) + " Upgrading..."
			mihomoNote = "brew upgrade mihomo"
		} else if m.settings.checkingMihomo {
			mihomoVal = m.spinner.View(m.theme.Cyan) + " Checking..."
			mihomoNote = "brew -> github"
		} else if m.settings.mihomoCheckErr != "" {
			mihomoVal = curVer + " (check failed)"
			mihomoNote = truncateVisual(m.settings.mihomoCheckErr, 24)
		} else if m.settings.mihomoLatest != "" {
			mihomoNote = "via " + m.settings.mihomoSource
			if curVer != "(unknown)" && compareSemver(curVer, m.settings.mihomoLatest) < 0 {
				mihomoVal = fmt.Sprintf("%s -> %s", curVer, m.settings.mihomoLatest)
			} else {
				mihomoVal = fmt.Sprintf("%s (up to date)", m.settings.mihomoLatest)
			}
		} else {
			mihomoVal = fmt.Sprintf("%s (not checked)", curVer)
			mihomoNote = "[Enter/c] Check latest"
		}

		workdir := cfg.Core.Workdir
		if workdir == "" {
			workdir = m.deps.Paths.RuntimeDir
		}
		present, missing, latestMod := geoDataSummary(workdir)
		var geoVal, geoNote string
		if m.settings.updatingGeo {
			geoVal = m.spinner.View(m.theme.Cyan) + " Updating..."
			geoNote = "POST /configs/geo"
		} else if m.settings.geoUpdateErr != "" {
			geoVal = "Update failed"
			geoNote = truncateVisual(m.settings.geoUpdateErr, 24)
		} else {
			geoVal = fmt.Sprintf("%d/%d files present", len(present), len(present)+len(missing))
			if !m.settings.geoUpdatedAt.IsZero() {
				geoNote = "updated " + m.settings.geoUpdatedAt.Format("15:04:05")
			} else if !latestMod.IsZero() {
				geoNote = "mtime " + latestMod.Format("01-02 15:04")
			} else {
				geoNote = "[Enter/u] Update GeoData"
			}
		}

		var provVal, provNote string
		if m.settings.updatingProviders {
			provVal = m.spinner.View(m.theme.Cyan) + " Refreshing..."
			provNote = "proxy & rule providers"
		} else if m.settings.providersErr != "" && m.settings.providersSummary == "" {
			provVal = "Refresh failed"
			provNote = truncateVisual(m.settings.providersErr, 24)
		} else if m.settings.providersSummary != "" {
			provVal = m.settings.providersSummary
			provNote = "updated " + m.settings.providersAt.Format("15:04:05")
		} else {
			provVal = "Proxy & Rule providers"
			provNote = "[Enter/p] Refresh all"
		}

		var subVal, subNote string
		if m.settings.updatingSubs {
			subVal = m.spinner.View(m.theme.Cyan) + " Updating..."
			subNote = "remote profiles"
		} else if m.settings.subsErr != "" {
			subVal = "Update failed"
			subNote = truncateVisual(m.settings.subsErr, 24)
		} else if m.settings.subsSummary != "" {
			subVal = m.settings.subsSummary
			subNote = "updated " + m.settings.subsAt.Format("15:04:05")
		} else {
			subVal = "Remote profiles"
			subNote = "[Enter/s] Update all"
		}

		upgNote := "Homebrew only"
		upgWarn := false
		if m.settings.mihomoLatest != "" && curVer != "(unknown)" && compareSemver(curVer, m.settings.mihomoLatest) < 0 && m.isHomebrewMihomo() {
			upgNote = "Update available -> " + m.settings.mihomoLatest
			upgWarn = true
		}

		itemRows = append(itemRows,
			rowLine(0, "mihomo Core", mihomoVal, mihomoNote),
			actionRow(1, "[ ↑ Upgrade mihomo (Homebrew) ]", upgNote, upgWarn),
			rowLine(2, "GeoData", geoVal, geoNote),
			rowLine(3, "Providers", provVal, provNote),
			rowLine(4, "Subscriptions", subVal, subNote),
			actionRow(5, "[ ✦ Flush FakeIP & DNS Cache ]", "[F]", false),
		)

		clashctlVer := strings.TrimSpace(m.snap.ClashctlVersion)
		if clashctlVer == "" {
			clashctlVer = "dev"
		}
		var clashctlParts []string
		clashctlParts = append(clashctlParts, clashctlVer)
		if commit := strings.TrimSpace(m.opts.ClashctlCommit); commit != "" && commit != "unknown" && !strings.Contains(clashctlVer, commit) {
			clashctlParts = append(clashctlParts, commit)
		}
		if built := strings.TrimSpace(m.opts.ClashctlBuildDate); built != "" && built != "unknown" {
			clashctlParts = append(clashctlParts, "built "+built)
		}

		extraInfo = append(extraInfo,
			m.theme.Dim.Render(strings.Repeat("─", innerW)),
			fmt.Sprintf("  clashctl         : %s", strings.Join(clashctlParts, " · ")),
			fmt.Sprintf("  Installed mihomo : %s", curVer),
		)
		if m.settings.mihomoLatest != "" && m.settings.mihomoCheckErr == "" {
			statusTxt := m.theme.Green.Render("Up to date")
			if curVer != "(unknown)" && compareSemver(curVer, m.settings.mihomoLatest) < 0 {
				statusTxt = m.theme.Yellow.Render(fmt.Sprintf("Update available (%s -> %s)", curVer, m.settings.mihomoLatest))
			}
			extraInfo = append(extraInfo, fmt.Sprintf("  Latest (%s)  : %s", m.settings.mihomoSource, statusTxt))
			if curVer != "(unknown)" && compareSemver(curVer, m.settings.mihomoLatest) < 0 {
				if m.isHomebrewMihomo() {
					extraInfo = append(extraInfo, "  Upgrade action   : select Upgrade above or press [U]")
				} else {
					extraInfo = append(extraInfo, "  Release page     : github.com/MetaCubeX/mihomo/releases/latest")
				}
			}
		} else if m.settings.mihomoCheckErr != "" {
			extraInfo = append(extraInfo, "  Check error      : "+m.theme.Red.Render(truncateVisual(m.settings.mihomoCheckErr, max(innerW-22, 16))))
		}
		if len(missing) > 0 {
			extraInfo = append(extraInfo, "  GeoData missing  : "+m.theme.Yellow.Render(strings.Join(missing, ", ")))
		} else {
			extraInfo = append(extraInfo, "  GeoData files    : "+m.theme.Green.Render(strings.Join(present, ", ")))
		}
		if m.settings.geoUpdateErr != "" {
			extraInfo = append(extraInfo, "  GeoData error    : "+m.theme.Red.Render(truncateVisual(m.settings.geoUpdateErr, max(innerW-22, 16))))
		}
		if st, err := autonomy.LoadState(m.deps.Paths.AutonomyStateFile); err == nil && st != nil {
			sup := "inactive"
			if autonomy.IsSupervisorActive(st, nil) {
				sup = fmt.Sprintf("active (pid %d)", st.SupervisorPID)
			}
			desired := st.DesiredProxy
			if desired == "" {
				desired = "unset"
			}
			extraInfo = append(extraInfo, fmt.Sprintf("  Autonomy         : %s · desired=%s · guard=%v", sup, desired, cfg.Proxy.Guard))
		}
		footerHint = "[←/Esc]Categories  [Enter]Run  [c]Check  [U]Upgrade  [u]Geo  [p]Prov  [s]Subs  [F]FlushDNS"
	}

	if width <= 80 {
		title += " [←/Esc]Back"
	}

	availBody := max(height-6, 2)
	var lines []string
	lines = append(lines, fixedHeader...)

	remForItems := max(availBody-len(lines), 1)
	if len(itemRows) > remForItems {
		start, end := scrollWindow(m.settings.itemIdx, len(itemRows), remForItems)
		lines = append(lines, itemRows[start:end]...)
	} else {
		lines = append(lines, itemRows...)
		for _, ex := range extraInfo {
			if len(lines) >= availBody {
				break
			}
			lines = append(lines, ex)
		}
	}

	for len(lines) < availBody {
		lines = append(lines, "")
	}
	if len(lines) > availBody {
		lines = lines[:availBody]
	}
	lines = append(lines, m.theme.Dim.Render(strings.Repeat("─", innerW)))
	lines = append(lines, m.theme.Dim.Render(footerHint))
	return renderPane(title, lines, width, height, focused, m.theme)
}

func boolCheck(b bool) string {
	if b {
		return "[✓]"
	}
	return "[ ]"
}

func cycleString(cur string, choices []string) string {
	if len(choices) == 0 {
		return cur
	}
	for i, c := range choices {
		if c == cur {
			return choices[(i+1)%len(choices)]
		}
	}
	return choices[0]
}
