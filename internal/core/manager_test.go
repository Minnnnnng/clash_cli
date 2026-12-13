package core

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"clashctl/internal/autonomy"
	"clashctl/internal/config"
)

// TestHelperProcess acts as a fake mihomo binary when GO_WANT_HELPER_PROCESS=1.
func TestHelperProcess(t *testing.T) {
	if os.Getenv("GO_WANT_HELPER_PROCESS") != "1" {
		return
	}

	var args []string
	for i, a := range os.Args {
		if a == "--" {
			args = os.Args[i+1:]
			break
		}
	}

	isValidate := false
	for _, a := range args {
		if a == "-t" {
			isValidate = true
			break
		}
	}
	if isValidate {
		if os.Getenv("HELPER_VALIDATE_FAIL") == "1" {
			_, _ = fmt.Fprintln(os.Stderr, "invalid configuration file")
			os.Exit(1)
		}
		os.Exit(0)
	}

	if os.Getenv("HELPER_EXIT_EARLY") == "1" {
		_, _ = fmt.Fprintln(os.Stderr, "fatal startup error")
		os.Exit(2)
	}

	sigCh := make(chan os.Signal, 4)
	signal.Notify(sigCh, syscall.SIGTERM, syscall.SIGINT, syscall.SIGHUP)

	if sock := os.Getenv("HELPER_SOCK"); sock != "" {
		if err := os.WriteFile(sock, []byte("ready\n"), 0o600); err != nil {
			_, _ = fmt.Fprintf(os.Stderr, "write sock marker %s: %v\n", sock, err)
			os.Exit(1)
		}
	}

	_, _ = fmt.Fprintln(os.Stdout, "helper mihomo started")

	for sig := range sigCh {
		if sig == syscall.SIGTERM && os.Getenv("HELPER_IGNORE_SIGTERM") == "1" {
			continue
		}
		os.Exit(0)
	}
}

type fakeAPI struct {
	mu      sync.Mutex
	version string
	err     error
}

func (f *fakeAPI) Version(_ context.Context) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.err != nil {
		return "", f.err
	}
	if f.version == "" {
		return "", errors.New("api unreachable")
	}
	return f.version, nil
}

func (f *fakeAPI) set(ver string, err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.version = ver
	f.err = err
}

// fileMarkerAPIClient treats presence of sockPath as an active core API in sandboxed tests.
type fileMarkerAPIClient struct {
	sockPath string
	version  string
}

func (f *fileMarkerAPIClient) Version(_ context.Context) (string, error) {
	data, err := os.ReadFile(f.sockPath)
	if err != nil {
		return "", err
	}
	if strings.TrimSpace(string(data)) != "ready" {
		return "", errors.New("socket not ready")
	}
	return f.version, nil
}

type fakeService struct {
	mu             sync.Mutex
	plistExists    bool
	loaded         bool
	bootstrapCalls int
	kickstartCalls int
	unloadCalls    int
	onBootstrap    func()
	onKickstart    func()
	onUnload       func()
}

func (f *fakeService) PlistExists() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.plistExists
}

func (f *fakeService) IsLoaded(_ context.Context) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.loaded
}

func (f *fakeService) Bootstrap(_ context.Context) error {
	f.mu.Lock()
	f.bootstrapCalls++
	f.loaded = true
	cb := f.onBootstrap
	f.mu.Unlock()
	if cb != nil {
		cb()
	}
	return nil
}

func (f *fakeService) Kickstart(_ context.Context) error {
	f.mu.Lock()
	f.kickstartCalls++
	cb := f.onKickstart
	f.mu.Unlock()
	if cb != nil {
		cb()
	}
	return nil
}

func (f *fakeService) Unload(_ context.Context) error {
	f.mu.Lock()
	f.unloadCalls++
	f.loaded = false
	cb := f.onUnload
	f.mu.Unlock()
	if cb != nil {
		cb()
	}
	return nil
}

type fakeProxy struct {
	mu       sync.Mutex
	enabled  bool
	onCalls  int
	offCalls int
}

func (f *fakeProxy) On(_ context.Context) ([]string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.onCalls++
	f.enabled = true
	return []string{"Wi-Fi"}, nil
}

