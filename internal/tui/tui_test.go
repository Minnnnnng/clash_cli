package tui

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"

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

type mockMihomoClient struct {
	mu          sync.Mutex
	online      bool
	version     string
	mode        string
	tunEnable   bool
	rejectTun   bool
	proxies     *mihomo.ProxiesResponse
	delays      map[string]int
	conns       *mihomo.ConnectionsResponse
	selected    map[string]string
	killedIDs   []string
	killedAll   bool
	proxyProviders map[string]mihomo.ProviderInfo
	ruleProviders  map[string]mihomo.RuleProviderInfo
	flushedFakeIP  int
	logCancelCh    chan struct{}
	logCtx         context.Context
}

func newMockClient() *mockMihomoClient {
	return &mockMihomoClient{
		online:  true,
		version: "v1.19.2",
		mode:    "rule",
		proxies: &mihomo.ProxiesResponse{
			Proxies: map[string]mihomo.ProxyInfo{
				"GLOBAL": {
					Name: "GLOBAL",
					Type: "Selector",
					Now:  "Proxy",
					All:  []string{"Proxy", "Auto-Best"},
				},
				"Proxy": {
					Name: "Proxy",
					Type: "Selector",
					Now:  "HK-01 流量倍率:1.0",
					All:  []string{"HK-01 流量倍率:1.0", "SG-02 流量倍率:1.5", "JP-03 流量倍率:2.0"},
				},
				"Auto-Best": {
					Name: "Auto-Best",
					Type: "URLTest",
					Now:  "HK-01 流量倍率:1.0",
					All:  []string{"HK-01 流量倍率:1.0", "SG-02 流量倍率:1.5"},
				},
				"HK-01 流量倍率:1.0": {
					Name:    "HK-01 流量倍率:1.0",
					History: []mihomo.DelayHistory{{Delay: 55}},
				},
				"SG-02 流量倍率:1.5": {
					Name:    "SG-02 流量倍率:1.5",
					History: []mihomo.DelayHistory{{Delay: 32}},
				},
				"JP-03 流量倍率:2.0": {
					Name:    "JP-03 流量倍率:2.0",
					History: []mihomo.DelayHistory{{Delay: 98}},
				},
			},
		},
		delays: map[string]int{
			"HK-01 流量倍率:1.0": 55,
			"SG-02 流量倍率:1.5": 32,
			"JP-03 流量倍率:2.0": 98,
		},
		conns: &mihomo.ConnectionsResponse{
			UploadTotal:   1024 * 500,
			DownloadTotal: 1024 * 1024 * 10,
			Connections: []mihomo.Connection{
				{
					ID:       "c1-github",
					Upload:   1200,
					Download: 24000,
					Start:    time.Now().Add(-30 * time.Second).Format(time.RFC3339),
					Chains:   []string{"Proxy", "SG-02"},
					Rule:     "DOMAIN-SUFFIX",
					Metadata: mihomo.ConnectionMetadata{
						Network:         "tcp",
						Type:            "mixed",
						SourceIP:        "127.0.0.1",
						SourcePort:      "54100",
						DestinationIP:   "140.82.113.4",
						DestinationPort: "443",
						Host:            "github.com",
					},
				},
				{
					ID:       "c2-baidu",
					Upload:   300,
					Download: 2000,
					Start:    time.Now().Add(-10 * time.Second).Format(time.RFC3339),
					Chains:   []string{"DIRECT"},
					Rule:     "DOMAIN-SUFFIX",
					Metadata: mihomo.ConnectionMetadata{
						Network:         "tcp",
						Type:            "mixed",
						SourceIP:        "127.0.0.1",
						SourcePort:      "54101",
						DestinationIP:   "220.181.38.148",
						DestinationPort: "443",
						Host:            "www.baidu.com",
					},
				},
			},
		},
		selected: make(map[string]string),
	}
}

func (c *mockMihomoClient) Version(context.Context) (*mihomo.VersionResponse, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.online {
		return nil, fmt.Errorf("offline")
	}
	return &mihomo.VersionResponse{Version: c.version}, nil
}

func (c *mockMihomoClient) Configs(context.Context) (*mihomo.ConfigsResponse, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.online {
		return nil, fmt.Errorf("offline")
	}
	return &mihomo.ConfigsResponse{
		MixedPort: 7897,
		Mode:      c.mode,
		Tun:       mihomo.TunConfig{Enable: c.tunEnable},
	}, nil
}

func (c *mockMihomoClient) PutConfigs(context.Context, string, bool) error { return nil }

func (c *mockMihomoClient) PatchMode(_ context.Context, mode string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.mode = mode
	return nil
}

func (c *mockMihomoClient) PatchTun(_ context.Context, enable bool) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.rejectTun {
		c.tunEnable = enable
	}
	return nil
}

func (c *mockMihomoClient) Proxies(context.Context) (*mihomo.ProxiesResponse, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.online {
		return nil, fmt.Errorf("offline")
	}
	return c.proxies, nil
}

func (c *mockMihomoClient) PutProxy(_ context.Context, group, name string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.selected[group] = name
	if grp, ok := c.proxies.Proxies[group]; ok {
		grp.Now = name
		c.proxies.Proxies[group] = grp
	}
	return nil
}

func (c *mockMihomoClient) Delay(_ context.Context, name, _ string, _ int) (int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if d, ok := c.delays[name]; ok {
		return d, nil
	}
	return 0, fmt.Errorf("timeout")
}

func (c *mockMihomoClient) Rules(context.Context) (*mihomo.RulesResponse, error) {
	return &mihomo.RulesResponse{}, nil
}

func (c *mockMihomoClient) DNSQuery(context.Context, string, string) (*mihomo.DNSQueryResponse, error) {
	return &mihomo.DNSQueryResponse{}, nil
}

func (c *mockMihomoClient) GroupDelay(context.Context, string, string, int) (map[string]int, error) {
	return map[string]int{}, nil
}

func (c *mockMihomoClient) Connections(context.Context) (*mihomo.ConnectionsResponse, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.online {
		return nil, fmt.Errorf("offline")
	}
	return c.conns, nil
}

func (c *mockMihomoClient) DeleteConnection(_ context.Context, id string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.killedIDs = append(c.killedIDs, id)
	return nil
}

func (c *mockMihomoClient) DeleteAllConnections(context.Context) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.killedAll = true
	return nil
}

func (c *mockMihomoClient) Logs(ctx context.Context, level string) (<-chan mihomo.LogEvent, <-chan error) {
	c.mu.Lock()
	c.logCtx = ctx
	c.mu.Unlock()
	ev := make(chan mihomo.LogEvent, 2)
	errs := make(chan error, 1)
	ev <- mihomo.LogEvent{Type: level, Payload: "test log stream started"}
	go func() {
		<-ctx.Done()
		close(ev)
		close(errs)
	}()
	return ev, errs
}

func (c *mockMihomoClient) Traffic(ctx context.Context) (<-chan mihomo.TrafficEvent, <-chan error) {
	ev := make(chan mihomo.TrafficEvent)
	errs := make(chan error)
	go func() {
		<-ctx.Done()
		close(ev)
		close(errs)
	}()
	return ev, errs
}

func (c *mockMihomoClient) ProxyProviders(context.Context) (map[string]mihomo.ProviderInfo, error) {
	return c.proxyProviders, nil
}
func (c *mockMihomoClient) RuleProviders(context.Context) (map[string]mihomo.RuleProviderInfo, error) {
	return c.ruleProviders, nil
}
func (c *mockMihomoClient) UpdateProxyProvider(context.Context, string) error { return nil }
func (c *mockMihomoClient) UpdateRuleProvider(context.Context, string) error  { return nil }
func (c *mockMihomoClient) UpdateGeoData(context.Context) error          { return nil }
func (c *mockMihomoClient) FlushFakeIP(context.Context) error {
	c.mu.Lock()
	c.flushedFakeIP++
	c.mu.Unlock()
	return nil
}

type mockSysProxy struct {
	on      bool
	onCalls int
	offCall int
}

func (s *mockSysProxy) On(context.Context) ([]string, error) {
	s.on = true
	s.onCalls++
	return []string{"Wi-Fi"}, nil
}
func (s *mockSysProxy) Off(context.Context) ([]string, error) {
	s.on = false
	s.offCall++
	return []string{"Wi-Fi"}, nil
}
func (s *mockSysProxy) Status(context.Context) ([]sysproxy.ServiceStatus, error) {
	return []sysproxy.ServiceStatus{{
		Name: "Wi-Fi",
		HTTP: sysproxy.ProtoState{Enabled: s.on, Server: "127.0.0.1", Port: 7897},
	}}, nil
}
func (s *mockSysProxy) Services(context.Context) ([]string, error) {
	return []string{"Wi-Fi", "Ethernet"}, nil
}

type mockCore struct {
	started   int
	restarted int
}

func (c *mockCore) Start(context.Context) error      { c.started++; return nil }
func (c *mockCore) Stop(context.Context) error       { return nil }
func (c *mockCore) Restart(context.Context) error    { c.restarted++; return nil }
func (c *mockCore) StopDirect(context.Context) error { return nil }
func (c *mockCore) WaitReady(context.Context) error  { return nil }
func (c *mockCore) Status(context.Context) (*core.CoreStatus, error) {
	return &core.CoreStatus{Running: true, PID: 1234}, nil
}

type mockService struct {
	enabled   int
	disabled  int
	kickstart int
	loaded    bool
}

func (s *mockService) Enable(context.Context, service.PlistConfig) error {
	s.enabled++
	s.loaded = true
	return nil
}
func (s *mockService) Disable(context.Context) error {
	s.disabled++
	s.loaded = false
	return nil
}
func (s *mockService) Kickstart(context.Context) error { s.kickstart++; return nil }
func (s *mockService) Status(context.Context) (*service.StatusInfo, error) {
	return &service.StatusInfo{
		Label:       "local.clashctl",
		PlistPath:   "/tmp/local.clashctl.plist",
		PlistExists: s.loaded,
		Loaded:      s.loaded,
		PID:         4120,
	}, nil
}
func (s *mockService) IsLoaded(context.Context) bool { return s.loaded }
func (s *mockService) PlistExists() bool             { return s.loaded }

type mockProfileMgr struct {
	items     []profile.ProfileSummary
	usedName  string
	updated   string
	updateAll int
	addedName string
	removed   string
}

