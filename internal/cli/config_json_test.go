package cli

import (
	"bytes"
	"encoding/json"
	"os"
	"strings"
	"testing"

	"clashctl/internal/config"
	"clashctl/internal/mihomo"
	"clashctl/internal/sysproxy"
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

	// validation errors
	if err := runCLI(t, app, &out, &errOut, "config", "set", "core.mixed_port", "99999"); err == nil {
		t.Fatal("expected out-of-range port error")
	}
	if err := runCLI(t, app, &out, &errOut, "config", "set", "core.log_level", "verbose"); err == nil {
		t.Fatal("expected invalid enum error")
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
	_ = os.Remove(sockPath)
}
