package migrate

import (
	"crypto/sha256"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"clashctl/internal/config"
	"gopkg.in/yaml.v3"
)

func TestDefaultClashVergeDir(t *testing.T) {
	dir, err := DefaultClashVergeDir()
	if err != nil {
		t.Fatalf("DefaultClashVergeDir() error = %v", err)
	}
	wantSuffix := filepath.Join("Library", "Application Support", "io.github.clash-verge-rev.clash-verge-rev")
	if !strings.HasSuffix(dir, wantSuffix) {
		t.Fatalf("DefaultClashVergeDir() = %q, want suffix %q", dir, wantSuffix)
	}
}

func TestFromClashVergeFixtureReadOnlyAndEnhancements(t *testing.T) {
	srcDir := t.TempDir()
	dstHome := t.TempDir()
	paths := config.PathsFromHome(dstHome)
	// Keep Unix socket path short for macOS sun_path (< 104 bytes).
	paths.SocketPath = "/tmp/cc-mig-fixture.sock"

	// Standard Clash Verge Rev layout uses srcDir/profiles/ for profile & enhance files.
	srcProfiles := filepath.Join(srcDir, "profiles")
	if err := os.MkdirAll(srcProfiles, 0o755); err != nil {
		t.Fatal(err)
	}

	writeFixture(t, filepath.Join(srcDir, "profiles.yaml"), `current: r_main
items:
  - uid: r_main
    type: remote
    name: "My / Provider: Main"
    file: r_main.yaml
    url: https://example.com/sub
    updated: 1700000000
    extra:
      upload: 100
      download: 200
      total: 1000
      expire: 1800000000
    option:
      update_interval: 1440
      merge: m_custom
      rules: r_custom
      proxies: p_custom
      groups: g_custom
      script: s_custom
  - uid: l_dup
    type: local
    name: "My / Provider: Main"
    file: l_dup.yaml
  - uid: m_custom
    type: merge
    name: custom-merge
    file: m_custom.yaml
  - uid: s_custom
    type: script
    name: custom-script
    file: s_custom.js
`)

	writeFixture(t, filepath.Join(srcProfiles, "r_main.yaml"), `mixed-port: 9999
CustomKey: KeepCase
proxies:
  - name: HK-01
    type: ss
    server: 1.1.1.1
    port: 443
proxy-groups:
  - name: Proxy
    type: select
    proxies:
      - HK-01
rules:
  - DOMAIN,base.example,Proxy
`)
	writeFixture(t, filepath.Join(srcProfiles, "l_dup.yaml"), `proxies:
  - name: LocalNode
    type: ss
    server: 2.2.2.2
    port: 443
`)
	writeFixture(t, filepath.Join(srcProfiles, "Merge.yaml"), `DNS:
  Enable: true
prepend-rules:
  - DOMAIN,global-merge.example,DIRECT
`)
	writeFixture(t, filepath.Join(srcProfiles, "m_custom.yaml"), `DNS:
  Listen: 127.0.0.1:5353
append-rules:
  - MATCH,Proxy
`)
	writeFixture(t, filepath.Join(srcProfiles, "r_custom.yaml"), `prepend:
  - DOMAIN,rule-patch.example,DIRECT
`)
	writeFixture(t, filepath.Join(srcProfiles, "p_custom.yaml"), `append:
  - name: ExtraNode
    type: trojan
    server: 3.3.3.3
    port: 443
`)
	writeFixture(t, filepath.Join(srcProfiles, "g_custom.yaml"), `append:
  - name: ExtraGroup
    type: url-test
    proxies:
      - HK-01
`)
	writeFixture(t, filepath.Join(srcProfiles, "Script.js"), `function main(config, profileName) {
  config.rules.push("MATCH,DIRECT");
  return config;
}
`)
	writeFixture(t, filepath.Join(srcProfiles, "s_custom.js"), `function main(config, profileName) {
  config.proxies.push({ name: "js" });
  return config;
}
`)

	writeFixture(t, filepath.Join(srcDir, "verge.yaml"), `verge_mixed_port: 8899
system_proxy_bypass: "127.0.0.1, localhost\n*.internal.local"
`)

	dataFiles := []string{"cache.db", "Country.mmdb", "geoip.dat", "geosite.dat", "ASN.mmdb"}
	for _, df := range dataFiles {
		writeFixture(t, filepath.Join(srcDir, df), "data-"+df)
	}

	// Snapshot source tree and make it read-only to guarantee zero writes to SourceDir.
	beforeSnap := snapshotTree(t, srcDir)
	setTreeReadOnly(t, srcDir, true)
	t.Cleanup(func() {
		setTreeReadOnly(t, srcDir, false)
	})

	// Without IgnoreScript, non-trivial JS scripts must abort cleanly without touching SourceDir or writing ConfigFile.
	if _, err := FromClashVerge(Options{
		SourceDir: srcDir,
		Paths:     paths,
	}); err == nil || !strings.Contains(err.Error(), "Script.js") || !strings.Contains(err.Error(), "s_custom") || !strings.Contains(err.Error(), "--ignore-script") {
		t.Fatalf("expected non-trivial script rejection error mentioning Script.js, s_custom, and --ignore-script, got %v", err)
	}
	if _, statErr := os.Stat(paths.ConfigFile); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatalf("expected ConfigFile not to exist after script rejection, stat err=%v", statErr)
	}

	validatorCalled := false
	report, err := FromClashVerge(Options{
		SourceDir:    srcDir,
		Paths:        paths,
		IgnoreScript: true,
		Validator: func(tmpPath string) error {
			validatorCalled = true
			if !strings.HasSuffix(tmpPath, ".tmp") {
				t.Fatalf("validator received %q, expected .tmp", tmpPath)
			}
			return nil
		},
	})
	if err != nil {
		t.Fatalf("FromClashVerge failed: %v", err)
	}
	if !validatorCalled {
		t.Fatal("expected Validator to be called")
	}

	// Verify SourceDir remained completely untouched.
	afterSnap := snapshotTree(t, srcDir)
	if !reflect.DeepEqual(beforeSnap, afterSnap) {
		t.Fatalf("SourceDir was modified! before=%v after=%v", beforeSnap, afterSnap)
	}

	if report.MigratedProfiles != 2 {
		t.Fatalf("MigratedProfiles = %d, want 2", report.MigratedProfiles)
	}
	if report.CurrentProfile != "My-Provider-Main" {
		t.Fatalf("CurrentProfile = %q, want %q", report.CurrentProfile, "My-Provider-Main")
	}
	if report.MixedPort != 8899 {
		t.Fatalf("MixedPort = %d, want 8899", report.MixedPort)
	}
	if !reflect.DeepEqual(report.CopiedDataFiles, dataFiles) {
		t.Fatalf("CopiedDataFiles = %v, want %v", report.CopiedDataFiles, dataFiles)
	}
	// Expect warnings for both global Script.js and per-profile s_custom script.
	if len(report.Warnings) != 2 {
		t.Fatalf("expected 2 script warnings, got %d: %v", len(report.Warnings), report.Warnings)
	}

	// Verify migrated config.yaml.
	loadedCfg, err := config.LoadConfig(paths.ConfigFile)
	if err != nil {
		t.Fatalf("LoadConfig failed: %v", err)
	}
	if loadedCfg.Core.MixedPort != 8899 {
		t.Fatalf("loaded MixedPort = %d, want 8899", loadedCfg.Core.MixedPort)
	}
	wantBypass := []string{"127.0.0.1", "localhost", "*.internal.local"}
	if !reflect.DeepEqual(loadedCfg.Proxy.Bypass, wantBypass) {
		t.Fatalf("loaded Bypass = %v, want %v", loadedCfg.Proxy.Bypass, wantBypass)
	}

	// Verify migrated profiles.yaml.
	loadedProfs, err := config.LoadProfiles(paths.ProfilesFile)
	if err != nil {
		t.Fatalf("LoadProfiles failed: %v", err)
	}
	if loadedProfs.Current != "My-Provider-Main" {
		t.Fatalf("profiles Current = %q", loadedProfs.Current)
	}
	if len(loadedProfs.Profiles) != 2 {
		t.Fatalf("profiles len = %d, want 2", len(loadedProfs.Profiles))
	}
	if loadedProfs.Profiles[1].Name != "My-Provider-Main-2" || loadedProfs.Profiles[1].File != "My-Provider-Main-2.yaml" {
		t.Fatalf("unexpected deduplicated second profile: %+v", loadedProfs.Profiles[1])
	}

	// Verify copied data files in RuntimeDir.
	for _, df := range dataFiles {
		b, err := os.ReadFile(filepath.Join(paths.RuntimeDir, df))
		if err != nil || string(b) != "data-"+df {
			t.Fatalf("copied data file %s = %q, err=%v", df, string(b), err)
		}
	}

	// Verify runtime/config.yaml merged enhancements & forced control plane.
	rtBytes, err := os.ReadFile(paths.RuntimeConfig)
	if err != nil {
		t.Fatalf("read runtime config: %v", err)
	}
	var rt map[string]any
	if err := yaml.Unmarshal(rtBytes, &rt); err != nil {
		t.Fatalf("unmarshal runtime config: %v", err)
	}
	if rt["mixed-port"] != 8899 {
		t.Fatalf("runtime mixed-port = %v, want 8899", rt["mixed-port"])
	}
	if rt["external-controller-unix"] != paths.SocketPath {
		t.Fatalf("runtime external-controller-unix = %v, want %s", rt["external-controller-unix"], paths.SocketPath)
	}
	if _, ok := rt["CustomKey"]; !ok {
		t.Fatal("CustomKey casing lost in runtime config")
	}
	wantRules := []any{
		"DOMAIN,global-merge.example,DIRECT",
		"DOMAIN,rule-patch.example,DIRECT",
		"DOMAIN,base.example,Proxy",
		"MATCH,Proxy",
	}
	if !reflect.DeepEqual(rt["rules"], wantRules) {
		t.Fatalf("runtime rules = %#v, want %#v", rt["rules"], wantRules)
	}
	profileSec := rt["profile"].(map[string]any)
	if profileSec["store-selected"] != true {
		t.Fatalf("expected profile.store-selected=true, got %#v", profileSec)
	}
}