func (p *mockProfileMgr) List() ([]profile.ProfileSummary, error) {
	return append([]profile.ProfileSummary(nil), p.items...), nil
}
func (p *mockProfileMgr) Use(_ context.Context, name string, _ bool) error {
	p.usedName = name
	for i := range p.items {
		p.items[i].IsCurrent = p.items[i].Name == name
	}
	return nil
}
func (p *mockProfileMgr) Update(_ context.Context, name string, _ profile.UpdateOptions) (*profile.UpdateResult, error) {
	p.updated = name
	return &profile.UpdateResult{Name: name, OldNodes: 10, NewNodes: 12, Reloaded: true}, nil
}
func (p *mockProfileMgr) UpdateAll(context.Context, profile.UpdateOptions) ([]*profile.UpdateResult, error) {
	p.updateAll++
	return []*profile.UpdateResult{{Name: "main", OldNodes: 10, NewNodes: 12}}, nil
}
func (p *mockProfileMgr) Add(_ context.Context, name, source string, setCurrent bool, _ profile.DownloadOptions) (*config.Profile, error) {
	p.addedName = name
	p.items = append(p.items, profile.ProfileSummary{
		Name:      name,
		Type:      "remote",
		URL:       source,
		File:      name + ".yaml",
		Nodes:     5,
		IsCurrent: setCurrent,
	})
	return &config.Profile{Name: name, Type: "remote", URL: source, File: name + ".yaml"}, nil
}
func (p *mockProfileMgr) Remove(_ context.Context, name string, _ bool) error {
	p.removed = name
	return nil
}
func (p *mockProfileMgr) SetInterval(name string, intervalMin int) (*config.Profile, error) {
	for i := range p.items {
		if p.items[i].Name == name {
			p.items[i].OptionIntervalMin = intervalMin
			if intervalMin < 0 {
				p.items[i].EffectiveIntervalMin = 0
				p.items[i].IntervalSource = "off"
			} else if intervalMin > 0 {
				p.items[i].EffectiveIntervalMin = intervalMin
				p.items[i].IntervalSource = "profile"
			} else {
				p.items[i].EffectiveIntervalMin = 1440
				p.items[i].IntervalSource = "default"
			}
			return &config.Profile{Name: name, Type: p.items[i].Type, Option: config.ProfileOption{UpdateInterval: intervalMin}}, nil
		}
	}
	return nil, fmt.Errorf("profile %q not found", name)
}

type mockDoctor struct {
	results  []doctor.CheckResult
	fixCalls int
	fixes    []doctor.FixAction
}

func (d *mockDoctor) RunAll(context.Context) []doctor.CheckResult {
	return d.results
}

func (d *mockDoctor) Fix(context.Context) ([]doctor.FixAction, []doctor.CheckResult) {
	d.fixCalls++
	return d.fixes, d.results
}

func newTestModel(t *testing.T) (Model, *mockMihomoClient, *mockSysProxy, *mockCore, *mockService, *mockProfileMgr) {
	t.Helper()
	tmpDir := t.TempDir()
	paths := config.Paths{
		ConfigDir:     filepath.Join(tmpDir, "config"),
		ProfilesDir:   filepath.Join(tmpDir, "config", "profiles"),
		BackupsDir:    filepath.Join(tmpDir, "config", "backups"),
		ConfigFile:    filepath.Join(tmpDir, "config", "config.yaml"),
		ProfilesFile:  filepath.Join(tmpDir, "config", "profiles.yaml"),
		StateDir:          filepath.Join(tmpDir, "state"),
		RuntimeDir:        filepath.Join(tmpDir, "state", "runtime"),
		RuntimeConfig:     filepath.Join(tmpDir, "state", "runtime", "config.yaml"),
		SocketPath:        "/tmp/clashctl-tui-test.sock",
		AutonomyStateFile: filepath.Join(tmpDir, "state", "autonomy.json"),
		LogsDir:           filepath.Join(tmpDir, "state", "logs"),
		CoreLog:           filepath.Join(tmpDir, "state", "logs", "core.log"),
		AutonomyLog:       filepath.Join(tmpDir, "state", "logs", "autonomy.log"),
	}
	_ = os.MkdirAll(paths.ProfilesDir, 0o755)
	_ = os.WriteFile(filepath.Join(paths.ProfilesDir, "main.yaml"), []byte("proxies:\n  - name: HK-01\nrules:\n  - MATCH,Proxy\n"), 0o600)
	_ = config.SaveProfiles(paths.ProfilesFile, &config.ProfilesFile{
		Current:  "main",
		Profiles: []config.Profile{{Name: "main", Type: "remote", URL: "https://example.com/sub", File: "main.yaml"}},
	})
	cfg := config.DefaultConfigWithPaths(paths)

	client := newMockClient()
	sys := &mockSysProxy{on: true}
	coreMgr := &mockCore{}
	svcMgr := &mockService{}
	profMgr := &mockProfileMgr{
		items: []profile.ProfileSummary{
			{
				Name:      "main",
				Type:      "remote",
				URL:       "https://example.com/sub",
				File:      "main.yaml",
				Updated:   time.Now().Add(-time.Hour).Unix(),
				Nodes:     3,
				IsCurrent: true,
				Extra:     config.ProfileExtra{Upload: 1024, Download: 2048, Total: 10240},
			},
			{
				Name:    "work",
				Type:    "local",
				File:    "work.yaml",
				Updated: time.Now().Add(-24 * time.Hour).Unix(),
				Nodes:   2,
			},
		},
	}
	doc := &mockDoctor{
		results: []doctor.CheckResult{
			{Name: "mihomo binary", Status: doctor.OK, Detail: "/opt/homebrew/bin/mihomo"},
			{Name: "launchd service", Status: doctor.Warn, Detail: "not installed", FixHint: "clashctl service enable"},
		},
	}

	m := NewApp(context.Background(), Options{
		ClashctlVersion: "v0.2.0",
		NoColor:         true,
	}, Deps{
		Client:            client,
		SysProxy:          sys,
		Core:              coreMgr,
		Service:           svcMgr,
		Profile:           profMgr,
		Doctor:            doc,
		Config:            cfg,
		Paths:             paths,
		ResolveSelfBinary: func() (string, error) { return "/opt/homebrew/bin/clashctl", nil },
		FindProcessOwner:  func(context.Context, string) (int, string, error) { return 4120, "root", nil },
		ProbeFn: func(context.Context, int, []dashboard.ProbeTarget, time.Duration) []dashboard.ProbeResult {
			return []dashboard.ProbeResult{{Name: "baidu", OK: true, LatencyMs: 24}}
		},
		ProcStatsFn: func(context.Context) (dashboard.ProcStats, dashboard.ProcStats) {
			return dashboard.ProcStats{Name: "mihomo", PID: 4120, Running: true}, dashboard.ProcStats{Name: "clashctl", PID: 99, Running: true}
		},
	})
	m.width = 120
	m.height = 40

	// Apply initial metrics & profiles snapshot synchronously.
	msg := m.collectFastCmd()()
	m = applyCmdResult(m, msg)
	msg2 := m.loadProfilesCmd()()
	m = applyCmdResult(m, msg2)
	msg3 := m.runDoctorCmd()()
	m = applyCmdResult(m, msg3)

	return m, client, sys, coreMgr, svcMgr, profMgr
}

func applyCmdResult(m Model, msg tea.Msg) Model {
	if msg == nil {
		return m
	}
	updated, _ := m.Update(msg)
	return updated.(Model)
}

func sendKey(m Model, s string) (Model, tea.Cmd) {
	var msg tea.KeyMsg
	switch s {
	case "enter":
		msg = tea.KeyMsg{Type: tea.KeyEnter}
	case "esc":
		msg = tea.KeyMsg{Type: tea.KeyEsc}
	case "tab":
		msg = tea.KeyMsg{Type: tea.KeyTab}
	case "shift+tab":
		msg = tea.KeyMsg{Type: tea.KeyShiftTab}
	case "ctrl+t":
		msg = tea.KeyMsg{Type: tea.KeyCtrlT}
	case "ctrl+r":
		msg = tea.KeyMsg{Type: tea.KeyCtrlR}
	case "ctrl+s":
		msg = tea.KeyMsg{Type: tea.KeyCtrlS}
	case "ctrl+c":
		msg = tea.KeyMsg{Type: tea.KeyCtrlC}
	case " ":
		msg = tea.KeyMsg{Type: tea.KeySpace}
	case "backspace":
		msg = tea.KeyMsg{Type: tea.KeyBackspace}
	case "left":
		msg = tea.KeyMsg{Type: tea.KeyLeft}
	case "right":
		msg = tea.KeyMsg{Type: tea.KeyRight}
	case "up":
		msg = tea.KeyMsg{Type: tea.KeyUp}
	case "down":
		msg = tea.KeyMsg{Type: tea.KeyDown}
	default:
		msg = tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(s)}
	}
	updated, cmd := m.Update(msg)
	return updated.(Model), cmd
}

func typeString(m Model, s string) Model {
	for _, r := range s {
		updated, _ := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}})
		m = updated.(Model)
	}
	return m
}

func TestParseTabAndIcons(t *testing.T) {
	cases := map[string]Tab{
		"":         TabOverview,
		"overview": TabOverview,
		"proxies":  TabProxies,
		"nodes":    TabProxies,
		"profiles": TabProfiles,
		"inspect":  TabInspect,
		"settings": TabSettings,
	}
	for in, want := range cases {
		got, err := ParseTab(in)
		if err != nil || got != want {
			t.Fatalf("ParseTab(%q) = (%v, %v), want (%v, nil)", in, got, err, want)
		}
	}
	if _, err := ParseTab("invalid"); err == nil {
		t.Fatalf("expected error for invalid tab")
	}

	nerd := NerdIcons()
	if nerd.ASCII || nerd.Overview != "\uf0e4" {
		t.Fatalf("unexpected NerdIcons: %+v", nerd)
	}
	ascii := ASCIIIcons()
	if !ascii.ASCII || ascii.Overview != "[*]" {
		t.Fatalf("unexpected ASCIIIcons: %+v", ascii)
	}
	t.Setenv("CLASHCTL_ASCII_ICONS", "1")
	if !DefaultIcons(false).ASCII {
		t.Fatalf("expected CLASHCTL_ASCII_ICONS=1 to return ASCII icons")
	}
	t.Setenv("CLASHCTL_ASCII_ICONS", "")
	t.Setenv("CLASHCTL_NERD_ICONS", "")
	t.Setenv("TERM_PROGRAM", "Apple_Terminal")
	t.Setenv("TERM", "xterm-256color")
	t.Setenv("KITTY_WINDOW_ID", "")
	t.Setenv("WEZTERM_EXECUTABLE", "")
	t.Setenv("GHOSTTY_RESOURCES_DIR", "")
	if !DefaultIcons(false).None {
		t.Fatalf("expected unknown/Apple_Terminal to fall back to NoneIcons cleanly")
	}
	t.Setenv("TERM_PROGRAM", "ghostty")
	if DefaultIcons(false).ASCII {
		t.Fatalf("expected ghostty to auto-enable Nerd Font icons")
	}
	t.Setenv("TERM_PROGRAM", "rex")
	if DefaultIcons(false).ASCII {
		t.Fatalf("expected rex to auto-enable Nerd Font icons")
	}
	t.Setenv("TERM_PROGRAM", "Apple_Terminal")
	t.Setenv("CLASHCTL_NERD_ICONS", "1")
	if DefaultIcons(false).ASCII {
		t.Fatalf("expected CLASHCTL_NERD_ICONS=1 to force Nerd Font icons")
	}
}

