package service

import (
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

type recordedCall struct {
	name string
	args []string
}

type mockRunner struct {
	calls []recordedCall
	fn    func(ctx context.Context, name string, args ...string) ([]byte, error)
}

func (m *mockRunner) Run(ctx context.Context, name string, args ...string) ([]byte, error) {
	cp := append([]string(nil), args...)
	m.calls = append(m.calls, recordedCall{name: name, args: cp})
	if m.fn != nil {
		return m.fn(ctx, name, args...)
	}
	return nil, nil
}

func TestRenderPlist_Validation(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name string
		cfg  PlistConfig
	}{
		{
			name: "empty label",
			cfg:  PlistConfig{Label: "", BinaryPath: "/usr/local/bin/clashctl", LogPath: "/tmp/core.log"},
		},
		{
			name: "whitespace label",
			cfg:  PlistConfig{Label: "   ", BinaryPath: "/usr/local/bin/clashctl", LogPath: "/tmp/core.log"},
		},
		{
			name: "empty binary path",
			cfg:  PlistConfig{Label: "local.clashctl", BinaryPath: "", LogPath: "/tmp/core.log"},
		},
		{
			name: "empty log path",
			cfg:  PlistConfig{Label: "local.clashctl", BinaryPath: "/usr/local/bin/clashctl", LogPath: ""},
		},
		{
			name: "tilde in binary path",
			cfg:  PlistConfig{Label: "local.clashctl", BinaryPath: "~/bin/clashctl", LogPath: "/tmp/core.log"},
		},
		{
			name: "tilde in log path",
			cfg:  PlistConfig{Label: "local.clashctl", BinaryPath: "/usr/local/bin/clashctl", LogPath: "~/.local/state/clashctl/logs/core.log"},
		},
		{
			name: "relative binary path",
			cfg:  PlistConfig{Label: "local.clashctl", BinaryPath: "bin/clashctl", LogPath: "/tmp/core.log"},
		},
		{
			name: "relative log path",
			cfg:  PlistConfig{Label: "local.clashctl", BinaryPath: "/usr/local/bin/clashctl", LogPath: "logs/core.log"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if _, err := RenderPlist(tc.cfg); err == nil {
				t.Fatalf("expected error for %s, got nil", tc.name)
			}
		})
	}
}

func TestRenderPlist_ValidXMLAndEscaping(t *testing.T) {
	t.Parallel()

	pc := PlistConfig{
		Label:      `local.clashctl&<test>"'`,
		BinaryPath: `/opt/clash&ctl/bin/clashctl`,
		LogPath:    `/var/log/clash<ctl>/core's "main".log`,
	}

	data, err := RenderPlist(pc)
	if err != nil {
		t.Fatalf("RenderPlist() error = %v", err)
	}

	text := string(data)
	requiredFragments := []string{
		`<key>Label</key>`,
		`<key>ProgramArguments</key>`,
		`<string>boot</string>`,
		`<key>RunAtLoad</key>`,
		`<true/>`,
		`<key>KeepAlive</key>`,
		`<key>SuccessfulExit</key>`,
		`<false/>`,
		`<key>ThrottleInterval</key>`,
		`<integer>10</integer>`,
		`<key>StandardOutPath</key>`,
		`<key>StandardErrorPath</key>`,
		`&amp;`,
		`&lt;`,
		`&gt;`,
	}
	for _, frag := range requiredFragments {
		if !strings.Contains(text, frag) {
			t.Errorf("rendered plist missing %q:\n%s", frag, text)
		}
	}

	// Verify well-formed XML via encoding/xml decoder.
	dec := xml.NewDecoder(strings.NewReader(text))
	var parsedStrings []string
	for {
		tok, err := dec.Token()
		if err != nil {
			if err.Error() == "EOF" {
				break
			}
			t.Fatalf("XML parse error: %v\n%s", err, text)
		}
		if se, ok := tok.(xml.StartElement); ok && se.Name.Local == "string" {
			var s string
			if err := dec.DecodeElement(&s, &se); err != nil {
				t.Fatalf("decode <string>: %v", err)
			}
			parsedStrings = append(parsedStrings, s)
		}
	}

	wantStrings := []string{pc.Label, pc.BinaryPath, "boot", pc.LogPath, pc.LogPath}
	if !reflect.DeepEqual(parsedStrings, wantStrings) {
		t.Fatalf("decoded <string> values = %#v, want %#v", parsedStrings, wantStrings)
	}

	// Also validate against real macOS plutil -lint.
	tmpPlist := filepath.Join(t.TempDir(), "test.plist")
	if err := os.WriteFile(tmpPlist, data, 0o644); err != nil {
		t.Fatalf("write temp plist: %v", err)
	}
	out, err := exec.Command("plutil", "-lint", tmpPlist).CombinedOutput()
	if err != nil {
		t.Fatalf("plutil -lint failed: %v (%s)", err, string(out))
	}
}

