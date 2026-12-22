package service

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

const (
	defaultPollInterval  = 250 * time.Millisecond
	defaultUnloadTimeout = 10 * time.Second
)

// CmdRunner executes external commands such as launchctl and plutil.
type CmdRunner interface {
	Run(ctx context.Context, name string, args ...string) ([]byte, error)
}

// ExecRunner is the default CmdRunner backed by os/exec.
type ExecRunner struct{}

// Run executes the command with context and returns combined stdout/stderr output.
func (ExecRunner) Run(ctx context.Context, name string, args ...string) ([]byte, error) {
	return exec.CommandContext(ctx, name, args...).CombinedOutput()
}

// Mode identifies whether launchd manages a user LaunchAgent or system LaunchDaemon.
type Mode string

const (
	ModeUser   Mode = "user"
	ModeSystem Mode = "system"
)

// StatusInfo describes the installation and runtime state of the launchd agent or daemon.
type StatusInfo struct {
	Label       string
	Mode        Mode
	PlistPath   string
	PlistExists bool
	Loaded      bool
	PID         int
}

// Manager manages a macOS launchd user agent or system daemon lifecycle.
type Manager struct {
	label         string
	plistPath     string
	mode          Mode
	uid           int
	runner        CmdRunner
	pollInterval  time.Duration
	unloadTimeout time.Duration
}

// NewManager creates a user-level LaunchAgent Manager.
func NewManager(label, plistPath string, runner CmdRunner) *Manager {
	if runner == nil {
		runner = ExecRunner{}
	}
	return &Manager{
		label:         label,
		plistPath:     plistPath,
		mode:          ModeUser,
		uid:           os.Getuid(),
		runner:        runner,
		pollInterval:  defaultPollInterval,
		unloadTimeout: defaultUnloadTimeout,
	}
}

// NewSystemManager creates a system-level LaunchDaemon Manager (/Library/LaunchDaemons).
func NewSystemManager(label, plistPath string, runner CmdRunner) *Manager {
	m := NewManager(label, plistPath, runner)
	m.mode = ModeSystem
	return m
}

// Mode returns the launchd domain mode (user or system).
func (m *Manager) Mode() Mode {
	if m.mode == "" {
		return ModeUser
	}
	return m.mode
}

func (m *Manager) domainTarget() string {
	if m.Mode() == ModeSystem {
		return "system"
	}
	return fmt.Sprintf("gui/%d", m.uid)
}

func (m *Manager) serviceTarget() string {
	if m.Mode() == ModeSystem {
		return fmt.Sprintf("system/%s", m.label)
	}
	return fmt.Sprintf("gui/%d/%s", m.uid, m.label)
}

// DetectDualInstall reports whether both user LaunchAgent and system LaunchDaemon plists exist.
func DetectDualInstall(userPlist, systemPlist string) bool {
	return fileExists(userPlist) && fileExists(systemPlist)
}

func fileExists(path string) bool {
	if strings.TrimSpace(path) == "" {
		return false
	}
	info, err := os.Stat(path)
	return err == nil && !info.IsDir()
}

// PlistExists reports whether the plist file exists on disk.
func (m *Manager) PlistExists() bool {
	if m.plistPath == "" {
		return false
	}
	info, err := os.Stat(m.plistPath)
	return err == nil && !info.IsDir()
}

// Install renders the plist, writes it with 0644 permissions, and validates it with plutil -lint.
func (m *Manager) Install(ctx context.Context, pc PlistConfig) error {
	if strings.TrimSpace(m.plistPath) == "" {
		return fmt.Errorf("plist path must not be empty")
	}

	data, err := RenderPlist(pc)
	if err != nil {
		return err
	}

	dir := filepath.Dir(m.plistPath)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("create plist directory %s: %w", dir, err)
	}

	tmp := m.plistPath + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return fmt.Errorf("write temp plist %s: %w", tmp, err)
	}
	if err := os.Chmod(tmp, 0o644); err != nil {
		_ = os.Remove(tmp)
		return fmt.Errorf("chmod temp plist %s: %w", tmp, err)
	}
	if err := os.Rename(tmp, m.plistPath); err != nil {
		_ = os.Remove(tmp)
		return fmt.Errorf("install plist %s: %w", m.plistPath, err)
	}

	out, err := m.runner.Run(ctx, "plutil", "-lint", m.plistPath)
	if err != nil {
		return formatCmdError("plutil -lint", out, err)
	}
	return nil
}

