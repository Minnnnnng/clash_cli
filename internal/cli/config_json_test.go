package cli

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"clashctl/internal/config"
	"clashctl/internal/mihomo"
	"clashctl/internal/service"
	"clashctl/internal/sysproxy"
	"clashctl/internal/version"
)

func TestCLIConfigCommands(t *testing.T) {
	home, err := os.MkdirTemp("/tmp", "cc-cfg-*")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(home) })
	paths := config.PathsFromHome(home)
	if err := config.EnsureDirs(paths); err != nil {
		t.Fatal(err)
	}
	cfg := config.DefaultConfigWithPaths(paths)
	if err := config.SaveConfig(paths.ConfigFile, cfg); err != nil {
		t.Fatal(err)
	}

	var out, errOut bytes.Buffer
	app := &App{
		Out:     &out,
		ErrOut:  &errOut,
		NoColor: true,
		Paths:   paths,
	}

	// config path
	if err := runCLI(t, app, &out, &errOut, "config", "path"); err != nil {
		t.Fatalf("config path: %v", err)
	}
	if strings.TrimSpace(out.String()) != paths.ConfigFile {
		t.Fatalf("expected path %q, got %q", paths.ConfigFile, out.String())
	}

	// config list --json
	if err := runCLI(t, app, &out, &errOut, "config", "list", "--json"); err != nil {
		t.Fatalf("config list --json: %v", err)
	}
	var listed map[string]any
	if err := json.Unmarshal(out.Bytes(), &listed); err != nil {
		t.Fatalf("unmarshal config list --json: %v\n%s", err, out.String())
	}
	if listed["core.log_level"] != "info" {
		t.Fatalf("expected core.log_level=info, got %v", listed["core.log_level"])
	}

	// config set core.log_level debug
	if err := runCLI(t, app, &out, &errOut, "config", "set", "core.log_level", "debug", "--json"); err != nil {
		t.Fatalf("config set core.log_level: %v", err)
	}
	var setResp map[string]any
	if err := json.Unmarshal(out.Bytes(), &setResp); err != nil {
		t.Fatalf("unmarshal config set: %v", err)
	}
	if setResp["value"] != "debug" {
		t.Fatalf("expected value=debug, got %v", setResp["value"])
	}

	// config set proxy.bypass CSV
	app.JSON = false
	if err := runCLI(t, app, &out, &errOut, "config", "set", "proxy.bypass", "127.0.0.1, localhost, *.corp"); err != nil {
		t.Fatalf("config set proxy.bypass: %v", err)
	}

	// Verify persisted to disk
	reloaded, err := config.LoadConfig(paths.ConfigFile)
	if err != nil {
		t.Fatalf("LoadConfig: %v", err)
	}
	if reloaded.Core.LogLevel != "debug" {
		t.Fatalf("expected persisted log_level=debug, got %q", reloaded.Core.LogLevel)
	}
	if len(reloaded.Proxy.Bypass) != 3 || reloaded.Proxy.Bypass[2] != "*.corp" {
		t.Fatalf("expected 3 bypass items ending with *.corp, got %v", reloaded.Proxy.Bypass)
	}

	// config get
	app.Config = nil
	if err := runCLI(t, app, &out, &errOut, "config", "get", "core.log_level"); err != nil {
		t.Fatalf("config get: %v", err)
	}
	if strings.TrimSpace(out.String()) != "debug" {
		t.Fatalf("expected debug, got %q", out.String())
	}

	// config set ui.theme catppuccin
	app.JSON = false
	if err := runCLI(t, app, &out, &errOut, "config", "set", "ui.theme", "catppuccin"); err != nil {
		t.Fatalf("config set ui.theme: %v", err)
	}
	app.Config = nil
	if err := runCLI(t, app, &out, &errOut, "config", "get", "ui.theme"); err != nil {
		t.Fatalf("config get ui.theme: %v", err)
	}
	if strings.TrimSpace(out.String()) != "catppuccin" {
		t.Fatalf("expected ui.theme=catppuccin, got %q", out.String())
	}

	// validation errors
	if err := runCLI(t, app, &out, &errOut, "config", "set", "core.mixed_port", "99999"); err == nil {
		t.Fatal("expected out-of-range port error")
	}
	if err := runCLI(t, app, &out, &errOut, "config", "set", "core.log_level", "verbose"); err == nil {
		t.Fatal("expected invalid enum error")
	}
	if err := runCLI(t, app, &out, &errOut, "config", "set", "ui.theme", "solarized"); err == nil {
		t.Fatal("expected invalid ui.theme error")
	}
	if err := runCLI(t, app, &out, &errOut, "config", "get", "nonexistent.key"); err == nil {
		t.Fatal("expected unknown key error")
	}
}

