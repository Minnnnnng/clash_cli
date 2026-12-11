package cli

import (
	"bytes"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"clashctl/internal/config"
	"clashctl/internal/mihomo"
)

type m2MockState struct {
	mu          sync.Mutex
	reloaded    string
	connections []mihomo.Connection
	deletedIDs  []string
	deletedAll  bool
	updatedProv []string
}

func startM2MockServer(t *testing.T, st *m2MockState) string {
	t.Helper()
	f, err := os.CreateTemp("/tmp", "cc-m2-*.sock")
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
		if r.Method == http.MethodPut {
			var body struct {
				Path string `json:"path"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			st.mu.Lock()
			st.reloaded = body.Path
			st.mu.Unlock()
			w.WriteHeader(http.StatusNoContent)
			return
		}
		_ = json.NewEncoder(w).Encode(mihomo.ConfigsResponse{MixedPort: 7897, Mode: "rule"})
	})
	mux.HandleFunc("/logs", func(w http.ResponseWriter, r *http.Request) {
		fl, _ := w.(http.Flusher)
		_ = json.NewEncoder(w).Encode(mihomo.LogEvent{Type: "info", Payload: "connected to hk-01"})
		_ = json.NewEncoder(w).Encode(mihomo.LogEvent{Type: "warning", Payload: "dns timeout for example.com"})
		if fl != nil {
			fl.Flush()
		}
	})
	mux.HandleFunc("/traffic", func(w http.ResponseWriter, r *http.Request) {
		fl, _ := w.(http.Flusher)
		_ = json.NewEncoder(w).Encode(mihomo.TrafficEvent{Up: 1024, Down: 20480})
		if fl != nil {
			fl.Flush()
		}
	})
	mux.HandleFunc("/connections", func(w http.ResponseWriter, r *http.Request) {
		st.mu.Lock()
		defer st.mu.Unlock()
		if r.Method == http.MethodDelete {
			st.deletedAll = true
			st.connections = nil
			w.WriteHeader(http.StatusNoContent)
			return
		}
		_ = json.NewEncoder(w).Encode(mihomo.ConnectionsResponse{
			UploadTotal:   4096,
			DownloadTotal: 81920,
			Connections:   st.connections,
		})
	})
	mux.HandleFunc("/connections/", func(w http.ResponseWriter, r *http.Request) {
		id := strings.TrimPrefix(r.URL.Path, "/connections/")
		st.mu.Lock()
		st.deletedIDs = append(st.deletedIDs, id)
		st.mu.Unlock()
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("/providers/proxies", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"providers": map[string]mihomo.ProviderInfo{
				"airport": {
					Name:        "airport",
					Type:        "Proxy",
					VehicleType: "HTTP",
					Proxies:     []mihomo.ProxyInfo{{Name: "HK-1"}},
					UpdatedAt:   "2026-12-10T12:00:00Z",
				},
			},
		})
	})
	mux.HandleFunc("/providers/rules", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"providers": map[string]mihomo.RuleProviderInfo{
				"direct": {
					Name:        "direct",
					Type:        "Rule",
					VehicleType: "HTTP",
					Behavior:    "domain",
					RuleCount:   120,
					UpdatedAt:   "2026-12-10T12:00:00Z",
				},
			},
		})
	})
	mux.HandleFunc("/providers/proxies/", func(w http.ResponseWriter, r *http.Request) {
		name := strings.TrimPrefix(r.URL.Path, "/providers/proxies/")
		st.mu.Lock()
		st.updatedProv = append(st.updatedProv, "proxy:"+name)
		st.mu.Unlock()
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("/providers/rules/", func(w http.ResponseWriter, r *http.Request) {
		name := strings.TrimPrefix(r.URL.Path, "/providers/rules/")
		st.mu.Lock()
		st.updatedProv = append(st.updatedProv, "rule:"+name)
		st.mu.Unlock()
		w.WriteHeader(http.StatusNoContent)
	})

	srv := &http.Server{Handler: mux}
	go func() { _ = srv.Serve(ln) }()
	t.Cleanup(func() { _ = srv.Close() })
	return sockPath
}

func TestCLIInitAndProfileLifecycle(t *testing.T) {
	home, err := os.MkdirTemp("/tmp", "cc-m2h-*")
	if err != nil {
		t.Fatalf("MkdirTemp: %v", err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(home) })
	paths := config.PathsFromHome(home)

	st := &m2MockState{}
	sockPath := startM2MockServer(t, st)

	var out, errOut bytes.Buffer
	app := &App{
		Out:     &out,
		ErrOut:  &errOut,
		NoColor: true,
		Paths:   paths,
		Client:  mihomo.NewUnixClient(sockPath, ""),
	}

	if err := runCLI(t, app, &out, &errOut, "init"); err != nil {
		t.Fatalf("init failed: %v", err)
	}
	if _, err := os.Stat(paths.ConfigFile); err != nil {
		t.Fatalf("expected config file: %v", err)
	}

	// Ensure App uses the test socket path after init saved default config.
	app.Config = nil
	cfg, err := config.LoadConfig(paths.ConfigFile)
	if err != nil {
		t.Fatalf("LoadConfig: %v", err)
	}
	cfg.API.Socket = sockPath
	cfg.Core.Binary = ""
	app.Config = cfg

	local1 := filepath.Join(home, "src1.yaml")
	if err := os.WriteFile(local1, []byte("proxies:\n  - name: HK-1\n    type: ss\n    server: 127.0.0.1\n    port: 8388\n    cipher: aes-256-gcm\n    password: secret\nrules:\n  - MATCH,DIRECT\n"), 0o644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	local2 := filepath.Join(home, "src2.yaml")
	if err := os.WriteFile(local2, []byte("proxies:\n  - name: JP-1\n    type: ss\n    server: 127.0.0.1\n    port: 8388\n    cipher: aes-256-gcm\n    password: secret\n  - name: US-1\n    type: ss\n    server: 127.0.0.1\n    port: 8389\n    cipher: aes-256-gcm\n    password: secret\nrules:\n  - MATCH,DIRECT\n"), 0o644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}

	if err := runCLI(t, app, &out, &errOut, "profile", "add", "p1", local1); err != nil {
		t.Fatalf("profile add p1: %v", err)
	}
	if err := runCLI(t, app, &out, &errOut, "profile", "add", "p2", local2); err != nil {
		t.Fatalf("profile add p2: %v", err)
	}
	if err := runCLI(t, app, &out, &errOut, "profile", "list"); err != nil {
		t.Fatalf("profile list: %v", err)
	}
	if !strings.Contains(out.String(), "p1") || !strings.Contains(out.String(), "p2") {
		t.Fatalf("unexpected profile list:\n%s", out.String())
	}

	if err := runCLI(t, app, &out, &errOut, "profile", "use", "p2"); err != nil {
		t.Fatalf("profile use p2: %v", err)
	}
	st.mu.Lock()
	reloaded := st.reloaded
	st.mu.Unlock()
	if reloaded != paths.RuntimeConfig {
		t.Fatalf("expected PutConfigs(%s), got %q", paths.RuntimeConfig, reloaded)
	}

	if err := runCLI(t, app, &out, &errOut, "profile", "backup"); err != nil {
		t.Fatalf("profile backup: %v", err)
	}
	if err := runCLI(t, app, &out, &errOut, "profile", "backup", "--list"); err != nil {
		t.Fatalf("profile backup --list: %v", err)
	}
	if strings.TrimSpace(out.String()) == "" {
		t.Fatalf("expected non-empty backup list")
	}

	if err := os.WriteFile(filepath.Join(paths.ProfilesDir, "p2.yaml"), []byte("proxies:\n  - name: JP-1\n    type: ss\n    server: 127.0.0.1\n    port: 8388\n    cipher: aes-256-gcm\n    password: secret\n  - name: US-1\n    type: ss\n    server: 127.0.0.1\n    port: 8389\n    cipher: aes-256-gcm\n    password: secret\nproxy-groups:\n  - name: Streaming\n    type: select\n    proxies:\n      - US-1\nrules:\n  - MATCH,DIRECT\n"), 0o600); err != nil {
		t.Fatalf("update live p2.yaml: %v", err)
	}
	if err := runCLI(t, app, &out, &errOut, "profile", "diff"); err != nil {
		t.Fatalf("profile diff: %v", err)
	}
	if !strings.Contains(out.String(), "nodes:") || !strings.Contains(out.String(), "+ group: Streaming") {
		t.Fatalf("unexpected diff output:\n%s", out.String())
	}

	// Partial failure on profile update --all should still print successful items.
	goodSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("proxies:\n  - name: OK-1\n    type: ss\n    server: 127.0.0.1\n    port: 8388\n    cipher: aes-256-gcm\n    password: secret\n"))
	}))
	t.Cleanup(goodSrv.Close)
	if err := runCLI(t, app, &out, &errOut, "profile", "add", "good-sub", goodSrv.URL); err != nil {
		t.Fatalf("profile add good-sub: %v", err)
	}
	pfSeed, err := config.LoadProfiles(paths.ProfilesFile)
	if err != nil {
		t.Fatal(err)
	}
	pfSeed.Profiles = append(pfSeed.Profiles, config.Profile{
		Name: "bad-sub",
		Type: "remote",
		URL:  "http://127.0.0.1:1/unreachable",
		File: "bad-sub.yaml",
	})
	if err := config.SaveProfiles(paths.ProfilesFile, pfSeed); err != nil {
		t.Fatal(err)
	}
	if err := runCLI(t, app, &out, &errOut, "profile", "update", "--all", "--proxy", "direct"); err == nil {
		t.Fatalf("expected partial failure error from profile update --all")
	}
	if !strings.Contains(out.String(), "good-sub") {
		t.Fatalf("expected successful good-sub output despite partial failure, got:\n%s", out.String())
	}

	if err := runCLI(t, app, &out, &errOut, "profile", "remove", "p1"); err != nil {
		t.Fatalf("profile remove p1: %v", err)
	}
}

func TestCLIObservabilityAndProviders(t *testing.T) {
	home, err := os.MkdirTemp("/tmp", "cc-m2o-*")
	if err != nil {
		t.Fatalf("MkdirTemp: %v", err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(home) })
	paths := config.PathsFromHome(home)
	if err := config.EnsureDirs(paths); err != nil {
		t.Fatalf("EnsureDirs: %v", err)
	}
	if err := os.WriteFile(paths.CoreLog, []byte("info line 1\nwarning line 2\nerror line 3\n"), 0o644); err != nil {
		t.Fatalf("WriteFile CoreLog: %v", err)
	}

	st := &m2MockState{
		connections: []mihomo.Connection{
			{
				ID:       "11111111-aaaa-bbbb-cccc-000000000001",
				Upload:   100,
				Download: 2048,
				Start:    time.Now().Add(-30 * time.Second).Format(time.RFC3339),
				Chains:   []string{"Proxy", "HK-1"},
				Metadata: mihomo.ConnectionMetadata{Host: "netflix.com", DestinationPort: "443"},
			},
		},
	}
	sockPath := startM2MockServer(t, st)
	cfg := config.DefaultConfigWithPaths(paths)
	cfg.API.Socket = sockPath

	var out, errOut bytes.Buffer
	app := &App{
		Out:     &out,
		ErrOut:  &errOut,
		NoColor: true,
		Paths:   paths,
		Config:  cfg,
		Client:  mihomo.NewUnixClient(sockPath, ""),
	}

	// log tail without --level shows all levels including warning & error
	if err := runCLI(t, app, &out, &errOut, "log"); err != nil {
		t.Fatalf("log tail all: %v", err)
	}
	if !strings.Contains(out.String(), "info line 1") || !strings.Contains(out.String(), "warning line 2") || !strings.Contains(out.String(), "error line 3") {
		t.Fatalf("expected all log lines by default, got:\n%s", out.String())
	}

	// log tail with --level warning includes warning & error, excludes info
	if err := runCLI(t, app, &out, &errOut, "log", "--level", "warning"); err != nil {
		t.Fatalf("log tail: %v", err)
	}
	if !strings.Contains(out.String(), "warning line 2") || !strings.Contains(out.String(), "error line 3") || strings.Contains(out.String(), "info line 1") {
		t.Fatalf("unexpected log tail:\n%s", out.String())
	}

	// log -f stream
	if err := runCLI(t, app, &out, &errOut, "log", "-f", "--grep", "dns"); err != nil {
		t.Fatalf("log -f: %v", err)
	}
	if !strings.Contains(out.String(), "dns timeout") || strings.Contains(out.String(), "connected to hk-01") {
		t.Fatalf("unexpected log -f:\n%s", out.String())
	}

	// connections & kill
	if err := runCLI(t, app, &out, &errOut, "connections"); err != nil {
		t.Fatalf("connections: %v", err)
	}
	if !strings.Contains(out.String(), "netflix.com:443") {
		t.Fatalf("unexpected connections:\n%s", out.String())
	}
	if err := runCLI(t, app, &out, &errOut, "kill", "--domain", "netflix.com"); err != nil {
		t.Fatalf("kill --domain: %v", err)
	}
	if !strings.Contains(out.String(), "closed 1 connection(s)") {
		t.Fatalf("unexpected kill output: %s", out.String())
	}

	// traffic one-shot
	if err := runCLI(t, app, &out, &errOut, "traffic"); err != nil {
		t.Fatalf("traffic: %v", err)
	}
	if !strings.Contains(out.String(), "1.0 KB/s") || !strings.Contains(out.String(), "20.0 KB/s") {
		t.Fatalf("unexpected traffic output:\n%s", out.String())
	}

	// providers list & update
	if err := runCLI(t, app, &out, &errOut, "providers", "list"); err != nil {
		t.Fatalf("providers list: %v", err)
	}
	if !strings.Contains(out.String(), "airport") || !strings.Contains(out.String(), "direct") {
		t.Fatalf("unexpected providers list:\n%s", out.String())
	}
	if err := runCLI(t, app, &out, &errOut, "providers", "update"); err != nil {
		t.Fatalf("providers update: %v", err)
	}
	st.mu.Lock()
	updCount := len(st.updatedProv)
	st.mu.Unlock()
	if updCount != 2 {
		t.Fatalf("expected 2 updated providers, got %d", updCount)
	}
}