func TestRenderPlist_RunAtLoadFalse(t *testing.T) {
	t.Parallel()

	runAtLoad := false
	data, err := RenderPlist(PlistConfig{
		Label:      "local.clashctl",
		BinaryPath: "/opt/homebrew/bin/clashctl",
		LogPath:    "/tmp/launchd.log",
		RunAtLoad:  &runAtLoad,
	})
	if err != nil {
		t.Fatalf("RenderPlist() error = %v", err)
	}
	text := string(data)
	if !strings.Contains(text, "<key>RunAtLoad</key>\n\t<false/>") {
		t.Fatalf("expected RunAtLoad false in plist:\n%s", text)
	}
	tmpPlist := filepath.Join(t.TempDir(), "false.plist")
	if err := os.WriteFile(tmpPlist, data, 0o644); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command("plutil", "-lint", tmpPlist).CombinedOutput(); err != nil {
		t.Fatalf("plutil -lint failed: %v (%s)", err, string(out))
	}
}

func TestManager_InstallAndPlistExists(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	plistPath := filepath.Join(dir, "LaunchAgents", "local.clashctl.plist")
	pc := PlistConfig{
		Label:      "local.clashctl",
		BinaryPath: "/opt/homebrew/bin/clashctl",
		LogPath:    "/tmp/clashctl-core.log",
	}

	runner := &mockRunner{}
	mgr := NewManager("local.clashctl", plistPath, runner)

	if mgr.PlistExists() {
		t.Fatal("expected PlistExists() == false before Install")
	}

	if err := mgr.Install(context.Background(), pc); err != nil {
		t.Fatalf("Install() error = %v", err)
	}

	if !mgr.PlistExists() {
		t.Fatal("expected PlistExists() == true after Install")
	}

	info, err := os.Stat(plistPath)
	if err != nil {
		t.Fatalf("stat installed plist: %v", err)
	}
	if perm := info.Mode().Perm(); perm != 0o644 {
		t.Fatalf("plist mode = %o, want 0644", perm)
	}

	wantCalls := []recordedCall{
		{name: "plutil", args: []string{"-lint", plistPath}},
	}
	if !reflect.DeepEqual(runner.calls, wantCalls) {
		t.Fatalf("calls = %#v, want %#v", runner.calls, wantCalls)
	}
}

func TestManager_InstallLintFailure(t *testing.T) {
	t.Parallel()

	plistPath := filepath.Join(t.TempDir(), "local.clashctl.plist")
	runner := &mockRunner{
		fn: func(_ context.Context, _ string, _ ...string) ([]byte, error) {
			return []byte("syntax error"), errors.New("exit status 1")
		},
	}

	mgr := NewManager("local.clashctl", plistPath, runner)
	err := mgr.Install(context.Background(), PlistConfig{
		Label:      "local.clashctl",
		BinaryPath: "/opt/homebrew/bin/clashctl",
		LogPath:    "/tmp/core.log",
	})
	if err == nil {
		t.Fatal("expected error when plutil -lint fails")
	}
}