func TestTabSwitchingAndVimHierarchyNavigation(t *testing.T) {
	m, _, _, _, _, _ := newTestModel(t)

	// Number keys 1..5 switch tabs directly, and Tab/Shift+Tab cycle tabs.
	m, _ = sendKey(m, "2")
	if m.activeTab != TabProxies {
		t.Fatalf("expected 2 to switch to TabProxies, got %v", m.activeTab)
	}
	m, _ = sendKey(m, "3")
	if m.activeTab != TabProfiles {
		t.Fatalf("expected 3 to switch to TabProfiles, got %v", m.activeTab)
	}
	m, _ = sendKey(m, "4")
	if m.activeTab != TabInspect {
		t.Fatalf("expected 4 to switch to TabInspect, got %v", m.activeTab)
	}
	m, _ = sendKey(m, "5")
	if m.activeTab != TabSettings {
		t.Fatalf("expected 5 to switch to TabSettings, got %v", m.activeTab)
	}
	m, _ = sendKey(m, "1")
	if m.activeTab != TabOverview {
		t.Fatalf("expected 1 to return to TabOverview, got %v", m.activeTab)
	}
	m, _ = sendKey(m, "tab")
	if m.activeTab != TabProxies {
		t.Fatalf("expected tab to switch to TabProxies, got %v", m.activeTab)
	}
	m, _ = sendKey(m, "shift+tab")
	if m.activeTab != TabOverview {
		t.Fatalf("expected shift+tab to return to TabOverview, got %v", m.activeTab)
	}

	// Wide tab bar displays all 5 numbered tabs; Left/Right arrows stay within the current page.
	barWide := m.renderTabBar(100, false)
	for _, want := range []string{"1 ", "Overview", "2 ", "Proxies", "3 ", "Profiles", "4 ", "Inspect", "5 ", "Settings"} {
		if !strings.Contains(barWide, want) {
			t.Fatalf("expected wide tab bar to contain %q, got %q", want, barWide)
		}
	}
	m, _ = sendKey(m, "right")
	if m.activeTab != TabOverview {
		t.Fatalf("expected right arrow NOT to switch top-level tabs, got %v", m.activeTab)
	}
	m, _ = sendKey(m, "left")
	if m.activeTab != TabOverview {
		t.Fatalf("expected left arrow NOT to switch top-level tabs, got %v", m.activeTab)
	}
	barNarrow := m.renderTabBar(60, true)
	if strings.Contains(barNarrow, "1 ") || !strings.Contains(barNarrow, "Overview") || !strings.Contains(barNarrow, "Proxies") || !strings.Contains(barNarrow, "Profiles") || strings.Contains(barNarrow, "Settings") {
		t.Fatalf("expected narrow tab bar to show 3 unnumbered full names, got %q", barNarrow)
	}

	// Overview -> 'l' must NOT enter Doctor; 'd' is the unique shortcut to enter Doctor.
	m, _ = sendKey(m, "l")
	if m.overview.inDoctor {
		t.Fatalf("expected l on Overview NOT to enter Doctor subpage")
	}
	m, _ = sendKey(m, "d")
	if !m.overview.inDoctor {
		t.Fatalf("expected d on Overview to enter Doctor subpage")
	}
	m, _ = sendKey(m, "j")
	if m.overview.doctorCursor != 1 {
		t.Fatalf("expected doctorCursor=1, got %d", m.overview.doctorCursor)
	}
	m, _ = sendKey(m, "h")
	if m.overview.inDoctor {
		t.Fatalf("expected h in Doctor to return to Overview")
	}
	// Pressing h at root must never quit.
	m, _ = sendKey(m, "h")
	if m.quitting {
		t.Fatalf("h at root level must not quit")
	}
}

func TestGlobalHotkeysAndTunVerification(t *testing.T) {
	m, client, sys, coreMgr, _, _ := newTestModel(t)

	// Toggle SysProxy via p.
	m, cmd := sendKey(m, "p")
	m = applyCmdResult(m, cmd())
	if sys.on {
		t.Fatalf("expected SysProxy OFF after p")
	}

	// Cycle mode via m.
	m, cmd = sendKey(m, "m")
	m = applyCmdResult(m, cmd())
	if client.mode != "global" {
		t.Fatalf("expected mode=global, got %s", client.mode)
	}

	// Non-root TUN check rejects.
	m.deps.FindProcessOwner = func(context.Context, string) (int, string, error) { return 4120, "alice", nil }
	m, cmd = sendKey(m, "ctrl+t")
	m = applyCmdResult(m, cmd())
	if !strings.Contains(m.toast.text, "root") {
		t.Fatalf("expected non-root TUN error toast, got %q", m.toast.text)
	}

	// Root TUN succeeds.
	m.deps.FindProcessOwner = func(context.Context, string) (int, string, error) { return 4120, "root", nil }
	m, cmd = sendKey(m, "ctrl+t")
	m = applyCmdResult(m, cmd())
	if !client.tunEnable {
		t.Fatalf("expected TUN enabled")
	}

	// Restart core via Ctrl+R requires confirmation; default focus is safe Cancel (1).
	m, _ = sendKey(m, "ctrl+r")
	if m.modal.kind != modalConfirm || m.modal.action != confirmRestartCore || m.modal.confirmFocus != 1 {
		t.Fatalf("expected confirmRestartCore modal focused on Cancel (1), got focus=%d", m.modal.confirmFocus)
	}
	m, _ = sendKey(m, "enter")
	if m.modal.kind != modalNone || coreMgr.restarted != 0 {
		t.Fatalf("expected Enter on default Cancel to dismiss without restarting")
	}
	m, _ = sendKey(m, "ctrl+r")
	m, _ = sendKey(m, "left")
	if m.modal.confirmFocus != 0 {
		t.Fatalf("expected left arrow to move confirmFocus to Confirm (0)")
	}
	m, cmd = sendKey(m, "y")
	m = applyCmdResult(m, cmd())
	if coreMgr.restarted != 1 {
		t.Fatalf("expected core restart count=1, got %d", coreMgr.restarted)
	}

	// Help overlay via ?.
	m, _ = sendKey(m, "?")
	if m.modal.kind != modalHelp {
		t.Fatalf("expected modalHelp")
	}
	helpView := m.View()
	if !strings.Contains(helpView, "Process Resource Thresholds") || !strings.Contains(helpView, "150~400 MiB") {
		t.Fatalf("expected CPU/MEM thresholds in help modal, got:\n%s", helpView)
	}
	m, _ = sendKey(m, "h")
	if m.modal.kind != modalNone {
		t.Fatalf("expected h to close help modal")
	}
}

func TestProxiesSearchSwitchAndConcurrentTest(t *testing.T) {
	m, client, _, _, _, _ := newTestModel(t)
	m, cmd := m.switchTab(TabProxies)
	m = applyCmdResult(m, cmd())

	if len(m.proxies.groups) != 2 {
		t.Fatalf("expected 2 groups (Proxy + Auto-Best), got %d", len(m.proxies.groups))
	}

	// Enter nodes list via right arrow (or l).
	m, _ = sendKey(m, "right")
	if m.proxies.focus != paneRight {
		t.Fatalf("expected paneRight via right arrow")
	}
	// Space opens proxy Action Menu; Esc closes it.
	m, _ = sendKey(m, " ")
	if m.modal.kind != modalActionMenu || m.modal.menuCtx != "proxy" {
		t.Fatalf("expected proxy modalActionMenu, got kind=%v ctx=%q", m.modal.kind, m.modal.menuCtx)
	}
	m, _ = sendKey(m, "esc")

	// Search /SG and select SG-02; verify cursor renders '_' without '[]' and right pane has no title header.
	m, _ = sendKey(m, "/")
	m = typeString(m, "SG")
	searchView := m.View()
	if strings.Contains(searchView, "L2 Node") || strings.Contains(searchView, "Sort:") {
		t.Fatalf("expected Proxies right pane to omit node list title/count/sort, got:\n%s", searchView)
	}
	if !strings.Contains(searchView, "SG_") || strings.Contains(searchView, "[_]") {
		t.Fatalf("expected search cursor '_' without '[]', got:\n%s", searchView)
	}
	m, _ = sendKey(m, "enter")
	nodes := m.filteredNodesInCurrentGroup()
	if len(nodes) != 1 || !strings.Contains(nodes[0], "SG-02") {
		t.Fatalf("unexpected filtered nodes: %v", nodes)
	}
	m, cmd = sendKey(m, "enter")
	m = applyCmdResult(m, cmd())
	if client.selected["Proxy"] != "SG-02 流量倍率:1.5" {
		t.Fatalf("expected SG-02 selected, got %q", client.selected["Proxy"])
	}

	// Clear search via / then Esc, sort by delay via s.
	m, _ = sendKey(m, "/")
	m, _ = sendKey(m, "esc")
	m, _ = sendKey(m, "s")
	sorted := m.filteredNodesInCurrentGroup()
	if !strings.Contains(sorted[0], "SG-02") {
		t.Fatalf("expected fastest node SG-02 (32ms) first, got %v", sorted)
	}

	// Batch test via T streams all 3 nodes to completion.
	m, cmd = sendKey(m, "T")
	startedMsg := cmd()
	updated, nextCmd := m.Update(startedMsg)
	mdl := updated.(Model)
	for mdl.proxies.testing && nextCmd != nil {
		res := nextCmd()
		var u tea.Model
		u, nextCmd = mdl.Update(res)
		mdl = u.(Model)
	}
	if mdl.proxies.testDone != 3 {
		t.Fatalf("expected 3 tested nodes, got %d", mdl.proxies.testDone)
	}

	// Auto-Best (URLTest) blocks manual switching; left arrow returns to groups pane.
	mdl, _ = sendKey(mdl, "left")
	if mdl.proxies.focus != paneLeft {
		t.Fatalf("expected left arrow to return to paneLeft")
	}
	mdl, _ = sendKey(mdl, "j")
	mdl, _ = sendKey(mdl, "right")
	mdl, _ = sendKey(mdl, "enter")
	if !strings.Contains(mdl.toast.text, "automatic") {
		t.Fatalf("expected read-only warning on URLTest group, got %q", mdl.toast.text)
	}
}