func TestFromClashVergeProfilesKeyFlatAndValidatorRollback(t *testing.T) {
	srcDir := t.TempDir()
	dstHome := t.TempDir()
	paths := config.PathsFromHome(dstHome)
	paths.SocketPath = "/tmp/cc-mig-flat.sock"

	// Use "profiles:" key instead of "items:" and flat files directly in srcDir.
	writeFixture(t, filepath.Join(srcDir, "profiles.yaml"), `current: p1
profiles:
  - uid: p1
    type: local
    name: Home
    file: p1.yaml
`)
	writeFixture(t, filepath.Join(srcDir, "p1.yaml"), `proxies:
  - name: DirectNode
    type: direct
rules:
  - MATCH,DIRECT
`)
	// Trivial Script.js should produce zero warnings.
	writeFixture(t, filepath.Join(srcDir, "Script.js"), "// default\nfunction main(config, profileName) {\n  return config;\n}\n")
	writeFixture(t, filepath.Join(srcDir, "verge.yaml"), `system_proxy_bypass:
  - 127.0.0.1
  - localhost
`)

	report, err := FromClashVerge(Options{
		SourceDir: srcDir,
		Paths:     paths,
	})
	if err != nil {
		t.Fatalf("FromClashVerge failed: %v", err)
	}
	if report.MigratedProfiles != 1 || report.CurrentProfile != "Home" {
		t.Fatalf("unexpected report: %+v", report)
	}
	if report.MixedPort != 7897 {
		t.Fatalf("MixedPort = %d, want default 7897", report.MixedPort)
	}
	if len(report.Warnings) != 0 {
		t.Fatalf("expected 0 warnings for trivial Script.js, got %v", report.Warnings)
	}

	cfg, err := config.LoadConfig(paths.ConfigFile)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(cfg.Proxy.Bypass, []string{"127.0.0.1", "localhost"}) {
		t.Fatalf("Bypass = %v", cfg.Proxy.Bypass)
	}

	// Failing validator must fail migration without writing RuntimeConfig.
	dstHome2 := t.TempDir()
	paths2 := config.PathsFromHome(dstHome2)
	paths2.SocketPath = "/tmp/cc-mig-fail.sock"
	valErr := errors.New("mihomo -t failed")
	_, err = FromClashVerge(Options{
		SourceDir: srcDir,
		Paths:     paths2,
		Validator: func(tmpPath string) error {
			return valErr
		},
	})
	if !errors.Is(err, valErr) {
		t.Fatalf("expected validator error, got %v", err)
	}
	if _, statErr := os.Stat(paths2.RuntimeConfig); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatalf("expected RuntimeConfig not to exist after validator failure, stat err=%v", statErr)
	}
}

