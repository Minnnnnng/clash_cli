package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"clashctl/internal/autonomy"
	"clashctl/internal/config"
	"clashctl/internal/mihomo"
	"clashctl/internal/sysproxy"
)

func TestCLIAutonomyConfigKeysAndProfileInterval(t *testing.T) {
	home, err := os.MkdirTemp("/tmp", "cc-acfg-*")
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
	app := &App{Out: &out, ErrOut: &errOut, NoColor: true, Paths: paths}

	for _, kv := range [][2]string{
		{"proxy.guard", "false"},
		{"proxy.guard_interval_sec", "45"},
		{"subscription.auto_update", "false"},
		{"subscription.update_interval_min", "720"},
		{"subscription.geo_auto_update", "true"},
		{"subscription.geo_update_interval_hours", "72"},
	} {
		app.Config = nil
		if err := runCLI(t, app, &out, &errOut, "config", "set", kv[0], kv[1]); err != nil {
			t.Fatalf("config set %s=%s: %v", kv[0], kv[1], err)
		}
	}
	if err := runCLI(t, app, &out, &errOut, "config", "set", "proxy.guard_interval_sec", "1"); err == nil {
		t.Fatal("expected error for proxy.guard_interval_sec=1")
	}

	loaded, err := config.LoadConfigWithPaths(paths.ConfigFile, paths)
	if err != nil {
		t.Fatal(err)
	}
	if loaded.Proxy.Guard || loaded.Proxy.GuardIntervalSec != 45 ||
		loaded.Subscription.AutoUpdate || loaded.Subscription.UpdateIntervalMin != 720 ||
		!loaded.Subscription.GeoAutoUpdate || loaded.Subscription.GeoUpdateIntervalHours != 72 {
		t.Fatalf("unexpected persisted autonomy config: %+v", loaded)
	}

	// Re-enable auto_update with default interval and test profile add --interval & profile interval
	app.Config = nil
	_ = runCLI(t, app, &out, &errOut, "config", "set", "subscription.auto_update", "true")
	_ = config.SaveProfiles(paths.ProfilesFile, &config.ProfilesFile{})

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

	st := &m2MockState{}
	sockPath := startM2MockServer(t, st)
	app.Client = mihomo.NewUnixClient(sockPath, "")

	if err := runCLI(t, app, &out, &errOut, "profile", "add", "sub", srv.URL, "--use", "--interval", "180"); err != nil {
		t.Fatalf("profile add --interval: %v", err)
	}
	if err := runCLI(t, app, &out, &errOut, "profile", "interval", "sub", "--json"); err != nil {
		t.Fatalf("profile interval --json: %v", err)
	}
	var iv struct {
		EffectiveIntervalMin int    `json:"effective_interval_min"`
		Source               string `json:"source"`
		Enabled              bool   `json:"enabled"`
	}
	if err := json.Unmarshal(out.Bytes(), &iv); err != nil || iv.EffectiveIntervalMin != 180 || iv.Source != "profile" || !iv.Enabled {
		t.Fatalf("unexpected profile interval --json: err=%v iv=%+v out=%s", err, iv, out.String())
	}

	app.JSON = false
	if err := runCLI(t, app, &out, &errOut, "profile", "interval", "sub", "off", "--json"); err != nil {
		t.Fatalf("profile interval off: %v", err)
	}
	if err := json.Unmarshal(out.Bytes(), &iv); err != nil || iv.Enabled || iv.Source != "off" {
		t.Fatalf("unexpected profile interval off: err=%v iv=%+v", err, iv)
	}

	app.JSON = false
	if err := runCLI(t, app, &out, &errOut, "profile", "interval", "sub", "default", "--json"); err != nil {
		t.Fatalf("profile interval default: %v", err)
	}
	if err := json.Unmarshal(out.Bytes(), &iv); err != nil || iv.EffectiveIntervalMin != 720 || iv.Source != "default" || !iv.Enabled {
		t.Fatalf("unexpected profile interval default: err=%v iv=%+v", err, iv)
	}

	// profile update --if-changed --json when unchanged
	app.JSON = false
	if err := runCLI(t, app, &out, &errOut, "profile", "update", "sub", "--if-changed", "--json"); err != nil {
		t.Fatalf("profile update --if-changed --json: %v", err)
	}
	var upd struct {
		Results []struct {
			Unchanged bool `json:"unchanged"`
			Reloaded  bool `json:"reloaded"`
		} `json:"results"`
	}
	if err := json.Unmarshal(out.Bytes(), &upd); err != nil || len(upd.Results) != 1 || !upd.Results[0].Unchanged || upd.Results[0].Reloaded {
		t.Fatalf("unexpected profile update --if-changed output: err=%v out=%s", err, out.String())
	}
}

