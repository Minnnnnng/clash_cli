package core

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"clashctl/internal/autonomy"
	"clashctl/internal/config"
	"clashctl/internal/sysproxy"
)

const (
	defaultBootTimeout      = 15 * time.Second
	defaultStartTimeout     = 10 * time.Second
	defaultGracePeriod      = 5 * time.Second
	defaultPollInterval     = 100 * time.Millisecond
	defaultAutonomyTick     = 5 * time.Second
	subUpdateProcessTimeout = 2 * time.Minute
	maxCoreLogBytes         = 10 << 20
)

// Manager orchestrates mihomo core lifecycle operations (boot, start, stop, restart, status).
type Manager struct {
	cfg     *config.Config
	paths   config.Paths
	api     APIClient
	svc     ServiceController
	proxy   ProxyController
	builder ConfigBuilder

	bootTimeout  time.Duration
	startTimeout time.Duration
	gracePeriod  time.Duration
	pollInterval time.Duration
	autonomyDeps AutonomyDeps

	checkPortConflictFn func(ctx context.Context, port int) (*PortOwner, error)
	isPortOpenFn        func(ctx context.Context, port int) bool
	cleanStaleSocketFn  func(sockPath string) error
	findProcessOwnerFn  func(ctx context.Context, nameSubstr string) (int, string, error)
}

// NewManager creates a Manager wired with configuration, paths, and narrow subsystem interfaces.
func NewManager(
	cfg *config.Config,
	paths config.Paths,
	api APIClient,
	svc ServiceController,
	proxy ProxyController,
	builder ConfigBuilder,
) *Manager {
	return &Manager{
		cfg:                 cfg,
		paths:               paths,
		api:                 api,
		svc:                 svc,
		proxy:               proxy,
		builder:             builder,
		bootTimeout:         defaultBootTimeout,
		startTimeout:        defaultStartTimeout,
		gracePeriod:         defaultGracePeriod,
		pollInterval:        defaultPollInterval,
		checkPortConflictFn: CheckPortConflict,
		isPortOpenFn:        isPortOpen,
		cleanStaleSocketFn:  CleanStaleSocket,
		findProcessOwnerFn:  FindProcessOwner,
	}
}

// SetAutonomyDeps configures optional background autonomy callbacks for Boot.
func (m *Manager) SetAutonomyDeps(deps AutonomyDeps) {
	m.autonomyDeps = deps
}

// Boot runs mihomo in the foreground as the launchd entrypoint ("clashctl boot"),
// forwards termination signals, enables system proxy once ready, and waits for exit.
func (m *Manager) Boot(ctx context.Context) error {
	if m.cfg == nil {
		return fmt.Errorf("config must not be nil")
	}
	if m.isAPIUp(ctx) {
		return nil
	}

	if m.builder != nil {
		if err := m.builder.BuildAndValidate(ctx); err != nil {
			return fmt.Errorf("build and validate config: %w", err)
		}
	}

	bin, err := m.prepareDirectLaunch(ctx)
	if err != nil {
		return err
	}

	logFile, err := openLogFile(m.paths.CoreLog)
	if err != nil {
		return err
	}
	defer func() { _ = logFile.Close() }()

	cmd := exec.Command(bin, "-d", m.workdir(), "-f", m.configPath())
	cmd.Stdout = logFile
	cmd.Stderr = logFile

	if err := cmd.Start(); err != nil {
		return fmt.Errorf("start core process: %w", err)
	}

	waitCh := make(chan error, 1)
	go func() {
		waitCh <- cmd.Wait()
	}()

	sigCh := make(chan os.Signal, 4)
	signal.Notify(sigCh, syscall.SIGTERM, syscall.SIGINT, syscall.SIGHUP)
	defer signal.Stop(sigCh)

	deadline := time.NewTimer(m.bootTimeout)
	defer deadline.Stop()
	ticker := time.NewTicker(m.pollInterval)
	defer ticker.Stop()

readyLoop:
	for {
		if m.isReady(ctx) {
			break readyLoop
		}
		select {
		case err := <-waitCh:
			if err != nil {
				return fmt.Errorf("core exited during boot: %w", err)
			}
			return fmt.Errorf("core exited unexpectedly during boot")
		case sig := <-sigCh:
			return terminateChild(cmd, waitCh, sig, m.gracePeriod)
		case <-ctx.Done():
			return terminateChild(cmd, waitCh, syscall.SIGTERM, m.gracePeriod)
		case <-deadline.C:
			_ = terminateChild(cmd, waitCh, syscall.SIGTERM, m.gracePeriod)
			return fmt.Errorf("timed out waiting for core readiness after %s", m.bootTimeout)
		case <-ticker.C:
		}
	}

	if m.cfg.Proxy.Enabled && m.proxy != nil {
		if _, err := m.proxy.On(ctx); err != nil {
			_, _ = fmt.Fprintf(logFile, "clashctl: warning: failed to enable system proxy: %v\n", err)
		}
	}

	if m.paths.AutonomyStateFile != "" {
		_ = autonomy.UpdateState(m.paths.AutonomyStateFile, func(st *autonomy.State) {
			st.SupervisorPID = os.Getpid()
			if m.cfg.Proxy.Enabled {
				st.DesiredProxy = autonomy.DesiredProxyOn
			} else {
				st.DesiredProxy = autonomy.DesiredProxyOff
			}
		})
		defer func() {
			_ = autonomy.UpdateState(m.paths.AutonomyStateFile, func(st *autonomy.State) {
				if st.SupervisorPID == os.Getpid() {
					st.SupervisorPID = 0
				}
			})
		}()
	}

	sched := m.newAutonomyScheduler()
	tickInterval := m.autonomyDeps.TickInterval
	if tickInterval <= 0 {
		tickInterval = defaultAutonomyTick
	}
	autonomyTicker := time.NewTicker(tickInterval)
	defer autonomyTicker.Stop()

	for {
		select {
		case err := <-waitCh:
			return err
		case sig := <-sigCh:
			return terminateChild(cmd, waitCh, sig, m.gracePeriod)
		case <-ctx.Done():
			return terminateChild(cmd, waitCh, syscall.SIGTERM, m.gracePeriod)
		case <-autonomyTicker.C:
			if sched != nil {
				sched.Step(ctx)
			}
		}
	}
}

