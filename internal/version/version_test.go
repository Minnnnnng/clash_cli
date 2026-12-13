package version

import (
	"runtime"
	"runtime/debug"
	"testing"
)

func TestResolveVersionInfo(t *testing.T) {
	t.Run("injected clean release tag", func(t *testing.T) {
		info := resolve("v1.0.0", "1234567890abcdef", "2026-12-13T00:00:00Z", nil)
		if info.Version != "v1.0.0" {
			t.Fatalf("expected v1.0.0, got %q", info.Version)
		}
		if info.Short() != "v1.0.0" {
			t.Fatalf("expected Short() v1.0.0, got %q", info.Short())
		}
		if info.Commit != "1234567" {
			t.Fatalf("expected 7-char commit 1234567, got %q", info.Commit)
		}
		if info.BuildDate != "2026-12-13T00:00:00Z" {
			t.Fatalf("unexpected build date %q", info.BuildDate)
		}
		if info.Dirty {
			t.Fatalf("expected Dirty=false")
		}
		if info.GoVersion != runtime.Version() {
			t.Fatalf("unexpected GoVersion %q", info.GoVersion)
		}
		if info.Platform != runtime.GOOS+"/"+runtime.GOARCH {
			t.Fatalf("unexpected Platform %q", info.Platform)
		}
	})

	t.Run("injected dirty tag", func(t *testing.T) {
		info := resolve("v1.0.0-1-gabcdef0-dirty", "abcdef0", "2026-12-13T01:00:00Z", nil)
		if !info.Dirty {
			t.Fatalf("expected Dirty=true")
		}
		if info.Version != "v1.0.0-1-gabcdef0-dirty" {
			t.Fatalf("unexpected version %q", info.Version)
		}
	})

	t.Run("plain go build fallback from BuildInfo clean", func(t *testing.T) {
		bi := &debug.BuildInfo{
			Settings: []debug.BuildSetting{
				{Key: "vcs.revision", Value: "fedcba9876543210"},
				{Key: "vcs.time", Value: "2026-12-13T02:00:00Z"},
				{Key: "vcs.modified", Value: "false"},
			},
		}
		info := resolve("dev", "", "", bi)
		if info.Version != "dev+fedcba9" {
			t.Fatalf("expected dev+fedcba9, got %q", info.Version)
		}
		if info.Commit != "fedcba9" {
			t.Fatalf("expected commit fedcba9, got %q", info.Commit)
		}
		if info.BuildDate != "2026-12-13T02:00:00Z" {
			t.Fatalf("unexpected BuildDate %q", info.BuildDate)
		}
		if info.Dirty {
			t.Fatalf("expected Dirty=false")
		}
	})

	t.Run("plain go build fallback from BuildInfo dirty", func(t *testing.T) {
		bi := &debug.BuildInfo{
			Settings: []debug.BuildSetting{
				{Key: "vcs.revision", Value: "abcdef123456"},
				{Key: "vcs.modified", Value: "true"},
			},
		}
		info := resolve("dev", "", "", bi)
		if info.Version != "dev+abcdef1-dirty" {
			t.Fatalf("expected dev+abcdef1-dirty, got %q", info.Version)
		}
		if !info.Dirty {
			t.Fatalf("expected Dirty=true")
		}
	})

	t.Run("no ldflags and no BuildInfo", func(t *testing.T) {
		info := resolve("dev", "", "", nil)
		if info.Version != "dev" || info.Commit != "unknown" || info.BuildDate != "unknown" || info.Dirty {
			t.Fatalf("unexpected empty fallback: %+v", info)
		}
	})
}
