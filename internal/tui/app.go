package tui

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"clashctl/internal/autonomy"
	"clashctl/internal/config"
	"clashctl/internal/core"
	"clashctl/internal/dashboard"
	"clashctl/internal/doctor"
	"clashctl/internal/mihomo"
	"clashctl/internal/profile"
	"clashctl/internal/service"
	"clashctl/internal/sysproxy"
)

// Tab identifies one of the 5 top-level TUI tabs.
type Tab int

const (
	TabOverview Tab = iota
	TabProxies
	TabProfiles
	TabInspect
	TabSettings
)

const tabCount = 5

// ParseTab parses a CLI --tab flag value into a Tab.
func ParseTab(raw string) (Tab, error) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "", "overview", "1":
		return TabOverview, nil
	case "proxies", "nodes", "2":
		return TabProxies, nil
	case "profiles", "profile", "3":
		return TabProfiles, nil
	case "inspect", "conn", "connections", "logs", "4":
		return TabInspect, nil
	case "settings", "config", "5":
		return TabSettings, nil
	default:
		return TabOverview, fmt.Errorf("unknown tab %q (expected overview|proxies|profiles|inspect|settings)", raw)
	}
}

type paneFocus int

const (
	paneLeft paneFocus = iota
	paneRight
)

type toastKind int

const (
	toastInfo toastKind = iota
	toastSuccess
	toastWarn
	toastErr
)

type toastState struct {
	text string
	kind toastKind
	seq  int
}

type streamHandle struct {
	cancel context.CancelFunc
}

// Options configures TUI refresh cadence, display preferences, and initial tab.
type Options struct {
	ClashctlVersion   string
	ClashctlCommit    string
	ClashctlBuildDate string
	MixedPort         int
	RefreshInterval time.Duration
	ProbeInterval   time.Duration
	ProbeTimeout    time.Duration
	HistoryLen      int
	InitialTab      Tab
	NoColor         bool
	ASCIIIcons      bool
}

func (o Options) withDefaults() Options {
	if o.ClashctlVersion == "" {
		o.ClashctlVersion = "dev"
	}
	if o.MixedPort <= 0 {
		o.MixedPort = 7897
	}
	if o.RefreshInterval <= 0 {
		o.RefreshInterval = time.Second
	}
	if o.ProbeInterval <= 0 {
		o.ProbeInterval = 10 * time.Second
	}
	if o.ProbeTimeout <= 0 {
		o.ProbeTimeout = 5 * time.Second
	}
	if o.HistoryLen <= 0 {
		o.HistoryLen = 120
	}
	return o
}

// SysProxyController abstracts macOS system proxy management.
type SysProxyController interface {
	On(ctx context.Context) ([]string, error)
	Off(ctx context.Context) ([]string, error)
	Status(ctx context.Context) ([]sysproxy.ServiceStatus, error)
	Services(ctx context.Context) ([]string, error)
}

// CoreController abstracts mihomo core process lifecycle management.
type CoreController interface {
	Start(ctx context.Context) error
	Stop(ctx context.Context) error
	Restart(ctx context.Context) error
	StopDirect(ctx context.Context) error
	WaitReady(ctx context.Context) error
	Status(ctx context.Context) (*core.CoreStatus, error)
}

// ServiceController abstracts launchd background service management.
type ServiceController interface {
	Enable(ctx context.Context, pc service.PlistConfig) error
	Disable(ctx context.Context) error
	Kickstart(ctx context.Context) error
	Status(ctx context.Context) (*service.StatusInfo, error)
	IsLoaded(ctx context.Context) bool
	PlistExists() bool
}

// ProfileController abstracts profile CRUD, activation, and remote updates.
type ProfileController interface {
	List() ([]profile.ProfileSummary, error)
	Use(ctx context.Context, name string, ignoreScript bool) error
	Update(ctx context.Context, name string, opts profile.UpdateOptions) (*profile.UpdateResult, error)
	UpdateAll(ctx context.Context, opts profile.UpdateOptions) ([]*profile.UpdateResult, error)
	Add(ctx context.Context, name, source string, setCurrent bool, dlOpts profile.DownloadOptions) (*config.Profile, error)
	Remove(ctx context.Context, name string, force bool) error
}

// DoctorRunner runs the 12-point diagnostic checks.
type DoctorRunner interface {
	RunAll(ctx context.Context) []doctor.CheckResult
}