func (m *Manager) newAutonomyScheduler() *autonomy.Scheduler {
	if m.paths.AutonomyStateFile == "" && m.paths.ConfigFile == "" {
		return nil
	}
	logger := autonomy.NewLogger(m.paths.AutonomyLog)
	cache := autonomy.NewConfigCache(m.paths, m.cfg, logger)

	guardFn := m.autonomyDeps.GuardFn
	if guardFn == nil && m.proxy != nil {
		guardFn = func(ctx context.Context, proxyCfg config.ProxyConfig, mixedPort int) ([]string, map[string]string, error) {
			return sysproxy.NewManager(proxyCfg, mixedPort, nil).GuardInspectAndHeal(ctx)
		}
	}

	subUpdater := m.autonomyDeps.SubUpdater
	if subUpdater == nil {
		subUpdater = m.runSubprocessProfileUpdate
	}

	return &autonomy.Scheduler{
		Paths:       m.paths,
		Cache:       cache,
		Logger:      logger,
		IsCoreReady: m.isReady,
		GuardFn:     guardFn,
		SubUpdater:  subUpdater,
		GeoUpdater:  m.autonomyDeps.GeoUpdater,
	}
}

func (m *Manager) runSubprocessProfileUpdate(ctx context.Context, profileName string) (string, error) {
	selfExe, err := os.Executable()
	if err != nil {
		return "", fmt.Errorf("resolve executable for subprocess update: %w", err)
	}
	args := make([]string, 0, 8)
	if strings.TrimSpace(m.paths.ConfigFile) != "" {
		args = append(args, "--config", m.paths.ConfigFile)
	}
	args = append(args, "profile", "update", profileName, "--if-changed", "--json")

	subCtx, cancel := context.WithTimeout(ctx, subUpdateProcessTimeout)
	defer cancel()

	cmd := exec.CommandContext(subCtx, selfExe, args...)
	var stdoutBuf, stderrBuf bytes.Buffer
	cmd.Stdout = &limitedWriter{w: &stdoutBuf, remain: 64 * 1024}
	cmd.Stderr = &limitedWriter{w: &stderrBuf, remain: 4 * 1024}

	runErr := cmd.Run()
	var parsed struct {
		Results []struct {
			Unchanged bool `json:"unchanged"`
			Reloaded  bool `json:"reloaded"`
		} `json:"results"`
		Error string `json:"error"`
	}
	if stdoutBuf.Len() > 0 {
		_ = json.Unmarshal(stdoutBuf.Bytes(), &parsed)
	}
	if runErr != nil {
		if parsed.Error != "" {
			return "", errors.New(parsed.Error)
		}
		if errTail := strings.TrimSpace(stderrBuf.String()); errTail != "" {
			return "", fmt.Errorf("%w: %s", runErr, errTail)
		}
		return "", runErr
	}
	if parsed.Error != "" {
		return "", errors.New(parsed.Error)
	}
	if len(parsed.Results) > 0 {
		if parsed.Results[0].Unchanged {
			return "unchanged", nil
		}
		if parsed.Results[0].Reloaded {
			return "reloaded", nil
		}
		return "saved", nil
	}
	return "updated", nil
}

