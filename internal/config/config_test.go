package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestExpandPath(t *testing.T) {
	home, err := os.UserHomeDir()
	if err != nil {
		t.Fatalf("UserHomeDir: %v", err)
	}
	got, err := ExpandPath("~/foo/bar")
	if err != nil {
		t.Fatalf("ExpandPath: %v", err)
	}
	want := filepath.Join(home, "foo", "bar")
	if got != want {
		t.Fatalf("got %q, want %q", got, want)
	}

	gotHome, err := ExpandPath("~")
	if err != nil {
		t.Fatalf("ExpandPath(~): %v", err)
	}
	if gotHome != filepath.Clean(home) {
		t.Fatalf("got %q, want %q", gotHome, filepath.Clean(home))
	}
}

func TestValidateSocketPath(t *testing.T) {
	okPath := "/" + strings.Repeat("a", 102)
	if len(okPath) != 103 {
		t.Fatalf("unexpected len %d", len(okPath))
	}
	if err := ValidateSocketPath(okPath); err != nil {
		t.Fatalf("expected 103-byte path to pass, got: %v", err)
	}

	tooLong := "/" + strings.Repeat("a", 103)
	if len(tooLong) != 104 {
		t.Fatalf("unexpected len %d", len(tooLong))
	}
	if err := ValidateSocketPath(tooLong); err == nil {
		t.Fatalf("expected 104-byte path to fail")
	}

	if err := ValidateSocketPath("~/.local/state/clashctl/mihomo.sock"); err == nil {
		t.Fatalf("expected unexpanded tilde socket path to fail")
	}
}

func TestConfigRoundTrip(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config.yaml")

	def, err := LoadConfig(cfgPath)
	if err != nil {
		t.Fatalf("LoadConfig(non-existent): %v", err)
	}
	if def.Core.MixedPort != 7897 {
		t.Fatalf("default MixedPort = %d, want 7897", def.Core.MixedPort)
	}

	def.Core.MixedPort = 7899
	def.API.Secret = "mysecret"
	def.Proxy.Socks = false
	if err := SaveConfig(cfgPath, def); err != nil {
		t.Fatalf("SaveConfig: %v", err)
	}
	if info, err := os.Stat(cfgPath); err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("config.yaml perm = %v, err=%v; want 0600", info.Mode().Perm(), err)
	}

	loaded, err := LoadConfig(cfgPath)
	if err != nil {
		t.Fatalf("LoadConfig(saved): %v", err)
	}
	if loaded.Core.MixedPort != 7899 || loaded.API.Secret != "mysecret" || loaded.Proxy.Socks {
		t.Fatalf("round-trip mismatch: %+v", loaded)
	}
}

func TestProfilesRoundTrip(t *testing.T) {
	dir := t.TempDir()
	pPath := filepath.Join(dir, "profiles.yaml")

	pf := &ProfilesFile{
		Current: "main",
		Profiles: []Profile{
			{
				Name:    "main",
				UID:     "r123",
				Type:    "remote",
				URL:     "https://example.com/sub",
				File:    "main.yaml",
				Updated: 1733800000,
				Extra: ProfileExtra{
					Upload:   100,
					Download: 200,
					Total:    1000,
					Expire:   1800000000,
				},
				Option: ProfileOption{
					UpdateInterval: 1440,
					Merge:          "merge.yaml",
				},
			},
		},
	}
	if err := SaveProfiles(pPath, pf); err != nil {
		t.Fatalf("SaveProfiles: %v", err)
	}
	if info, err := os.Stat(pPath); err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("profiles.yaml perm = %v, err=%v; want 0600", info.Mode().Perm(), err)
	}

	loaded, err := LoadProfiles(pPath)
	if err != nil {
		t.Fatalf("LoadProfiles: %v", err)
	}
	cur, err := loaded.CurrentProfile()
	if err != nil {
		t.Fatalf("CurrentProfile: %v", err)
	}
	if cur.UID != "r123" || cur.Extra.Total != 1000 || cur.Option.Merge != "merge.yaml" {
		t.Fatalf("profile mismatch: %+v", cur)
	}
}