// Deps bundles all subsystem dependencies required by the TUI.
type Deps struct {
	Client   mihomo.Client
	SysProxy SysProxyController
	Core     CoreController
	Service  ServiceController
	Profile  ProfileController
	Doctor   DoctorRunner
	Config   *config.Config
	Paths    config.Paths

	ResolveSelfBinary func() (string, error)
	ValidateConfig    func(ctx context.Context, tmpPath string) error
	FindProcessOwner  func(ctx context.Context, name string) (int, string, error)
	ProbeFn           func(ctx context.Context, mixedPort int, targets []dashboard.ProbeTarget, timeout time.Duration) []dashboard.ProbeResult
	ProcStatsFn       func(ctx context.Context) (mihomoProc, clashctlProc dashboard.ProcStats)
	EditorCmd         func(path string) *exec.Cmd
	CheckMihomoLatest func(ctx context.Context) (version string, source string, err error)
	UpgradeMihomo     func(ctx context.Context) error
	FlushSystemDNS    func(ctx context.Context) error
}

type metricsTickMsg time.Time
type probeTickMsg time.Time
type doctorTickMsg time.Time
type toastExpireMsg struct {
	seq int
}

type fastMetricsMsg struct {
	now           time.Time
	coreOnline    bool
	mihomoVersion string
	mode          string
	tunEnabled    bool
	mixedPort     int
	sysProxyOn    bool
	sysProxyKnown bool
	conns         *mihomo.ConnectionsResponse
	upRate        int64
	downRate      int64
	hasRate       bool
	mihomoProc    dashboard.ProcStats
	clashctlProc  dashboard.ProcStats
}

type probeResultsMsg struct {
	at      time.Time
	results []dashboard.ProbeResult
	manual  bool
}

type doctorResultsMsg struct {
	runID      int
	manual     bool
	at         time.Time
	results    []doctor.CheckResult
	fixSummary string
	fixKind    toastKind
}

type actionResultMsg struct {
	toast               string
	kind                toastKind
	refreshFast         bool
	reloadProxies       bool
	reloadProfile       bool
	reloadService       bool
	settingsSaved       bool
	settingsSaveFailed   bool
	coreRestartRequired  bool
	coreRestarted        bool
	clearProfileUpdating bool
}

// Model implements tea.Model for the full interactive clashctl TUI.
type Model struct {
	ctx     context.Context
	opts    Options
	deps    Deps
	theme   Theme
	icons   IconSet
	sampler *dashboard.TrafficSampler
	targets []dashboard.ProbeTarget

	width    int
	height   int
	quitting bool

	activeTab Tab
	modal     modalState
	toast     toastState
	spinner   Spinner

	snap       dashboard.Snapshot
	prevConns  map[string]mihomo.Connection
	prevConnAt time.Time

	overview overviewState
	proxies  proxiesState
	profiles profilesState
	inspect  inspectState
	settings settingsState
}

// NewApp constructs the root Bubble Tea Model for the interactive TUI.
func NewApp(ctx context.Context, opts Options, deps Deps) Model {
	if ctx == nil {
		ctx = context.Background()
	}
	opts = opts.withDefaults()
	targets := dashboard.DefaultProbeTargets()
	initProbes := make([]dashboard.ProbeResult, len(targets))
	for i, t := range targets {
		initProbes[i] = dashboard.ProbeResult{Name: t.Name, URL: t.URL}
	}

	if deps.ProbeFn == nil {
		deps.ProbeFn = dashboard.ProbeTargetsViaProxy
	}
	if deps.ProcStatsFn == nil {
		deps.ProcStatsFn = dashboard.CollectProcessStats
	}
	if deps.FindProcessOwner == nil {
		deps.FindProcessOwner = core.FindProcessOwner
	}
	if deps.EditorCmd == nil {
		deps.EditorCmd = defaultEditorCmd
	}

	var workingCfg *config.Config
	if deps.Config != nil {
		cp := cloneConfig(deps.Config)
		workingCfg = cp
	} else {
		workingCfg = config.DefaultConfigWithPaths(deps.Paths)
	}

	icons := ResolveIcons(workingCfg.UI.Icons, opts.ASCIIIcons)
	m := Model{
		ctx:       ctx,
		opts:      opts,
		deps:      deps,
		theme:     NewThemeWithName(workingCfg.UI.Theme, opts.NoColor),
		icons:     icons,
		sampler:   dashboard.NewTrafficSampler(deps.Client),
		targets:   targets,
		activeTab: opts.InitialTab,
		spinner:   NewBrailleSpinner(icons.ASCII),
		snap: dashboard.Snapshot{
			ClashctlVersion: opts.ClashctlVersion,
			MixedPort:       opts.MixedPort,
			Probes:          initProbes,
			Probing:         true,
		},
		prevConns: make(map[string]mihomo.Connection),
		overview: overviewState{
			doctorRunning: true,
			doctorLoading: true,
			doctorRunID:   1,
		},
		proxies: proxiesState{
			searchInput: newTextInput("Filter nodes..."),
			testHandle:  &streamHandle{},
		},
		inspect: inspectState{
			filterInput: newTextInput("Filter host or chain..."),
			logLevel:    "info",
			autoScroll:  true,
			logHandle:   &streamHandle{},
		},
		settings: settingsState{
			working: workingCfg,
		},
	}
	m.spinner.Activate()
	return m
}