type limitedWriter struct {
	w      io.Writer
	remain int64
}

func (l *limitedWriter) Write(p []byte) (int, error) {
	origLen := len(p)
	if l.remain <= 0 {
		return origLen, nil
	}
	if int64(len(p)) > l.remain {
		p = p[:l.remain]
	}
	n, err := l.w.Write(p)
	l.remain -= int64(n)
	if err != nil {
		return n, err
	}
	return origLen, nil
}

// Start ensures the mihomo core is running via launchd if configured, or as a detached
// background process otherwise, and enables system proxy when configured.
func (m *Manager) Start(ctx context.Context) error {
	if m.cfg == nil {
		return fmt.Errorf("config must not be nil")
	}
	if m.isAPIUp(ctx) {
		return nil
	}

	port := m.mixedPort()
	owner, err := m.checkPortConflictFn(ctx, port)
	if err != nil {
		return err
	}
	if owner != nil {
		if owner.IsClashVerge {
			return fmt.Errorf("port %d is already in use by Clash Verge (%s, pid %d); quit Clash Verge.app before starting clashctl", port, owner.Command, owner.PID)
		}
		if owner.PID > 0 {
			return fmt.Errorf("port %d is already in use by %s (pid %d)", port, owner.Command, owner.PID)
		}
		return fmt.Errorf("port %d is already in use", port)
	}

	viaLaunchd := m.svc != nil && m.svc.PlistExists()
	var childWaitCh <-chan error
	var childCmd *exec.Cmd

	if viaLaunchd {
		if !m.svc.IsLoaded(ctx) {
			if err := m.svc.Bootstrap(ctx); err != nil {
				return fmt.Errorf("bootstrap launchd service: %w", err)
			}
			if !m.cfg.Service.AutoStart {
				if err := m.svc.Kickstart(ctx); err != nil {
					return fmt.Errorf("kickstart launchd service: %w", err)
				}
			}
		} else {
			if err := m.svc.Kickstart(ctx); err != nil {
				return fmt.Errorf("kickstart launchd service: %w", err)
			}
		}
	} else {
		bin, err := m.prepareDirectLaunch(ctx)
		if err != nil {
			return err
		}

		logFile, err := openLogFile(m.paths.CoreLog)
		if err != nil {
			return err
		}

		cmd := exec.Command(bin, "-d", m.workdir(), "-f", m.configPath())
		cmd.Stdout = logFile
		cmd.Stderr = logFile
		cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}

		if err := cmd.Start(); err != nil {
			_ = logFile.Close()
			return fmt.Errorf("start core process: %w", err)
		}
		_ = logFile.Close()

		waitCh := make(chan error, 1)
		go func() {
			waitCh <- cmd.Wait()
		}()
		childWaitCh = waitCh
		childCmd = cmd

		if err := writePIDFile(m.paths.PIDFile, cmd.Process.Pid); err != nil {
			_ = terminateChild(cmd, waitCh, syscall.SIGTERM, m.gracePeriod)
			return fmt.Errorf("write pid file: %w", err)
		}
	}

	if err := m.waitForReadiness(ctx, childWaitCh, m.startTimeout); err != nil {
		if childCmd != nil {
			_ = terminateChild(childCmd, childWaitCh, syscall.SIGTERM, m.gracePeriod)
			_ = os.Remove(m.paths.PIDFile)
		}
		return err
	}

	if !viaLaunchd && m.cfg.Proxy.Enabled && m.proxy != nil {
		if _, err := m.proxy.On(ctx); err != nil {
			return fmt.Errorf("enable system proxy: %w", err)
		}
		_ = autonomy.SetDesiredProxy(m.paths.AutonomyStateFile, true)
	}
	return nil
}

// StopDirect stops any manually started PID-file core process and cleans stale sockets
// without unloading launchd or disabling system proxy.
func (m *Manager) StopDirect(_ context.Context) error {
	var errs []error
	if err := m.stopPIDFileProcess(); err != nil {
		errs = append(errs, err)
	}
	if err := m.cleanStaleSocketFn(m.socketPath()); err != nil {
		errs = append(errs, err)
	}
	return errors.Join(errs...)
}

// WaitReady blocks until the core API socket and mixed-port are ready or startTimeout expires.
func (m *Manager) WaitReady(ctx context.Context) error {
	return m.waitForReadiness(ctx, nil, m.startTimeout)
}