func TestProfilesAddBackupDiffAndDelete(t *testing.T) {
	m, _, _, _, _, profMgr := newTestModel(t)
	m, cmd := m.switchTab(TabProfiles)
	m = applyCmdResult(m, cmd())

	// Pressing Enter on a profile opens Profile Action Menu with Activate first; Enter again activates.
	m, _ = sendKey(m, "enter")
	if m.modal.kind != modalActionMenu || m.modal.menuCtx != "profile" {
		t.Fatalf("expected profile modalActionMenu, got kind=%v ctx=%q", m.modal.kind, m.modal.menuCtx)
	}
	m, cmd = sendKey(m, "enter")
	m = applyCmdResult(m, cmd())
	if profMgr.usedName != "main" {
		t.Fatalf("expected double-Enter to activate 'main', got %q", profMgr.usedName)
	}

	// Create backup via b accelerator and reload profiles/backups list.
	m, cmd = sendKey(m, "b")
	m = applyCmdResult(m, cmd())
	if !strings.Contains(m.toast.text, "Backup created") {
		t.Fatalf("expected backup toast, got %q", m.toast.text)
	}
	m = applyCmdResult(m, m.loadProfilesCmd()())

	// Right arrow enters backups pane; Enter opens Backup Action Menu.
	m, _ = sendKey(m, "right")
	if m.profiles.focus != paneRight {
		t.Fatalf("expected right arrow to focus backups pane")
	}
	m, _ = sendKey(m, "enter")
	if m.modal.kind != modalActionMenu || m.modal.menuCtx != "backup" {
		t.Fatalf("expected backup modalActionMenu, got kind=%v ctx=%q", m.modal.kind, m.modal.menuCtx)
	}
	m, _ = sendKey(m, "esc")
	m, _ = sendKey(m, "left")

	// Open Diff via d.
	m, cmd = sendKey(m, "d")
	m = applyCmdResult(m, cmd())
	if !m.profiles.inDiff {
		t.Fatalf("expected inDiff=true")
	}
	m, _ = sendKey(m, "left")
	if m.profiles.inDiff {
		t.Fatalf("expected left arrow to exit diff")
	}

	// Update All via uppercase [U], and "+ Add Subscription / Local Profile" at bottom of list.
	m, cmd = sendKey(m, "U")
	if !m.profiles.updating || !m.spinner.Active() {
		t.Fatalf("expected [U] to activate profile updating spinner")
	}
	m = applyCmdResult(m, cmd())
	if profMgr.updateAll != 1 {
		t.Fatalf("expected UpdateAll called via [U], got %d", profMgr.updateAll)
	}
	if m.profiles.updating {
		t.Fatalf("expected updating flag cleared after UpdateAll finishes")
	}
	m, _ = sendKey(m, "G") // + Add Profile row
	m, _ = sendKey(m, "enter")
	if m.modal.kind != modalAddProfile {
		t.Fatalf("expected modalAddProfile from + Add action row")
	}
	m = typeString(m, "new-sub")
	m, _ = sendKey(m, "tab")
	m = typeString(m, "https://example.com/new")
	m, cmd = sendKey(m, "enter")
	m = applyCmdResult(m, cmd())
	if profMgr.addedName != "new-sub" {
		t.Fatalf("expected added profile new-sub, got %q", profMgr.addedName)
	}

	// Return cursor to profile 0 and update via u.
	m, _ = sendKey(m, "g")
	m, cmd = sendKey(m, "u")
	m = applyCmdResult(m, cmd())
	if profMgr.updated == "" {
		t.Fatalf("expected profile update call")
	}

	// Delete confirmation via x -> y.
	m, _ = sendKey(m, "x")
	if m.modal.kind != modalConfirm || m.modal.action != confirmDeleteProfile {
		t.Fatalf("expected confirmDeleteProfile")
	}
	m, cmd = sendKey(m, "y")
	m = applyCmdResult(m, cmd())
	if profMgr.removed == "" {
		t.Fatalf("expected profile remove call")
	}
}

func TestInspectConnectionsAndOnDemandLogs(t *testing.T) {
	m, client, _, _, _, _ := newTestModel(t)
	m, cmd := m.switchTab(TabInspect)
	if cmd != nil {
		m = applyCmdResult(m, cmd())
	}

	// TabInspect starts directly in Connections view (no left menu barrier).
	connsView := m.View()
	for _, want := range []string{"Connections (2)", "Logs (IDLE)", "Search: /", "Endpoint", "Node", "▲ Up Rate", "▼ Down Rate", "ID: c1-github"} {
		if !strings.Contains(connsView, want) {
			t.Fatalf("expected %q in Inspect Connections view:\n%s", want, connsView)
		}
	}

	// Space opens Connections Action Menu; Esc closes.
	m, _ = sendKey(m, " ")
	if m.modal.kind != modalActionMenu || m.modal.menuCtx != "inspect_conns" {
		t.Fatalf("expected inspect_conns modalActionMenu")
	}
	m, _ = sendKey(m, "esc")

	// Enter opens detail modal; left arrow focuses Close button and Enter kills connection.
	m, _ = sendKey(m, "enter")
	if m.modal.kind != modalConnDetail || m.modal.connBtnFocus != 1 {
		t.Fatalf("expected modalConnDetail defaulting to Back button")
	}
	m, _ = sendKey(m, "left")
	m, cmd = sendKey(m, "enter")
	m = applyCmdResult(m, cmd())
	if len(client.killedIDs) != 1 {
		t.Fatalf("expected 1 killed connection, got %d", len(client.killedIDs))
	}

	// Right arrow switches straight to Logs and auto-starts on-demand log stream.
	m, cmd = sendKey(m, "right")
	started := cmd()
	m = applyCmdResult(m, started)
	if m.inspect.subView != inspectLogs || m.inspect.logCh == nil {
		t.Fatalf("expected inspectLogs with active logCh on right arrow")
	}
	client.mu.Lock()
	logCtx := client.logCtx
	client.mu.Unlock()
	if logCtx == nil {
		t.Fatalf("expected log stream context")
	}

	// Space opens Logs Action Menu; p pauses stream.
	m, _ = sendKey(m, " ")
	if m.modal.kind != modalActionMenu || m.modal.menuCtx != "inspect_logs" {
		t.Fatalf("expected inspect_logs modalActionMenu")
	}
	m, _ = sendKey(m, "p")
	if !m.inspect.paused {
		t.Fatalf("expected paused=true after 'p' inside log action menu")
	}

	// Switching away via Tab cancels log stream context.
	m, _ = sendKey(m, "tab")
	select {
	case <-logCtx.Done():
	case <-time.After(time.Second):
		t.Fatalf("expected log stream context to be cancelled when leaving Inspect")
	}
}

func TestSettingsEditValidateSaveAndService(t *testing.T) {
	m, _, _, coreMgr, svcMgr, _ := newTestModel(t)
	m, cmd := m.switchTab(TabSettings)
	if cmd != nil {
		m = applyCmdResult(m, cmd())
	}

	// Enter Core pane via right arrow -> edit mixed_port -> invalid rejected, valid auto-saved immediately.
	m, _ = sendKey(m, "right")
	m, _ = sendKey(m, "enter")
	if m.modal.kind != modalTextEdit {
		t.Fatalf("expected modalTextEdit for mixed_port")
	}
	m.modal.editInput.SetValue("99999")
	m, _ = sendKey(m, "enter")
	if m.settings.working.Core.MixedPort == 99999 {
		t.Fatalf("expected invalid port 99999 to be rejected")
	}

	m, _ = sendKey(m, "enter")
	m.modal.editInput.SetValue("7899")
	m, cmd = sendKey(m, "enter")
	m = applyCmdResult(m, cmd())
	if m.settings.working.Core.MixedPort != 7899 || m.settings.dirty || !m.settings.savedNeedsRestart {
		t.Fatalf("expected auto-saved port=7899, dirty=false, savedNeedsRestart=true (dirty=%v savedNeedsRestart=%v)",
			m.settings.dirty, m.settings.savedNeedsRestart)
	}
	saved, err := config.LoadConfigWithPaths(m.deps.Paths.ConfigFile, m.deps.Paths)
	if err != nil || saved.Core.MixedPort != 7899 {
		t.Fatalf("expected persisted mixed_port=7899 without Ctrl+S, got %+v (err=%v)", saved, err)
	}

	// Core action row 7 ("Rebuild & Restart Core") opens confirmation and restarts core.
	for i := 0; i < 7; i++ {
		m, _ = sendKey(m, "down")
	}
	m, _ = sendKey(m, "enter")
	if m.modal.kind != modalConfirm || m.modal.action != confirmRestartCore {
		t.Fatalf("expected confirmRestartCore modal from Core action row")
	}
	m, _ = sendKey(m, "left") // move focus from safe Cancel (1) to Confirm (0)
	m, cmd = sendKey(m, "enter")
	m = applyCmdResult(m, cmd())
	if coreMgr.restarted != 1 || m.settings.savedNeedsRestart {
		t.Fatalf("expected core restarted and savedNeedsRestart cleared")
	}

	// Navigate to Proxy -> open bypass list editor -> add entry -> auto-saves.
	m, _ = sendKey(m, "esc")
	m, _ = sendKey(m, "down")
	m, _ = sendKey(m, "right")
	m, _ = sendKey(m, "down")
	m, _ = sendKey(m, "down")
	m, _ = sendKey(m, "down")
	m, _ = sendKey(m, "enter")
	if m.modal.kind != modalListEditor || m.modal.listFieldID != "proxy.bypass" {
		t.Fatalf("expected modalListEditor for proxy.bypass")
	}
	beforeLen := len(m.settings.working.Proxy.Bypass)
	m, _ = sendKey(m, "a")
	m = typeString(m, "100.64.0.0/10")
	m, cmd = sendKey(m, "enter")
	m = applyCmdResult(m, cmd())
	m, cmd = sendKey(m, "esc")
	if cmd != nil {
		m = applyCmdResult(m, cmd())
	}
	if len(m.settings.working.Proxy.Bypass) != beforeLen+1 {
		t.Fatalf("expected bypass entry added")
	}

	// Navigate to Service -> select "[ ✓ Install & Enable Service ]" row (index 2) and press Enter.
	m, _ = sendKey(m, "esc")
	m, _ = sendKey(m, "down")
	m, _ = sendKey(m, "down")
	m, _ = sendKey(m, "down")
	m, _ = sendKey(m, "right")
	m, _ = sendKey(m, "down")
	m, _ = sendKey(m, "down")
	m, cmd = sendKey(m, "enter")
	m = applyCmdResult(m, cmd())
	if svcMgr.enabled != 1 {
		t.Fatalf("expected service Enable called once via action row Enter, got %d", svcMgr.enabled)
	}
}

func TestSettingsCoreValuesFillAvailableCardWidth(t *testing.T) {
	m, _, _, _, _, _ := newTestModel(t)
	m.settings.working.Core.Workdir = strings.Repeat("w", 100)

	view := m.renderSettingsRightPane(100, 30, true)
	var row string
	for _, line := range strings.Split(view, "\n") {
		if strings.Contains(line, "workdir") {
			row = line
			break
		}
	}
	if row == "" {
		t.Fatalf("expected workdir row in settings render:\n%s", view)
	}
	// The card is 100 columns wide (96 inner columns). A long value should
	// consume the 79 columns after the marker and label, not the old fixed 24.
	if !strings.Contains(row, strings.Repeat("w", 70)) {
		t.Fatalf("expected workdir value to fill the card, got %q", row)
	}
	if !strings.Contains(row, "…") {
		t.Fatalf("expected long workdir value to be truncated once, got %q", row)
	}

	m.settings.working.Core.Workdir = "/tmp/clashctl"
	view = m.renderSettingsRightPane(100, 30, true)
	for _, line := range strings.Split(view, "\n") {
		if strings.Contains(line, "workdir") {
			row = line
			break
		}
	}
	if strings.Contains(row, "…") {
		t.Fatalf("expected short workdir value to render without truncation, got %q", row)
	}
}

func TestWideNarrowAndOfflineRendering(t *testing.T) {
	m, client, _, _, _, _ := newTestModel(t)

	// Render all 5 tabs in wide (120x40) and narrow (72x24) modes.
	for _, size := range [][2]int{{120, 40}, {72, 24}} {
		m.width = size[0]
		m.height = size[1]
		for tab := TabOverview; tab <= TabSettings; tab++ {
			m.activeTab = tab
			out := m.View()
			if strings.TrimSpace(out) == "" {
				t.Fatalf("empty render for tab %d at %dx%d", tab, size[0], size[1])
			}
		}
	}

	// Offline fallback view.
	client.online = false
	m = applyCmdResult(m, m.collectFastCmd()())
	m.activeTab = TabOverview
	m.width = 100
	m.height = 30
	if !strings.Contains(m.View(), "Offline") {
		t.Fatalf("expected Offline guidance in View()")
	}
}