func (m Model) isLoadingToast() bool {
	return m.toast.kind == toastInfo && strings.HasSuffix(m.toast.text, "...")
}

func (m Model) needsSpinner() bool {
	return m.overview.doctorLoading ||
		m.snap.Probing ||
		m.profiles.updating ||
		m.proxies.testing ||
		m.settings.checkingMihomo ||
		m.settings.updatingGeo ||
		m.settings.upgradingMihomo ||
		m.settings.updatingProviders ||
		m.settings.updatingSubs ||
		m.isLoadingToast()
}

func (m *Model) syncSpinner() tea.Cmd {
	if m.needsSpinner() {
		return m.spinner.Start()
	}
	m.spinner.Stop()
	return nil
}

func defaultEditorCmd(path string) *exec.Cmd {
	ed := strings.TrimSpace(os.Getenv("EDITOR"))
	if ed == "" {
		ed = "vi"
	}
	fields := strings.Fields(ed)
	args := append(fields[1:], path)
	return exec.Command(fields[0], args...)
}

// Init starts background collectors and schedules initial data loads.
func (m Model) Init() tea.Cmd {
	m.sampler.Start(m.ctx)
	cmds := []tea.Cmd{
		m.collectFastCmd(),
		m.runProbesCmdWith(false),
		m.runDoctorCmdWith(m.overview.doctorRunID, false),
		m.loadProfilesCmd(),
		scheduleMetricsTick(m.opts.RefreshInterval),
		scheduleProbeTick(m.opts.ProbeInterval),
		scheduleDoctorTick(m.opts.ProbeInterval),
		m.spinner.TickCmd(),
	}
	switch m.activeTab {
	case TabProxies:
		cmds = append(cmds, m.loadProxiesCmd())
	case TabSettings:
		cmds = append(cmds, m.loadServiceStatusCmd())
	}
	return tea.Batch(cmds...)
}