func (f *fakeProxy) Off(_ context.Context) ([]string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.offCalls++
	f.enabled = false
	return []string{"Wi-Fi"}, nil
}

func (f *fakeProxy) IsAnyEnabled(_ context.Context) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.enabled, nil
}

type fakeBuilder struct {
	mu    sync.Mutex
	calls int
	err   error
}

func (f *fakeBuilder) BuildAndValidate(_ context.Context) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls++
	return f.err
}

func writeHelperWrapper(t *testing.T, dir string, sockPath string, extraEnv ...string) string {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatalf("os.Executable: %v", err)
	}
	wrapper := filepath.Join(dir, "mihomo")
	var envLines strings.Builder
	envLines.WriteString("export GO_WANT_HELPER_PROCESS=1\n")
	if sockPath != "" {
		fmt.Fprintf(&envLines, "export HELPER_SOCK=%q\n", sockPath)
	}
	for _, kv := range extraEnv {
		fmt.Fprintf(&envLines, "export %s\n", kv)
	}
	script := fmt.Sprintf("#!/bin/sh\n%sexec %q -test.run=^TestHelperProcess$ -- \"$@\"\n", envLines.String(), exe)
	if err := os.WriteFile(wrapper, []byte(script), 0o755); err != nil {
		t.Fatalf("write helper wrapper: %v", err)
	}
	return wrapper
}

func newTestPathsAndConfig(t *testing.T, port int, sockPath, binPath string) (config.Paths, *config.Config) {
	t.Helper()
	root := t.TempDir()
	paths := config.PathsFromHome(root)
	paths.SocketPath = sockPath
	if err := config.EnsureDirs(paths); err != nil {
		t.Fatalf("EnsureDirs: %v", err)
	}
	if err := os.WriteFile(paths.RuntimeConfig, []byte("mixed-port: 7897\n"), 0o644); err != nil {
		t.Fatalf("write runtime config: %v", err)
	}
	cfg := config.DefaultConfigWithPaths(paths)
	cfg.Core.Binary = binPath
	cfg.Core.MixedPort = port
	cfg.API.Socket = sockPath
	return paths, cfg
}

func fileExists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