func extractNonTickDoctorCmd(cmd tea.Cmd) doctorResultsMsg {
	if cmd == nil {
		return doctorResultsMsg{}
	}
	msg := cmd()
	if batch, ok := msg.(tea.BatchMsg); ok {
		for _, sub := range batch {
			if sub == nil {
				continue
			}
			// Execute sub-commands only when they are not spinner ticks;
			// runDoctorCmdWith executes immediately in tests.
			if res := execImmediateNonSpinnerCmd(sub); res != nil {
				if docMsg, ok := res.(doctorResultsMsg); ok {
					return docMsg
				}
			}
		}
		return doctorResultsMsg{}
	}
	if docMsg, ok := msg.(doctorResultsMsg); ok {
		return docMsg
	}
	return doctorResultsMsg{}
}

func extractNonTickProbeCmd(cmd tea.Cmd) probeResultsMsg {
	if cmd == nil {
		return probeResultsMsg{}
	}
	msg := cmd()
	if batch, ok := msg.(tea.BatchMsg); ok {
		for _, sub := range batch {
			if sub == nil {
				continue
			}
			if res := execImmediateNonSpinnerCmd(sub); res != nil {
				if pMsg, ok := res.(probeResultsMsg); ok {
					return pMsg
				}
			}
		}
		return probeResultsMsg{}
	}
	if pMsg, ok := msg.(probeResultsMsg); ok {
		return pMsg
	}
	return probeResultsMsg{}
}

func execImmediateNonSpinnerCmd(cmd tea.Cmd) tea.Msg {
	done := make(chan tea.Msg, 1)
	go func() {
		done <- cmd()
	}()
	select {
	case msg := <-done:
		return msg
	case <-time.After(30 * time.Millisecond):
		// Timer-backed commands (like 80ms SpinnerTickMsg) won't fire within 30ms.
		return nil
	}
}

func TestOverviewDoctorRerunSpinnerAndToast(t *testing.T) {
	t.Setenv("CLASHCTL_NERD_ICONS", "1")
	m, _, _, _, _, _ := newTestModel(t)
	// Finish initial probes so spinner only tracks Doctor during this test.
	m = applyCmdResult(m, m.runProbesCmd()())

	// Entering Doctor via 'd' triggers loading state and renders Braille spinner badge instead of [OK].
	m, enterCmd := sendKey(m, "d")
	if !m.overview.inDoctor || !m.overview.doctorLoading || !m.spinner.Active() {
		t.Fatalf("expected Doctor subpage loading and spinner active, got inDoctor=%v loading=%v spinner=%v",
			m.overview.inDoctor, m.overview.doctorLoading, m.spinner.Active())
	}
	view1 := m.View()
	if !strings.Contains(view1, "[ ⠋ ]") || strings.Contains(view1, "[OK]") {
		t.Fatalf("expected Braille spinner badge [ ⠋ ] replacing [OK] while loading, got:\n%s", view1)
	}

	// Advancing SpinnerTickMsg rotates the dot-matrix frame to ⠙.
	updated, _ := m.Update(SpinnerTickMsg{ID: m.spinner.id, Tag: m.spinner.tag, At: time.Now()})
	m = updated.(Model)
	view2 := m.View()
	if !strings.Contains(view2, "[ ⠙ ]") {
		t.Fatalf("expected rotated Braille spinner badge [ ⠙ ], got:\n%s", view2)
	}

	// Completing initial Doctor run restores [OK] / [WARN] badges and stops spinner.
	docMsg := extractNonTickDoctorCmd(enterCmd)
	m = applyCmdResult(m, docMsg)
	if m.overview.doctorLoading || m.spinner.Active() {
		t.Fatalf("expected Doctor loading and spinner stopped after completion")
	}
	viewDone := m.View()
	if !strings.Contains(viewDone, "[OK]") || !strings.Contains(viewDone, "[WARN]") {
		t.Fatalf("expected [OK] and [WARN] badges after completion, got:\n%s", viewDone)
	}

	// Pressing 'r' starts manual re-run with loading toast & spinner badge.
	m, rerunCmd := sendKey(m, "r")
	if !m.overview.doctorLoading || !m.overview.doctorManual || !m.spinner.Active() {
		t.Fatalf("expected Doctor manual rerun state active")
	}
	if m.toast.text != "Running 12-point health check..." {
		t.Fatalf("unexpected toast while running: %q", m.toast.text)
	}
	if !strings.Contains(m.View(), "[ ⠋ ]") {
		t.Fatalf("expected spinner badge during manual Doctor rerun")
	}

	// Duplicate 'r' while running is ignored (returns nil cmd).
	var dupCmd tea.Cmd
	m, dupCmd = sendKey(m, "r")
	if dupCmd != nil {
		t.Fatalf("expected duplicate 'r' while Doctor is loading to be ignored")
	}

	// Stale doctorResultsMsg from an earlier runID must be ignored.
	m = applyCmdResult(m, doctorResultsMsg{
		runID:   m.overview.doctorRunID - 1,
		manual:  false,
		at:      time.Now(),
		results: nil,
	})
	if !m.overview.doctorLoading {
		t.Fatalf("stale doctorResultsMsg must not clear current loading state")
	}

	// Delivering current run's doctorResultsMsg clears spinner, updates toast, and schedules expiration.
	rerunMsg := extractNonTickDoctorCmd(rerunCmd)
	u2, toastCmd := m.Update(rerunMsg)
	m = u2.(Model)
	if m.overview.doctorLoading || m.overview.doctorRunning || m.spinner.Active() {
		t.Fatalf("expected Doctor loading/running/spinner cleared after rerun completion")
	}
	if m.overview.doctorLastRun.IsZero() {
		t.Fatalf("expected doctorLastRun recorded")
	}
	if !strings.Contains(m.toast.text, "Doctor done:") {
		t.Fatalf("expected completion toast, got %q", m.toast.text)
	}
	if toastCmd == nil {
		t.Fatalf("expected auto-expire cmd for completion toast")
	}

	// Delivering toastExpireMsg clears the toast.
	m = applyCmdResult(m, toastExpireMsg{seq: m.toast.seq})
	if m.toast.text != "" {
		t.Fatalf("expected toast cleared after toastExpireMsg, got %q", m.toast.text)
	}
}

func TestOverviewProbeManualToastUpdate(t *testing.T) {
	m, _, _, _, _, _ := newTestModel(t)
	m = applyCmdResult(m, m.runProbesCmd()())

	m, probeCmd := sendKey(m, "r")
	if !m.snap.Probing || !m.overview.probeManual || !m.spinner.Active() {
		t.Fatalf("expected manual probing state and spinner active")
	}
	if m.toast.text != "Probing 4 sites..." {
		t.Fatalf("unexpected probing toast: %q", m.toast.text)
	}

	probeMsg := extractNonTickProbeCmd(probeCmd)
	u, toastCmd := m.Update(probeMsg)
	m = u.(Model)
	if m.snap.Probing || m.spinner.Active() {
		t.Fatalf("expected probing and spinner stopped after probe results")
	}
	if !strings.Contains(m.toast.text, "Probes done:") {
		t.Fatalf("expected probe completion toast, got %q", m.toast.text)
	}
	if toastCmd == nil {
		t.Fatalf("expected auto-expire cmd for probe completion toast")
	}
}

func TestOverviewThreeRowLayoutAndDynamicConnections(t *testing.T) {
	m, client, _, _, _, _ := newTestModel(t)

	conns := make([]mihomo.Connection, 25)
	for i := 0; i < 25; i++ {
		conns[i] = mihomo.Connection{
			ID:       fmt.Sprintf("c-%02d", i+1),
			Upload:   int64((25 - i) * 1000),
			Download: int64((25 - i) * 10000),
			Chains:   []string{"Proxy", fmt.Sprintf("HK-%02d", i+1)},
			Metadata: mihomo.ConnectionMetadata{
				Host:            fmt.Sprintf("host-%02d.example.com", i+1),
				DestinationPort: "443",
			},
		}
	}
	client.mu.Lock()
	client.conns = &mihomo.ConnectionsResponse{
		UploadTotal:   1024 * 1024,
		DownloadTotal: 1024 * 1024 * 20,
		Connections:   conns,
	}
	client.mu.Unlock()

	m = applyCmdResult(m, m.collectFastCmd()())
	if len(m.snap.TopConns) != 25 {
		t.Fatalf("expected all 25 active connections retained in TopConns, got %d", len(m.snap.TopConns))
	}

	m.snap.UpHistory = []int64{1024, 4096, 8192}
	m.snap.DownHistory = []int64{2048, 8192, 16384}

	m.activeTab = TabOverview
	m.width = 120
	m.height = 40
	view := m.View()

	// Verify 3-row ordering: Row 1 (3 summary cards) -> Row 2 (traffic) -> Row 3 (active connections).
	idxTotals := strings.Index(view, "Totals")
	idxProc := strings.Index(view, "Processes")
	idxProbe := strings.Index(view, "Site Latency")
	idxTraffic := strings.Index(view, "Traffic Rate")
	idxConns := strings.Index(view, "Connections")
	if idxTotals < 0 || idxProc < 0 || idxProbe < 0 || idxTraffic < 0 || idxConns < 0 {
		t.Fatalf("missing expected Overview sections in view:\n%s", view)
	}
	if !(idxTotals < idxTraffic && idxProc < idxTraffic && idxProbe < idxTraffic && idxTraffic < idxConns) {
		t.Fatalf("unexpected Overview row order: totals=%d proc=%d probe=%d traffic=%d conns=%d",
			idxTotals, idxProc, idxProbe, idxTraffic, idxConns)
	}
	if strings.Contains(view, "Active Conns") || strings.Contains(view, "Current Profile") {
		t.Fatalf("did not expect Active Conns or Current Profile in totals card:\n%s", view)
	}
	if !strings.Contains(view, "Upload") || !strings.Contains(view, "Download") ||
		!strings.Contains(view, "●") || !strings.Contains(view, "○") {
		t.Fatalf("expected quantized dot bar in totals card:\n%s", view)
	}

	// Verify top menu card is separate from Overview's status card.
	idxHealth := strings.Index(view, "Health:")
	if idxHealth < 0 {
		t.Fatalf("expected Health summary in Overview status card:\n%s", view)
	}
	menuSection := view[:idxHealth]
	if strings.Contains(menuSection, "Health:") || strings.Contains(menuSection, "SysProxy:") ||
		strings.Contains(menuSection, "TUN:") || strings.Contains(menuSection, "[?]Help") {
		t.Fatalf("expected top menu card to contain only tabs, got:\n%s", menuSection)
	}
	statusSection := view[idxHealth:idxTotals]
	for _, tag := range []string{"[d]", "[m]", "[p]", "[t]"} {
		if strings.Contains(statusSection, tag) {
			t.Fatalf("did not expect phantom shortcut tag %q in global header status bar:\n%s", tag, statusSection)
		}
	}
	if strings.Contains(view[:idxTotals], "clashctl ") || strings.Contains(view[:idxTotals], "mihomo ") {
		t.Fatalf("did not expect clashctl/mihomo version in header/status:\n%s", view[:idxTotals])
	}

	// Verify probe card title has right-aligned [r] and Overview footer shows real contextual shortcuts + [?]Help.
	probeTitleSection := view[idxProbe:idxTraffic]
	if !strings.Contains(probeTitleSection, "[r]") {
		t.Fatalf("expected [r] on probe card title:\n%s", probeTitleSection)
	}
	lines := strings.Split(view, "\n")
	lastLine := lines[len(lines)-1]
	if !strings.Contains(lastLine, "[?]Help") || !strings.Contains(lastLine, "[d]Doctor") || !strings.Contains(lastLine, "[Space]Actions") {
		t.Fatalf("expected Overview footer to show contextual shortcuts and [?]Help, got %q", lastLine)
	}

	// Verify 't' toggles TUN and 'd' enters Doctor in Overview, and d/m/p/t are no-ops on other tabs.
	m, tunCmd := sendKey(m, "t")
	m = applyCmdResult(m, tunCmd())
	if !client.tunEnable {
		t.Fatalf("expected 't' to toggle TUN on in Overview")
	}
	m, _ = sendKey(m, "d")
	if !m.overview.inDoctor {
		t.Fatalf("expected 'd' to open Doctor subpage in Overview")
	}
	m, _ = sendKey(m, "h")

	m, _ = sendKey(m, " ") // Overview contextual action menu
	if m.modal.kind != modalActionMenu || m.modal.menuCtx != "overview" {
		t.Fatalf("expected Space on Overview to open overview action menu, got kind=%v ctx=%q", m.modal.kind, m.modal.menuCtx)
	}
	m, _ = sendKey(m, "esc")

	m, _ = sendKey(m, "5") // TabSettings
	settingsFooter := m.renderFooter(100)
	if !strings.Contains(settingsFooter, "[l/Enter]Open") || strings.Contains(settingsFooter, "[d]Doctor") {
		t.Fatalf("expected Settings footer to show Settings-specific hints, got %q", settingsFooter)
	}
	for _, k := range []string{"p", "m", "d", "t"} {
		var c tea.Cmd
		m, c = sendKey(m, k)
		if c != nil {
			t.Fatalf("expected %q on TabSettings not to trigger Overview command", k)
		}
	}
	if m.overview.inDoctor {
		t.Fatalf("expected 'd' on TabSettings not to enter Doctor")
	}
	m, _ = sendKey(m, "1")
	m.activeTab = TabOverview

	// Verify 3-row traffic chart height inside Row 2.
	trafficSection := view[idxTraffic:idxConns]
	chartRows := 0
	for _, line := range strings.Split(trafficSection, "\n") {
		if strings.ContainsAny(line, "▁▂▃▄▅▆▇█") {
			chartRows++
		}
	}
	if chartRows != 3 {
		t.Fatalf("expected 3-row traffic bar chart, got %d chart rows in:\n%s", chartRows, trafficSection)
	}

	// Verify Row 3 has 3-column headers.
	connsSection := view[idxConns:]
	for _, hdr := range []string{"Endpoint", "Node", "▲ Up Rate", "▼ Down Rate"} {
		if !strings.Contains(connsSection, hdr) {
			t.Fatalf("expected column header %q in active connections section:\n%s", hdr, connsSection)
		}
	}

	// Verify dynamic connection count scales with terminal height.
	m.height = 30
	shortView := m.View()
	if !strings.Contains(shortView, "host-01.example.com") {
		t.Fatalf("expected host-01 visible at height 30:\n%s", shortView)
	}
	if strings.Contains(shortView, "host-05.example.com") {
		t.Fatalf("did not expect host-05 visible at height 30:\n%s", shortView)
	}

	m.height = 50
	tallView := m.View()
	if !strings.Contains(tallView, "host-20.example.com") {
		t.Fatalf("expected host-20 visible at height 50:\n%s", tallView)
	}
	if strings.Contains(tallView, "host-25.example.com") {
		t.Fatalf("did not expect host-25 visible at height 50:\n%s", tallView)
	}
	if !strings.Contains(tallView, "23/25") {
		t.Fatalf("expected dynamic count indicator '23/25' at height 50:\n%s", tallView)
	}
}