// Update handles terminal resize, keyboard/mouse events, async results, and ticks.
func (m Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width = msg.Width
		m.height = msg.Height
		return m, nil

	case tea.MouseMsg:
		return m.handleMouse(msg)

	case tea.KeyMsg:
		return m.handleKey(msg)

	case metricsTickMsg:
		return m, tea.Batch(
			m.collectFastCmd(),
			scheduleMetricsTick(m.opts.RefreshInterval),
		)

	case SpinnerTickMsg:
		if !m.needsSpinner() {
			m.spinner.Stop()
			return m, nil
		}
		return m, m.spinner.Update(msg)

	case probeTickMsg:
		var cmds []tea.Cmd
		if !m.snap.Probing {
			m.snap.Probing = true
			cmds = append(cmds, m.runProbesCmdWith(false), m.syncSpinner())
		}
		cmds = append(cmds, scheduleProbeTick(m.opts.ProbeInterval))
		return m, tea.Batch(cmds...)

	case doctorTickMsg:
		var cmds []tea.Cmd
		if !m.overview.doctorRunning {
			m.overview.doctorRunID++
			m.overview.doctorRunning = true
			cmds = append(cmds, m.runDoctorCmdWith(m.overview.doctorRunID, false))
		}
		cmds = append(cmds, scheduleDoctorTick(m.opts.ProbeInterval))
		return m, tea.Batch(cmds...)

	case toastExpireMsg:
		if msg.seq == m.toast.seq && m.toast.kind != toastErr {
			m.toast.text = ""
			m.syncSpinner()
		}
		return m, nil

	case fastMetricsMsg:
		m.applyFastMetrics(msg)
		return m, nil

	case probeResultsMsg:
		wasManual := msg.manual || m.overview.probeManual
		m.snap.Probes = msg.results
		m.snap.LastProbeAt = msg.at
		m.snap.Probing = false
		m.overview.probeManual = false
		if wasManual {
			okCount := 0
			for _, p := range msg.results {
				if p.OK {
					okCount++
				}
			}
			kind := toastWarn
			if len(msg.results) > 0 && okCount == len(msg.results) {
				kind = toastSuccess
			}
			cmd := m.setToastCmd(fmt.Sprintf("Probes done: %d/%d reachable", okCount, len(msg.results)), kind)
			m.syncSpinner()
			return m, cmd
		}
		m.syncSpinner()
		return m, nil

	case doctorResultsMsg:
		if msg.runID != 0 && msg.runID < m.overview.doctorRunID {
			return m, nil
		}
		wasManual := msg.manual || m.overview.doctorManual
		m.overview.doctorRunning = false
		m.overview.doctorLoading = false
		m.overview.doctorManual = false
		if !msg.at.IsZero() {
			m.overview.doctorLastRun = msg.at
		} else {
			m.overview.doctorLastRun = time.Now()
		}
		m.overview.doctorResults = msg.results
		if len(msg.results) > 0 {
			m.overview.doctorCursor = clamp(m.overview.doctorCursor, 0, len(msg.results)-1)
		} else {
			m.overview.doctorCursor = 0
		}
		m.snap.Doctor = dashboard.SummarizeDoctor(msg.results)
		if msg.fixSummary != "" {
			cmd := m.setToastCmd(msg.fixSummary, msg.fixKind)
			m.syncSpinner()
			return m, cmd
		}
		if wasManual {
			if len(msg.results) == 0 {
				cmd := m.setToastCmd("Doctor returned no results (not configured)", toastWarn)
				m.syncSpinner()
				return m, cmd
			}
			sum := m.snap.Doctor
			kind := toastSuccess
			if sum.Fail > 0 || sum.Warn > 0 {
				kind = toastWarn
			}
			cmd := m.setToastCmd(fmt.Sprintf("Doctor done: %d OK, %d Warn, %d Fail", sum.OK, sum.Warn, sum.Fail), kind)
			m.syncSpinner()
			return m, cmd
		}
		m.syncSpinner()
		return m, nil

	case proxiesLoadedMsg:
		return m.handleProxiesLoaded(msg)

	case proxyBatchStartedMsg:
		return m.handleProxyBatchStarted(msg)

	case proxyDelayResultMsg:
		return m.handleProxyDelayResult(msg)

	case proxyBatchDoneMsg:
		return m.handleProxyBatchDone(msg)

	case profilesLoadedMsg:
		return m.handleProfilesLoaded(msg)

	case profileDiffLoadedMsg:
		return m.handleProfileDiffLoaded(msg)

	case editorFinishedMsg:
		return m.handleEditorFinished(msg)

	case logStreamStartedMsg:
		return m.handleLogStreamStarted(msg)

	case logLineMsg:
		return m.handleLogLine(msg)

	case logStreamErrMsg:
		return m.handleLogStreamErr(msg)

	case serviceStatusMsg:
		return m.handleServiceStatus(msg)

	case availServicesMsg:
		m.settings.availServices = msg.services
		return m, nil

	case mihomoCheckResultMsg:
		return m.handleMihomoCheckResult(msg)

	case mihomoUpgradeResultMsg:
		return m.handleMihomoUpgradeResult(msg)

	case geoUpdateResultMsg:
		return m.handleGeoUpdateResult(msg)

	case providersUpdateResultMsg:
		return m.handleProvidersUpdateResult(msg)

	case subsUpdateResultMsg:
		return m.handleSubsUpdateResult(msg)

	case actionResultMsg:
		var cmds []tea.Cmd
		if msg.settingsSaveFailed {
			m.settings.dirty = true
		} else if msg.settingsSaved {
			m.settings.dirty = false
			if msg.coreRestartRequired || m.settings.needsRestart {
				m.settings.savedNeedsRestart = true
				m.settings.needsRestart = false
			}
		}
		if msg.coreRestarted {
			m.settings.savedNeedsRestart = false
		}
		if msg.clearProfileUpdating {
			m.profiles.updating = false
		}
		if msg.toast != "" {
			cmds = append(cmds, m.setToastCmd(msg.toast, msg.kind))
		}
		if spinCmd := m.syncSpinner(); spinCmd != nil {
			cmds = append(cmds, spinCmd)
		}
		if msg.refreshFast {
			cmds = append(cmds, m.collectFastCmd())
		}
		if msg.reloadProxies {
			cmds = append(cmds, m.loadProxiesCmd())
		}
		if msg.reloadProfile {
			cmds = append(cmds, m.loadProfilesCmd())
		}
		if msg.reloadService {
			cmds = append(cmds, m.loadServiceStatusCmd())
		}
		return m, tea.Batch(cmds...)
	}

	return m, nil
}

// View renders the full TUI layout or modal overlay.
func (m Model) View() string {
	if m.quitting {
		return ""
	}
	w := m.width
	if w <= 0 {
		w = 100
	}
	h := m.height
	if h <= 0 {
		h = 30
	}

	if m.modal.kind != modalNone {
		return m.renderModal(w, h)
	}

	header := m.renderHeader(w)
	footer := m.renderFooter(w)
	headerH := lipgloss.Height(header)
	footerH := lipgloss.Height(footer)
	bodyH := max(h-headerH-footerH, 6)

	var body string
	switch m.activeTab {
	case TabOverview:
		body = m.renderOverview(w, bodyH)
	case TabProxies:
		body = m.renderProxies(w, bodyH)
	case TabProfiles:
		body = m.renderProfiles(w, bodyH)
	case TabInspect:
		body = m.renderInspect(w, bodyH)
	case TabSettings:
		body = m.renderSettings(w, bodyH)
	}

	return header + "\n" + body + "\n" + footer
}

