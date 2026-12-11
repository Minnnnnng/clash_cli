package dashboard

import (
	"context"
	"sync"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"clashctl/internal/doctor"
	"clashctl/internal/mihomo"
	"clashctl/internal/sysproxy"
)

// Options configures dashboard refresh, probe, and display behavior.
type Options struct {
	ClashctlVersion string
	MixedPort       int
	RefreshInterval time.Duration
	ProbeInterval   time.Duration
	ProbeTimeout    time.Duration
	HistoryLen      int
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
		o.HistoryLen = 40
	}
	return o
}

// ProbeTarget defines a website latency probe target.
type ProbeTarget struct {
	Name string
	URL  string
}

// DefaultProbeTargets returns the 4 built-in latency probe targets.
func DefaultProbeTargets() []ProbeTarget {
	return []ProbeTarget{
		{Name: "baidu", URL: "https://www.baidu.com"},
		{Name: "github", URL: "https://github.com"},
		{Name: "google", URL: "https://www.google.com/generate_204"},
		{Name: "youtube", URL: "https://www.youtube.com/generate_204"},
	}
}

// ProbeResult stores the latest latency check result for one target.
type ProbeResult struct {
	Name      string
	URL       string
	LatencyMs int
	OK        bool
	Err       string
}

// ConnRate describes an active connection with computed per-second rates.
type ConnRate struct {
	ID       string
	Dest     string
	Chain    string
	UpRate   int64
	DownRate int64
	Upload   int64
	Download int64
}

// ProcStats holds CPU and memory usage for a single process.
type ProcStats struct {
	Name        string
	PID         int
	CPUPercent  float64
	MemoryBytes int64
	Running     bool
}

// DoctorSummary condenses clashctl doctor check results for the dashboard banner.
type DoctorSummary struct {
	Total    int
	OK       int
	Warn     int
	Fail     int
	TopIssue string
}

// Snapshot holds the complete state rendered by the dashboard view.
type Snapshot struct {
	ClashctlVersion string
	MihomoVersion   string
	CoreOnline      bool
	Mode            string
	TunEnabled      bool
	MixedPort       int
	SysProxyOn      bool
	SysProxyKnown   bool

	ActiveConns   int
	UploadTotal   int64
	DownloadTotal int64
	UpRate        int64
	DownRate      int64
	UpHistory     []int64
	DownHistory   []int64
	TopConns      []ConnRate

	MihomoProc   ProcStats
	ClashctlProc ProcStats

	Probes      []ProbeResult
	LastProbeAt time.Time
	Probing     bool

	Doctor      DoctorSummary
	LastUpdated time.Time
}

// Deps groups external dependencies used by the dashboard collector.
type Deps struct {
	Client   mihomo.Client
	SysProxy *sysproxy.Manager
	Doctor   *doctor.Doctor

	ProbeFn     func(ctx context.Context, mixedPort int, targets []ProbeTarget, timeout time.Duration) []ProbeResult
	ProcStatsFn func(ctx context.Context) (mihomoProc, clashctlProc ProcStats)
}

// TrafficSampler subscribes to mihomo's /traffic stream in the background
// and retains the latest sample, reconnecting automatically if the core restarts.
type TrafficSampler struct {
	client mihomo.Client

	mu     sync.RWMutex
	latest mihomo.TrafficEvent
	at     time.Time
}

// NewTrafficSampler creates a TrafficSampler for client.
func NewTrafficSampler(client mihomo.Client) *TrafficSampler {
	return &TrafficSampler{client: client}
}

// Start runs the auto-reconnecting traffic stream loop until ctx is cancelled.
func (s *TrafficSampler) Start(ctx context.Context) {
	if s.client == nil {
		return
	}
	go func() {
		for {
			if ctx.Err() != nil {
				return
			}
			events, errs := s.client.Traffic(ctx)
			streamOpen := true
			for streamOpen {
				select {
				case <-ctx.Done():
					return
				case ev, ok := <-events:
					if !ok {
						streamOpen = false
						break
					}
					s.mu.Lock()
					s.latest = ev
					s.at = time.Now()
					s.mu.Unlock()
				case _, ok := <-errs:
					if !ok {
						streamOpen = false
						break
					}
					streamOpen = false
				}
			}
			select {
			case <-ctx.Done():
				return
			case <-time.After(time.Second):
			}
		}
	}()
}