func TestManager_Boot_LifecycleAndSignal(t *testing.T) {
	sockPath := tempSocketPath(t)
	binDir := t.TempDir()
	bin := writeHelperWrapper(t, binDir, sockPath)

	paths, cfg := newTestPathsAndConfig(t, 7897, sockPath, bin)
	cfg.Proxy.Enabled = true

	api := &fileMarkerAPIClient{sockPath: sockPath, version: "v1.18.10"}
	proxy := &fakeProxy{}

	mgr := NewManager(cfg, paths, api, nil, proxy, nil)
	mgr.bootTimeout = 5 * time.Second
	mgr.gracePeriod = 3 * time.Second
	mgr.pollInterval = 25 * time.Millisecond
	mgr.isPortOpenFn = func(context.Context, int) bool { return fileExists(sockPath) }

	ctx, cancel := context.WithCancel(context.Background())
	errCh := make(chan error, 1)
	go func() {
		errCh <- mgr.Boot(ctx)
	}()

	deadline := time.Now().Add(4 * time.Second)
	for time.Now().Before(deadline) {
		proxy.mu.Lock()
		on := proxy.onCalls
		proxy.mu.Unlock()
		if on > 0 {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}

	proxy.mu.Lock()
	if proxy.onCalls != 1 {
		proxy.mu.Unlock()
		cancel()
		t.Fatalf("expected proxy.On to be called once, got %d", proxy.onCalls)
	}
	proxy.mu.Unlock()

	cancel()
	select {
	case err := <-errCh:
		if err != nil {
			logData, _ := os.ReadFile(paths.CoreLog)
			t.Fatalf("expected clean exit on SIGTERM after ctx cancel, got %v (log=%q)", err, string(logData))
		}
	case <-time.After(4 * time.Second):
		t.Fatal("Boot did not exit after context cancellation")
	}

	logData, err := os.ReadFile(paths.CoreLog)
	if err != nil {
		t.Fatalf("read core log: %v", err)
	}
	if !strings.Contains(string(logData), "helper mihomo started") {
		t.Fatalf("expected child output in CoreLog, got %q", string(logData))
	}
}

func TestManager_Boot_SigkillFallback(t *testing.T) {
	sockPath := tempSocketPath(t)
	binDir := t.TempDir()
	bin := writeHelperWrapper(t, binDir, sockPath, "HELPER_IGNORE_SIGTERM=1")

	paths, cfg := newTestPathsAndConfig(t, 7897, sockPath, bin)
	cfg.Proxy.Enabled = false

	api := &fileMarkerAPIClient{sockPath: sockPath, version: "v1.18.10"}
	mgr := NewManager(cfg, paths, api, nil, nil, nil)
	mgr.bootTimeout = 5 * time.Second
	mgr.gracePeriod = 200 * time.Millisecond
	mgr.pollInterval = 25 * time.Millisecond
	mgr.isPortOpenFn = func(context.Context, int) bool { return fileExists(sockPath) }

	ctx, cancel := context.WithCancel(context.Background())
	errCh := make(chan error, 1)
	go func() {
		errCh <- mgr.Boot(ctx)
	}()

	deadline := time.Now().Add(4 * time.Second)
	for time.Now().Before(deadline) {
		if _, err := api.Version(context.Background()); err == nil {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}

	cancel()
	select {
	case err := <-errCh:
		if err == nil || !strings.Contains(err.Error(), "killed") {
			t.Fatalf("expected SIGKILL exit after grace period, got %v", err)
		}
	case <-time.After(4 * time.Second):
		t.Fatal("Boot did not force-kill unresponsive child")
	}
}

func TestManager_Boot_InvalidConfig(t *testing.T) {
	sockPath := tempSocketPath(t)
	binDir := t.TempDir()
	bin := writeHelperWrapper(t, binDir, sockPath, "HELPER_VALIDATE_FAIL=1")

	paths, cfg := newTestPathsAndConfig(t, 7897, sockPath, bin)
	proxy := &fakeProxy{}
	mgr := NewManager(cfg, paths, &fileMarkerAPIClient{sockPath: sockPath, version: "v1"}, nil, proxy, nil)

	err := mgr.Boot(context.Background())
	if err == nil || !strings.Contains(err.Error(), "invalid configuration file") {
		t.Fatalf("expected config validation failure, got %v", err)
	}
	if proxy.onCalls != 0 {
		t.Fatalf("expected proxy.On not to be called, got %d", proxy.onCalls)
	}
}

func TestManager_Start_AlreadyRunning(t *testing.T) {
	sockPath := tempSocketPath(t)
	paths, cfg := newTestPathsAndConfig(t, 7897, sockPath, "/nonexistent")

	api := &fakeAPI{version: "v1.18.0"}
	svc := &fakeService{plistExists: true}
	mgr := NewManager(cfg, paths, api, svc, nil, nil)

	if err := mgr.Start(context.Background()); err != nil {
		t.Fatalf("expected nil when already running, got %v", err)
	}
	if svc.bootstrapCalls != 0 || svc.kickstartCalls != 0 {
		t.Fatalf("expected no service calls when API already up")
	}
}

func TestManager_Start_PortConflict_ClashVerge(t *testing.T) {
	sockPath := tempSocketPath(t)
	paths, cfg := newTestPathsAndConfig(t, 7897, sockPath, "/nonexistent")
	mgr := NewManager(cfg, paths, &fakeAPI{}, nil, nil, nil)
	mgr.checkPortConflictFn = func(context.Context, int) (*PortOwner, error) {
		return &PortOwner{PID: 8888, Command: "verge-mihomo", IsClashVerge: true}, nil
	}

	err := mgr.Start(context.Background())
	if err == nil || !strings.Contains(err.Error(), "Clash Verge") {
		t.Fatalf("expected Clash Verge port conflict error, got %v", err)
	}
}

func TestManager_Start_LaunchdPath(t *testing.T) {
	sockPath := tempSocketPath(t)
	paths, cfg := newTestPathsAndConfig(t, 7897, sockPath, "/nonexistent")
	cfg.Proxy.Enabled = true

	api := &fakeAPI{}
	proxy := &fakeProxy{}
	var portUp bool
	var mu sync.Mutex

	svc := &fakeService{
		plistExists: true,
		loaded:      false,
		onBootstrap: func() {
			mu.Lock()
			portUp = true
			mu.Unlock()
			api.set("v1.18.9", nil)
		},
	}

	mgr := NewManager(cfg, paths, api, svc, proxy, nil)
	mgr.startTimeout = 3 * time.Second
	mgr.pollInterval = 20 * time.Millisecond
	mgr.checkPortConflictFn = func(context.Context, int) (*PortOwner, error) { return nil, nil }
	mgr.isPortOpenFn = func(context.Context, int) bool {
		mu.Lock()
		defer mu.Unlock()
		return portUp
	}

	if err := mgr.Start(context.Background()); err != nil {
		t.Fatalf("Start via launchd failed: %v", err)
	}
	if svc.bootstrapCalls != 1 || svc.kickstartCalls != 0 {
		t.Fatalf("expected Bootstrap=1, Kickstart=0 when AutoStart=true; got %d, %d", svc.bootstrapCalls, svc.kickstartCalls)
	}
	if proxy.onCalls != 0 {
		t.Fatalf("expected Start not to call proxy.On on launchd path, got %d", proxy.onCalls)
	}

	// AutoStart=false must call both Bootstrap and Kickstart.
	api.set("", errors.New("down"))
	mu.Lock()
	portUp = false
	mu.Unlock()
	cfg.Service.AutoStart = false
	svc2 := &fakeService{
		plistExists: true,
		loaded:      false,
		onKickstart: func() {
			mu.Lock()
			portUp = true
			mu.Unlock()
			api.set("v1.18.9", nil)
		},
	}
	mgr2 := NewManager(cfg, paths, api, svc2, proxy, nil)
	mgr2.startTimeout = 3 * time.Second
	mgr2.pollInterval = 20 * time.Millisecond
	mgr2.checkPortConflictFn = func(context.Context, int) (*PortOwner, error) { return nil, nil }
	mgr2.isPortOpenFn = mgr.isPortOpenFn
	if err := mgr2.Start(context.Background()); err != nil {
		t.Fatalf("Start with AutoStart=false failed: %v", err)
	}
	if svc2.bootstrapCalls != 1 || svc2.kickstartCalls != 1 {
		t.Fatalf("expected Bootstrap=1, Kickstart=1 when AutoStart=false; got %d, %d", svc2.bootstrapCalls, svc2.kickstartCalls)
	}

	// Already loaded must call Kickstart only.
	api.set("", errors.New("down"))
	mu.Lock()
	portUp = false
	mu.Unlock()
	svc3 := &fakeService{
		plistExists: true,
		loaded:      true,
		onKickstart: svc2.onKickstart,
	}
	mgr3 := NewManager(cfg, paths, api, svc3, proxy, nil)
	mgr3.startTimeout = 3 * time.Second
	mgr3.pollInterval = 20 * time.Millisecond
	mgr3.checkPortConflictFn = func(context.Context, int) (*PortOwner, error) { return nil, nil }
	mgr3.isPortOpenFn = mgr.isPortOpenFn
	if err := mgr3.Start(context.Background()); err != nil {
		t.Fatalf("Start when already loaded failed: %v", err)
	}
	if svc3.bootstrapCalls != 0 || svc3.kickstartCalls != 1 {
		t.Fatalf("expected Bootstrap=0, Kickstart=1 when already loaded; got %d, %d", svc3.bootstrapCalls, svc3.kickstartCalls)
	}
}

func TestManager_StartDirect_Status_And_Stop(t *testing.T) {
	sockPath := tempSocketPath(t)
	binDir := t.TempDir()
	bin := writeHelperWrapper(t, binDir, sockPath)

	paths, cfg := newTestPathsAndConfig(t, 7897, sockPath, bin)
	cfg.Proxy.Enabled = true

	// Pre-create stale socket file to verify CleanStaleSocket runs during direct Start.
	if err := os.WriteFile(sockPath, nil, 0o600); err != nil {
		t.Fatalf("write stale socket: %v", err)
	}

	api := &fileMarkerAPIClient{sockPath: sockPath, version: "v1.18.10"}
	proxy := &fakeProxy{}
	mgr := NewManager(cfg, paths, api, nil, proxy, nil)
	mgr.startTimeout = 5 * time.Second
	mgr.gracePeriod = 3 * time.Second
	mgr.pollInterval = 25 * time.Millisecond
	mgr.checkPortConflictFn = func(context.Context, int) (*PortOwner, error) { return nil, nil }
	mgr.isPortOpenFn = func(context.Context, int) bool { return fileExists(sockPath) }
	mgr.cleanStaleSocketFn = func(p string) error {
		return cleanStaleSocketWith(p, func(string, time.Duration) error {
			return errors.New("stale")
		})
	}
	mgr.findProcessOwnerFn = func(context.Context, string) (int, string, error) { return 0, "", nil }

	if err := mgr.Start(context.Background()); err != nil {
		t.Fatalf("direct Start failed: %v", err)
	}
	t.Cleanup(func() { _ = mgr.Stop(context.Background()) })

	pid, err := readPIDFile(paths.PIDFile)
	if err != nil || pid <= 0 {
		t.Fatalf("expected valid PID file, got (%d, %v)", pid, err)
	}
	if proxy.onCalls != 1 {
		t.Fatalf("expected proxy.On once, got %d", proxy.onCalls)
	}

	st, err := mgr.Status(context.Background())
	if err != nil {
		t.Fatalf("Status failed: %v", err)
	}
	if !st.Running || !st.SocketUp || !st.PortOpen || st.PID != pid || st.ViaLaunchd {
		t.Fatalf("unexpected CoreStatus: %+v", st)
	}
	if st.Version != "v1.18.10" {
		t.Fatalf("Version = %q, want v1.18.10", st.Version)
	}

	if err := mgr.Stop(context.Background()); err != nil {
		t.Fatalf("Stop failed: %v", err)
	}
	if _, err := os.Stat(paths.PIDFile); !os.IsNotExist(err) {
		t.Fatalf("expected PIDFile removed on Stop, stat err: %v", err)
	}
	if _, err := os.Stat(sockPath); !os.IsNotExist(err) {
		t.Fatalf("expected stale socket removed on Stop, stat err: %v", err)
	}
	if proxy.offCalls != 1 {
		t.Fatalf("expected proxy.Off once, got %d", proxy.offCalls)
	}
}

func TestManager_Restart_InvalidConfigDoesNotStopCore(t *testing.T) {
	sockPath := tempSocketPath(t)
	paths, cfg := newTestPathsAndConfig(t, 7897, sockPath, "/nonexistent")

	api := &fakeAPI{version: "v1.18.0"}
	svc := &fakeService{plistExists: true, loaded: true}
	proxy := &fakeProxy{enabled: true}
	builder := &fakeBuilder{err: errors.New("broken merge.yaml")}

	mgr := NewManager(cfg, paths, api, svc, proxy, builder)

	err := mgr.Restart(context.Background())
	if err == nil || !strings.Contains(err.Error(), "broken merge.yaml") {
		t.Fatalf("expected builder error, got %v", err)
	}
	if builder.calls != 1 {
		t.Fatalf("expected BuildAndValidate called once, got %d", builder.calls)
	}
	if svc.unloadCalls != 0 || svc.kickstartCalls != 0 {
		t.Fatalf("running core must NOT be stopped/restarted on invalid config (unload=%d kickstart=%d)", svc.unloadCalls, svc.kickstartCalls)
	}
	if proxy.offCalls != 0 || proxy.onCalls != 0 {
		t.Fatalf("proxy must NOT be touched on failed Restart (off=%d on=%d)", proxy.offCalls, proxy.onCalls)
	}
	if !proxy.enabled {
		t.Fatal("proxy should remain enabled")
	}
}

func TestManager_Restart_RestoresProxyOnLaunchd(t *testing.T) {
	sockPath := tempSocketPath(t)
	paths, cfg := newTestPathsAndConfig(t, 7897, sockPath, "/nonexistent")
	cfg.Proxy.Enabled = true

	api := &fakeAPI{version: "v1.18.0"}
	proxy := &fakeProxy{enabled: true}
	builder := &fakeBuilder{}
	var portUp bool
	var mu sync.Mutex

	svc := &fakeService{
		plistExists: true,
		loaded:      true,
		onUnload: func() {
			api.set("", errors.New("stopped"))
			mu.Lock()
			portUp = false
			mu.Unlock()
		},
		onBootstrap: func() {
			mu.Lock()
			portUp = true
			mu.Unlock()
			api.set("v1.18.1", nil)
		},
	}

	mgr := NewManager(cfg, paths, api, svc, proxy, builder)
	mgr.startTimeout = 3 * time.Second
	mgr.pollInterval = 20 * time.Millisecond
	mgr.checkPortConflictFn = func(context.Context, int) (*PortOwner, error) { return nil, nil }
	mgr.isPortOpenFn = func(context.Context, int) bool {
		mu.Lock()
		defer mu.Unlock()
		return portUp
	}

	if err := mgr.Restart(context.Background()); err != nil {
		t.Fatalf("Restart failed: %v", err)
	}
	if builder.calls != 1 {
		t.Fatalf("expected BuildAndValidate once, got %d", builder.calls)
	}
	if svc.unloadCalls != 1 || svc.bootstrapCalls != 1 || svc.kickstartCalls != 0 {
		t.Fatalf("unexpected service calls: unload=%d bootstrap=%d kickstart=%d", svc.unloadCalls, svc.bootstrapCalls, svc.kickstartCalls)
	}
	if proxy.offCalls != 1 || proxy.onCalls != 1 || !proxy.enabled {
		t.Fatalf("expected proxy to be turned off and restored (off=%d on=%d enabled=%v)", proxy.offCalls, proxy.onCalls, proxy.enabled)
	}
}

func TestManager_BootBuildsConfig_And_LogRotation_And_StopDirectWaitReady(t *testing.T) {
	sockPath := tempSocketPath(t)
	binDir := t.TempDir()
	bin := writeHelperWrapper(t, binDir, sockPath)

	paths, cfg := newTestPathsAndConfig(t, 7897, sockPath, bin)
	cfg.Proxy.Enabled = false

	// Seed an oversized core.log to verify rotation to .1
	if err := os.WriteFile(paths.CoreLog, []byte("old log contents exceeding threshold\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	f, err := openLogFileWithLimit(paths.CoreLog, 10)
	if err != nil {
		t.Fatalf("openLogFileWithLimit: %v", err)
	}
	_ = f.Close()
	if _, err := os.Stat(paths.CoreLog + ".1"); err != nil {
		t.Fatalf("expected rotated log %s.1, err=%v", paths.CoreLog, err)
	}

	builder := &fakeBuilder{}
	api := &fileMarkerAPIClient{sockPath: sockPath, version: "v1.18.10"}
	mgr := NewManager(cfg, paths, api, nil, nil, builder)
	mgr.bootTimeout = 5 * time.Second
	mgr.startTimeout = 3 * time.Second
	mgr.gracePeriod = 2 * time.Second
	mgr.pollInterval = 25 * time.Millisecond
	mgr.isPortOpenFn = func(context.Context, int) bool { return fileExists(sockPath) }

	ctx, cancel := context.WithCancel(context.Background())
	errCh := make(chan error, 1)
	go func() { errCh <- mgr.Boot(ctx) }()

	if err := mgr.WaitReady(context.Background()); err != nil {
		cancel()
		t.Fatalf("WaitReady failed: %v", err)
	}
	if builder.calls != 1 {
		cancel()
		t.Fatalf("expected Boot to invoke builder once, got %d", builder.calls)
	}

	cancel()
	if err := <-errCh; err != nil {
		t.Fatalf("Boot exit error: %v", err)
	}

	// Verify StopDirect stops a PID-file process and cleans stale socket.
	if err := os.WriteFile(sockPath, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	mgr.cleanStaleSocketFn = func(p string) error {
		return cleanStaleSocketWith(p, func(string, time.Duration) error { return errors.New("stale") })
	}
	if err := mgr.StopDirect(context.Background()); err != nil {
		t.Fatalf("StopDirect: %v", err)
	}
	if _, err := os.Stat(sockPath); !os.IsNotExist(err) {
		t.Fatalf("expected stale socket removed after StopDirect")
	}
}

func TestManager_BootAutonomyLoopAndSupervisorPID(t *testing.T) {
	sockPath := tempSocketPath(t)
	binDir := t.TempDir()
	bin := writeHelperWrapper(t, binDir, sockPath)

	paths, cfg := newTestPathsAndConfig(t, 7897, sockPath, bin)
	cfg.Proxy.Enabled = true
	cfg.Proxy.Guard = true
	cfg.Proxy.GuardIntervalSec = 5
	cfg.Subscription.AutoUpdate = true
	cfg.Subscription.UpdateIntervalMin = 60
	if err := config.SaveConfig(paths.ConfigFile, cfg); err != nil {
		t.Fatal(err)
	}
	if err := config.SaveProfiles(paths.ProfilesFile, &config.ProfilesFile{
		Current: "sub",
		Profiles: []config.Profile{
			{Name: "sub", Type: "remote", URL: "https://example.com/sub", File: "sub.yaml", Updated: 0},
		},
	}); err != nil {
		t.Fatal(err)
	}

	api := &fileMarkerAPIClient{sockPath: sockPath, version: "v1.18.10"}
	proxy := &fakeProxy{}
	mgr := NewManager(cfg, paths, api, nil, proxy, nil)
	mgr.bootTimeout = 5 * time.Second
	mgr.startTimeout = 3 * time.Second
	mgr.gracePeriod = 2 * time.Second
	mgr.pollInterval = 20 * time.Millisecond
	mgr.isPortOpenFn = func(context.Context, int) bool { return fileExists(sockPath) }

	var mu sync.Mutex
	var guardCalls int
	var subCalls []string
	mgr.SetAutonomyDeps(AutonomyDeps{
		TickInterval: 20 * time.Millisecond,
		GuardFn: func(context.Context, config.ProxyConfig, int) ([]string, map[string]string, error) {
			mu.Lock()
			guardCalls++
			mu.Unlock()
			return []string{"Wi-Fi"}, nil, nil
		},
		SubUpdater: func(_ context.Context, name string) (string, error) {
			mu.Lock()
			subCalls = append(subCalls, name)
			mu.Unlock()
			return "unchanged", nil
		},
	})

	ctx, cancel := context.WithCancel(context.Background())
	errCh := make(chan error, 1)
	go func() { errCh <- mgr.Boot(ctx) }()

	if err := mgr.WaitReady(context.Background()); err != nil {
		cancel()
		t.Fatalf("WaitReady: %v", err)
	}

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		mu.Lock()
		g, s := guardCalls, len(subCalls)
		mu.Unlock()
		if g >= 1 && s >= 1 {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}

	stDuring, err := autonomy.LoadState(paths.AutonomyStateFile)
	if err != nil {
		cancel()
		t.Fatal(err)
	}
	if stDuring.SupervisorPID != os.Getpid() || stDuring.DesiredProxy != autonomy.DesiredProxyOn {
		cancel()
		t.Fatalf("unexpected live autonomy state: %+v", stDuring)
	}

	cancel()
	if err := <-errCh; err != nil {
		t.Fatalf("Boot exit error: %v", err)
	}

	stAfter, err := autonomy.LoadState(paths.AutonomyStateFile)
	if err != nil {
		t.Fatal(err)
	}
	if stAfter.SupervisorPID != 0 {
		t.Fatalf("expected SupervisorPID cleared on Boot exit, got %d", stAfter.SupervisorPID)
	}
	mu.Lock()
	defer mu.Unlock()
	if guardCalls == 0 || len(subCalls) != 1 || subCalls[0] != "sub" {
		t.Fatalf("unexpected autonomy calls: guard=%d sub=%v", guardCalls, subCalls)
	}
}