func TestSettingsUIThemeSwitchingAndPersistence(t *testing.T) {
	m, _, _, _, _, _ := newTestModel(t)
	if m.theme.Name != ThemeTokyoNight {
		t.Fatalf("expected default theme %q, got %q", ThemeTokyoNight, m.theme.Name)
	}

	m, cmd := m.switchTab(TabSettings)
	if cmd != nil {
		m = applyCmdResult(m, cmd())
	}

	// Jump to last category (Updates), step up once to UI Theme, then enter right pane.
	m, _ = sendKey(m, "G")
	m, _ = sendKey(m, "k")
	m, _ = sendKey(m, "l")

	// Cycle to catppuccin (auto-saves immediately).
	m, cmd = sendKey(m, " ")
	m = applyCmdResult(m, cmd())
	if m.theme.Name != ThemeCatppuccin || m.settings.working.UI.Theme != ThemeCatppuccin {
		t.Fatalf("expected theme %q, got theme=%q cfg=%q", ThemeCatppuccin, m.theme.Name, m.settings.working.UI.Theme)
	}
	if m.settings.needsRestart {
		t.Fatalf("changing UI theme must not require core restart")
	}

	// Cycle to one-dark (auto-saves without Ctrl+S).
	m, cmd = sendKey(m, "enter")
	m = applyCmdResult(m, cmd())
	if m.theme.Name != ThemeOneDark || m.settings.working.UI.Theme != ThemeOneDark {
		t.Fatalf("expected theme %q, got theme=%q cfg=%q", ThemeOneDark, m.theme.Name, m.settings.working.UI.Theme)
	}

	saved, err := config.LoadConfigWithPaths(m.deps.Paths.ConfigFile, m.deps.Paths)
	if err != nil || saved.UI.Theme != ThemeOneDark {
		t.Fatalf("expected auto-persisted ui.theme=%q, got %+v (err=%v)", ThemeOneDark, saved, err)
	}

	// Bare 'u' must NOT silently reset UI theme.
	m, _ = sendKey(m, "u")
	if m.theme.Name != ThemeOneDark {
		t.Fatalf("expected bare 'u' not to reset UI theme, got %q", m.theme.Name)
	}

	// Item 1 is Icons (auto -> nerd -> ascii -> none) with live preview & auto-save.
	m, _ = sendKey(m, "down")
	uiView := m.View()
	if !strings.Contains(uiView, "Icon Preview") || !strings.Contains(uiView, "nerd") || !strings.Contains(uiView, "ascii") || !strings.Contains(uiView, "none") {
		t.Fatalf("expected inline Icon Preview block in Settings > UI, got:\n%s", uiView)
	}
	m, cmd = sendKey(m, " ") // auto -> nerd
	m = applyCmdResult(m, cmd())
	if m.settings.working.UI.Icons != "nerd" || m.icons.ASCII || m.icons.None {
		t.Fatalf("expected icons=nerd, got cfg=%q icons=%+v", m.settings.working.UI.Icons, m.icons)
	}
	m, cmd = sendKey(m, "left") // nerd -> auto (does NOT exit paneRight)
	m = applyCmdResult(m, cmd())
	if m.settings.focus != paneRight || m.settings.working.UI.Icons != "auto" {
		t.Fatalf("expected left arrow to step icons to auto and stay in paneRight, got focus=%v icons=%q", m.settings.focus, m.settings.working.UI.Icons)
	}
	m, cmd = sendKey(m, "right") // auto -> nerd
	m = applyCmdResult(m, cmd())
	if m.settings.working.UI.Icons != "nerd" {
		t.Fatalf("expected right arrow to step icons to nerd, got %q", m.settings.working.UI.Icons)
	}
	m, cmd = sendKey(m, " ") // nerd -> ascii
	m = applyCmdResult(m, cmd())
	if m.settings.working.UI.Icons != "ascii" || !m.icons.ASCII {
		t.Fatalf("expected icons=ascii, got cfg=%q icons=%+v", m.settings.working.UI.Icons, m.icons)
	}
	m, cmd = sendKey(m, " ") // ascii -> none
	m = applyCmdResult(m, cmd())
	if m.settings.working.UI.Icons != "none" || !m.icons.None {
		t.Fatalf("expected icons=none, got cfg=%q icons=%+v", m.settings.working.UI.Icons, m.icons)
	}
	narrowNone := m.renderTabBar(60, true)
	if !strings.Contains(narrowNone, "Settings") || !strings.Contains(narrowNone, "1") || !strings.Contains(narrowNone, "2") {
		t.Fatalf("expected narrow tab bar in none mode to fall back to numeric labels, got %q", narrowNone)
	}
	saved, err = config.LoadConfigWithPaths(m.deps.Paths.ConfigFile, m.deps.Paths)
	if err != nil || saved.UI.Icons != "none" {
		t.Fatalf("expected auto-persisted ui.icons=none, got %+v (err=%v)", saved, err)
	}

	// Selecting Reset action row (index 2) + confirming restores defaults and auto-saves.
	m, _ = sendKey(m, "down")
	m, _ = sendKey(m, "enter")
	if m.modal.kind != modalConfirm || m.modal.action != confirmResetSettings {
		t.Fatalf("expected confirmResetSettings modal")
	}
	m, _ = sendKey(m, "left") // move focus from safe Cancel (1) to Confirm (0)
	m, cmd = sendKey(m, "enter")
	m = applyCmdResult(m, cmd())
	if m.theme.Name != ThemeTokyoNight || m.settings.working.UI.Theme != ThemeTokyoNight || m.settings.working.UI.Icons != "auto" {
		t.Fatalf("expected reset to theme=%q icons=auto, got theme=%q cfg=%q icons=%q", ThemeTokyoNight, m.theme.Name, m.settings.working.UI.Theme, m.settings.working.UI.Icons)
	}
}

func TestSettingsUpdatesCheckMihomoAndGeoData(t *testing.T) {
	m, _, _, _, _, _ := newTestModel(t)
	m.snap.MihomoVersion = "v1.19.2"
	m.deps.CheckMihomoLatest = func(context.Context) (string, string, error) {
		return "v1.19.35", "brew", nil
	}

	m, cmd := m.switchTab(TabSettings)
	if cmd != nil {
		m = applyCmdResult(m, cmd())
	}

	// Jump to Updates (last category) and enter right pane (auto-checks mihomo).
	m, _ = sendKey(m, "G")
	m, checkCmd := sendKey(m, "l")
	if !m.settings.checkingMihomo {
		t.Fatalf("expected checkingMihomo=true when entering Updates")
	}
	if checkCmd == nil {
		t.Fatalf("expected check cmd when entering Updates")
	}
	m = applyCmdResult(m, checkCmd())
	if m.settings.checkingMihomo {
		t.Fatalf("expected checkingMihomo=false after check completes")
	}
	if m.settings.mihomoLatest != "v1.19.35" || m.settings.mihomoSource != "brew" {
		t.Fatalf("unexpected mihomo check result: latest=%q source=%q", m.settings.mihomoLatest, m.settings.mihomoSource)
	}
	view := m.View()
	if !strings.Contains(view, "Update available") || !strings.Contains(view, "Upgrade mihomo (Homebrew)") {
		t.Fatalf("expected update available and upgrade row in view:\n%s", view)
	}
	// Selecting Upgrade row (index 1) and pressing Enter opens confirmUpgradeMihomo.
	m, _ = sendKey(m, "down")
	m, _ = sendKey(m, "enter")
	if m.modal.kind != modalConfirm || m.modal.action != confirmUpgradeMihomo {
		t.Fatalf("expected confirmUpgradeMihomo modal from Upgrade action row")
	}
	m, _ = sendKey(m, "esc")

	// Trigger GeoData update via 'u'.
	m, geoCmd := sendKey(m, "u")
	if !m.settings.updatingGeo {
		t.Fatalf("expected updatingGeo=true while GeoData update runs")
	}
	if geoCmd == nil {
		t.Fatalf("expected geo update cmd")
	}
	m = applyCmdResult(m, geoCmd())
	if m.settings.updatingGeo {
		t.Fatalf("expected updatingGeo=false after GeoData update completes")
	}
	if !strings.Contains(m.toast.text, "GeoData updated") {
		t.Fatalf("expected GeoData updated toast, got %q", m.toast.text)
	}

	if compareSemver("v1.19.2", "v1.19.35") >= 0 {
		t.Fatalf("expected v1.19.2 < v1.19.35")
	}
	if compareSemver("v1.19.35", "1.19.35") != 0 {
		t.Fatalf("expected v1.19.35 == 1.19.35")
	}
}

