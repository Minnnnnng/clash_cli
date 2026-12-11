package core

import (
	"context"
	"errors"
	"os"
	"os/user"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func tempSocketPath(t *testing.T) string {
	t.Helper()
	f, err := os.CreateTemp("/tmp", "cc-*.sock")
	if err != nil {
		t.Fatalf("create temp socket placeholder: %v", err)
	}
	sockPath := f.Name()
	_ = f.Close()
	if err := os.Remove(sockPath); err != nil {
		t.Fatalf("remove temp socket placeholder: %v", err)
	}
	t.Cleanup(func() { _ = os.Remove(sockPath) })
	return sockPath
}

func TestCleanStaleSocket_NonExistent(t *testing.T) {
	sockPath := tempSocketPath(t)
	if err := CleanStaleSocket(sockPath); err != nil {
		t.Fatalf("expected nil for missing socket, got %v", err)
	}
}

func TestCleanStaleSocket_StaleFile(t *testing.T) {
	sockPath := tempSocketPath(t)
	if err := os.WriteFile(sockPath, nil, 0o600); err != nil {
		t.Fatalf("create stale file: %v", err)
	}
	err := cleanStaleSocketWith(sockPath, func(string, time.Duration) error {
		return errors.New("connection refused")
	})
	if err != nil {
		t.Fatalf("expected nil removing stale file, got %v", err)
	}
	if _, err := os.Stat(sockPath); !os.IsNotExist(err) {
		t.Fatalf("expected stale socket %s to be removed", sockPath)
	}
}

func TestCleanStaleSocket_ActiveSocket(t *testing.T) {
	sockPath := tempSocketPath(t)
	if err := os.WriteFile(sockPath, nil, 0o600); err != nil {
		t.Fatalf("create socket placeholder: %v", err)
	}

	err := cleanStaleSocketWith(sockPath, func(string, time.Duration) error {
		return nil // simulate active listener
	})
	if err == nil || !strings.Contains(err.Error(), "still active") {
		t.Fatalf("expected active socket error, got %v", err)
	}
	if _, statErr := os.Stat(sockPath); statErr != nil {
		t.Fatalf("active socket should not be removed, stat err: %v", statErr)
	}
}

func TestParseLsofOutput(t *testing.T) {
	curUser, err := user.Current()
	if err != nil {
		t.Fatalf("current user: %v", err)
	}

	out := "p4321\ncverge-mihomo\nu" + curUser.Uid + "\n"
	owner := parseLsofOutput(out)
	if owner == nil {
		t.Fatal("expected parsed owner, got nil")
	}
	if owner.PID != 4321 {
		t.Fatalf("PID = %d, want 4321", owner.PID)
	}
	if owner.Command != "verge-mihomo" {
		t.Fatalf("Command = %q, want %q", owner.Command, "verge-mihomo")
	}
	if owner.User != curUser.Username {
		t.Fatalf("User = %q, want %q", owner.User, curUser.Username)
	}
	if !owner.IsClashVerge {
		t.Fatal("expected IsClashVerge = true for verge-mihomo")
	}

	regular := parseLsofOutput("p999\ncmihomo\nu" + curUser.Uid + "\n")
	if regular == nil || regular.IsClashVerge {
		t.Fatalf("expected non-ClashVerge owner, got %+v", regular)
	}

	if got := parseLsofOutput(""); got != nil {
		t.Fatalf("expected nil on empty output, got %+v", got)
	}
}

func TestParsePSOutput(t *testing.T) {
	psOut := strings.Join([]string{
		"  101 root     /sbin/launchd",
		"  150 alice    /Applications/Clash Verge.app/Contents/MacOS/verge-mihomo -d /tmp/cv",
		"  202 alice    /opt/homebrew/bin/mihomo -d /tmp/rt",
		"  303 bob      /Applications/Clash Verge.app/Contents/MacOS/clash-verge",
	}, "\n")

	pid, procUser := parsePSOutput(psOut, "mihomo", 9999)
	if pid != 202 || procUser != "alice" {
		t.Fatalf("got (%d, %q), want (202, alice)", pid, procUser)
	}

	// verge-mihomo alone must NOT match "mihomo".
	vergeOnly := "  150 alice    /Applications/Clash Verge.app/Contents/MacOS/verge-mihomo -d /tmp/cv\n"
	if pid, _ := parsePSOutput(vergeOnly, "mihomo", 9999); pid != 0 {
		t.Fatalf("expected verge-mihomo not to match mihomo, got pid %d", pid)
	}

	// Self PID must be skipped.
	pid, procUser = parsePSOutput(psOut, "mihomo", 202)
	if pid != 0 || procUser != "" {
		t.Fatalf("expected self pid 202 to be skipped, got (%d, %q)", pid, procUser)
	}
}

func TestFindProcessOwnerWith(t *testing.T) {
	pid, procUser, err := findProcessOwnerWith(context.Background(), "mihomo", func(context.Context, string, ...string) ([]byte, error) {
		return []byte("  888 alice /opt/homebrew/bin/mihomo -d /tmp/rt\n"), nil
	})
	if err != nil {
		t.Fatalf("findProcessOwnerWith: %v", err)
	}
	if pid != 888 || procUser != "alice" {
		t.Fatalf("got (%d, %q), want (888, alice)", pid, procUser)
	}
}

func TestCheckPortConflict(t *testing.T) {
	ctx := context.Background()

	// Closed port
	owner, err := checkPortConflictWith(ctx, 7897,
		func(context.Context, string, time.Duration) error { return errors.New("connection refused") },
		func(context.Context, string, ...string) ([]byte, error) { return nil, nil },
	)
	if err != nil {
		t.Fatalf("closed port unexpected err: %v", err)
	}
	if owner != nil {
		t.Fatalf("expected nil PortOwner for closed port, got %+v", owner)
	}

	// Open port with Clash Verge lsof output
	owner, err = checkPortConflictWith(ctx, 7897,
		func(context.Context, string, time.Duration) error { return nil },
		func(context.Context, string, ...string) ([]byte, error) {
			return []byte("p4242\ncverge-mihomo\nu501\n"), nil
		},
	)
	if err != nil {
		t.Fatalf("open port unexpected err: %v", err)
	}
	if owner == nil || !owner.IsClashVerge || owner.PID != 4242 {
		t.Fatalf("expected Clash Verge owner PID 4242, got %+v", owner)
	}

	// Open port when lsof fails/missing -> gracefully returns non-nil empty PortOwner
	owner, err = checkPortConflictWith(ctx, 7897,
		func(context.Context, string, time.Duration) error { return nil },
		func(context.Context, string, ...string) ([]byte, error) {
			return nil, errors.New("exec: lsof: not found")
		},
	)
	if err != nil {
		t.Fatalf("expected nil error when lsof fails, got %v", err)
	}
	if owner == nil {
		t.Fatal("expected non-nil PortOwner even when lsof fails")
	}
}

func TestValidateConfig(t *testing.T) {
	dir := t.TempDir()
	okBin := filepath.Join(dir, "mihomo-ok")
	if err := os.WriteFile(okBin, []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
		t.Fatalf("write ok script: %v", err)
	}
	if err := ValidateConfig(context.Background(), okBin, dir, filepath.Join(dir, "config.yaml")); err != nil {
		t.Fatalf("expected ValidateConfig to pass, got %v", err)
	}

	failBin := filepath.Join(dir, "mihomo-fail")
	if err := os.WriteFile(failBin, []byte("#!/bin/sh\necho 'line1'\necho 'bad rule at line 42' >&2\nexit 1\n"), 0o755); err != nil {
		t.Fatalf("write fail script: %v", err)
	}
	err := ValidateConfig(context.Background(), failBin, dir, filepath.Join(dir, "config.yaml"))
	if err == nil {
		t.Fatal("expected ValidateConfig to fail")
	}
	if !strings.Contains(err.Error(), "bad rule at line 42") {
		t.Fatalf("expected stderr tail in error, got %v", err)
	}
}