// Stop stops the running core (launchd service and/or PID file process), cleans any
// stale Unix socket, and disables system proxy settings.
func (m *Manager) Stop(ctx context.Context) error {
	var errs []error

	if m.svc != nil && m.svc.IsLoaded(ctx) {
		if err := m.svc.Unload(ctx); err != nil {
			errs = append(errs, fmt.Errorf("unload launchd service: %w", err))
		}
	}

	if err := m.stopPIDFileProcess(); err != nil {
		errs = append(errs, err)
	}

	if err := m.cleanStaleSocketFn(m.socketPath()); err != nil {
		errs = append(errs, err)
	}

	if m.proxy != nil {
		if _, err := m.proxy.Off(ctx); err != nil {
			errs = append(errs, fmt.Errorf("disable system proxy: %w", err))
		}
	}

	return errors.Join(errs...)
}

// Restart validates the rebuilt runtime config BEFORE stopping the running core,
// then stops, starts, and restores system proxy state if needed.
func (m *Manager) Restart(ctx context.Context) error {
	if m.builder != nil {
		if err := m.builder.BuildAndValidate(ctx); err != nil {
			return fmt.Errorf("build and validate config: %w", err)
		}
	}

	var wasProxyOn bool
	if m.proxy != nil {
		enabled, err := m.proxy.IsAnyEnabled(ctx)
		if err == nil {
			wasProxyOn = enabled
		}
	}

	if err := m.Stop(ctx); err != nil {
		return fmt.Errorf("stop core during restart: %w", err)
	}
	if err := m.Start(ctx); err != nil {
		return fmt.Errorf("start core during restart: %w", err)
	}

	if wasProxyOn && m.proxy != nil {
		enabled, err := m.proxy.IsAnyEnabled(ctx)
		if err != nil || !enabled {
			if _, err := m.proxy.On(ctx); err != nil {
				return fmt.Errorf("restore system proxy: %w", err)
			}
			_ = autonomy.SetDesiredProxy(m.paths.AutonomyStateFile, true)
		}
	}
	return nil
}

// Status collects runtime health indicators for the mihomo core.
func (m *Manager) Status(ctx context.Context) (*CoreStatus, error) {
	status := &CoreStatus{
		PortOpen:   m.isPortOpenFn(ctx, m.mixedPort()),
		ViaLaunchd: m.svc != nil && m.svc.IsLoaded(ctx),
	}

	if m.api != nil {
		if ver, err := m.api.Version(ctx); err == nil {
			status.SocketUp = true
			status.Version = ver
		}
	}

	pid, procUser, err := m.findProcessOwnerFn(ctx, "mihomo")
	if err == nil && pid > 0 {
		status.PID = pid
		status.User = procUser
	} else if pidFromFile, fileErr := readPIDFile(m.paths.PIDFile); fileErr == nil && pidFromFile > 0 && processAlive(pidFromFile) {
		status.PID = pidFromFile
	}

	status.Running = status.SocketUp || status.PID > 0
	return status, nil
}

func (m *Manager) prepareDirectLaunch(ctx context.Context) (string, error) {
	bin, err := config.ResolveBinary(m.cfg.Core.Binary)
	if err != nil {
		return "", err
	}
	if err := m.cleanStaleSocketFn(m.socketPath()); err != nil {
		return "", err
	}
	if err := config.EnsureDirs(m.paths); err != nil {
		return "", err
	}
	if _, statErr := os.Stat(m.configPath()); errors.Is(statErr, os.ErrNotExist) && m.builder != nil {
		if err := m.builder.BuildAndValidate(ctx); err != nil {
			return "", fmt.Errorf("build and validate config: %w", err)
		}
	}
	if err := ValidateConfig(ctx, bin, m.workdir(), m.configPath()); err != nil {
		return "", err
	}
	return bin, nil
}

func (m *Manager) waitForReadiness(ctx context.Context, childWaitCh <-chan error, timeout time.Duration) error {
	deadline := time.NewTimer(timeout)
	defer deadline.Stop()
	ticker := time.NewTicker(m.pollInterval)
	defer ticker.Stop()

	for {
		if m.isReady(ctx) {
			return nil
		}
		select {
		case err := <-childWaitCh:
			if err != nil {
				return fmt.Errorf("core exited prematurely: %w", err)
			}
			return fmt.Errorf("core exited prematurely")
		case <-ctx.Done():
			return fmt.Errorf("wait for core readiness: %w", ctx.Err())
		case <-deadline.C:
			return fmt.Errorf("timed out waiting for core readiness after %s", timeout)
		case <-ticker.C:
		}
	}
}

