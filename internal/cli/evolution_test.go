package cli

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"clashctl/internal/config"
	"clashctl/internal/mihomo"
)

func TestCLIEvolutionCommands(t *testing.T) {
	tmp := t.TempDir()
	paths := config.PathsFromHome(tmp)
	if err := config.EnsureDirs(paths); err != nil {
		t.Fatalf("EnsureDirs: %v", err)
	}
	cfg := config.DefaultConfigWithPaths(paths)
	cfg.API.Socket = filepath.Join("/tmp", "cc-evo-test.sock")
	cfg.API.Secret = "super-secret-token"
	if err := config.SaveConfig(paths.ConfigFile, cfg); err != nil {
		t.Fatalf("SaveConfig: %v", err)
	}

	// Minimal profile so rule add can save without reload.
	if err := os.WriteFile(filepath.Join(paths.ProfilesDir, "main.yaml"), []byte("proxies: []\nrules: []\n"), 0o600); err != nil {
		t.Fatalf("write profile: %v", err)
	}
	pf := &config.ProfilesFile{
		Current: "main",
		Profiles: []config.Profile{
			{Name: "main", Type: "remote", URL: "https://example.com/sub/secret-path?token=abc", File: "main.yaml"},
		},
	}
	if err := config.SaveProfiles(paths.ProfilesFile, pf); err != nil {
		t.Fatalf("SaveProfiles: %v", err)
	}

	// Mock mihomo HTTP server over localhost for rules / dns query / proxies / connections.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/version":
			_ = json.NewEncoder(w).Encode(mihomo.VersionResponse{Version: "v1.19.0", Meta: true})
		case "/configs":
			_ = json.NewEncoder(w).Encode(mihomo.ConfigsResponse{Mode: "rule", MixedPort: 7897})
		case "/proxies":
			_ = json.NewEncoder(w).Encode(mihomo.ProxiesResponse{
				Proxies: map[string]mihomo.ProxyInfo{
					"Proxy": {Name: "Proxy", Type: "Selector", Now: "HK-01", All: []string{"HK-01", "SG-01"}},
				},
			})
		case "/rules":
			_ = json.NewEncoder(w).Encode(mihomo.RulesResponse{
				Rules: []mihomo.RuleInfo{
					{Type: "DOMAIN-SUFFIX", Payload: "openai.com", Proxy: "Proxy"},
					{Type: "MATCH", Payload: "", Proxy: "DIRECT"},
				},
			})
		case "/dns/query":
			_ = json.NewEncoder(w).Encode(mihomo.DNSQueryResponse{
				Status: 0,
				Answer: []mihomo.DNSAnswer{{Name: "openai.com.", Type: 1, TTL: 60, Data: "1.2.3.4"}},
			})
		case "/connections":
			_ = json.NewEncoder(w).Encode(mihomo.ConnectionsResponse{
				Connections: []mihomo.Connection{
					{ID: "c1", Metadata: mihomo.ConnectionMetadata{Network: "tcp", Host: "openai.com", DestinationPort: "443"}, Chains: []string{"HK-01", "Proxy"}},
					{ID: "c2", Metadata: mihomo.ConnectionMetadata{Network: "udp", Host: "dns.google", DestinationPort: "53"}, Chains: []string{"DIRECT"}},
				},
			})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	sock := filepath.Join(t.TempDir(), "fake.sock")
	_ = sock
	// Use a real HTTP client wrapper? Wait: reuse NewUnixClient via a tiny helper server.
	_ = srv
	// Run commands that do not need Unix socket directly: rule add/list/remove --no-reload, export --redact-secrets.
	runCLI := func(args ...string) (string, error) {
		var out, errBuf bytes.Buffer
		app := &App{Out: &out, ErrOut: &errBuf, Paths: paths, Config: cfg, NoColor: true}
		root := NewRootCmd(&out, &errBuf, app)
		root.SetArgs(args)
		err := root.Execute()
		return out.String(), err
	}

	if _, err := runCLI("rule", "add", "DOMAIN-SUFFIX,openai.com,Proxy", "--no-reload", "--json"); err != nil {
		t.Fatalf("rule add: %v", err)
	}
	listOut, err := runCLI("rule", "list", "--json")
	if err != nil {
		t.Fatalf("rule list: %v", err)
	}
	if !strings.Contains(listOut, "DOMAIN-SUFFIX,openai.com,Proxy") {
		t.Fatalf("expected added rule in list output, got:\n%s", listOut)
	}
	if _, err := runCLI("rule", "remove", "1", "--no-reload", "--json"); err != nil {
		t.Fatalf("rule remove: %v", err)
	}

	exportOut, err := runCLI("export", "--redact-secrets", "--json")
	if err != nil {
		t.Fatalf("export --redact-secrets: %v", err)
	}
	if strings.Contains(exportOut, "super-secret-token") || strings.Contains(exportOut, "token=abc") || strings.Contains(exportOut, "secret-path") {
		t.Fatalf("expected secrets redacted in export output, got:\n%s", exportOut)
	}
	if !strings.Contains(exportOut, "REDACTED") {
		t.Fatalf("expected REDACTED marker in export output, got:\n%s", exportOut)
	}

	runOut, err := runCLI("run", "--", "sh", "-c", "echo $http_proxy")
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	if !strings.Contains(runOut, "http://127.0.0.1:7897") {
		t.Fatalf("expected http_proxy injected into child process, got: %q", runOut)
	}
}