func TestCLIHelpGroupingAndJSONOutputs(t *testing.T) {
	home, err := os.MkdirTemp("/tmp", "cc-json-*")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(home) })
	paths := config.PathsFromHome(home)
	if err := config.EnsureDirs(paths); err != nil {
		t.Fatal(err)
	}
	st := &mockMihomoState{mode: "rule", tunEnable: false, currentNode: "HK-01-流量倍率:0.5"}
	sockPath := startMockMihomoUnixServer(t, st)
	cfg := config.DefaultConfigWithPaths(paths)
	cfg.API.Socket = sockPath
	if err := config.SaveConfig(paths.ConfigFile, cfg); err != nil {
		t.Fatal(err)
	}
	if err := config.SaveProfiles(paths.ProfilesFile, &config.ProfilesFile{}); err != nil {
		t.Fatal(err)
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

	// Grouped help output
	if err := runCLI(t, app, &out, &errOut, "--help"); err != nil {
		t.Fatalf("--help: %v", err)
	}
	for _, groupTitle := range []string{
		"Core & Service:",
		"Proxy & Nodes:",
		"Profiles & Config:",
		"Observability & Diagnostics:",
		"Setup & UI:",
	} {
		if !strings.Contains(out.String(), groupTitle) {
			t.Fatalf("expected group %q in help:\n%s", groupTitle, out.String())
		}
	}
	if strings.Contains(out.String(), "\n  boot ") {
		t.Fatalf("hidden boot command must not appear in help")
	}

	// status --json
	if err := runCLI(t, app, &out, &errOut, "status", "--json"); err != nil {
		t.Fatalf("status --json: %v", err)
	}
	var statusJSON struct {
		MixedPort int `json:"mixed_port"`
		Core      struct {
			Online bool   `json:"online"`
			Mode   string `json:"mode"`
			Tun    bool   `json:"tun"`
		} `json:"core"`
		Groups map[string]string `json:"groups"`
	}
	if err := json.Unmarshal(out.Bytes(), &statusJSON); err != nil {
		t.Fatalf("unmarshal status --json: %v\n%s", err, out.String())
	}
	if !statusJSON.Core.Online || statusJSON.Core.Mode != "rule" || statusJSON.Groups["Proxy"] != "HK-01-流量倍率:0.5" {
		t.Fatalf("unexpected status JSON: %+v", statusJSON)
	}

	// nodes --json
	app.JSON = false
	if err := runCLI(t, app, &out, &errOut, "nodes", "--json"); err != nil {
		t.Fatalf("nodes --json: %v", err)
	}
	var nodesJSON struct {
		Group string `json:"group"`
		Now   string `json:"now"`
		Nodes []struct {
			ID       int    `json:"id"`
			Name     string `json:"name"`
			Selected bool   `json:"selected"`
			DelayMs  *int   `json:"delay_ms"`
		} `json:"nodes"`
	}
	if err := json.Unmarshal(out.Bytes(), &nodesJSON); err != nil {
		t.Fatalf("unmarshal nodes --json: %v\n%s", err, out.String())
	}
	if nodesJSON.Group != "Proxy" || len(nodesJSON.Nodes) != 3 || !nodesJSON.Nodes[0].Selected {
		t.Fatalf("unexpected nodes JSON: %+v", nodesJSON)
	}

	// doctor --json (may return error if some checks fail in temp home, but must still emit valid JSON)
	app.JSON = false
	_ = runCLI(t, app, &out, &errOut, "doctor", "--json")
	var docJSON struct {
		Results []struct {
			Name   string `json:"name"`
			Status string `json:"status"`
		} `json:"results"`
	}
	if err := json.Unmarshal(out.Bytes(), &docJSON); err != nil {
		t.Fatalf("unmarshal doctor --json: %v\n%s", err, out.String())
	}
	if len(docJSON.Results) == 0 {
		t.Fatalf("expected non-empty doctor JSON results")
	}

	// profile list --json (empty slice -> [])
	app.JSON = false
	if err := runCLI(t, app, &out, &errOut, "profile", "list", "--json"); err != nil {
		t.Fatalf("profile list --json: %v", err)
	}
	if strings.TrimSpace(out.String()) != "[]" && strings.TrimSpace(out.String()) != "null" {
		t.Fatalf("expected empty JSON array/null for empty profiles, got %q", out.String())
	}

	// mode --json (get and set)
	app.JSON = false
	if err := runCLI(t, app, &out, &errOut, "mode", "--json"); err != nil {
		t.Fatalf("mode --json: %v", err)
	}
	var modeJSON map[string]string
	if err := json.Unmarshal(out.Bytes(), &modeJSON); err != nil {
		t.Fatalf("unmarshal mode --json: %v", err)
	}
	if modeJSON["mode"] != "rule" {
		t.Fatalf("expected mode=rule, got %v", modeJSON)
	}
	app.JSON = false
	if err := runCLI(t, app, &out, &errOut, "mode", "global", "--json"); err != nil {
		t.Fatalf("mode global --json: %v", err)
	}
	if err := json.Unmarshal(out.Bytes(), &modeJSON); err != nil || modeJSON["mode"] != "global" {
		t.Fatalf("expected mode=global, got %v err=%v", modeJSON, err)
	}

	// tun --json (status and on)
	app.JSON = false
	if err := runCLI(t, app, &out, &errOut, "tun", "--json"); err != nil {
		t.Fatalf("tun --json: %v", err)
	}
	var tunJSON map[string]bool
	if err := json.Unmarshal(out.Bytes(), &tunJSON); err != nil || tunJSON["tun"] {
		t.Fatalf("expected tun=false, got %v err=%v", tunJSON, err)
	}
	app.JSON = false
	if err := runCLI(t, app, &out, &errOut, "tun", "on", "--allow-non-root", "--json"); err != nil {
		t.Fatalf("tun on --json: %v", err)
	}
	if err := json.Unmarshal(out.Bytes(), &tunJSON); err != nil || !tunJSON["tun"] {
		t.Fatalf("expected tun=true, got %v err=%v", tunJSON, err)
	}

	// test --json
	app.JSON = false
	if err := runCLI(t, app, &out, &errOut, "test", "Proxy", "--top", "2", "--json"); err != nil {
		t.Fatalf("test --json: %v", err)
	}
	var testJSON struct {
		Group   string `json:"group"`
		Results []struct {
			Name    string `json:"name"`
			DelayMs *int   `json:"delay_ms"`
			OK      bool   `json:"ok"`
		} `json:"results"`
		Fastest []struct {
			Name    string `json:"name"`
			DelayMs *int   `json:"delay_ms"`
		} `json:"fastest"`
	}
	if err := json.Unmarshal(out.Bytes(), &testJSON); err != nil {
		t.Fatalf("unmarshal test --json: %v\n%s", err, out.String())
	}
	if testJSON.Group != "Proxy" || len(testJSON.Results) != 3 || len(testJSON.Fastest) != 2 {
		t.Fatalf("unexpected test --json: %+v", testJSON)
	}
	if testJSON.Fastest[0].DelayMs == nil || *testJSON.Fastest[0].DelayMs != 35 {
		t.Fatalf("expected fastest HK 35ms, got %+v", testJSON.Fastest[0])
	}

	// service status --json
	app.JSON = false
	if err := runCLI(t, app, &out, &errOut, "service", "status", "--json"); err != nil {
		t.Fatalf("service status --json: %v", err)
	}
	var svcJSON struct {
		Service struct {
			Label string `json:"label"`
		} `json:"service"`
		Core *struct {
			SocketUp bool   `json:"socket_up"`
			Version  string `json:"version"`
		} `json:"core"`
	}
	if err := json.Unmarshal(out.Bytes(), &svcJSON); err != nil {
		t.Fatalf("unmarshal service status --json: %v\n%s", err, out.String())
	}
	if svcJSON.Service.Label != cfg.Service.Label || svcJSON.Core == nil || !svcJSON.Core.SocketUp {
		t.Fatalf("unexpected service status --json: %+v", svcJSON)
	}

	// version --json works even with corrupt config.yaml
	if err := os.WriteFile(paths.ConfigFile, []byte(":::corrupt"), 0o600); err != nil {
		t.Fatal(err)
	}
	verApp := &App{Out: &out, ErrOut: &errOut, NoColor: true, Paths: paths}
	if err := runCLI(t, verApp, &out, &errOut, "version", "--json"); err != nil {
		t.Fatalf("version --json with corrupt config: %v", err)
	}
	var verJSON version.Info
	if err := json.Unmarshal(out.Bytes(), &verJSON); err != nil {
		t.Fatalf("unmarshal version --json: %v\n%s", err, out.String())
	}
	if verJSON.Version == "" || verJSON.GoVersion == "" {
		t.Fatalf("unexpected version --json: %+v", verJSON)
	}
	_ = os.Remove(sockPath)
}