func (m Model) handleKey(msg tea.KeyMsg) (Model, tea.Cmd) {
	if msg.Type == tea.KeyCtrlC {
		return m.requestQuit()
	}

	// Priority 1: Active modal.
	if m.modal.kind != modalNone {
		next, cmd := m.handleModalKey(msg)
		if next.isLoadingToast() {
			if spinCmd := next.syncSpinner(); spinCmd != nil {
				cmd = tea.Batch(cmd, spinCmd)
			}
		}
		return next, cmd
	}

	// Priority 2: Inline search/filter input.
	if m.activeTab == TabProxies && m.proxies.searching {
		return m.handleProxiesSearchKey(msg)
	}
	if m.activeTab == TabInspect && m.inspect.filtering {
		return m.handleInspectFilterKey(msg)
	}

	// Priority 3: Global Tab switches (1..5, ←/→, Tab, Shift+Tab).
	switch msg.String() {
	case "1":
		return m.switchTab(TabOverview)
	case "2":
		return m.switchTab(TabProxies)
	case "3":
		return m.switchTab(TabProfiles)
	case "4":
		return m.switchTab(TabInspect)
	case "5":
		return m.switchTab(TabSettings)
	case "tab":
		return m.switchTab((m.activeTab + 1) % tabCount)
	case "shift+tab":
		return m.switchTab((m.activeTab + tabCount - 1) % tabCount)
	}

	// Priority 4: Conflict-free global actions.
	switch msg.String() {
	case "?":
		m.openHelpModal()
		return m, nil
	case "q":
		return m.requestQuit()
	case "ctrl+t":
		return m, m.toggleTunCmd()
	case "ctrl+r":
		m.openConfirmModal(
			"Rebuild & Restart Core",
			[]string{"Rebuild and validate runtime config, then safely restart mihomo core."},
			confirmRestartCore,
			"",
		)
		return m, nil
	}

	// Priority 5: Active Tab keymap.
	prevInSub := (m.activeTab == TabOverview && m.overview.inDoctor) ||
		(m.activeTab == TabProfiles && m.profiles.inDiff) ||
		(m.activeTab == TabProxies && m.proxies.focus == paneRight) ||
		(m.activeTab == TabProfiles && m.profiles.focus == paneRight) ||
		(m.activeTab == TabSettings && m.settings.focus == paneRight)
	var next Model
	var cmd tea.Cmd
	switch m.activeTab {
	case TabOverview:
		next, cmd = m.handleOverviewKey(msg)
	case TabProxies:
		next, cmd = m.handleProxiesKey(msg)
	case TabProfiles:
		next, cmd = m.handleProfilesKey(msg)
	case TabInspect:
		next, cmd = m.handleInspectKey(msg)
	case TabSettings:
		next, cmd = m.handleSettingsKey(msg)
	default:
		next = m
	}
	if cmd == nil && msg.Type == tea.KeyEsc && !prevInSub && next.toast.kind == toastErr && next.toast.text != "" {
		next.toast.text = ""
	}
	if next.isLoadingToast() {
		if spinCmd := next.syncSpinner(); spinCmd != nil {
			cmd = tea.Batch(cmd, spinCmd)
		}
	}
	return next, cmd
}

func (m Model) handleMouse(msg tea.MouseMsg) (Model, tea.Cmd) {
	if m.modal.kind != modalNone {
		return m, nil
	}
	if msg.Action == tea.MouseActionPress {
		switch msg.Button {
		case tea.MouseButtonWheelUp:
			return m.handleKey(tea.KeyMsg{Type: tea.KeyUp})
		case tea.MouseButtonWheelDown:
			return m.handleKey(tea.KeyMsg{Type: tea.KeyDown})
		case tea.MouseButtonLeft:
			// Click on the tab bar row (row index 1 inside the header box).
			if msg.Y == 1 {
				w := max(m.width, 40)
				innerW := max(w-4, 38)
				_, spans := m.tabBarLayout(innerW, w <= 80)
				// HeaderBox has 1-col border + 1-col left padding = offset 2.
				const tabOffsetX = 2
				for _, sp := range spans {
					if msg.X >= tabOffsetX+sp.startX && msg.X < tabOffsetX+sp.endX {
						return m.switchTab(sp.tab)
					}
				}
			}
		}
	}
	return m, nil
}

func (m Model) requestQuit() (Model, tea.Cmd) {
	m.quitting = true
	m.stopAllStreams()
	return m, tea.Quit
}

func (m Model) switchTab(target Tab) (Model, tea.Cmd) {
	if target == m.activeTab {
		return m, nil
	}
	if m.activeTab == TabInspect && target != TabInspect {
		m.stopLogStream()
	}
	m.activeTab = target

	switch target {
	case TabProxies:
		return m, m.loadProxiesCmd()
	case TabProfiles:
		return m, m.loadProfilesCmd()
	case TabInspect:
		if m.inspect.subView == inspectLogs && m.snap.CoreOnline {
			return m, m.startLogStreamCmd()
		}
		return m, m.collectFastCmd()
	case TabSettings:
		return m, tea.Batch(m.loadServiceStatusCmd(), m.loadAvailServicesCmd())
	}
	return m, nil
}

