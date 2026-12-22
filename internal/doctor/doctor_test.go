package doctor

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"clashctl/internal/autonomy"
	"clashctl/internal/config"
	"clashctl/internal/core"
	"clashctl/internal/sysproxy"
)

type mockAPI struct {
	ver string
	err error
}

func (m *mockAPI) Version(_ context.Context) (string, error) {
	if m.err != nil {
		return "", m.err
	}
	return m.ver, nil
}

type mockService struct {
	plistExists bool
	loaded      bool
}

func (m *mockService) PlistExists() bool              { return m.plistExists }
func (m *mockService) IsLoaded(_ context.Context) bool { return m.loaded }

type mockProxy struct {
	services []ProxyServiceStatus
	err      error
}

func (m *mockProxy) Inspect(_ context.Context) ([]ProxyServiceStatus, error) {
	if m.err != nil {
		return nil, m.err
	}
	return m.services, nil
}

type mockSystem struct {
	binPath  string
	binErr   error
	procPID  int
	procUser string
	procErr  error
	owner    *core.PortOwner
	portErr  error
	valErr   error
}

func (m *mockSystem) ResolveBinary(_ string) (string, error) {
	if m.binErr != nil {
		return "", m.binErr
	}
	return m.binPath, nil
}

func (m *mockSystem) FindProcessOwner(_ context.Context, _ string) (int, string, error) {
	return m.procPID, m.procUser, m.procErr
}

func (m *mockSystem) CheckPortConflict(_ context.Context, _ int) (*core.PortOwner, error) {
	return m.owner, m.portErr
}

func (m *mockSystem) ValidateConfig(_ context.Context, _, _, _ string) error {
	return m.valErr
}

func tempShortSock(t *testing.T) string {
	t.Helper()
	f, err := os.CreateTemp("/tmp", "cc-doc-*.sock")
	if err != nil {
		t.Fatalf("CreateTemp: %v", err)
	}
	p := f.Name()
	_ = f.Close()
	_ = os.Remove(p)
	t.Cleanup(func() { _ = os.Remove(p) })
	return p
}

func setupHealthyEnv(t *testing.T) (Input, *mockSystem) {
	t.Helper()
	home := t.TempDir()
	paths := config.PathsFromHome(home)
	paths.SocketPath = tempShortSock(t)
	if err := config.EnsureDirs(paths); err != nil {
		t.Fatalf("EnsureDirs: %v", err)
	}

	cfg := config.DefaultConfigWithPaths(paths)
	cfg.Core.Binary = "/opt/homebrew/bin/mihomo"
	cfg.API.Socket = paths.SocketPath
	if err := config.SaveConfig(paths.ConfigFile, cfg); err != nil {
		t.Fatalf("SaveConfig: %v", err)
	}

	if err := os.WriteFile(paths.RuntimeConfig, []byte("mixed-port: 7897\n"), 0o644); err != nil {
		t.Fatalf("write RuntimeConfig: %v", err)
	}
	for _, geo := range []string{"Country.mmdb", "geoip.dat", "geosite.dat"} {
		if err := os.WriteFile(filepath.Join(paths.RuntimeDir, geo), []byte("data"), 0o644); err != nil {
			t.Fatalf("write %s: %v", geo, err)
		}
	}

	profilePath := filepath.Join(paths.ProfilesDir, "main.yaml")
	if err := os.WriteFile(profilePath, []byte("proxies: []\n"), 0o644); err != nil {
		t.Fatalf("write profile: %v", err)
	}
	pf := &config.ProfilesFile{
		Current: "main",
		Profiles: []config.Profile{
			{Name: "main", Type: "local", File: profilePath},
		},
	}
	if err := config.SaveProfiles(paths.ProfilesFile, pf); err != nil {
		t.Fatalf("SaveProfiles: %v", err)
	}

	sys := &mockSystem{
		binPath:  "/opt/homebrew/bin/mihomo",
		procPID:  1234,
		procUser: "alice",
		owner:    &core.PortOwner{PID: 1234, Command: "mihomo", User: "alice"},
	}

	in := Input{
		Paths:   paths,
		API:     &mockAPI{ver: "v1.18.10"},
		Service: &mockService{plistExists: true, loaded: true},
		Proxy: &mockProxy{
			services: []ProxyServiceStatus{
				{Service: "Wi-Fi", Enabled: true, HTTPPort: 7897, HTTPSPort: 7897, SOCKSPort: 7897},
			},
		},
		System: sys,
	}
	return in, sys
}

