package config

import (
	"strings"
	"testing"
)

func TestSchemaSetFieldAndAtomicRollback(t *testing.T) {
	paths := PathsFromHome("/tmp/cc-schema")
	cfg := DefaultConfigWithPaths(paths)

	spec, err := cfg.SetField("core.mixed_port", "7899")
	if err != nil {
		t.Fatalf("SetField core.mixed_port: %v", err)
	}
	if !spec.NeedsRestart || spec.Section != "core" || cfg.Core.MixedPort != 7899 {
		t.Fatalf("unexpected spec/port: %+v port=%d", spec, cfg.Core.MixedPort)
	}

	// Out-of-range port must leave cfg unchanged.
	if _, err := cfg.SetField("core.mixed_port", "70000"); err == nil {
		t.Fatal("expected error for port 70000")
	}
	if cfg.Core.MixedPort != 7899 {
		t.Fatalf("expected rollback to 7899, got %d", cfg.Core.MixedPort)
	}

	// Overlong socket path must fail NormalizeAndValidate and roll back.
	origSocket := cfg.API.Socket
	longSock := "/" + strings.Repeat("a", 120) + ".sock"
	if _, err := cfg.SetField("api.socket", longSock); err == nil {
		t.Fatal("expected sun_path length error")
	}
	if cfg.API.Socket != origSocket {
		t.Fatalf("expected socket rollback to %q, got %q", origSocket, cfg.API.Socket)
	}

	// Harmonized rules across CLI & TUI.
	if _, err := cfg.SetField("test.url", "ftp://invalid"); err == nil {
		t.Fatal("expected error for non-http test.url")
	}
	if _, err := cfg.SetField("test.concurrency", "96"); err != nil || cfg.Test.Concurrency != 96 {
		t.Fatalf("expected concurrency 96 (<=128) to succeed, err=%v", err)
	}
	if _, err := cfg.SetField("subscription.user_agent", "  "); err == nil {
		t.Fatal("expected empty user_agent error")
	}
}

func TestSchemaCycleOrToggleFieldAndClone(t *testing.T) {
	paths := PathsFromHome("/tmp/cc-schema")
	cfg := DefaultConfigWithPaths(paths)

	// Toggle boolean
	origGuard := cfg.Proxy.Guard
	if _, err := cfg.CycleOrToggleField("proxy.guard"); err != nil {
		t.Fatalf("toggle proxy.guard: %v", err)
	}
	if cfg.Proxy.Guard == origGuard {
		t.Fatal("expected proxy.guard to toggle")
	}

	// Cycle enum
	cfg.Core.LogLevel = "info"
	if _, err := cfg.CycleOrToggleField("core.log_level"); err != nil {
		t.Fatalf("cycle core.log_level: %v", err)
	}
	if cfg.Core.LogLevel != "warning" {
		t.Fatalf("expected warning after info, got %q", cfg.Core.LogLevel)
	}

	// Non-toggleable field
	if _, err := cfg.CycleOrToggleField("core.mixed_port"); err == nil {
		t.Fatal("expected error when cycling integer field")
	}

	// Deep clone independence
	cp := cfg.Clone()
	cp.Proxy.Bypass[0] = "mutated"
	if cfg.Proxy.Bypass[0] == "mutated" {
		t.Fatal("expected Clone to deep-copy Proxy.Bypass slice")
	}
}
