package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"clashctl/internal/config"
	"clashctl/internal/mihomo"
	"clashctl/internal/service"
	"clashctl/internal/sysproxy"
	"clashctl/internal/version"
)

type mockMihomoState struct {
	mu          sync.Mutex
	mode        string
	tunEnable   bool
	rejectTun   bool
	currentNode string
}

func startMockMihomoUnixServer(t *testing.T, st *mockMihomoState) string {
	t.Helper()
	f, err := os.CreateTemp("/tmp", "cc-cli-*.sock")
	if err != nil {
		t.Fatalf("CreateTemp: %v", err)
	}
	sockPath := f.Name()
	_ = f.Close()
	_ = os.Remove(sockPath)
	t.Cleanup(func() { _ = os.Remove(sockPath) })

	ln, err := net.Listen("unix", sockPath)
	if err != nil {
		t.Fatalf("Listen unix %s: %v", sockPath, err)
	}
	t.Cleanup(func() { _ = ln.Close() })

	mux := http.NewServeMux()
	mux.HandleFunc("/version", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(mihomo.VersionResponse{Version: "v1.19.0", Meta: true})
	})
	mux.HandleFunc("/configs", func(w http.ResponseWriter, r *http.Request) {
		st.mu.Lock()
		defer st.mu.Unlock()
		switch r.Method {
		case http.MethodGet:
			_ = json.NewEncoder(w).Encode(mihomo.ConfigsResponse{
				MixedPort: 7897,
				Mode:      st.mode,
				Tun:       mihomo.TunConfig{Enable: st.tunEnable},
			})
		case http.MethodPatch:
			var body struct {
				Mode *string `json:"mode"`
				Tun  *struct {
					Enable bool `json:"enable"`
				} `json:"tun"`
			}
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			if body.Mode != nil {
				st.mode = *body.Mode
			}
			if body.Tun != nil && !st.rejectTun {
				st.tunEnable = body.Tun.Enable
			}
			w.WriteHeader(http.StatusNoContent)
		}
	})
	mux.HandleFunc("/proxies", func(w http.ResponseWriter, r *http.Request) {
		st.mu.Lock()
		cur := st.currentNode
		st.mu.Unlock()
		resp := mihomo.ProxiesResponse{
			Proxies: map[string]mihomo.ProxyInfo{
				"GLOBAL": {
					Name: "GLOBAL",
					Type: "Selector",
					Now:  "Proxy",
					All:  []string{"Proxy", "Fallback", "DIRECT"},
				},
				"Proxy": {
					Name: "Proxy",
					Type: "Selector",
					Now:  cur,
					All:  []string{"HK-01-流量倍率:0.5", "JP-01-流量倍率:1", "US-01-流量倍率:2"},
				},
				"HK-01-流量倍率:0.5": {
					Name:    "HK-01-流量倍率:0.5",
					Type:    "Shadowsocks",
					History: []mihomo.DelayHistory{{Delay: 42}},
				},
				"JP-01-流量倍率:1": {
					Name:    "JP-01-流量倍率:1",
					Type:    "Shadowsocks",
					History: []mihomo.DelayHistory{{Delay: 180}},
				},
				"US-01-流量倍率:2": {
					Name: "US-01-流量倍率:2",
					Type: "Shadowsocks",
				},
			},
		}
		_ = json.NewEncoder(w).Encode(resp)
	})
	mux.HandleFunc("/proxies/", func(w http.ResponseWriter, r *http.Request) {
		trimmed := strings.TrimPrefix(r.URL.EscapedPath(), "/proxies/")
		if strings.HasSuffix(trimmed, "/delay") {
			rawName := strings.TrimSuffix(trimmed, "/delay")
			name, _ := url.PathUnescape(rawName)
			delay := 95
			switch {
			case strings.Contains(name, "HK"):
				delay = 35
			case strings.Contains(name, "JP"):
				delay = 70
			case strings.Contains(name, "US"):
				http.Error(w, `{"message":"timeout"}`, http.StatusGatewayTimeout)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]int{"delay": delay})
			return
		}
		if r.Method == http.MethodPut {
			var body struct {
				Name string `json:"name"`
			}
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			st.mu.Lock()
			st.currentNode = body.Name
			st.mu.Unlock()
			w.WriteHeader(http.StatusNoContent)
			return
		}
		http.NotFound(w, r)
	})

	srv := &http.Server{Handler: mux}
	go func() { _ = srv.Serve(ln) }()
	t.Cleanup(func() { _ = srv.Close() })
	return sockPath
}

type fakeSysProxyRunner struct {
	httpsPort string
}

