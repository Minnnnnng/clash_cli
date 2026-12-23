package tui

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"clashctl/internal/config"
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
	return cfg.Clone()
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
	case "esc":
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
	case "h", "left":
		return m.cycleSettingsItem(-1)
	case "l", "right":
		return m.cycleSettingsItem(1)
	case " ":
		return m.toggleSettingsItem()
	case "enter":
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
		return 3
	case catUpdates:
		return 6
	default:
		return 0
	}
}

func (m Model) cycleOrToggleSettingsField(key string, step int) (Model, tea.Cmd) {
	cfg := m.settings.working
	if cfg == nil {
		return m, nil
	}
	spec, err := cfg.CycleOrToggleFieldStep(key, step)
	if err != nil {
		m.setToast(err.Error(), toastErr)
		return m, nil
	}
	if spec.Key == "ui.theme" {
		m.theme = NewThemeWithName(cfg.UI.Theme, m.opts.NoColor)
	}
	if spec.Key == "ui.icons" {
		m.icons = ResolveIcons(cfg.UI.Icons, m.opts.ASCIIIcons)
	}
	m.settings.markDirty(spec.Section)
	return m, m.autoSaveSettingsCmd(spec.Section)
}

func (m Model) toggleSettingsItem() (Model, tea.Cmd) {
	return m.cycleSettingsItem(1)
}

func (m Model) cycleSettingsItem(step int) (Model, tea.Cmd) {
	if m.settings.working == nil {
		return m, nil
	}
	switch settingsCategory(m.settings.catIdx) {
	case catCore:
		if m.settings.itemIdx == 1 {
			return m.cycleOrToggleSettingsField("core.log_level", step)
		}
		if step > 0 && m.settings.itemIdx >= 7 {
			return m.activateSettingsItem()
		}
	case catProxy:
		switch m.settings.itemIdx {
		case 0:
			return m.cycleOrToggleSettingsField("proxy.enabled", step)
		case 1:
			return m.cycleOrToggleSettingsField("proxy.socks", step)
		case 4:
			return m.cycleOrToggleSettingsField("proxy.guard", step)
		case 6, 7:
			if step > 0 {
				return m.activateSettingsItem()
			}
		}
	case catSubscription:
		switch m.settings.itemIdx {
		case 0:
			return m.cycleOrToggleSettingsField("subscription.proxy_mode", step)
		case 3:
			return m.cycleOrToggleSettingsField("subscription.auto_update", step)
		case 5:
			return m.cycleOrToggleSettingsField("subscription.geo_auto_update", step)
		case 7:
			if step > 0 {
				return m.activateSettingsItem()
			}
		}
	case catTest:
		if step > 0 && m.settings.itemIdx == 3 {
			return m.activateSettingsItem()
		}
	case catService:
		if m.settings.itemIdx == 1 {
			return m.cycleOrToggleSettingsField("service.auto_start", step)
		}
		if step > 0 && m.settings.itemIdx >= 2 {
			return m.activateSettingsItem()
		}
	case catUI:
		switch m.settings.itemIdx {
		case 0:
			return m.cycleOrToggleSettingsField("ui.theme", step)
		case 1:
			return m.cycleOrToggleSettingsField("ui.icons", step)
		case 2:
			if step > 0 {
				return m.activateSettingsItem()
			}
		}
	case catUpdates:
		if step > 0 {
			return m.activateSettingsItem()
		}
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
			m.openTextEditModal("test.concurrency", "Probe Concurrency", "Recommended 1..128 (default 8)", strconv.Itoa(cfg.Test.Concurrency))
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
		case 0, 1:
			return m.toggleSettingsItem()
		case 2:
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
	if fieldID == "proxy.bypass.item" {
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

	spec, err := cfg.SetField(fieldID, val)
	if err != nil {
		if spec.Key == "" {
			return m, nil
		}
		m.setToast(err.Error(), toastErr)
		return m, nil
	}
	m.settings.markDirty(spec.Section)
	return m, m.autoSaveSettingsCmd(spec.Section)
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
		m.icons = ResolveIcons(def.UI.Icons, m.opts.ASCIIIcons)
		section = "ui"
	default:
		return m, nil
	}
	m.settings.markDirty(section)
	return m, m.autoSaveSettingsCmd(section)
}
