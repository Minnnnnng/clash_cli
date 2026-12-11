package enhance

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"clashctl/internal/config"
	"gopkg.in/yaml.v3"
)

func TestIsTrivialScript(t *testing.T) {
	tests := []struct {
		name    string
		content string
		want    bool
	}{
		{name: "empty", content: "", want: true},
		{name: "whitespace only", content: "  \t\r\n  \n", want: true},
		{name: "comments only", content: "// header\r\n// second line\n", want: true},
		{
			name: "verge default LF",
			content: `// Define main function (script entry)

function main(config, profileName) {
  return config;
}
`,
			want: true,
		},
		{
			name:    "verge default CRLF with inline comments",
			content: "// Clash Verge\r\nfunction main(config, profileName) { // entry\r\n  return config; // noop\r\n}\r\n",
			want:    true,
		},
		{
			name:    "block comment and arrow template",
			content: "/* header\n   comment */\nconst main = (config, profileName) => config;\n",
			want:    true,
		},
		{
			name:    "single arg block arrow template",
			content: "/* noop */ const main = (config) => { return config; }",
			want:    true,
		},
		{
			name: "non-trivial mutating config",
			content: `function main(config, profileName) {
  config.rules.unshift("DOMAIN,example.com,DIRECT");
  return config;
}`,
			want: false,
		},
		{
			name: "non-trivial console log",
			content: `function main(config, profileName) {
  console.log(profileName);
  return config;
}`,
			want: false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := IsTrivialScript(tc.content); got != tc.want {
				t.Fatalf("IsTrivialScript() = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestIsTrivialYAML(t *testing.T) {
	tests := []struct {
		name    string
		content string
		want    bool
	}{
		{name: "empty", content: "", want: true},
		{name: "comments only", content: "# template\n# second line\n", want: true},
		{
			name: "default list template",
			content: `# Profile Enhancement Rules Template
prepend: []
append: []
delete: []
`,
			want: true,
		},
		{
			name: "default merge template",
			content: `# Profile Enhancement Merge Template
profile:
  store-selected: true
`,
			want: true,
		},
		{
			name: "empty profile section",
			content: `profile:
prepend-rules: []
`,
			want: true,
		},
		{
			name: "non-empty prepend",
			content: `prepend:
  - DOMAIN,example.com,DIRECT
append: []
delete: []
`,
			want: false,
		},
		{
			name: "store-selected false",
			content: `profile:
  store-selected: false
`,
			want: false,
		},
		{
			name: "extra profile key",
			content: `profile:
  store-selected: true
  store-fake-ip: true
`,
			want: false,
		},
		{
			name:    "arbitrary config key",
			content: "dns:\n  enable: true\n",
			want:    false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := IsTrivialYAML(tc.content); got != tc.want {
				t.Fatalf("IsTrivialYAML() = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestListPatchApply(t *testing.T) {
	t.Run("rules delete exact string and prepend/append", func(t *testing.T) {
		root := map[string]any{
			"rules": []any{
				"DOMAIN,keep.com,DIRECT",
				"DOMAIN,drop.com,Proxy",
			},
		}
		patch := ListPatch{
			Prepend: []any{"DOMAIN,first.com,DIRECT"},
			Append:  []any{"MATCH,Proxy"},
			Delete:  []string{"DOMAIN,drop.com,Proxy"},
		}
		if err := patch.Apply(root, "rules"); err != nil {
			t.Fatalf("Apply rules failed: %v", err)
		}
		want := []any{
			"DOMAIN,first.com,DIRECT",
			"DOMAIN,keep.com,DIRECT",
			"MATCH,Proxy",
		}
		if !reflect.DeepEqual(root["rules"], want) {
			t.Fatalf("rules = %#v, want %#v", root["rules"], want)
		}
	})

	t.Run("proxies and proxy-groups delete by name field", func(t *testing.T) {
		root := map[string]any{
			"proxies": []any{
				map[string]any{"name": "HK-01", "type": "ss"},
				map[string]any{"name": "US-DROP", "type": "vmess"},
			},
			"proxy-groups": []any{
				map[string]any{"name": "Proxy", "type": "select"},
				map[string]any{"name": "DropGroup", "type": "url-test"},
			},
		}
		proxyPatch := ListPatch{
			Prepend: []any{map[string]any{"name": "JP-PRE", "type": "ss"}},
			Append:  []any{map[string]any{"name": "SG-APP", "type": "ss"}},
			Delete:  []string{"US-DROP"},
		}
		if err := proxyPatch.Apply(root, "proxies"); err != nil {
			t.Fatalf("Apply proxies failed: %v", err)
		}
		gotProxies := root["proxies"].([]any)
		if len(gotProxies) != 3 {
			t.Fatalf("expected 3 proxies, got %d: %#v", len(gotProxies), gotProxies)
		}
		if gotProxies[0].(map[string]any)["name"] != "JP-PRE" ||
			gotProxies[1].(map[string]any)["name"] != "HK-01" ||
			gotProxies[2].(map[string]any)["name"] != "SG-APP" {
			t.Fatalf("unexpected proxies order: %#v", gotProxies)
		}

		groupPatch := ListPatch{
			Append: []any{map[string]any{"name": "CustomGroup", "type": "select"}},
			Delete: []string{"DropGroup"},
		}
		if err := groupPatch.Apply(root, "proxy-groups"); err != nil {
			t.Fatalf("Apply proxy-groups failed: %v", err)
		}
		gotGroups := root["proxy-groups"].([]any)
		if len(gotGroups) != 2 {
			t.Fatalf("expected 2 groups, got %d: %#v", len(gotGroups), gotGroups)
		}
		if gotGroups[0].(map[string]any)["name"] != "Proxy" ||
			gotGroups[1].(map[string]any)["name"] != "CustomGroup" {
			t.Fatalf("unexpected groups: %#v", gotGroups)
		}
	})

	t.Run("non-list existing field errors", func(t *testing.T) {
		root := map[string]any{"rules": "not-a-list"}
		patch := ListPatch{Append: []any{"MATCH,DIRECT"}}
		if err := patch.Apply(root, "rules"); err == nil {
			t.Fatal("expected error for non-list target")
		}
	})
}

func TestApplyMergePreservesCaseAndSpecialLists(t *testing.T) {
	base := map[string]any{
		"Mixed-Port": 7890,
		"DNS": map[string]any{
			"Enable":     true,
			"Nameserver": []any{"1.1.1.1"},
			"Fake-IP-Filter": []any{
				"*.lan",
			},
		},
		"rules": []any{"DOMAIN,base.com,Proxy"},
		"proxies": []any{
			map[string]any{"name": "BaseNode", "type": "ss"},
		},
		"proxy-groups": []any{
			map[string]any{"name": "GLOBAL", "type": "select"},
		},
	}

	overlay := map[string]any{
		"DNS": map[string]any{
			"Listen": "0.0.0.0:1053",
		},
		"Rule-Set":             map[string]any{"Custom": "enabled"},
		"prepend-rules":        []any{"DOMAIN,pre.com,DIRECT"},
		"append-rules":         []any{"MATCH,DIRECT"},
		"prepend-proxies":      []any{map[string]any{"name": "PreNode", "type": "trojan"}},
		"append-proxies":       []any{map[string]any{"name": "AppNode", "type": "ss"}},
		"prepend-proxy-groups": []any{map[string]any{"name": "PreGroup", "type": "select"}},
		"append-proxy-groups":  []any{map[string]any{"name": "AppGroup", "type": "url-test"}},
	}

	merged := ApplyMerge(base, overlay)

	if _, exists := merged["Mixed-Port"]; !exists {
		t.Fatal("expected Mixed-Port casing to be preserved")
	}
	if _, exists := merged["mixed-port"]; exists {
		t.Fatal("unexpected lowercased mixed-port key")
	}
	if _, exists := merged["Rule-Set"]; !exists {
		t.Fatal("expected Rule-Set casing to be preserved")
	}

	dnsMap := merged["DNS"].(map[string]any)
	if dnsMap["Enable"] != true || dnsMap["Listen"] != "0.0.0.0:1053" {
		t.Fatalf("unexpected merged DNS map: %#v", dnsMap)
	}

	for _, forbidden := range []string{
		"prepend-rules", "append-rules",
		"prepend-proxies", "append-proxies",
		"prepend-proxy-groups", "append-proxy-groups",
	} {
		if _, exists := merged[forbidden]; exists {
			t.Fatalf("special key %q should not remain in merged output", forbidden)
		}
	}

	wantRules := []any{"DOMAIN,pre.com,DIRECT", "DOMAIN,base.com,Proxy", "MATCH,DIRECT"}
	if !reflect.DeepEqual(merged["rules"], wantRules) {
		t.Fatalf("rules = %#v, want %#v", merged["rules"], wantRules)
	}
	if len(merged["proxies"].([]any)) != 3 {
		t.Fatalf("expected 3 proxies, got %#v", merged["proxies"])
	}
	if len(merged["proxy-groups"].([]any)) != 3 {
		t.Fatalf("expected 3 proxy-groups, got %#v", merged["proxy-groups"])
	}

	// Ensure base was not mutated.
	if len(base["rules"].([]any)) != 1 {
		t.Fatalf("base rules mutated: %#v", base["rules"])
	}
	if _, mutated := base["DNS"].(map[string]any)["Listen"]; mutated {
		t.Fatal("base DNS map mutated")
	}
}

func TestBuildRuntimeConfigPipelineAndControlPlane(t *testing.T) {
	dir := t.TempDir()

	writeTestFile(t, filepath.Join(dir, "sub.yaml"), `mixed-port: 9999
external-controller: 127.0.0.1:9090
log-level: debug
secret: old-secret
profile:
  store-fake-ip: true
CustomTopKey: KeepMe
proxies:
  - name: NodeA
    type: ss
    server: 1.2.3.4
    port: 443
  - name: NodeDrop
    type: ss
    server: 5.6.7.8
    port: 443
proxy-groups:
  - name: Proxy
    type: select
    proxies:
      - NodeA
rules:
  - DOMAIN,drop.example,Proxy
  - DOMAIN,keep.example,Proxy
`)

	writeTestFile(t, filepath.Join(dir, "rules1.yaml"), `prepend:
  - DOMAIN,patch-pre.example,DIRECT
delete:
  - DOMAIN,drop.example,Proxy
`)
	writeTestFile(t, filepath.Join(dir, "proxies1.yaml"), `append:
  - name: NodeApp
    type: trojan
    server: 9.9.9.9
    port: 443
delete:
  - NodeDrop
`)
	writeTestFile(t, filepath.Join(dir, "groups1.yaml"), `append:
  - name: ExtraGroup
    type: url-test
    proxies:
      - NodeA
`)
	writeTestFile(t, filepath.Join(dir, "Merge.yaml"), `prepend-rules:
  - DOMAIN,global-merge.example,DIRECT
DNS:
  Enable: true
`)
	writeTestFile(t, filepath.Join(dir, "prof-merge.yaml"), `append-rules:
  - MATCH,Proxy
DNS:
  Listen: 127.0.0.1:5353
`)
	// Trivial Script.js should not block or warn.
	writeTestFile(t, filepath.Join(dir, "Script.js"), "// default\r\nfunction main(config, profileName) {\r\n  return config;\r\n}\r\n")

	cfg := &config.Config{
		Core: config.CoreConfig{
			MixedPort: 7897,
			LogLevel:  "warning",
		},
		API: config.APIConfig{
			Socket: "/tmp/cc-unit.sock",
			Secret: "",
		},
	}
	prof := &config.Profile{
		Name: "main",
		File: "sub.yaml",
		Option: config.ProfileOption{
			Rules:   "rules1",
			Proxies: "proxies1.yaml",
			Groups:  "groups1",
			Merge:   "prof-merge",
		},
	}

	out, warnings, err := BuildRuntimeConfig(cfg, prof, Options{ProfilesDir: dir})
	if err != nil {
		t.Fatalf("BuildRuntimeConfig failed: %v", err)
	}
	if len(warnings) != 0 {
		t.Fatalf("expected no warnings, got %v", warnings)
	}

	var parsed map[string]any
	if err := yaml.Unmarshal(out, &parsed); err != nil {
		t.Fatalf("unmarshal output failed: %v", err)
	}

	if parsed["mixed-port"] != 7897 {
		t.Fatalf("mixed-port = %v, want 7897", parsed["mixed-port"])
	}
	if parsed["external-controller"] != "" {
		t.Fatalf("external-controller = %v, want empty string", parsed["external-controller"])
	}
	if parsed["external-controller-unix"] != "/tmp/cc-unit.sock" {
		t.Fatalf("external-controller-unix = %v", parsed["external-controller-unix"])
	}
	if parsed["log-level"] != "warning" {
		t.Fatalf("log-level = %v, want warning", parsed["log-level"])
	}
	// Secret was empty in cfg, so must not overwrite with empty string.
	if parsed["secret"] != "old-secret" {
		t.Fatalf("secret = %v, want old-secret (unchanged when cfg.API.Secret is empty)", parsed["secret"])
	}
	if _, ok := parsed["CustomTopKey"]; !ok {
		t.Fatal("CustomTopKey case not preserved")
	}

	profileSec := parsed["profile"].(map[string]any)
	if profileSec["store-selected"] != true || profileSec["store-fake-ip"] != true {
		t.Fatalf("unexpected profile section: %#v", profileSec)
	}

	dnsSec := parsed["DNS"].(map[string]any)
	if dnsSec["Enable"] != true || dnsSec["Listen"] != "127.0.0.1:5353" {
		t.Fatalf("unexpected DNS section: %#v", dnsSec)
	}

	wantRules := []any{
		"DOMAIN,global-merge.example,DIRECT",
		"DOMAIN,patch-pre.example,DIRECT",
		"DOMAIN,keep.example,Proxy",
		"MATCH,Proxy",
	}
	if !reflect.DeepEqual(parsed["rules"], wantRules) {
		t.Fatalf("rules = %#v, want %#v", parsed["rules"], wantRules)
	}

	// Now test non-empty secret injection.
	cfg.API.Secret = "new-secret"
	out2, _, err := BuildRuntimeConfig(cfg, prof, Options{ProfilesDir: dir})
	if err != nil {
		t.Fatalf("BuildRuntimeConfig with secret failed: %v", err)
	}
	var parsed2 map[string]any
	if err := yaml.Unmarshal(out2, &parsed2); err != nil {
		t.Fatalf("unmarshal out2 failed: %v", err)
	}
	if parsed2["secret"] != "new-secret" {
		t.Fatalf("secret = %v, want new-secret", parsed2["secret"])
	}
}

func TestBuildRuntimeConfigScriptDetection(t *testing.T) {
	dir := t.TempDir()
	writeTestFile(t, filepath.Join(dir, "base.yaml"), "proxies: []\n")
	writeTestFile(t, filepath.Join(dir, "Script.js"), "function main(config, profileName) { config.foo = 1; return config; }\n")
	writeTestFile(t, filepath.Join(dir, "custom.js"), "function main(config, profileName) { config.bar = 2; return config; }\n")

	cfg := &config.Config{
		Core: config.CoreConfig{MixedPort: 7897, LogLevel: "info"},
		API:  config.APIConfig{Socket: "/tmp/cc-script.sock"},
	}
	prof := &config.Profile{
		Name:   "test",
		File:   "base.yaml",
		Option: config.ProfileOption{Script: "custom"},
	}

	_, _, err := BuildRuntimeConfig(cfg, prof, Options{ProfilesDir: dir, IgnoreScript: false})
	if err == nil {
		t.Fatal("expected error for non-trivial scripts when IgnoreScript is false")
	}
	msg := err.Error()
	if !strings.Contains(msg, "Script.js") || !strings.Contains(msg, "custom.js") {
		t.Fatalf("error %q should name offending scripts", msg)
	}
	if !strings.Contains(msg, "merge.yaml") || !strings.Contains(msg, "--ignore-script") {
		t.Fatalf("error %q should advise merge.yaml and --ignore-script", msg)
	}

	out, warnings, err := BuildRuntimeConfig(cfg, prof, Options{ProfilesDir: dir, IgnoreScript: true})
	if err != nil {
		t.Fatalf("expected success when IgnoreScript=true, got %v", err)
	}
	if len(out) == 0 {
		t.Fatal("expected non-empty output")
	}
	if len(warnings) != 2 {
		t.Fatalf("expected 2 warnings, got %d: %v", len(warnings), warnings)
	}
}

func TestWriteRuntimeConfigAtomicRollbackAndSiblings(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "runtime")
	target := filepath.Join(dir, "config.yaml")

	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, target, "original: true\n")
	siblings := []string{"cache.db", "Country.mmdb", "geoip.dat", "geosite.dat", "ASN.mmdb"}
	for _, s := range siblings {
		writeTestFile(t, filepath.Join(dir, s), "keep-"+s)
	}

	// Failing validator must remove .tmp and preserve original target + siblings.
	valErr := errors.New("syntax error")
	err := WriteRuntimeConfigAtomic(target, []byte("broken: [\n"), func(tmpPath string) error {
		if !strings.HasSuffix(tmpPath, ".tmp") {
			t.Fatalf("expected .tmp path passed to validator, got %s", tmpPath)
		}
		return valErr
	})
	if !errors.Is(err, valErr) {
		t.Fatalf("expected wrapped validator error, got %v", err)
	}
	if _, statErr := os.Stat(target + ".tmp"); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatalf("expected .tmp to be cleaned up, stat err=%v", statErr)
	}
	got, err := os.ReadFile(target)
	if err != nil || string(got) != "original: true\n" {
		t.Fatalf("original config corrupted after rollback: %q, err=%v", string(got), err)
	}

	// Passing validator atomically replaces target and preserves sibling files.
	if err := WriteRuntimeConfigAtomic(target, []byte("updated: true\n"), func(tmpPath string) error {
		return nil
	}); err != nil {
		t.Fatalf("WriteRuntimeConfigAtomic failed: %v", err)
	}
	got, err = os.ReadFile(target)
	if err != nil || string(got) != "updated: true\n" {
		t.Fatalf("updated config = %q, err=%v", string(got), err)
	}
	info, err := os.Stat(target)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("mode = %o, want 0600", info.Mode().Perm())
	}

	for _, s := range siblings {
		data, err := os.ReadFile(filepath.Join(dir, s))
		if err != nil || string(data) != "keep-"+s {
			t.Fatalf("sibling file %s modified or missing: %q, err=%v", s, string(data), err)
		}
	}
}

func writeTestFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}