func (m *Model) stopAllStreams() {
	m.stopLogStream()
	m.stopProxyTest()
}

func (m *Model) setToast(text string, kind toastKind) {
	m.toast.seq++
	m.toast.text = text
	m.toast.kind = kind
	if m.isLoadingToast() {
		m.spinner.Activate()
	}
}

func (m *Model) setToastCmd(text string, kind toastKind) tea.Cmd {
	m.setToast(text, kind)
	if kind == toastErr {
		return nil
	}
	seq := m.toast.seq
	return tea.Tick(4*time.Second, func(time.Time) tea.Msg {
		return toastExpireMsg{seq: seq}
	})
}

func (m Model) collectFastCmd() tea.Cmd {
	ctx := m.ctx
	deps := m.deps
	sampler := m.sampler
	defaultPort := m.opts.MixedPort

	return func() tea.Msg {
		now := time.Now()
		callCtx, cancel := context.WithTimeout(ctx, 900*time.Millisecond)
		defer cancel()

		msg := fastMetricsMsg{
			now:       now,
			mixedPort: defaultPort,
		}

		if deps.Client != nil {
			if ver, err := deps.Client.Version(callCtx); err == nil && ver != nil {
				msg.coreOnline = true
				msg.mihomoVersion = ver.Version
			}
			if msg.coreOnline {
				if cfg, err := deps.Client.Configs(callCtx); err == nil && cfg != nil {
					msg.mode = cfg.Mode
					msg.tunEnabled = cfg.Tun.Enable
					if cfg.MixedPort > 0 {
						msg.mixedPort = cfg.MixedPort
					}
				}
				if conns, err := deps.Client.Connections(callCtx); err == nil {
					msg.conns = conns
				}
				if ev, ok := sampler.Latest(2500 * time.Millisecond); ok {
					msg.upRate = ev.Up
					msg.downRate = ev.Down
					msg.hasRate = true
				}
			}
		}

		if deps.SysProxy != nil {
			if statuses, err := deps.SysProxy.Status(callCtx); err == nil {
				msg.sysProxyKnown = true
				for _, s := range statuses {
					if s.HTTP.Enabled || s.HTTPS.Enabled || s.SOCKS.Enabled {
						msg.sysProxyOn = true
						break
					}
				}
			}
		}

		msg.mihomoProc, msg.clashctlProc = deps.ProcStatsFn(callCtx)
		return msg
	}
}

func (m *Model) applyFastMetrics(msg fastMetricsMsg) {
	m.snap.CoreOnline = msg.coreOnline
	if msg.mihomoVersion != "" {
		m.snap.MihomoVersion = msg.mihomoVersion
	}
	if msg.mode != "" {
		m.snap.Mode = msg.mode
	}
	m.snap.TunEnabled = msg.tunEnabled
	if msg.mixedPort > 0 {
		m.snap.MixedPort = msg.mixedPort
	}
	m.snap.SysProxyOn = msg.sysProxyOn
	m.snap.SysProxyKnown = msg.sysProxyKnown
	m.snap.MihomoProc = msg.mihomoProc
	m.snap.ClashctlProc = msg.clashctlProc
	m.snap.LastUpdated = msg.now

	if !msg.coreOnline {
		m.snap.UpRate = 0
		m.snap.DownRate = 0
		m.snap.TopConns = nil
		m.snap.ActiveConns = 0
		m.inspect.rawConns = nil
		m.inspect.connRates = map[string][2]int64{}
		m.prevConns = make(map[string]mihomo.Connection)
		m.prevConnAt = time.Time{}
	} else {
		if msg.hasRate {
			m.snap.UpRate = msg.upRate
			m.snap.DownRate = msg.downRate
		}
		if msg.conns != nil {
			m.snap.ActiveConns = len(msg.conns.Connections)
			m.snap.UploadTotal = msg.conns.UploadTotal
			m.snap.DownloadTotal = msg.conns.DownloadTotal
			m.snap.TopConns = dashboard.ComputeTopConnections(msg.conns.Connections, m.prevConns, m.prevConnAt, msg.now, len(msg.conns.Connections))
			m.inspect.updateConnections(msg.conns.Connections, m.prevConns, m.prevConnAt, msg.now)

			nextPrev := make(map[string]mihomo.Connection, len(msg.conns.Connections))
			for _, c := range msg.conns.Connections {
				nextPrev[c.ID] = c
			}
			m.prevConns = nextPrev
			m.prevConnAt = msg.now
		}
	}

	m.snap.UpHistory = appendHistory(m.snap.UpHistory, m.snap.UpRate, m.opts.HistoryLen)
	m.snap.DownHistory = appendHistory(m.snap.DownHistory, m.snap.DownRate, m.opts.HistoryLen)
}