// Latest returns the most recent TrafficEvent if it was received within maxAge.
func (s *TrafficSampler) Latest(maxAge time.Duration) (mihomo.TrafficEvent, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.at.IsZero() || time.Since(s.at) > maxAge {
		return mihomo.TrafficEvent{}, false
	}
	return s.latest, true
}

type metricsTickMsg time.Time
type probeTickMsg time.Time
type doctorTickMsg time.Time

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
	mihomoProc    ProcStats
	clashctlProc  ProcStats
}

type probeResultsMsg struct {
	at      time.Time
	results []ProbeResult
}

type doctorSummaryMsg struct {
	summary DoctorSummary
}

// Model implements tea.Model for the clashctl monitoring dashboard.
type Model struct {
	ctx     context.Context
	opts    Options
	deps    Deps
	sampler *TrafficSampler
	targets []ProbeTarget

	snap     Snapshot
	width    int
	height   int
	quitting bool

	prevConns  map[string]mihomo.Connection
	prevConnAt time.Time
}

// NewModel constructs a dashboard Bubble Tea model.
func NewModel(ctx context.Context, opts Options, deps Deps) Model {
	opts = opts.withDefaults()
	targets := DefaultProbeTargets()
	initProbes := make([]ProbeResult, len(targets))
	for i, t := range targets {
		initProbes[i] = ProbeResult{Name: t.Name, URL: t.URL}
	}

	if deps.ProbeFn == nil {
		deps.ProbeFn = ProbeTargetsViaProxy
	}
	if deps.ProcStatsFn == nil {
		deps.ProcStatsFn = CollectProcessStats
	}

	return Model{
		ctx:     ctx,
		opts:    opts,
		deps:    deps,
		sampler: NewTrafficSampler(deps.Client),
		targets: targets,
		snap: Snapshot{
			ClashctlVersion: opts.ClashctlVersion,
			MixedPort:       opts.MixedPort,
			Probes:          initProbes,
			Probing:         true,
		},
		prevConns: make(map[string]mihomo.Connection),
	}
}

// Init starts the background traffic sampler and schedules initial metric, probe, and doctor loads.
func (m Model) Init() tea.Cmd {
	m.sampler.Start(m.ctx)
	return tea.Batch(
		m.collectFastCmd(),
		m.runProbesCmd(),
		m.runDoctorCmd(),
		scheduleMetricsTick(m.opts.RefreshInterval),
		scheduleProbeTick(m.opts.ProbeInterval),
		scheduleDoctorTick(m.opts.ProbeInterval),
	)
}

// Update handles terminal resize, keyboard shortcuts, ticks, and async data messages.
func (m Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width = msg.Width
		m.height = msg.Height
		return m, nil

	case tea.KeyMsg:
		switch msg.String() {
		case "q", "esc", "ctrl+c":
			m.quitting = true
			return m, tea.Quit
		case "r":
			if !m.snap.Probing {
				m.snap.Probing = true
				return m, m.runProbesCmd()
			}
			return m, nil
		}

	case metricsTickMsg:
		return m, tea.Batch(
			m.collectFastCmd(),
			scheduleMetricsTick(m.opts.RefreshInterval),
		)

	case probeTickMsg:
		var cmds []tea.Cmd
		if !m.snap.Probing {
			m.snap.Probing = true
			cmds = append(cmds, m.runProbesCmd())
		}
		cmds = append(cmds, scheduleProbeTick(m.opts.ProbeInterval))
		return m, tea.Batch(cmds...)

	case doctorTickMsg:
		return m, tea.Batch(
			m.runDoctorCmd(),
			scheduleDoctorTick(m.opts.ProbeInterval),
		)

	case fastMetricsMsg:
		m.applyFastMetrics(msg)
		return m, nil

	case probeResultsMsg:
		m.snap.Probes = msg.results
		m.snap.LastProbeAt = msg.at
		m.snap.Probing = false
		return m, nil

	case doctorSummaryMsg:
		m.snap.Doctor = msg.summary
		return m, nil
	}

	return m, nil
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
			m.snap.TopConns = ComputeTopConnections(msg.conns.Connections, m.prevConns, m.prevConnAt, msg.now, 10)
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