func (m *Manager) isReady(ctx context.Context) bool {
	if m.api != nil && !m.isAPIUp(ctx) {
		return false
	}
	return m.isPortOpenFn(ctx, m.mixedPort())
}

func (m *Manager) isAPIUp(ctx context.Context) bool {
	if m.api == nil {
		return false
	}
	_, err := m.api.Version(ctx)
	return err == nil
}

func (m *Manager) mixedPort() int {
	if m.cfg != nil && m.cfg.Core.MixedPort > 0 {
		return m.cfg.Core.MixedPort
	}
	return 7897
}

func (m *Manager) workdir() string {
	if m.cfg != nil && strings.TrimSpace(m.cfg.Core.Workdir) != "" {
		return m.cfg.Core.Workdir
	}
	return m.paths.RuntimeDir
}

func (m *Manager) configPath() string {
	if m.cfg != nil && strings.TrimSpace(m.cfg.Core.Config) != "" {
		return m.cfg.Core.Config
	}
	return m.paths.RuntimeConfig
}

func (m *Manager) socketPath() string {
	if m.cfg != nil && strings.TrimSpace(m.cfg.API.Socket) != "" {
		return m.cfg.API.Socket
	}
	return m.paths.SocketPath
}

func (m *Manager) stopPIDFileProcess() error {
	if strings.TrimSpace(m.paths.PIDFile) == "" {
		return nil
	}
	pid, err := readPIDFile(m.paths.PIDFile)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		_ = os.Remove(m.paths.PIDFile)
		return fmt.Errorf("read pid file %s: %w", m.paths.PIDFile, err)
	}

	if pid > 0 {
		if err := terminatePID(pid, m.gracePeriod, m.pollInterval); err != nil {
			_ = os.Remove(m.paths.PIDFile)
			return err
		}
	}
	if err := os.Remove(m.paths.PIDFile); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("remove pid file %s: %w", m.paths.PIDFile, err)
	}
	return nil
}

func terminateChild(cmd *exec.Cmd, waitCh <-chan error, sig os.Signal, grace time.Duration) error {
	if sig == nil {
		sig = syscall.SIGTERM
	}
	if cmd != nil && cmd.Process != nil {
		_ = cmd.Process.Signal(sig)
	}
	timer := time.NewTimer(grace)
	defer timer.Stop()

	select {
	case err := <-waitCh:
		return err
	case <-timer.C:
		if cmd != nil && cmd.Process != nil {
			_ = cmd.Process.Kill()
		}
		return <-waitCh
	}
}

func terminatePID(pid int, grace, pollInterval time.Duration) error {
	if err := syscall.Kill(pid, syscall.SIGTERM); err != nil {
		if errors.Is(err, syscall.ESRCH) {
			return nil
		}
		return fmt.Errorf("send SIGTERM to pid %d: %w", pid, err)
	}

	deadline := time.Now().Add(grace)
	for time.Now().Before(deadline) {
		if !processAlive(pid) {
			return nil
		}
		time.Sleep(pollInterval)
	}

	if err := syscall.Kill(pid, syscall.SIGKILL); err != nil && !errors.Is(err, syscall.ESRCH) {
		return fmt.Errorf("send SIGKILL to pid %d: %w", pid, err)
	}
	return nil
}

func processAlive(pid int) bool {
	if pid <= 0 {
		return false
	}
	err := syscall.Kill(pid, 0)
	return err == nil || errors.Is(err, syscall.EPERM)
}

func openLogFile(path string) (*os.File, error) {
	return openLogFileWithLimit(path, maxCoreLogBytes)
}

func openLogFileWithLimit(path string, maxBytes int64) (*os.File, error) {
	if strings.TrimSpace(path) == "" {
		return nil, fmt.Errorf("core log path must not be empty")
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, fmt.Errorf("create log directory for %s: %w", path, err)
	}
	if maxBytes > 0 {
		if info, err := os.Stat(path); err == nil && !info.IsDir() && info.Size() > maxBytes {
			_ = os.Rename(path, path+".1")
		}
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return nil, fmt.Errorf("open core log %s: %w", path, err)
	}
	return f, nil
}

func writePIDFile(path string, pid int) error {
	if strings.TrimSpace(path) == "" {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return fmt.Errorf("create pid directory: %w", err)
	}
	return os.WriteFile(path, []byte(strconv.Itoa(pid)+"\n"), 0o644)
}

func readPIDFile(path string) (int, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return 0, err
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(data)))
	if err != nil {
		return 0, fmt.Errorf("invalid pid value %q: %w", strings.TrimSpace(string(data)), err)
	}
	return pid, nil
}