func writeFixture(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("write fixture %s: %v", path, err)
	}
}

func snapshotTree(t *testing.T, root string) map[string][32]byte {
	t.Helper()
	snap := make(map[string][32]byte)
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		snap[rel] = sha256.Sum256(data)
		return nil
	})
	if err != nil {
		t.Fatalf("snapshotTree(%s): %v", root, err)
	}
	return snap
}

func setTreeReadOnly(t *testing.T, root string, readOnly bool) {
	t.Helper()
	var dirs []string
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			dirs = append(dirs, path)
			return nil
		}
		mode := fs.FileMode(0o644)
		if readOnly {
			mode = 0o444
		}
		return os.Chmod(path, mode)
	})
	if err != nil {
		t.Fatalf("setTreeReadOnly files: %v", err)
	}
	// Apply directory permissions bottom-up when locking, top-down when unlocking.
	if readOnly {
		for i := len(dirs) - 1; i >= 0; i-- {
			if err := os.Chmod(dirs[i], 0o555); err != nil {
				t.Fatalf("chmod dir %s: %v", dirs[i], err)
			}
		}
		return
	}
	for _, d := range dirs {
		if err := os.Chmod(d, 0o755); err != nil {
			t.Fatalf("chmod dir %s: %v", d, err)
		}
	}
}