func TestSettingsUpdatesUpgradeProvidersAndSubs(t *testing.T) {
	m, client, _, coreMgr, _, profMgr := newTestModel(t)
	m.snap.MihomoVersion = "v1.19.2"
	m.snap.CoreOnline = true
	client.proxyProviders = map[string]mihomo.ProviderInfo{
		"sub-http":  {Name: "sub-http", VehicleType: "HTTP"},
		"sub-local": {Name: "sub-local", VehicleType: "File"},
	}
	client.ruleProviders = map[string]mihomo.RuleProviderInfo{
		"reject": {Name: "reject", VehicleType: "HTTP"},
	}

	upgraded := false
	m.deps.CheckMihomoLatest = func(context.Context) (string, string, error) {
		return "v1.19.35", "brew", nil
	}
	m.deps.UpgradeMihomo = func(context.Context) error {
		upgraded = true
		return nil
	}

	m, cmd := m.switchTab(TabSettings)
	if cmd != nil {
		m = applyCmdResult(m, cmd())
	}
	m, _ = sendKey(m, "G")
	m, checkCmd := sendKey(m, "l")
	m = applyCmdResult(m, checkCmd())

	// Press U -> opens confirm modal -> y confirms upgrade & restarts core.
	m, _ = sendKey(m, "U")
	if m.modal.kind != modalConfirm || m.modal.action != confirmUpgradeMihomo {
		t.Fatalf("expected confirmUpgradeMihomo modal, got kind=%v action=%v", m.modal.kind, m.modal.action)
	}
	m, upgCmd := sendKey(m, "y")
	if !m.settings.upgradingMihomo || upgCmd == nil {
		t.Fatalf("expected upgradingMihomo=true and non-nil cmd")
	}
	m = applyCmdResult(m, upgCmd())
	if !upgraded {
		t.Fatalf("expected UpgradeMihomo callback to run")
	}
	if coreMgr.restarted == 0 {
		t.Fatalf("expected core restart after mihomo upgrade")
	}
	if m.settings.upgradingMihomo {
		t.Fatalf("expected upgradingMihomo=false after completion")
	}

	// Press p -> refreshes HTTP proxy & rule providers (1 proxy + 1 rule, skipping File).
	m, provCmd := sendKey(m, "p")
	if !m.settings.updatingProviders || provCmd == nil {
		t.Fatalf("expected updatingProviders=true and non-nil cmd")
	}
	m = applyCmdResult(m, provCmd())
	if m.settings.providersSummary != "1 proxy + 1 rule" {
		t.Fatalf("expected providers summary '1 proxy + 1 rule', got %q", m.settings.providersSummary)
	}

	// Press s -> updates all remote subscriptions.
	m, subCmd := sendKey(m, "s")
	if !m.settings.updatingSubs || subCmd == nil {
		t.Fatalf("expected updatingSubs=true and non-nil cmd")
	}
	m = applyCmdResult(m, subCmd())
	if profMgr.updateAll == 0 {
		t.Fatalf("expected Profile.UpdateAll to be called")
	}
	if !strings.Contains(m.settings.subsSummary, "remote profiles") {
		t.Fatalf("expected subsSummary to mention remote profiles, got %q", m.settings.subsSummary)
	}
}

func TestProfilesFlattenDiffAndPercentageQuota(t *testing.T) {
	m, _, _, _, _, profMgr := newTestModel(t)
	profMgr.items[0].Extra = config.ProfileExtra{
		Upload:   100 * 1024 * 1024,
		Download: 400 * 1024 * 1024,
		Total:    1000 * 1024 * 1024,
	}
	m.width = 120
	m.height = 36

	if got := profilesLeftWidth(120); got != 48 {
		t.Fatalf("expected wide profilesLeftWidth(120)=48, got %d", got)
	}

	m, cmd := m.switchTab(TabProfiles)
	if cmd != nil {
		m = applyCmdResult(m, cmd())
	}

	view := m.View()
	if !strings.Contains(view, "50.0%") {
		t.Fatalf("expected percentage quota 50.0%% in Profiles left pane:\n%s", view)
	}

	// Press 'd' from paneLeft -> opens diff in right pane while keeping L1 Profiles visible.
	m, _ = sendKey(m, "d")
	m = applyCmdResult(m, profileDiffLoadedMsg{
		backupName: "bak-1",
		diff: &profile.DiffResult{
			BackupName: "bak-1",
			OldNodes:   10,
			NewNodes:   12,
			AddedNodes: []string{"HK-01"},
		},
	})
	if !m.profiles.inDiff || m.profiles.focus != paneRight {
		t.Fatalf("expected inDiff=true and focus=paneRight, got inDiff=%v focus=%v", m.profiles.inDiff, m.profiles.focus)
	}
	diffView := m.View()
	if !strings.Contains(diffView, "Profiles (") || !strings.Contains(diffView, "Diff:") {
		t.Fatalf("expected Profiles and Diff pane side-by-side in wide mode:\n%s", diffView)
	}

	// Press 'h' -> exits diff straight back to paneLeft (1-level depth).
	m, _ = sendKey(m, "h")
	if m.profiles.inDiff || m.profiles.focus != paneLeft {
		t.Fatalf("expected inDiff=false and focus=paneLeft after 'h', got inDiff=%v focus=%v", m.profiles.inDiff, m.profiles.focus)
	}
}

func TestNarrowModeLayoutOptimizations(t *testing.T) {
	m, _, _, _, _, _ := newTestModel(t)
	m.width = 72
	m.height = 42
	m.snap.CoreOnline = true
	m.snap.Mode = "rule"
	m.snap.SysProxyKnown = true
	m.snap.SysProxyOn = true
	m.snap.TunEnabled = true
	m.snap.Doctor = dashboard.DoctorSummary{Total: 12, OK: 11, Warn: 1, TopIssue: "DNS cache"}
	m.snap.UpRate = 1536
	m.snap.DownRate = 24576
	m.snap.TopConns = []dashboard.ConnRate{
		{Dest: "api.github.com:443", Chain: "Proxy-HK", UpRate: 512, DownRate: 4096},
	}

	// 1. Narrow tab bar keeps full names for the 3 visible tabs (no abbreviations).
	bar := m.renderTabBar(68, true)
	for _, want := range []string{"Overview", "Proxies", "Profiles"} {
		if !strings.Contains(bar, want) {
			t.Fatalf("expected narrow tab bar to contain full name %q, got %q", want, bar)
		}
	}
	for _, abbr := range []string{"Over ", "Prox ", "Prof "} {
		if strings.Contains(bar, abbr) {
			t.Fatalf("expected narrow tab bar not to abbreviate %q, got %q", abbr, bar)
		}
	}

	// 2. Narrow status card wraps and preserves full info (Health, Mode, SysProxy, TUN).
	statusCard := m.renderOverviewStatusCard(72)
	for _, want := range []string{"Health: 11/12 OK", "Mode: rule", "SysProxy: ON", "TUN: ON"} {
		if !strings.Contains(statusCard, want) {
			t.Fatalf("expected narrow status card to contain %q, got:\n%s", want, statusCard)
		}
	}

	// 3. Narrow overview uses separate stacked cards, shows Up/Down labels, and 2-line connections.
	ov := m.renderOverviewNarrow(72, 42)
	for _, want := range []string{"Totals", "Processes", "Site Latency", "Traffic Rate (1s)", "Connections", "▲ Up", "▼ Down"} {
		if !strings.Contains(ov, want) {
			t.Fatalf("expected narrow overview to contain %q, got:\n%s", want, ov)
		}
	}
	// Verify Totals, Processes, Site Latency appear in stacked order (3 rows).
	idxTotals := strings.Index(ov, "Totals")
	idxProc := strings.Index(ov, "Processes")
	idxSite := strings.Index(ov, "Site Latency")
	if !(idxTotals >= 0 && idxProc > idxTotals && idxSite > idxProc) {
		t.Fatalf("expected Totals -> Processes -> Site Latency stacked vertically, got:\n%s", ov)
	}
	// Verify 2-line connection format: endpoint + ▲ on one line, [node] + ▼ on next line.
	lines := strings.Split(ov, "\n")
	foundConnPair := false
	for i := 0; i+1 < len(lines); i++ {
		if strings.Contains(lines[i], "api.github.com:443") && strings.Contains(lines[i], "▲") &&
			strings.Contains(lines[i+1], "[Proxy-HK]") && strings.Contains(lines[i+1], "▼") {
			foundConnPair = true
			break
		}
	}
	if !foundConnPair {
		t.Fatalf("expected 2-line connection row in narrow overview, got:\n%s", ov)
	}

	// 4. Inspect Connections pane in narrow mode also uses 2-line connection format.
	m.inspect.rawConns = []mihomo.Connection{
		{
			ID:     "c1",
			Chains: []string{"Proxy-JP"},
			Metadata: mihomo.ConnectionMetadata{
				Host:            "example.com",
				DestinationPort: "443",
				Network:         "tcp",
			},
		},
	}
	m.inspect.connRates = map[string][2]int64{"c1": {256, 2048}}
	insp := m.renderInspectConnsPane(72, 24, true)
	inspLines := strings.Split(insp, "\n")
	foundInspPair := false
	for i := 0; i+1 < len(inspLines); i++ {
		if strings.Contains(inspLines[i], "example.com:443") && strings.Contains(inspLines[i], "▲") &&
			strings.Contains(inspLines[i+1], "[Proxy-JP]") && strings.Contains(inspLines[i+1], "▼") {
			foundInspPair = true
			break
		}
	}
	if !foundInspPair {
		t.Fatalf("expected 2-line connection row in narrow inspect connections, got:\n%s", insp)
	}
}

func TestSettingsUpdatesShowsClashctlVersion(t *testing.T) {
	m, _, _, _, _, _ := newTestModel(t)
	m.snap.ClashctlVersion = "v1.0.0"
	m.opts.ClashctlCommit = "abc1234"
	m.opts.ClashctlBuildDate = "2026-12-13T00:00:00Z"

	m, cmd := m.switchTab(TabSettings)
	if cmd != nil {
		m = applyCmdResult(m, cmd())
	}
	m.settings.catIdx = int(catUpdates)
	view := m.View()
	for _, want := range []string{"clashctl", "v1.0.0", "abc1234", "built 2026-12-13T00:00:00Z"} {
		if !strings.Contains(view, want) {
			t.Fatalf("expected Settings -> Updates view to contain %q, got:\n%s", want, view)
		}
	}
}