func appendHistory(hist []int64, val int64, maxLen int) []int64 {
	hist = append(hist, val)
	if len(hist) > maxLen {
		hist = hist[len(hist)-maxLen:]
	}
	return hist
}

func (m Model) runProbesCmd() tea.Cmd {
	return m.runProbesCmdWith(false)
}

func (m Model) runProbesCmdWith(manual bool) tea.Cmd {
	ctx := m.ctx
	probeFn := m.deps.ProbeFn
	port := m.snap.MixedPort
	if port <= 0 {
		port = m.opts.MixedPort
	}
	targets := m.targets
	timeout := m.opts.ProbeTimeout

	return func() tea.Msg {
		results := probeFn(ctx, port, targets, timeout)
		return probeResultsMsg{at: time.Now(), results: results, manual: manual}
	}
}

func (m Model) runDoctorCmd() tea.Cmd {
	return m.runDoctorCmdWith(m.overview.doctorRunID, false)
}

func (m Model) runDoctorCmdWith(runID int, manual bool) tea.Cmd {
	ctx := m.ctx
	doc := m.deps.Doctor
	return func() tea.Msg {
		if doc == nil {
			return doctorResultsMsg{
				runID:  runID,
				manual: manual,
				at:     time.Now(),
			}
		}
		callCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
		defer cancel()
		return doctorResultsMsg{
			runID:   runID,
			manual:  manual,
			at:      time.Now(),
			results: doc.RunAll(callCtx),
		}
	}
}

type doctorFixer interface {
	Fix(ctx context.Context) ([]doctor.FixAction, []doctor.CheckResult)
}

func (m Model) runDoctorFixCmd(runID int) tea.Cmd {
	ctx := m.ctx
	doc := m.deps.Doctor
	return func() tea.Msg {
		if doc == nil {
			return doctorResultsMsg{
				runID:      runID,
				at:         time.Now(),
				fixSummary: "Doctor unavailable",
				fixKind:    toastWarn,
			}
		}
		fixer, ok := doc.(doctorFixer)
		if !ok {
			callCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
			defer cancel()
			return doctorResultsMsg{
				runID:      runID,
				at:         time.Now(),
				results:    doc.RunAll(callCtx),
				fixSummary: "Doctor auto-fix unavailable",
				fixKind:    toastWarn,
			}
		}
		callCtx, cancel := context.WithTimeout(ctx, 12*time.Second)
		defer cancel()
		fixes, results := fixer.Fix(callCtx)
		var fixed, skipped, failed int
		for _, fx := range fixes {
			switch fx.Status {
			case "fixed":
				fixed++
			case "skipped":
				skipped++
			default:
				failed++
			}
		}
		summary := fmt.Sprintf("Doctor fix: %d fixed, %d skipped", fixed, skipped)
		kind := toastSuccess
		if failed > 0 {
			summary = fmt.Sprintf("Doctor fix: %d fixed, %d skipped, %d failed", fixed, skipped, failed)
			kind = toastWarn
		} else if len(fixes) == 0 {
			summary = "Doctor fix: nothing needed"
		} else if fixed == 0 && skipped > 0 {
			kind = toastWarn
		}
		return doctorResultsMsg{
			runID:      runID,
			at:         time.Now(),
			results:    results,
			fixSummary: summary,
			fixKind:    kind,
		}
	}
}

func (m Model) flushDNSCmd() tea.Cmd {
	client := m.deps.Client
	flushSys := m.deps.FlushSystemDNS
	ctx := m.ctx
	return func() tea.Msg {
		if client == nil {
			return actionResultMsg{toast: "mihomo client unavailable", kind: toastErr}
		}
		callCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		if err := client.FlushFakeIP(callCtx); err != nil {
			return actionResultMsg{toast: "Flush FakeIP failed: " + err.Error(), kind: toastErr}
		}
		if flushSys != nil {
			if err := flushSys(callCtx); err != nil {
				return actionResultMsg{toast: "Flushed FakeIP (macOS DNS warn: " + err.Error() + ")", kind: toastWarn}
			}
		}
		return actionResultMsg{toast: "Flushed FakeIP & macOS DNS cache", kind: toastSuccess}
	}
}