func TestResolveBinary(t *testing.T) {
	dir := t.TempDir()
	binPath := filepath.Join(dir, "mihomo")
	if err := os.WriteFile(binPath, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	got, err := ResolveBinary(binPath)
	if err != nil {
		t.Fatalf("ResolveBinary: %v", err)
	}
	if got != binPath {
		t.Fatalf("got %q, want %q", got, binPath)
	}

	nonExec := filepath.Join(dir, "not-exec")
	if err := os.WriteFile(nonExec, []byte("data"), 0o644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	if _, err := ResolveBinary(nonExec); err == nil {
		t.Fatalf("expected error for non-executable file")
	}
}

func TestEnsureDirs(t *testing.T) {
	home := t.TempDir()
	p := PathsFromHome(home)
	if err := EnsureDirs(p); err != nil {
		t.Fatalf("EnsureDirs: %v", err)
	}
	for _, dir := range []string{p.ConfigDir, p.StateDir} {
		info, err := os.Stat(dir)
		if err != nil {
			t.Fatalf("Stat %s: %v", dir, err)
		}
		if info.Mode().Perm() != 0o700 {
			t.Fatalf("%s perm = %o, want 700", dir, info.Mode().Perm())
		}
	}
}

func TestPlistPathForLabel(t *testing.T) {
	p := PathsFromHome("/Users/alice")
	if got := p.PlistPathForLabel(""); got != p.PlistPath {
		t.Fatalf("empty label = %q, want %q", got, p.PlistPath)
	}
	if got := p.PlistPathForLabel("  "); got != p.PlistPath {
		t.Fatalf("blank label = %q, want %q", got, p.PlistPath)
	}
	want := "/Users/alice/Library/LaunchAgents/com.example.clash.plist"
	if got := p.PlistPathForLabel(" com.example.clash "); got != want {
		t.Fatalf("custom label = %q, want %q", got, want)
	}
}

func TestAutonomyConfigDefaultsCompatAndValidation(t *testing.T) {
	home, err := os.MkdirTemp("/tmp", "cc-cfg-*")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(home) })
	paths := PathsFromHome(home)
	if !strings.HasSuffix(paths.AutonomyStateFile, filepath.Join("state", "clashctl", "autonomy.json")) {
		t.Fatalf("unexpected AutonomyStateFile: %q", paths.AutonomyStateFile)
	}
	if !strings.HasSuffix(paths.AutonomyLog, filepath.Join("logs", "autonomy.log")) {
		t.Fatalf("unexpected AutonomyLog: %q", paths.AutonomyLog)
	}

	def := DefaultConfigWithPaths(paths)
	if !def.Proxy.Guard || def.Proxy.GuardIntervalSec != 30 {
		t.Fatalf("unexpected Proxy guard defaults: %+v", def.Proxy)
	}
	if !def.Subscription.AutoUpdate || def.Subscription.UpdateIntervalMin != 1440 ||
		def.Subscription.GeoAutoUpdate || def.Subscription.GeoUpdateIntervalHours != 168 {
		t.Fatalf("unexpected Subscription autonomy defaults: %+v", def.Subscription)
	}

	// Simulate loading a v1.0.0 config.yaml missing v1.1 keys.
	legacyYAML := "core:\n  mixed_port: 7897\nproxy:\n  enabled: true\nsubscription:\n  proxy_mode: auto\n"
	if err := os.MkdirAll(filepath.Dir(paths.ConfigFile), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(paths.ConfigFile, []byte(legacyYAML), 0o600); err != nil {
		t.Fatal(err)
	}
	loaded, err := LoadConfigWithPaths(paths.ConfigFile, paths)
	if err != nil {
		t.Fatalf("LoadConfigWithPaths(legacy): %v", err)
	}
	if !loaded.Proxy.Guard || loaded.Proxy.GuardIntervalSec != 30 ||
		!loaded.Subscription.AutoUpdate || loaded.Subscription.UpdateIntervalMin != 1440 ||
		loaded.Subscription.GeoAutoUpdate || loaded.Subscription.GeoUpdateIntervalHours != 168 {
		t.Fatalf("legacy config should inherit v1.1 defaults: %+v", loaded)
	}

	// Out-of-range checks
	bad := DefaultConfigWithPaths(paths)
	bad.Proxy.GuardIntervalSec = 2
	if err := bad.NormalizeAndValidate(); err == nil {
		t.Fatal("expected error for guard_interval_sec=2")
	}

	bad = DefaultConfigWithPaths(paths)
	bad.Subscription.UpdateIntervalMin = 5
	if err := bad.NormalizeAndValidate(); err == nil {
		t.Fatal("expected error for update_interval_min=5")
	}
	bad.Subscription.UpdateIntervalMin = 0 // 0 disables global fallback cleanly
	if err := bad.NormalizeAndValidate(); err != nil {
		t.Fatalf("expected update_interval_min=0 to be valid, got %v", err)
	}

	bad = DefaultConfigWithPaths(paths)
	bad.Subscription.GeoUpdateIntervalHours = 800
	if err := bad.NormalizeAndValidate(); err == nil {
		t.Fatal("expected error for geo_update_interval_hours=800")
	}
}

func TestProfileEffectiveUpdateIntervalMin(t *testing.T) {
	subCfg := SubscriptionConfig{AutoUpdate: true, UpdateIntervalMin: 1440}
	local := Profile{Name: "loc", Type: "local"}
	if min, src, ok := local.EffectiveUpdateIntervalMin(subCfg); ok || src != "local" || min != 0 {
		t.Fatalf("local got (%d, %q, %v)", min, src, ok)
	}

	remoteDefault := Profile{Name: "r1", Type: "remote", URL: "https://example.com"}
	if min, src, ok := remoteDefault.EffectiveUpdateIntervalMin(subCfg); !ok || src != "default" || min != 1440 {
		t.Fatalf("default got (%d, %q, %v)", min, src, ok)
	}

	remoteOverride := Profile{Name: "r2", Type: "remote", URL: "https://example.com", Option: ProfileOption{UpdateInterval: 60}}
	if min, src, ok := remoteOverride.EffectiveUpdateIntervalMin(subCfg); !ok || src != "profile" || min != 60 {
		t.Fatalf("override got (%d, %q, %v)", min, src, ok)
	}

	remoteOff := Profile{Name: "r3", Type: "remote", URL: "https://example.com", Option: ProfileOption{UpdateInterval: -1}}
	if min, src, ok := remoteOff.EffectiveUpdateIntervalMin(subCfg); ok || src != "off" || min != 0 {
		t.Fatalf("off got (%d, %q, %v)", min, src, ok)
	}

	subCfgOff := SubscriptionConfig{AutoUpdate: false, UpdateIntervalMin: 1440}
	if min, src, ok := remoteOverride.EffectiveUpdateIntervalMin(subCfgOff); ok || src != "global-off" || min != 0 {
		t.Fatalf("global-off got (%d, %q, %v)", min, src, ok)
	}

	subCfgNoDefault := SubscriptionConfig{AutoUpdate: true, UpdateIntervalMin: 0}
	if min, src, ok := remoteDefault.EffectiveUpdateIntervalMin(subCfgNoDefault); ok || src != "off" || min != 0 {
		t.Fatalf("no-default got (%d, %q, %v)", min, src, ok)
	}

	for _, valid := range []int{-1, 0, 15, 1440, 43200} {
		if err := ValidateProfileIntervalMin(valid); err != nil {
			t.Fatalf("ValidateProfileIntervalMin(%d) failed: %v", valid, err)
		}
	}
	for _, invalid := range []int{-2, 1, 14, 43201} {
		if err := ValidateProfileIntervalMin(invalid); err == nil {
			t.Fatalf("ValidateProfileIntervalMin(%d) should fail", invalid)
		}
	}
}