func TestManager_UnloadPolling(t *testing.T) {
	t.Parallel()

	t.Run("polls until unloaded", func(t *testing.T) {
		t.Parallel()

		var printCount atomic.Int32
		runner := &mockRunner{
			fn: func(_ context.Context, name string, args ...string) ([]byte, error) {
				if name == "launchctl" && len(args) > 0 && args[0] == "bootout" {
					return nil, nil
				}
				if name == "launchctl" && len(args) > 0 && args[0] == "print" {
					if printCount.Add(1) < 3 {
						return []byte("state = running\n"), nil
					}
					return []byte("Could not find service"), errors.New("exit status 113")
				}
				return nil, nil
			},
		}

		mgr := NewManager("local.clashctl", "/tmp/test.plist", runner)
		mgr.pollInterval = 10 * time.Millisecond
		mgr.unloadTimeout = 500 * time.Millisecond

		if err := mgr.Unload(context.Background()); err != nil {
			t.Fatalf("Unload() error = %v", err)
		}
		if got := printCount.Load(); got != 3 {
			t.Fatalf("print poll count = %d, want 3", got)
		}
	})

	t.Run("ignores not loaded bootout error", func(t *testing.T) {
		t.Parallel()

		for _, msg := range []string{
			"Boot-out failed: 3: No such process",
			"Could not find service \"local.clashctl\" in domain for user gui: 501",
			"service is not loaded",
		} {
			runner := &mockRunner{
				fn: func(_ context.Context, _ string, args ...string) ([]byte, error) {
					if args[0] == "bootout" {
						return []byte(msg), errors.New("exit status 3")
					}
					return []byte("not found"), errors.New("exit status 113")
				},
			}
			mgr := NewManager("local.clashctl", "/tmp/test.plist", runner)
			if err := mgr.Unload(context.Background()); err != nil {
				t.Fatalf("Unload() for %q returned error = %v", msg, err)
			}
		}
	})

	t.Run("returns unexpected bootout error", func(t *testing.T) {
		t.Parallel()

		runner := &mockRunner{
			fn: func(_ context.Context, _ string, _ ...string) ([]byte, error) {
				return []byte("Operation not permitted"), errors.New("exit status 1")
			},
		}
		mgr := NewManager("local.clashctl", "/tmp/test.plist", runner)
		if err := mgr.Unload(context.Background()); err == nil {
			t.Fatal("expected error for unexpected bootout failure")
		}
	})

	t.Run("times out if still loaded", func(t *testing.T) {
		t.Parallel()

		runner := &mockRunner{
			fn: func(_ context.Context, _ string, _ ...string) ([]byte, error) {
				return []byte("state = running"), nil
			},
		}
		mgr := NewManager("local.clashctl", "/tmp/test.plist", runner)
		mgr.pollInterval = 10 * time.Millisecond
		mgr.unloadTimeout = 35 * time.Millisecond

		if err := mgr.Unload(context.Background()); err == nil {
			t.Fatal("expected timeout error when service stays loaded")
		}
	})
}