func (r fakeSysProxyRunner) Run(_ context.Context, _ string, args ...string) ([]byte, error) {
	if len(args) > 0 && args[0] == "-listallnetworkservices" {
		return []byte("An asterisk (*) denotes that a network service is disabled.\nWi-Fi\n"), nil
	}
	if len(args) > 0 && args[0] == "-getsecurewebproxy" && r.httpsPort != "" {
		return []byte("Enabled: Yes\nServer: 127.0.0.1\nPort: " + r.httpsPort + "\n"), nil
	}
	return []byte("Enabled: Yes\nServer: 127.0.0.1\nPort: 7897\n"), nil
}

type fakeServiceRunner struct{}

func (fakeServiceRunner) Run(_ context.Context, _ string, _ ...string) ([]byte, error) {
	return []byte(""), nil
}

func newTestApp(t *testing.T, sockPath string) (*App, *bytes.Buffer, *bytes.Buffer) {
	t.Helper()
	home := t.TempDir()
	paths := config.PathsFromHome(home)
	if err := config.EnsureDirs(paths); err != nil {
		t.Fatalf("EnsureDirs: %v", err)
	}
	cfg := config.DefaultConfigWithPaths(paths)
	cfg.API.Socket = sockPath
	if err := config.SaveConfig(paths.ConfigFile, cfg); err != nil {
		t.Fatalf("SaveConfig: %v", err)
	}
	if err := config.SaveProfiles(paths.ProfilesFile, &config.ProfilesFile{}); err != nil {
		t.Fatalf("SaveProfiles: %v", err)
	}

	var out, errOut bytes.Buffer
	app := &App{
		Out:      &out,
		ErrOut:   &errOut,
		NoColor:  true,
		Paths:    paths,
		Config:   cfg,
		Client:   mihomo.NewUnixClient(sockPath, ""),
		SysProxy: sysproxy.NewManager(cfg.Proxy, cfg.Core.MixedPort, fakeSysProxyRunner{}),
		Service:  service.NewManager(cfg.Service.Label, paths.PlistPath, fakeServiceRunner{}),
	}
	return app, &out, &errOut
}

func runCLI(t *testing.T, app *App, out, errOut *bytes.Buffer, args ...string) error {
	t.Helper()
	out.Reset()
	errOut.Reset()
	cmd := NewRootCmd(out, errOut, app)
	cmd.SetArgs(args)
	return cmd.ExecuteContext(context.Background())
}

func TestCLIIntegrationCommands(t *testing.T) {
	st := &mockMihomoState{
		mode:        "rule",
		tunEnable:   false,
		currentNode: "HK-01-流量倍率:0.5",
	}
	sockPath := startMockMihomoUnixServer(t, st)
	app, out, errOut := newTestApp(t, sockPath)

	// status
	if err := runCLI(t, app, out, errOut, "status"); err != nil {
		t.Fatalf("status failed: %v", err)
	}
	got := out.String()
	if !strings.Contains(got, "v1.19.0") || !strings.Contains(got, "Proxy -> HK-01-流量倍率:0.5") ||
		!strings.Contains(got, "HTTP:7897 HTTPS:7897 SOCKS:7897") {
		t.Fatalf("unexpected status output:\n%s", got)
	}

	// status detects HTTPS port mismatch
	appMismatch := *app
	appMismatch.SysProxy = sysproxy.NewManager(app.Config.Proxy, app.Config.Core.MixedPort, fakeSysProxyRunner{httpsPort: "7899"})
	if err := runCLI(t, &appMismatch, out, errOut, "status"); err != nil {
		t.Fatalf("status mismatch failed: %v", err)
	}
	if !strings.Contains(out.String(), "HTTPS=7899") {
		t.Fatalf("expected HTTPS port mismatch in status output:\n%s", out.String())
	}

	// nodes
	if err := runCLI(t, app, out, errOut, "nodes"); err != nil {
		t.Fatalf("nodes failed: %v", err)
	}
	got = out.String()
	if !strings.Contains(got, "HK-01") || !strings.Contains(got, "0.5") || !strings.Contains(got, "42ms") {
		t.Fatalf("unexpected nodes output:\n%s", got)
	}

	// use by substring
	if err := runCLI(t, app, out, errOut, "use", "JP-01"); err != nil {
		t.Fatalf("use failed: %v", err)
	}
	if !strings.Contains(out.String(), "Proxy -> JP-01-流量倍率:1") {
		t.Fatalf("unexpected use output: %s", out.String())
	}

	// test concurrency & top summary
	if err := runCLI(t, app, out, errOut, "test", "--top", "2", "--concurrency", "2"); err != nil {
		t.Fatalf("test failed: %v", err)
	}
	got = out.String()
	if !strings.Contains(got, "fastest 2:") || !strings.Contains(got, "FAIL") || !strings.Contains(got, "35ms") {
		t.Fatalf("unexpected test output:\n%s", got)
	}

	// mode switch shorthand
	if err := runCLI(t, app, out, errOut, "mode", "g"); err != nil {
		t.Fatalf("mode g failed: %v", err)
	}
	if err := runCLI(t, app, out, errOut, "mode"); err != nil {
		t.Fatalf("mode query failed: %v", err)
	}
	if strings.TrimSpace(out.String()) != "global" {
		t.Fatalf("expected mode global, got %q", out.String())
	}

	// tun on (success)
	if err := runCLI(t, app, out, errOut, "tun", "on", "--allow-non-root"); err != nil {
		t.Fatalf("tun on failed: %v", err)
	}
	if !strings.Contains(out.String(), "tun -> on") {
		t.Fatalf("unexpected tun on output: %s", out.String())
	}

	// tun off when mihomo silently rolls back -> must fail readback verification
	st.mu.Lock()
	st.rejectTun = true
	st.mu.Unlock()
	if err := runCLI(t, app, out, errOut, "tun", "off"); err == nil {
		t.Fatalf("expected tun off to fail when mihomo silently rolls back")
	}
}