func TestCLIProfileAndTrafficJSONOutputs(t *testing.T) {
	home, err := os.MkdirTemp("/tmp", "cc-pj-*")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(home) })
	paths := config.PathsFromHome(home)
	if err := config.EnsureDirs(paths); err != nil {
		t.Fatal(err)
	}

	st := &m2MockState{}
	sockPath := startM2MockServer(t, st)
	cfg := config.DefaultConfigWithPaths(paths)
	cfg.API.Socket = sockPath
	if err := config.SaveConfig(paths.ConfigFile, cfg); err != nil {
		t.Fatal(err)
	}
	if err := config.SaveProfiles(paths.ProfilesFile, &config.ProfilesFile{}); err != nil {
		t.Fatal(err)
	}

	subYAML := `mixed-port: 7897
proxies:
  - name: HK-1
    type: ss
    server: 1.1.1.1
    port: 443
    cipher: aes-128-gcm
    password: secret
proxy-groups:
  - name: Proxy
    type: select
    proxies:
      - HK-1
rules:
  - MATCH,Proxy
`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(subYAML))
	}))
	defer srv.Close()

	var out, errOut bytes.Buffer
	app := &App{
		Out:      &out,
		ErrOut:   &errOut,
		NoColor:  true,
		Paths:    paths,
		Config:   cfg,
		Client:   mihomo.NewUnixClient(sockPath, ""),
		SysProxy: sysproxy.NewManager(cfg.Proxy, cfg.Core.MixedPort, fakeSysProxyRunner{}),
	}

	if err := runCLI(t, app, &out, &errOut, "profile", "add", "main", srv.URL, "--use"); err != nil {
		t.Fatalf("profile add: %v", err)
	}

	// profile backup --json & --list --json
	app.JSON = false
	if err := runCLI(t, app, &out, &errOut, "profile", "backup", "--json"); err != nil {
		t.Fatalf("profile backup --json: %v", err)
	}
	var bk map[string]string
	if err := json.Unmarshal(out.Bytes(), &bk); err != nil || bk["name"] == "" {
		t.Fatalf("unexpected profile backup --json: %v (%s)", err, out.String())
	}

	app.JSON = false
	if err := runCLI(t, app, &out, &errOut, "profile", "backup", "--list", "--json"); err != nil {
		t.Fatalf("profile backup --list --json: %v", err)
	}
	var bkList []map[string]string
	if err := json.Unmarshal(out.Bytes(), &bkList); err != nil || len(bkList) != 2 {
		t.Fatalf("unexpected profile backup --list --json: %v (%s)", err, out.String())
	}

	// Update server payload so update + diff see a node addition.
	subYAML = `mixed-port: 7897
proxies:
  - name: HK-1
    type: ss
    server: 1.1.1.1
    port: 443
    cipher: aes-128-gcm
    password: secret
  - name: SG-1
    type: ss
    server: 2.2.2.2
    port: 443
    cipher: aes-128-gcm
    password: secret
proxy-groups:
  - name: Proxy
    type: select
    proxies:
      - HK-1
      - SG-1
rules:
  - MATCH,Proxy
`
	app.JSON = false
	if err := runCLI(t, app, &out, &errOut, "profile", "update", "main", "--json"); err != nil {
		t.Fatalf("profile update --json: %v", err)
	}
	var updJSON struct {
		Results []struct {
			Name     string `json:"name"`
			OldNodes int    `json:"old_nodes"`
			NewNodes int    `json:"new_nodes"`
			Reloaded bool   `json:"reloaded"`
		} `json:"results"`
	}
	if err := json.Unmarshal(out.Bytes(), &updJSON); err != nil || len(updJSON.Results) != 1 || updJSON.Results[0].NewNodes != 2 {
		t.Fatalf("unexpected profile update --json: err=%v out=%s", err, out.String())
	}

	app.JSON = false
	if err := runCLI(t, app, &out, &errOut, "profile", "diff", "--json"); err != nil {
		t.Fatalf("profile diff --json: %v", err)
	}
	var diffJSON struct {
		OldNodes   int      `json:"old_nodes"`
		NewNodes   int      `json:"new_nodes"`
		AddedNodes []string `json:"added_nodes"`
	}
	if err := json.Unmarshal(out.Bytes(), &diffJSON); err != nil || diffJSON.NewNodes != 2 || len(diffJSON.AddedNodes) != 1 {
		t.Fatalf("unexpected profile diff --json: err=%v out=%s", err, out.String())
	}

	// traffic --json (snapshot) & reject watch+--json
	app.JSON = false
	if err := runCLI(t, app, &out, &errOut, "traffic", "--json"); err != nil {
		t.Fatalf("traffic --json: %v", err)
	}
	var trafJSON struct {
		UpBps         int64 `json:"up_bps"`
		DownBps       int64 `json:"down_bps"`
		UploadTotal   int64 `json:"upload_total"`
		DownloadTotal int64 `json:"download_total"`
	}
	if err := json.Unmarshal(out.Bytes(), &trafJSON); err != nil || trafJSON.UpBps != 1024 || trafJSON.DownloadTotal != 81920 {
		t.Fatalf("unexpected traffic --json: err=%v out=%s", err, out.String())
	}
	app.JSON = false
	if err := runCLI(t, app, &out, &errOut, "traffic", "-w", "--json"); err == nil {
		t.Fatal("expected error for traffic -w --json")
	}
}