func TestCLIDNSFlushDoctorFixLogAutonomyAndDesiredProxy(t *testing.T) {
	home, err := os.MkdirTemp("/tmp", "cc-adns-*")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(home) })
	paths := config.PathsFromHome(home)
	if err := config.EnsureDirs(paths); err != nil {
		t.Fatal(err)
	}

	f, err := os.CreateTemp("/tmp", "cc-adns-*.sock")
	if err != nil {
		t.Fatal(err)
	}
	sockPath := f.Name()
	_ = f.Close()
	_ = os.Remove(sockPath)
	t.Cleanup(func() { _ = os.Remove(sockPath) })

	ln, err := net.Listen("unix", sockPath)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })

	flushed := 0
	mux := http.NewServeMux()
	mux.HandleFunc("/version", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(mihomo.VersionResponse{Version: "v1.19.0", Meta: true})
	})
	mux.HandleFunc("/configs", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(mihomo.ConfigsResponse{MixedPort: 7897, Mode: "rule"})
	})
	mux.HandleFunc("/proxies", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(mihomo.ProxiesResponse{Proxies: map[string]mihomo.ProxyInfo{}})
	})
	mux.HandleFunc("/cache/fakeip/flush", func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			flushed++
			w.WriteHeader(http.StatusNoContent)
			return
		}
		w.WriteHeader(http.StatusMethodNotAllowed)
	})
	srv := &http.Server{Handler: mux}
	go func() { _ = srv.Serve(ln) }()
	t.Cleanup(func() { _ = srv.Close() })

	cfg := config.DefaultConfigWithPaths(paths)
	cfg.API.Socket = sockPath
	if err := config.SaveConfig(paths.ConfigFile, cfg); err != nil {
		t.Fatal(err)
	}

	var out, errOut bytes.Buffer
	app := &App{
		Out:            &out,
		ErrOut:         &errOut,
		NoColor:        true,
		Paths:          paths,
		Config:         cfg,
		Client:         mihomo.NewUnixClient(sockPath, ""),
		SysProxy:       sysproxy.NewManager(cfg.Proxy, cfg.Core.MixedPort, fakeSysProxyRunner{}),
		FlushSystemDNS: func(context.Context) error { return errors.New("dscacheutil unavailable") },
	}

	// dns flush --json (succeeds even when macOS user DNS flush emits a warning)
	if err := runCLI(t, app, &out, &errOut, "dns", "flush", "--json"); err != nil {
		t.Fatalf("dns flush --json: %v", err)
	}
	var dnsResp struct {
		FakeIPFlushed   bool   `json:"fakeip_flushed"`
		MacOSDNSFlushed bool   `json:"macos_dns_flushed"`
		Warning         string `json:"warning"`
	}
	if err := json.Unmarshal(out.Bytes(), &dnsResp); err != nil || !dnsResp.FakeIPFlushed || dnsResp.MacOSDNSFlushed || dnsResp.Warning == "" {
		t.Fatalf("unexpected dns flush --json: err=%v resp=%+v out=%s", err, dnsResp, out.String())
	}
	if flushed != 1 {
		t.Fatalf("expected FlushFakeIP called once, got %d", flushed)
	}

	// on / off updates desired_proxy in autonomy.json, and status --json reports autonomy object
	app.JSON = false
	if err := runCLI(t, app, &out, &errOut, "on"); err != nil {
		t.Fatalf("on: %v", err)
	}
	st, _ := autonomy.LoadState(paths.AutonomyStateFile)
	if st.DesiredProxy != autonomy.DesiredProxyOn {
		t.Fatalf("expected desired_proxy=on after clashctl on, got %q", st.DesiredProxy)
	}
	if err := runCLI(t, app, &out, &errOut, "off"); err != nil {
		t.Fatalf("off: %v", err)
	}
	st, _ = autonomy.LoadState(paths.AutonomyStateFile)
	if st.DesiredProxy != autonomy.DesiredProxyOff {
		t.Fatalf("expected desired_proxy=off after clashctl off, got %q", st.DesiredProxy)
	}

	if err := runCLI(t, app, &out, &errOut, "status", "--json"); err != nil {
		t.Fatalf("status --json: %v", err)
	}
	var statusResp struct {
		Autonomy map[string]any `json:"autonomy"`
	}
	if err := json.Unmarshal(out.Bytes(), &statusResp); err != nil || statusResp.Autonomy["desired_proxy"] != autonomy.DesiredProxyOff {
		t.Fatalf("unexpected status --json autonomy field: err=%v out=%s", err, out.String())
	}

	// log --autonomy (missing -> empty, populated -> filtered, -f -> error)
	app.JSON = false
	if err := runCLI(t, app, &out, &errOut, "log", "--autonomy", "--json"); err != nil {
		t.Fatalf("log --autonomy --json (missing): %v", err)
	}
	logger := autonomy.NewLogger(paths.AutonomyLog)
	logger.Infof("proxy guard healed Wi-Fi")
	logger.Warnf("subscription failed")

	app.JSON = false
	if err := runCLI(t, app, &out, &errOut, "log", "--autonomy", "--level", "warning", "--json"); err != nil {
		t.Fatalf("log --autonomy --level warning --json: %v", err)
	}
	var logResp struct {
		Lines []string `json:"lines"`
	}
	if err := json.Unmarshal(out.Bytes(), &logResp); err != nil || len(logResp.Lines) != 1 || !strings.Contains(logResp.Lines[0], "subscription failed") {
		t.Fatalf("unexpected log --autonomy output: err=%v out=%s", err, out.String())
	}
	app.JSON = false
	if err := runCLI(t, app, &out, &errOut, "log", "--autonomy", "-f"); err == nil {
		t.Fatal("expected error when combining --autonomy with -f")
	}

	// doctor --fix --json fixes 0700 permission drift and outputs fixes + results
	if err := os.Chmod(paths.ConfigDir, 0o755); err != nil {
		t.Fatal(err)
	}
	app.Doctor = nil
	app.JSON = false
	_ = runCLI(t, app, &out, &errOut, "doctor", "--fix", "--json")
	var docResp struct {
		Fixes   []map[string]any `json:"fixes"`
		Results []map[string]any `json:"results"`
	}
	if err := json.Unmarshal(out.Bytes(), &docResp); err != nil || len(docResp.Fixes) == 0 || len(docResp.Results) != 12 {
		t.Fatalf("unexpected doctor --fix --json: err=%v out=%s", err, out.String())
	}
	if info, err := os.Stat(paths.ConfigDir); err != nil || info.Mode().Perm() != 0o700 {
		t.Fatalf("expected ConfigDir fixed to 0700, got %v (err=%v)", info, err)
	}
}