func (m Model) toggleSysProxyCmd() tea.Cmd {
	sys := m.deps.SysProxy
	statePath := m.deps.Paths.AutonomyStateFile
	currentlyOn := m.snap.SysProxyOn
	ctx := m.ctx
	return func() tea.Msg {
		if sys == nil {
			return actionResultMsg{toast: "SysProxy manager unavailable", kind: toastErr}
		}
		callCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		if currentlyOn {
			svcs, err := sys.Off(callCtx)
			if err != nil {
				return actionResultMsg{toast: "Disable SysProxy failed: " + err.Error(), kind: toastErr}
			}
			_ = autonomy.SetDesiredProxy(statePath, false)
			return actionResultMsg{toast: fmt.Sprintf("SysProxy OFF (%s)", strings.Join(svcs, ", ")), kind: toastSuccess, refreshFast: true}
		}
		svcs, err := sys.On(callCtx)
		if err != nil {
			return actionResultMsg{toast: "Enable SysProxy failed: " + err.Error(), kind: toastErr}
		}
		_ = autonomy.SetDesiredProxy(statePath, true)
		return actionResultMsg{toast: fmt.Sprintf("SysProxy ON (%s)", strings.Join(svcs, ", ")), kind: toastSuccess, refreshFast: true}
	}
}

func (m Model) cycleModeCmd() tea.Cmd {
	client := m.deps.Client
	cur := strings.ToLower(m.snap.Mode)
	ctx := m.ctx
	next := "rule"
	switch cur {
	case "rule":
		next = "global"
	case "global":
		next = "direct"
	default:
		next = "rule"
	}
	return func() tea.Msg {
		if client == nil {
			return actionResultMsg{toast: "mihomo client unavailable", kind: toastErr}
		}
		callCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
		defer cancel()
		if err := client.PatchMode(callCtx, next); err != nil {
			return actionResultMsg{toast: "Switch mode failed: " + err.Error(), kind: toastErr}
		}
		return actionResultMsg{toast: "Mode -> " + next, kind: toastSuccess, refreshFast: true}
	}
}

func (m Model) toggleTunCmd() tea.Cmd {
	client := m.deps.Client
	findOwner := m.deps.FindProcessOwner
	logPath := m.deps.Paths.CoreLog
	target := !m.snap.TunEnabled
	ctx := m.ctx
	return func() tea.Msg {
		if client == nil {
			return actionResultMsg{toast: "mihomo client unavailable", kind: toastErr}
		}
		callCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		if target && findOwner != nil {
			if _, user, err := findOwner(callCtx, "mihomo"); err == nil && user != "" && user != "root" {
				return actionResultMsg{
					toast: fmt.Sprintf("TUN requires root core (running as: %s)", user),
					kind:  toastErr,
				}
			}
		}
		if err := client.PatchTun(callCtx, target); err != nil {
			return actionResultMsg{toast: "Toggle TUN failed: " + err.Error(), kind: toastErr}
		}
		cfg, err := client.Configs(callCtx)
		if err != nil {
			return actionResultMsg{toast: "TUN verify failed: " + err.Error(), kind: toastErr}
		}
		if cfg.Tun.Enable != target {
			return actionResultMsg{
				toast: fmt.Sprintf("mihomo reverted TUN toggle (check %s)", logPath),
				kind:  toastErr,
				refreshFast: true,
			}
		}
		state := "OFF"
		if target {
			state = "ON"
		}
		return actionResultMsg{toast: "TUN -> " + state, kind: toastSuccess, refreshFast: true}
	}
}

func (m Model) restartCoreCmd() tea.Cmd {
	coreMgr := m.deps.Core
	ctx := m.ctx
	return func() tea.Msg {
		if coreMgr == nil {
			return actionResultMsg{toast: "Core manager unavailable", kind: toastErr}
		}
		callCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
		defer cancel()
		if err := coreMgr.Restart(callCtx); err != nil {
			return actionResultMsg{toast: "Restart core failed: " + err.Error(), kind: toastErr, refreshFast: true}
		}
		return actionResultMsg{toast: "Runtime config rebuilt and core restarted", kind: toastSuccess, refreshFast: true, reloadProxies: true, coreRestarted: true}
	}
}

func (m Model) startCoreCmd() tea.Cmd {
	coreMgr := m.deps.Core
	ctx := m.ctx
	return func() tea.Msg {
		if coreMgr == nil {
			return actionResultMsg{toast: "Core manager unavailable", kind: toastErr}
		}
		callCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
		defer cancel()
		if err := coreMgr.Start(callCtx); err != nil {
			return actionResultMsg{toast: "Start core failed: " + err.Error(), kind: toastErr, refreshFast: true}
		}
		return actionResultMsg{toast: "mihomo core started", kind: toastSuccess, refreshFast: true, reloadProxies: true, coreRestarted: true}
	}
}

func scheduleMetricsTick(d time.Duration) tea.Cmd {
	return tea.Tick(d, func(t time.Time) tea.Msg {
		return metricsTickMsg(t)
	})
}

func scheduleProbeTick(d time.Duration) tea.Cmd {
	return tea.Tick(d, func(t time.Time) tea.Msg {
		return probeTickMsg(t)
	})
}

func scheduleDoctorTick(d time.Duration) tea.Cmd {
	return tea.Tick(d, func(t time.Time) tea.Msg {
		return doctorTickMsg(t)
	})
}