func TestManager_EnableDisableBootstrapKickstart(t *testing.T) {
	t.Parallel()

	uid := os.Getuid()
	domain := fmt.Sprintf("gui/%d", uid)
	target := fmt.Sprintf("gui/%d/local.clashctl", uid)
	plistPath := filepath.Join(t.TempDir(), "local.clashctl.plist")
	pc := PlistConfig{
		Label:      "local.clashctl",
		BinaryPath: "/opt/homebrew/bin/clashctl",
		LogPath:    "/tmp/core.log",
	}

	t.Run("Enable when already loaded", func(t *testing.T) {
		t.Parallel()

		loaded := true
		runner := &mockRunner{
			fn: func(_ context.Context, name string, args ...string) ([]byte, error) {
				if name == "launchctl" && args[0] == "print" {
					if loaded {
						return []byte("pid = 123\n"), nil
					}
					return []byte("No such process"), errors.New("exit status 3")
				}
				if name == "launchctl" && args[0] == "bootout" {
					loaded = false
					return nil, nil
				}
				return nil, nil
			},
		}

		mgr := NewManager("local.clashctl", plistPath, runner)
		mgr.pollInterval = 5 * time.Millisecond
		if err := mgr.Enable(context.Background(), pc); err != nil {
			t.Fatalf("Enable() error = %v", err)
		}

		wantCalls := []recordedCall{
			{name: "plutil", args: []string{"-lint", plistPath}},
			{name: "launchctl", args: []string{"print", target}},
			{name: "launchctl", args: []string{"bootout", target}},
			{name: "launchctl", args: []string{"print", target}},
			{name: "launchctl", args: []string{"bootstrap", domain, plistPath}},
		}
		if !reflect.DeepEqual(runner.calls, wantCalls) {
			t.Fatalf("calls mismatch:\ngot:  %#v\nwant: %#v", runner.calls, wantCalls)
		}
	})

	t.Run("Kickstart and Disable", func(t *testing.T) {
		t.Parallel()

		p := filepath.Join(t.TempDir(), "local.clashctl.plist")
		if err := os.WriteFile(p, []byte("<plist/>"), 0o644); err != nil {
			t.Fatalf("seed plist: %v", err)
		}

		loaded := true
		runner := &mockRunner{
			fn: func(_ context.Context, _ string, args ...string) ([]byte, error) {
				if args[0] == "print" {
					if loaded {
						return []byte("pid = 999\n"), nil
					}
					return []byte("not loaded"), errors.New("exit status 113")
				}
				if args[0] == "bootout" {
					loaded = false
					return nil, nil
				}
				return nil, nil
			},
		}

		mgr := NewManager("local.clashctl", p, runner)
		mgr.pollInterval = 5 * time.Millisecond

		if err := mgr.Kickstart(context.Background()); err != nil {
			t.Fatalf("Kickstart() error = %v", err)
		}
		if err := mgr.Disable(context.Background()); err != nil {
			t.Fatalf("Disable() error = %v", err)
		}
		if mgr.PlistExists() {
			t.Fatal("expected plist to be removed after Disable")
		}

		wantCalls := []recordedCall{
			{name: "launchctl", args: []string{"kickstart", target}},
			{name: "launchctl", args: []string{"print", target}},
			{name: "launchctl", args: []string{"bootout", target}},
			{name: "launchctl", args: []string{"print", target}},
		}
		if !reflect.DeepEqual(runner.calls, wantCalls) {
			t.Fatalf("calls mismatch:\ngot:  %#v\nwant: %#v", runner.calls, wantCalls)
		}
	})
}

func TestManager_Status(t *testing.T) {
	t.Parallel()

	t.Run("loaded with PID", func(t *testing.T) {
		t.Parallel()

		plistPath := filepath.Join(t.TempDir(), "local.clashctl.plist")
		if err := os.WriteFile(plistPath, []byte("<plist/>"), 0o644); err != nil {
			t.Fatalf("write plist: %v", err)
		}

		runner := &mockRunner{
			fn: func(_ context.Context, _ string, _ ...string) ([]byte, error) {
				return []byte("gui/501/local.clashctl = {\n\tstate = running\n\tpid = 48219\n}\n"), nil
			},
		}
		mgr := NewManager("local.clashctl", plistPath, runner)
		got, err := mgr.Status(context.Background())
		if err != nil {
			t.Fatalf("Status() error = %v", err)
		}
		want := &StatusInfo{
			Label:       "local.clashctl",
			Mode:        ModeUser,
			PlistPath:   plistPath,
			PlistExists: true,
			Loaded:      true,
			PID:         48219,
		}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("Status() = %#v, want %#v", got, want)
		}
	})

	t.Run("not loaded", func(t *testing.T) {
		t.Parallel()

		plistPath := filepath.Join(t.TempDir(), "missing.plist")
		runner := &mockRunner{
			fn: func(_ context.Context, _ string, _ ...string) ([]byte, error) {
				return []byte("Could not find service"), errors.New("exit status 113")
			},
		}
		mgr := NewManager("local.clashctl", plistPath, runner)
		got, err := mgr.Status(context.Background())
		if err != nil {
			t.Fatalf("Status() error = %v", err)
		}
		want := &StatusInfo{
			Label:       "local.clashctl",
			Mode:        ModeUser,
			PlistPath:   plistPath,
			PlistExists: false,
			Loaded:      false,
			PID:         0,
		}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("Status() = %#v, want %#v", got, want)
		}
	})
}

func TestNewManagerDefaultsRunner(t *testing.T) {
	t.Parallel()
	mgr := NewManager("local.clashctl", "/tmp/test.plist", nil)
	if mgr.runner == nil {
		t.Fatal("expected non-nil default runner")
	}
	if _, ok := mgr.runner.(ExecRunner); !ok {
		t.Fatalf("expected ExecRunner, got %T", mgr.runner)
	}
}