// IsLoaded reports whether the launchd service is currently loaded in the GUI domain.
func (m *Manager) IsLoaded(ctx context.Context) bool {
	_, err := m.runner.Run(ctx, "launchctl", "print", m.serviceTarget())
	return err == nil
}

// Unload boots out the service and polls IsLoaded until launchd finishes tearing it down.
func (m *Manager) Unload(ctx context.Context) error {
	out, err := m.runner.Run(ctx, "launchctl", "bootout", m.serviceTarget())
	if err != nil && !isNotLoadedError(out, err) {
		return formatCmdError("launchctl bootout", out, err)
	}

	interval := m.pollInterval
	if interval <= 0 {
		interval = defaultPollInterval
	}
	timeout := m.unloadTimeout
	if timeout <= 0 {
		timeout = defaultUnloadTimeout
	}

	deadline := time.Now().Add(timeout)
	ticker := time.NewTicker(interval)
	defer ticker.Stop()

	for {
		if !m.IsLoaded(ctx) {
			return nil
		}
		if !time.Now().Before(deadline) {
			return fmt.Errorf("timed out waiting for service %s to unload", m.serviceTarget())
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
		}
	}
}

// Bootstrap registers and starts the service plist in the user's GUI launchd domain.
func (m *Manager) Bootstrap(ctx context.Context) error {
	out, err := m.runner.Run(ctx, "launchctl", "bootstrap", m.domainTarget(), m.plistPath)
	if err != nil {
		return formatCmdError("launchctl bootstrap", out, err)
	}
	return nil
}

// Kickstart triggers launchd to start the service immediately.
func (m *Manager) Kickstart(ctx context.Context) error {
	out, err := m.runner.Run(ctx, "launchctl", "kickstart", m.serviceTarget())
	if err != nil {
		return formatCmdError("launchctl kickstart", out, err)
	}
	return nil
}

// Enable installs the plist, unloads any existing service, and bootstraps the new configuration.
func (m *Manager) Enable(ctx context.Context, pc PlistConfig) error {
	if err := m.Install(ctx, pc); err != nil {
		return err
	}
	if m.IsLoaded(ctx) {
		if err := m.Unload(ctx); err != nil {
			return err
		}
	}
	return m.Bootstrap(ctx)
}

// Disable unloads the service if loaded and removes the plist file.
func (m *Manager) Disable(ctx context.Context) error {
	if m.IsLoaded(ctx) {
		if err := m.Unload(ctx); err != nil {
			return err
		}
	}
	if err := os.Remove(m.plistPath); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("remove plist %s: %w", m.plistPath, err)
	}
	return nil
}

// Status queries plist presence, launchd load state, and active PID if running.
func (m *Manager) Status(ctx context.Context) (*StatusInfo, error) {
	info := &StatusInfo{
		Label:       m.label,
		Mode:        m.Mode(),
		PlistPath:   m.plistPath,
		PlistExists: m.PlistExists(),
	}

	out, err := m.runner.Run(ctx, "launchctl", "print", m.serviceTarget())
	if err != nil {
		if ctx.Err() != nil || errors.Is(err, exec.ErrNotFound) {
			return nil, formatCmdError("launchctl print", out, err)
		}
		return info, nil
	}

	info.Loaded = true
	info.PID = parsePID(out)
	return info, nil
}

func parsePID(out []byte) int {
	for _, raw := range strings.Split(string(out), "\n") {
		line := strings.TrimSpace(raw)
		key, val, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		if strings.TrimSpace(key) == "pid" {
			pid, err := strconv.Atoi(strings.TrimSpace(val))
			if err == nil && pid > 0 {
				return pid
			}
		}
	}
	return 0
}

func isNotLoadedError(out []byte, err error) bool {
	combined := strings.ToLower(string(out) + " " + err.Error())
	return strings.Contains(combined, "no such process") ||
		strings.Contains(combined, "not loaded") ||
		strings.Contains(combined, "could not find service") ||
		strings.Contains(combined, "could not find specified service")
}

func formatCmdError(action string, out []byte, err error) error {
	msg := strings.TrimSpace(string(out))
	if msg == "" {
		return fmt.Errorf("%s: %w", action, err)
	}
	return fmt.Errorf("%s: %w (%s)", action, err, msg)
}