func TestCLIMigrateAndDoctor(t *testing.T) {
	home, err := os.MkdirTemp("/tmp", "cc-h-*")
	if err != nil {
		t.Fatalf("MkdirTemp: %v", err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(home) })
	paths := config.PathsFromHome(home)

	vergeDir := filepath.Join(home, "verge")
	if err := os.MkdirAll(filepath.Join(vergeDir, "profiles"), 0o755); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}
	profilesYAML := `current: u1
items:
  - uid: u1
    type: remote
    name: MainSub
    url: https://example.com/sub
`
	if err := os.WriteFile(filepath.Join(vergeDir, "profiles.yaml"), []byte(profilesYAML), 0o644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	if err := os.WriteFile(filepath.Join(vergeDir, "profiles", "u1.yaml"), []byte("proxies:\n  - name: Node1\n    type: ss\n    server: 127.0.0.1\n    port: 8388\n    cipher: aes-256-gcm\n    password: secret\n"), 0o644); err != nil {
		t.Fatalf("WriteFile profile: %v", err)
	}

	var out, errOut bytes.Buffer
	app := &App{
		Out:     &out,
		ErrOut:  &errOut,
		NoColor: true,
		Paths:   paths,
	}

	if err := runCLI(t, app, &out, &errOut, "migrate", "--from", "clash-verge", "--source", vergeDir); err != nil {
		t.Fatalf("migrate failed: %v", err)
	}
	if !strings.Contains(out.String(), "migrated 1 profile(s)") {
		t.Fatalf("unexpected migrate output: %s", out.String())
	}

	// Verify runtime config was generated.
	if _, err := os.Stat(paths.RuntimeConfig); err != nil {
		t.Fatalf("expected runtime config at %s: %v", paths.RuntimeConfig, err)
	}

	// Run doctor help smoke check via cobra.
	if err := runCLI(t, app, &out, &errOut, "--help"); err != nil {
		t.Fatalf("--help failed: %v", err)
	}
	if !strings.Contains(out.String(), "doctor") || !strings.Contains(out.String(), "migrate") {
		t.Fatalf("unexpected help output:\n%s", out.String())
	}

	// --version outputs Version
	if err := runCLI(t, app, &out, &errOut, "--version"); err != nil {
		t.Fatalf("--version failed: %v", err)
	}
	wantVer := version.Current().Short()
	if !strings.Contains(out.String(), wantVer) {
		t.Fatalf("expected version %q, got %q", wantVer, out.String())
	}

	// Corrupt config.yaml must NOT block init --force or completion zsh.
	if err := os.WriteFile(paths.ConfigFile, []byte(":::corrupt"), 0o600); err != nil {
		t.Fatal(err)
	}
	appCorrupt := &App{
		Out:     &out,
		ErrOut:  &errOut,
		NoColor: true,
		Paths:   paths,
	}
	if err := runCLI(t, appCorrupt, &out, &errOut, "completion", "zsh"); err != nil {
		t.Fatalf("completion zsh failed with corrupt config: %v", err)
	}
	if !strings.Contains(out.String(), "#compdef clashctl") {
		t.Fatalf("unexpected completion output")
	}
	if err := runCLI(t, appCorrupt, &out, &errOut, "init", "--force"); err != nil {
		t.Fatalf("init --force failed with corrupt config: %v", err)
	}
	if _, err := config.LoadConfig(paths.ConfigFile); err != nil {
		t.Fatalf("expected repaired config after init --force, got %v", err)
	}
}