func TestTUIAutonomyDoctorFixFlushDNSIntervalAndDesiredProxy(t *testing.T) {
	m, client, _, _, _, profMgr := newTestModel(t)
	m.snap.SysProxyOn = true
	m.deps.FlushSystemDNS = func(context.Context) error { return nil }
	if doc, ok := m.deps.Doctor.(*mockDoctor); ok {
		doc.fixes = []doctor.FixAction{{Target: "state dir", Status: "fixed", Detail: "chmod 0755 -> 0700"}}
	}

	// 1. Overview [p] updates desired_proxy in autonomy.json.
	m, cmd := sendKey(m, "p")
	m = applyCmdResult(m, cmd())
	st, err := autonomy.LoadState(m.deps.Paths.AutonomyStateFile)
	if err != nil || st.DesiredProxy != autonomy.DesiredProxyOff {
		t.Fatalf("expected desired_proxy=off after [p], got %+v (err=%v)", st, err)
	}

	// 2. Overview -> Doctor [f] runs Doctor.Fix and [F] flushes FakeIP/DNS.
	m, cmd = sendKey(m, "d")
	if cmd != nil {
		m = applyCmdResult(m, cmd())
	}
	m, cmd = sendKey(m, "f")
	if cmd == nil {
		t.Fatal("expected runDoctorFixCmd on 'f'")
	}
	m = applyCmdResult(m, cmd())
	if doc := m.deps.Doctor.(*mockDoctor); doc.fixCalls != 1 {
		t.Fatalf("expected Doctor.Fix called once, got %d", doc.fixCalls)
	}
	if !strings.Contains(m.toast.text, "1 fixed") {
		t.Fatalf("expected doctor fix toast, got %q", m.toast.text)
	}

	m, cmd = sendKey(m, "F")
	m = applyCmdResult(m, cmd())
	if client.flushedFakeIP != 1 {
		t.Fatalf("expected FlushFakeIP called once, got %d", client.flushedFakeIP)
	}

	// 3. Profiles [i] opens interval modal and saves interval via SetInterval.
	m, _ = sendKey(m, "esc") // exit Doctor subpage
	m, cmd = sendKey(m, "3")
	if cmd != nil {
		m = applyCmdResult(m, cmd())
	}
	m, _ = sendKey(m, "i")
	if m.modal.kind != modalTextEdit || m.modal.editFieldID != "profile.interval:main" {
		t.Fatalf("expected modalTextEdit for profile.interval:main, got %+v", m.modal)
	}
	m.modal.editInput.SetValue("90")
	m, cmd = sendKey(m, "enter")
	m = applyCmdResult(m, cmd())
	if profMgr.items[0].OptionIntervalMin != 90 {
		t.Fatalf("expected OptionIntervalMin=90, got %d", profMgr.items[0].OptionIntervalMin)
	}

	// 4. Settings -> Proxy toggles proxy.guard (index 4) and saves to config.yaml.
	m, cmd = sendKey(m, "5")
	if cmd != nil {
		m = applyCmdResult(m, cmd())
	}
	m, _ = sendKey(m, "down")  // catProxy
	m, _ = sendKey(m, "right") // paneRight
	for i := 0; i < 4; i++ {
		m, _ = sendKey(m, "down")
	}
	beforeGuard := m.settings.working.Proxy.Guard
	m, cmd = sendKey(m, " ")
	m = applyCmdResult(m, cmd())
	if m.settings.working.Proxy.Guard == beforeGuard {
		t.Fatalf("expected proxy.guard toggled")
	}
}

func TestUXOptimizationRegressions(t *testing.T) {
	// 1. Proxies offline 'S' starts core (matching UI affordance).
	m, _, _, coreMgr, _, _ := newTestModel(t)
	m.snap.CoreOnline = false
	m.proxies.groups = nil
	m.activeTab = TabProxies
	m, cmd := sendKey(m, "S")
	if cmd == nil {
		t.Fatalf("expected S on offline Proxies tab to return startCoreCmd")
	}
	m = applyCmdResult(m, cmd())
	if coreMgr.started != 1 {
		t.Fatalf("expected core started=1, got %d", coreMgr.started)
	}

	// 2. Persistent error toast clears on Esc when not in modal/subpage, and footer hints [Esc]Clear.
	m, _, _, _, _, _ = newTestModel(t)
	m.setToast("boom error", toastErr)
	footer := m.renderFooter(100)
	if !strings.Contains(footer, "[Esc]Clear") {
		t.Fatalf("expected footer to show [Esc]Clear for error toast, got %q", footer)
	}
	m, _ = sendKey(m, "esc")
	if m.toast.text != "" {
		t.Fatalf("expected Esc to clear error toast, got %q", m.toast.text)
	}

	// 3. modalAddProfile checkbox focus ignores 'h' (does not discard form).
	m.openAddProfileModal()
	m.modal.addFocus = 2
	m.syncAddProfileFocus()
	m, _ = sendKey(m, "h")
	if m.modal.kind != modalAddProfile {
		t.Fatalf("expected 'h' on Add Profile checkbox NOT to close modal")
	}
	view := m.View()
	if !strings.Contains(view, "Source (URL/Path):  ") {
		t.Fatalf("expected proper spacing after Source (URL/Path): label")
	}

	// 4. textInput horizontal scrolling keeps cursor tail visible & Ctrl+W / Ctrl+K work.
	ti := newTextInput("")
	longURL := "https://example.com/api/v1/client/subscribe?token=abcdefghijklmnopqrstuvwxyz1234567890"
	ti.SetValue(longURL)
	ti.Focus()
	rendered := ti.View(24, NewTheme(true))
	if !strings.Contains(rendered, "7890") {
		t.Fatalf("expected scrolled textInput view to keep tail visible, got %q", rendered)
	}
	ti.SetValue("hello world foo")
	ti.HandleKey(tea.KeyMsg{Type: tea.KeyCtrlW})
	if ti.Value != "hello world " {
		t.Fatalf("expected Ctrl+W to delete previous word, got %q", ti.Value)
	}
	ti.Cursor = 5
	ti.HandleKey(tea.KeyMsg{Type: tea.KeyCtrlK})
	if ti.Value != "hello" {
		t.Fatalf("expected Ctrl+K to delete to end of line, got %q", ti.Value)
	}

	// 5. Global header contains status summary across non-Overview tabs.
	m, _, _, _, _, _ = newTestModel(t)
	m.activeTab = TabProxies
	hdr := m.renderHeader(120)
	if !strings.Contains(hdr, "SysProxy:") || !strings.Contains(hdr, "TUN:") || !strings.Contains(hdr, "Health:") {
		t.Fatalf("expected global header to include status bar on Proxies tab, got:\n%s", hdr)
	}

	// 6. Accurate mouse hit-testing uses actual tabBarLayout spans.
	_, spans := m.tabBarLayout(116, false)
	if len(spans) != tabCount {
		t.Fatalf("expected %d tab spans, got %d", tabCount, len(spans))
	}
	target := spans[TabSettings]
	updated, _ := m.Update(tea.MouseMsg{
		X:      2 + target.startX + 1,
		Y:      1,
		Action: tea.MouseActionPress,
		Button: tea.MouseButtonLeft,
	})
	if updated.(Model).activeTab != TabSettings {
		t.Fatalf("expected click inside Settings span to switch to TabSettings, got %v", updated.(Model).activeTab)
	}
	m = updated.(Model)
	// Clicking far-right empty area must NOT switch tabs.
	updated, _ = m.Update(tea.MouseMsg{
		X:      118,
		Y:      1,
		Action: tea.MouseActionPress,
		Button: tea.MouseButtonLeft,
	})
	if updated.(Model).activeTab != TabSettings {
		t.Fatalf("expected click in empty header area not to change tab")
	}
}

func TestDeModalizedInlineConfirmTextEditActionDrawerAndLivePreview(t *testing.T) {
	m, _, _, _, _, _ := newTestModel(t)
	m.width = 100
	m.height = 28

	// 1. Confirm renders as a centered modal preserving full multi-line warning details.
	m.openConfirmModal("Rebuild & Restart Core", []string{"Safely restart mihomo core.", "Active connections may reconnect."}, confirmRestartCore, "")
	view := m.View()
	if !strings.Contains(view, "Rebuild & Restart Core") || !strings.Contains(view, "Active connections may reconnect.") {
		t.Fatalf("expected centered confirm modal to display all warning lines, got:\n%s", view)
	}
	if !strings.Contains(view, "Confirm (y)") || !strings.Contains(view, "Cancel (n)") {
		t.Fatalf("expected confirm/cancel buttons in modal, got:\n%s", view)
	}
	m.closeModal()

	// 2. TextEdit renders as a centered modal so focus stays right where the user is looking.
	m.activeTab = TabSettings
	m.openTextEditModal("core.mixed_port", "Mixed Port", "1..65535", "7897")
	view = m.View()
	if !strings.Contains(view, "Edit: Mixed Port") || !strings.Contains(view, "[Enter] Confirm") {
		t.Fatalf("expected centered text edit modal, got:\n%s", view)
	}
	m.closeModal()

	// 3. ActionMenu renders as a compact centered modal.
	m.activeTab = TabOverview
	m.openOverviewActionMenu()
	view = m.View()
	if !strings.Contains(view, "Overview Actions") || !strings.Contains(view, "[↑/↓]Select") {
		t.Fatalf("expected action menu modal to render title and navigation hint, got:\n%s", view)
	}
	m.closeModal()

	// 4. Inspect Connections preview pane displays full Chain live without opening a modal.
	m.activeTab = TabInspect
	m.inspect.subView = inspectConnections
	m.inspect.rawConns = []mihomo.Connection{{
		ID:          "c1",
		Upload:      1024,
		Download:    4096,
		Rule:        "DOMAIN-SUFFIX",
		RulePayload: "example.com",
		Chains:      []string{"HK-01", "PROXY"},
		Metadata: mihomo.ConnectionMetadata{
			Network:         "tcp",
			Host:            "example.com",
			SourceIP:        "127.0.0.1",
			SourcePort:      "54321",
			DestinationIP:   "93.184.216.34",
			DestinationPort: "443",
		},
	}}
	view = m.View()
	if !strings.Contains(view, "Chain: HK-01 → PROXY") {
		t.Fatalf("expected live full Chain in Connections preview pane, got:\n%s", view)
	}
}

func TestAllLoadingToastsActivateSpinner(t *testing.T) {
	m, _, _, _, _, _ := newTestModel(t)
	m.overview.doctorLoading = false
	m.snap.Probing = false
	m.spinner.Stop()

	// Non-loading info toast must NOT spin.
	m.setToast("Sort: delay asc", toastInfo)
	if m.needsSpinner() {
		t.Fatalf("did not expect non-loading info toast to activate spinner")
	}

	// Any loading toast ending with "..." MUST activate the braille spinner immediately.
	m.setToast("Flushing FakeIP & DNS cache...", toastInfo)
	if !m.needsSpinner() || !m.spinner.Active() {
		t.Fatalf("expected loading toast to activate spinner")
	}
	footer := m.renderFooter(100)
	if strings.Contains(footer, "⟳") {
		t.Fatalf("expected braille spinner frame instead of static ⟳, got %q", footer)
	}
}