func resultMap(t *testing.T, results []CheckResult) map[string]CheckResult {
	t.Helper()
	m := make(map[string]CheckResult, len(results))
	for _, r := range results {
		m[r.Name] = r
	}
	return m
}

func TestDoctor_RunAll_AllHealthy(t *testing.T) {
	in, _ := setupHealthyEnv(t)
	doc := New(in)

	results := doc.RunAll(context.Background())
	if len(results) != 12 {
		t.Fatalf("expected 12 check results, got %d", len(results))
	}

	expectedOrder := []string{
		"config",
		"core binary",
		"api socket path",
		"core process",
		"api socket",
		"proxy port",
		"runtime config",
		"geo data",
		"system proxy",
		"launchd service",
		"profile & scripts",
		"logs",
	}
	for i, name := range expectedOrder {
		if results[i].Name != name {
			t.Fatalf("check[%d].Name = %q, want %q", i, results[i].Name, name)
		}
		if results[i].Status != OK {
			t.Fatalf("check %q expected OK, got %s (detail=%q, hint=%q)", name, results[i].Status, results[i].Detail, results[i].FixHint)
		}
	}
}

func TestDoctor_ChecksFailuresAndHints(t *testing.T) {
	in, sys := setupHealthyEnv(t)

	// 1. Corrupt config.yaml
	if err := os.WriteFile(in.Paths.ConfigFile, []byte(":::bad yaml"), 0o644); err != nil {
		t.Fatal(err)
	}
	// 2. Missing core binary
	sys.binPath = ""
	sys.binErr = errors.New("mihomo not found")
	// 3. StateDir wrong permissions (0755 instead of 0700)
	if err := os.Chmod(in.Paths.StateDir, 0o755); err != nil {
		t.Fatal(err)
	}
	// 4. Core process not running
	sys.procPID = 0
	sys.procUser = ""
	// 5. API socket unreachable
	in.API = &mockAPI{err: errors.New("dial unix: connection refused")}
	// 6. Proxy port occupied by Clash Verge
	sys.owner = &core.PortOwner{PID: 5555, Command: "verge-mihomo", IsClashVerge: true}
	// 7. Missing runtime config
	if err := os.Remove(in.Paths.RuntimeConfig); err != nil {
		t.Fatal(err)
	}
	// 8. Missing geoip.dat
	if err := os.Remove(filepath.Join(in.Paths.RuntimeDir, "geoip.dat")); err != nil {
		t.Fatal(err)
	}
	// 9. System proxy disabled
	in.Proxy = &mockProxy{services: []ProxyServiceStatus{{Service: "Wi-Fi", Enabled: false}}}
	// 10. Launchd service not loaded
	in.Service = &mockService{plistExists: true, loaded: false}
	// 11. Non-trivial Script.js in ProfilesDir
	if err := os.WriteFile(filepath.Join(in.Paths.ProfilesDir, "Script.js"), []byte("function main(config) { config.mode = 'rule'; return config; }\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	// 12. Logs dir missing
	if err := os.RemoveAll(in.Paths.LogsDir); err != nil {
		t.Fatal(err)
	}

	doc := New(in)
	m := resultMap(t, doc.RunAll(context.Background()))

	assertCheck := func(name string, wantStatus Severity, hintSubstr string) {
		t.Helper()
		res, ok := m[name]
		if !ok {
			t.Fatalf("missing check %q", name)
		}
		if res.Status != wantStatus {
			t.Fatalf("check %q status = %s, want %s (detail=%q)", name, res.Status, wantStatus, res.Detail)
		}
		if hintSubstr != "" && !strings.Contains(res.FixHint, hintSubstr) {
			t.Fatalf("check %q FixHint = %q, want substring %q", name, res.FixHint, hintSubstr)
		}
	}

	assertCheck("config", Fail, "config.yaml")
	assertCheck("core binary", Fail, "brew install mihomo")
	assertCheck("api socket path", Warn, "chmod 700")
	assertCheck("core process", Fail, "clashctl start")
	assertCheck("api socket", Fail, "clashctl start")
	assertCheck("proxy port", Fail, "Clash Verge.app")
	assertCheck("runtime config", Fail, "clashctl restart")
	assertCheck("geo data", Warn, "geoip.dat")
	assertCheck("system proxy", Warn, "clashctl on")
	assertCheck("launchd service", Warn, "clashctl service enable")
	assertCheck("profile & scripts", Warn, "YAML")
	assertCheck("logs", Fail, "clashctl init")
}

func TestDoctor_SocketPathTooLong_And_RuntimeValidationFailure(t *testing.T) {
	in, sys := setupHealthyEnv(t)

	// Socket path >= 104 bytes in config
	longSock := "/tmp/" + strings.Repeat("a", 105) + ".sock"
	in.Config = config.DefaultConfigWithPaths(in.Paths)
	in.Config.API.Socket = longSock
	// Remove ConfigFile so RunAll falls back to in.Config
	_ = os.Remove(in.Paths.ConfigFile)

	// Runtime config validation fails
	sys.valErr = errors.New("bad proxy group")

	// System proxy port mismatch
	in.Proxy = &mockProxy{
		services: []ProxyServiceStatus{
			{Service: "Wi-Fi", Enabled: true, HTTPPort: 7890, HTTPSPort: 7890, SOCKSPort: 7890},
		},
	}

	m := resultMap(t, New(in).RunAll(context.Background()))

	if m["config"].Status != Fail || m["config"].FixHint != "clashctl init" {
		t.Fatalf("unexpected config result: %+v", m["config"])
	}
	if m["api socket path"].Status != Fail || !strings.Contains(m["api socket path"].FixHint, "104") {
		t.Fatalf("unexpected api socket path result: %+v", m["api socket path"])
	}
	if m["runtime config"].Status != Fail || !strings.Contains(m["runtime config"].Detail, "bad proxy group") {
		t.Fatalf("unexpected runtime config result: %+v", m["runtime config"])
	}
	if m["system proxy"].Status != Warn || m["system proxy"].FixHint != "clashctl on" {
		t.Fatalf("unexpected system proxy result: %+v", m["system proxy"])
	}
}

func TestDoctor_ProfileScriptChecks(t *testing.T) {
	in, _ := setupHealthyEnv(t)

	// Trivial Script.js in ProfilesDir should stay OK
	trivial := "// default template\nfunction main(config, profileName) {\n  return config;\n}\n"
	if err := os.WriteFile(filepath.Join(in.Paths.ProfilesDir, "Script.js"), []byte(trivial), 0o600); err != nil {
		t.Fatal(err)
	}
	m := resultMap(t, New(in).RunAll(context.Background()))
	if m["profile & scripts"].Status != OK {
		t.Fatalf("expected trivial Script.js to pass as OK, got %+v", m["profile & scripts"])
	}
	_ = os.Remove(filepath.Join(in.Paths.ProfilesDir, "Script.js"))

	// Legacy fallback: non-trivial Script.js in ConfigDir should also warn
	if err := os.WriteFile(filepath.Join(in.Paths.ConfigDir, "Script.js"), []byte("function main(config) { config.mode = 'direct'; return config; }\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	m = resultMap(t, New(in).RunAll(context.Background()))
	if m["profile & scripts"].Status != Warn {
		t.Fatalf("expected Warn on fallback ConfigDir Script.js, got %+v", m["profile & scripts"])
	}
	_ = os.Remove(filepath.Join(in.Paths.ConfigDir, "Script.js"))

	// Profile-specific non-trivial script option
	scriptPath := filepath.Join(in.Paths.ProfilesDir, "custom.js")
	if err := os.WriteFile(scriptPath, []byte("function main(config) { config.rules.unshift('DOMAIN,example.com,DIRECT'); return config; }"), 0o644); err != nil {
		t.Fatal(err)
	}
	pf, err := config.LoadProfiles(in.Paths.ProfilesFile)
	if err != nil {
		t.Fatal(err)
	}
	pf.Profiles[0].Option.Script = "custom.js"
	if err := config.SaveProfiles(in.Paths.ProfilesFile, pf); err != nil {
		t.Fatal(err)
	}

	m = resultMap(t, New(in).RunAll(context.Background()))
	if m["profile & scripts"].Status != Warn || !strings.Contains(m["profile & scripts"].Detail, "non-trivial") {
		t.Fatalf("expected Warn on non-trivial profile script, got %+v", m["profile & scripts"])
	}
}

func TestDoctor_GeoDataPrefersConfigWorkdir(t *testing.T) {
	in, _ := setupHealthyEnv(t)
	customWorkdir := filepath.Join(t.TempDir(), "custom-runtime")
	if err := os.MkdirAll(customWorkdir, 0o755); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.LoadConfig(in.Paths.ConfigFile)
	if err != nil {
		t.Fatal(err)
	}
	cfg.Core.Workdir = customWorkdir
	if err := config.SaveConfig(in.Paths.ConfigFile, cfg); err != nil {
		t.Fatal(err)
	}

	m := resultMap(t, New(in).RunAll(context.Background()))
	if m["geo data"].Status != Warn || !strings.Contains(m["geo data"].Detail, customWorkdir) {
		t.Fatalf("expected geo data check to inspect customWorkdir %s, got %+v", customWorkdir, m["geo data"])
	}
}

type mockPortAwareSystem struct {
	*mockSystem
	portOwners map[int]*core.PortOwner
}

func (m *mockPortAwareSystem) CheckPortConflict(ctx context.Context, port int) (*core.PortOwner, error) {
	if m.portOwners != nil {
		return m.portOwners[port], nil
	}
	return m.mockSystem.CheckPortConflict(ctx, port)
}

type mockProxyFixer struct {
	statuses []sysproxy.ServiceStatus
	onCalls  int
}

func (m *mockProxyFixer) On(_ context.Context) ([]string, error) {
	m.onCalls++
	for i := range m.statuses {
		m.statuses[i].HTTP = sysproxy.ProtoState{Enabled: true, Server: "127.0.0.1", Port: 7897}
		m.statuses[i].HTTPS = sysproxy.ProtoState{Enabled: true, Server: "127.0.0.1", Port: 7897}
		m.statuses[i].SOCKS = sysproxy.ProtoState{Enabled: true, Server: "127.0.0.1", Port: 7897}
	}
	return []string{"Wi-Fi"}, nil
}

func (m *mockProxyFixer) Status(_ context.Context) ([]sysproxy.ServiceStatus, error) {
	return m.statuses, nil
}

func TestDoctor_Fix_PermissionsStaleFilesAndSafeProxyDrift(t *testing.T) {
	in, baseSys := setupHealthyEnv(t)
	sys := &mockPortAwareSystem{
		mockSystem: baseSys,
		portOwners: map[int]*core.PortOwner{
			7897: {PID: 1234, Command: "mihomo", User: "alice"},
			// 7890 has nil owner -> dead port drift
		},
	}
	in.System = sys

	// Introduce deterministic issues: 0755 ConfigDir & StateDir, missing LogsDir, stale socket, zombie core.pid, dead-port proxy drift.
	if err := os.Chmod(in.Paths.ConfigDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(in.Paths.StateDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(in.Paths.LogsDir); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(in.Paths.PIDFile, []byte("999999\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(in.Paths.SocketPath, []byte("stale"), 0o600); err != nil {
		t.Fatal(err)
	}

	// Simulate API down during stale socket fix first, then verify proxy fix separately.
	in.API = &mockAPI{err: errors.New("connection refused")}
	in.CleanStaleSocket = func(p string) error { return os.Remove(p) }
	in.ProcessAlive = func(int) bool { return false }
	fixer := &mockProxyFixer{
		statuses: []sysproxy.ServiceStatus{
			{Name: "Wi-Fi", HTTP: sysproxy.ProtoState{Enabled: true, Server: "127.0.0.1", Port: 7890}},
		},
	}
	in.ProxyFixer = fixer

	fixes, _ := New(in).Fix(context.Background())
	if fixer.onCalls != 0 {
		t.Fatalf("must NOT touch proxy or start core while API is offline; onCalls=%d", fixer.onCalls)
	}
	if _, err := os.Stat(in.Paths.SocketPath); !os.IsNotExist(err) {
		t.Fatalf("expected stale socket removed")
	}
	if _, err := os.Stat(in.Paths.PIDFile); !os.IsNotExist(err) {
		t.Fatalf("expected zombie core.pid removed")
	}
	for _, dir := range []string{in.Paths.ConfigDir, in.Paths.StateDir} {
		info, err := os.Stat(dir)
		if err != nil || info.Mode().Perm() != 0o700 {
			t.Fatalf("expected %s fixed to 0700, got %v (err=%v)", dir, info, err)
		}
	}
	if len(fixes) < 5 {
		t.Fatalf("expected at least 5 fix actions, got %+v", fixes)
	}

	// Now bring API online with dead-port drift -> should repair proxy!
	in.API = &mockAPI{ver: "v1.19.0"}
	fixes, _ = New(in).Fix(context.Background())
	if fixer.onCalls != 1 {
		t.Fatalf("expected dead-port proxy drift to be fixed once, got %d (fixes=%+v)", fixer.onCalls, fixes)
	}

	// Now simulate active third-party proxy on port 8888 -> MUST NOT overwrite!
	sys.portOwners[8888] = &core.PortOwner{PID: 5555, Command: "Charles"}
	fixer.statuses = []sysproxy.ServiceStatus{
		{Name: "Wi-Fi", HTTP: sysproxy.ProtoState{Enabled: true, Server: "127.0.0.1", Port: 8888}},
	}
	fixes, _ = New(in).Fix(context.Background())
	if fixer.onCalls != 1 {
		t.Fatalf("must NOT overwrite active third-party proxy port 8888; onCalls=%d fixes=%+v", fixer.onCalls, fixes)
	}
	foundSkip := false
	for _, f := range fixes {
		if f.Target == "system proxy" && f.Status == "skipped" && strings.Contains(f.Detail, "Charles") {
			foundSkip = true
		}
	}
	if !foundSkip {
		t.Fatalf("expected skipped fix action mentioning Charles, got %+v", fixes)
	}
}

func TestDoctor_AutonomyStateWarnings(t *testing.T) {
	in, _ := setupHealthyEnv(t)
	if err := autonomy.SaveState(in.Paths.AutonomyStateFile, &autonomy.State{
		DesiredProxy: autonomy.DesiredProxyOn,
		Guard: autonomy.GuardState{
			SkippedConflicts: map[string]string{"Wi-Fi": "HTTP=127.0.0.1:8888"},
		},
		Subscriptions: map[string]autonomy.SubUpdateState{
			"main": {LastOutcome: "failed", LastError: "dial timeout"},
		},
		GeoData: autonomy.GeoUpdateState{
			LastOutcome: "failed",
			LastError:   "http 503",
		},
	}); err != nil {
		t.Fatal(err)
	}

	m := resultMap(t, New(in).RunAll(context.Background()))
	if m["system proxy"].Status != Warn || !strings.Contains(m["system proxy"].Detail, "127.0.0.1:8888") {
		t.Fatalf("expected system proxy warn from autonomy conflict, got %+v", m["system proxy"])
	}
	if m["profile & scripts"].Status != Warn || !strings.Contains(m["profile & scripts"].Detail, "dial timeout") {
		t.Fatalf("expected profile warn from autonomy sub failure, got %+v", m["profile & scripts"])
	}
	if m["geo data"].Status != Warn || !strings.Contains(m["geo data"].Detail, "http 503") {
		t.Fatalf("expected geo data warn from autonomy geo failure, got %+v", m["geo data"])
	}
}
