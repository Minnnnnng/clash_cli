package doctor

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"syscall"

	"clashctl/internal/autonomy"
	"clashctl/internal/config"
	"clashctl/internal/core"
	"clashctl/internal/enhance"
	"clashctl/internal/sysproxy"
)

// Severity represents the outcome severity of a doctor diagnostic check.
type Severity int

const (
	OK Severity = iota
	Warn
	Fail
)

// String returns the uppercase severity label ("OK", "WARN", or "FAIL").
func (s Severity) String() string {
	switch s {
	case OK:
		return "OK"
	case Warn:
		return "WARN"
	case Fail:
		return "FAIL"
	default:
		return "UNKNOWN"
	}
}

// CheckResult describes the outcome of a single diagnostic check.
type CheckResult struct {
	Name    string
	Status  Severity
	Detail  string
	FixHint string
}

// APIClient checks reachability and version of the mihomo controller API.
type APIClient interface {
	Version(ctx context.Context) (string, error)
}

// ServiceInspector checks launchd plist presence and load state.
type ServiceInspector interface {
	PlistExists() bool
	IsLoaded(ctx context.Context) bool
}

// ProxyServiceStatus describes system proxy configuration for a single network service.
type ProxyServiceStatus struct {
	Service   string
	Enabled   bool
	HTTPPort  int
	HTTPSPort int
	SOCKSPort int
}

// FixAction describes a single deterministic remediation attempt by Doctor.Fix.
type FixAction struct {
	Target string `json:"target"`
	Status string `json:"status"` // "fixed", "skipped", "failed"
	Detail string `json:"detail"`
}

// ProxyFixer inspects and safely enables macOS system proxy settings.
type ProxyFixer interface {
	On(ctx context.Context) ([]string, error)
	Status(ctx context.Context) ([]sysproxy.ServiceStatus, error)
}

// ProxyInspector inspects macOS system proxy settings across active network services.
type ProxyInspector interface {
	Inspect(ctx context.Context) ([]ProxyServiceStatus, error)
}

// SystemInspector abstracts OS/process/binary inspections so doctor checks can be unit tested.
type SystemInspector interface {
	ResolveBinary(configured string) (string, error)
	FindProcessOwner(ctx context.Context, nameSubstr string) (pid int, user string, err error)
	CheckPortConflict(ctx context.Context, port int) (*core.PortOwner, error)
	ValidateConfig(ctx context.Context, binary, workdir, configPath string) error
}

type defaultSystemInspector struct{}

func (defaultSystemInspector) ResolveBinary(configured string) (string, error) {
	return config.ResolveBinary(configured)
}

func (defaultSystemInspector) FindProcessOwner(ctx context.Context, nameSubstr string) (int, string, error) {
	return core.FindProcessOwner(ctx, nameSubstr)
}

func (defaultSystemInspector) CheckPortConflict(ctx context.Context, port int) (*core.PortOwner, error) {
	return core.CheckPortConflict(ctx, port)
}

func (defaultSystemInspector) ValidateConfig(ctx context.Context, binary, workdir, configPath string) error {
	return core.ValidateConfig(ctx, binary, workdir, configPath)
}

// Input provides paths, optional config, and subsystem dependencies for Doctor.
type Input struct {
	Paths            config.Paths
	Config           *config.Config
	API              APIClient
	Service          ServiceInspector
	Proxy            ProxyInspector
	ProxyFixer       ProxyFixer
	System           SystemInspector
	CleanStaleSocket func(sockPath string) error
	ProcessAlive     func(pid int) bool
}

// Doctor executes diagnostic checks against a clashctl installation.
type Doctor struct {
	in               Input
	sys              SystemInspector
	cleanStaleSocket func(sockPath string) error
	processAlive     func(pid int) bool
}

// New constructs a Doctor with the supplied Input, defaulting nil System to OS-backed helpers.
func New(in Input) *Doctor {
	sys := in.System
	if sys == nil {
		sys = defaultSystemInspector{}
	}
	cleanSock := in.CleanStaleSocket
	if cleanSock == nil {
		cleanSock = core.CleanStaleSocket
	}
	procAlive := in.ProcessAlive
	if procAlive == nil {
		procAlive = defaultProcessAlive
	}
	return &Doctor{
		in:               in,
		sys:              sys,
		cleanStaleSocket: cleanSock,
		processAlive:     procAlive,
	}
}

// RunAll executes all 12 diagnostic checks in canonical order and returns their results.
func (d *Doctor) RunAll(ctx context.Context) []CheckResult {
	cfgRes, cfg := d.checkConfig()
	if cfg == nil {
		if d.in.Config != nil {
			cfg = d.in.Config
		} else {
			cfg = config.DefaultConfigWithPaths(d.in.Paths)
		}
	}

	binRes, resolvedBin := d.checkCoreBinary(cfg)
	sockPathRes := d.checkAPISocketPath(cfg)
	procRes, corePID := d.checkCoreProcess(ctx)
	apiRes := d.checkAPISocket(ctx)
	portRes := d.checkProxyPort(ctx, cfg, corePID)
	runtimeRes := d.checkRuntimeConfig(ctx, cfg, resolvedBin)
	geoRes := d.checkGeoData(cfg)
	sysProxyRes := d.checkSystemProxy(ctx, cfg)
	svcRes := d.checkLaunchdService(ctx)
	profileRes := d.checkProfileAndScripts()
	logsRes := d.checkLogs()

	return []CheckResult{
		cfgRes,
		binRes,
		sockPathRes,
		procRes,
		apiRes,
		portRes,
		runtimeRes,
		geoRes,
		sysProxyRes,
		svcRes,
		profileRes,
		logsRes,
	}
}

func (d *Doctor) checkConfig() (CheckResult, *config.Config) {
	const name = "config"
	path := d.in.Paths.ConfigFile
	if _, err := os.Stat(path); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return CheckResult{
				Name:    name,
				Status:  Fail,
				Detail:  fmt.Sprintf("%s not found", path),
				FixHint: "clashctl init",
			}, nil
		}
		return CheckResult{
			Name:    name,
			Status:  Fail,
			Detail:  fmt.Sprintf("stat %s: %v", path, err),
			FixHint: "check permissions on " + path,
		}, nil
	}

	cfg, err := config.LoadConfig(path)
	if err != nil {
		return CheckResult{
			Name:    name,
			Status:  Fail,
			Detail:  err.Error(),
			FixHint: "fix syntax or values in " + path,
		}, nil
	}
	if d.in.Paths.ConfigDir != "" {
		if cInfo, statErr := os.Stat(d.in.Paths.ConfigDir); statErr == nil && cInfo.IsDir() && cInfo.Mode().Perm() != 0o700 {
			return CheckResult{
				Name:    name,
				Status:  Warn,
				Detail:  fmt.Sprintf("%s loaded, but config dir %s mode is %04o (want 0700)", path, d.in.Paths.ConfigDir, cInfo.Mode().Perm()),
				FixHint: "clashctl doctor --fix",
			}, cfg
		}
	}
	return CheckResult{
		Name:   name,
		Status: OK,
		Detail: path,
	}, cfg
}

func (d *Doctor) checkCoreBinary(cfg *config.Config) (CheckResult, string) {
	const name = "core binary"
	bin, err := d.sys.ResolveBinary(cfg.Core.Binary)
	if err != nil {
		return CheckResult{
			Name:    name,
			Status:  Fail,
			Detail:  err.Error(),
			FixHint: "brew install mihomo",
		}, ""
	}
	return CheckResult{
		Name:   name,
		Status: OK,
		Detail: bin,
	}, bin
}

func (d *Doctor) checkAPISocketPath(cfg *config.Config) CheckResult {
	const name = "api socket path"
	sockPath := cfg.API.Socket
	if strings.TrimSpace(sockPath) == "" {
		sockPath = d.in.Paths.SocketPath
	}

	if err := config.ValidateSocketPath(sockPath); err != nil {
		return CheckResult{
			Name:    name,
			Status:  Fail,
			Detail:  err.Error(),
			FixHint: "set api.socket to a path shorter than 104 bytes",
		}
	}

	stateDir := d.in.Paths.StateDir
	info, err := os.Stat(stateDir)
	if err != nil {
		return CheckResult{
			Name:    name,
			Status:  Warn,
			Detail:  fmt.Sprintf("%s (%d/%d bytes), state dir missing: %v", sockPath, len(sockPath), config.MaxUnixSocketPathLen, err),
			FixHint: fmt.Sprintf("mkdir -p %s && chmod 700 %s", stateDir, stateDir),
		}
	}
	if !info.IsDir() {
		return CheckResult{
			Name:    name,
			Status:  Fail,
			Detail:  fmt.Sprintf("%s is not a directory", stateDir),
			FixHint: fmt.Sprintf("remove %s and run clashctl init", stateDir),
		}
	}
	if info.Mode().Perm() != 0o700 {
		return CheckResult{
			Name:    name,
			Status:  Warn,
			Detail:  fmt.Sprintf("%s (%d/%d bytes), state dir %s mode is %04o (want 0700)", sockPath, len(sockPath), config.MaxUnixSocketPathLen, stateDir, info.Mode().Perm()),
			FixHint: fmt.Sprintf("chmod 700 %s", stateDir),
		}
	}

	sockDir := filepath.Clean(filepath.Dir(sockPath))
	if sockDir != "" && sockDir != filepath.Clean(stateDir) && !isSharedTempDir(sockDir) {
		sInfo, err := os.Stat(sockDir)
		if err != nil {
			return CheckResult{
				Name:    name,
				Status:  Warn,
				Detail:  fmt.Sprintf("%s (%d/%d bytes), socket dir %s missing: %v", sockPath, len(sockPath), config.MaxUnixSocketPathLen, sockDir, err),
				FixHint: fmt.Sprintf("mkdir -p %s && chmod 700 %s", sockDir, sockDir),
			}
		}
		if !sInfo.IsDir() {
			return CheckResult{
				Name:    name,
				Status:  Fail,
				Detail:  fmt.Sprintf("socket parent %s is not a directory", sockDir),
				FixHint: fmt.Sprintf("fix api.socket path in %s", d.in.Paths.ConfigFile),
			}
		}
		if sInfo.Mode().Perm() != 0o700 {
			return CheckResult{
				Name:    name,
				Status:  Warn,
				Detail:  fmt.Sprintf("%s (%d/%d bytes), socket dir %s mode is %04o (want 0700)", sockPath, len(sockPath), config.MaxUnixSocketPathLen, sockDir, sInfo.Mode().Perm()),
				FixHint: fmt.Sprintf("chmod 700 %s", sockDir),
			}
		}
	}
	return CheckResult{
		Name:   name,
		Status: OK,
		Detail: fmt.Sprintf("%s (%d/%d bytes), state dir 0700", sockPath, len(sockPath), config.MaxUnixSocketPathLen),
	}
}

func (d *Doctor) checkCoreProcess(ctx context.Context) (CheckResult, int) {
	const name = "core process"
	pid, procUser, err := d.sys.FindProcessOwner(ctx, "mihomo")
	if err != nil {
		return CheckResult{
			Name:    name,
			Status:  Fail,
			Detail:  err.Error(),
			FixHint: "inspect running processes with ps",
		}, 0
	}
	if pid <= 0 {
		return CheckResult{
			Name:    name,
			Status:  Fail,
			Detail:  "no running mihomo process found",
			FixHint: "clashctl start",
		}, 0
	}
	detail := fmt.Sprintf("pid %d", pid)
	if procUser != "" {
		detail = fmt.Sprintf("pid %d (user %s)", pid, procUser)
	}
	return CheckResult{
		Name:   name,
		Status: OK,
		Detail: detail,
	}, pid
}

func (d *Doctor) checkAPISocket(ctx context.Context) CheckResult {
	const name = "api socket"
	if d.in.API == nil {
		return CheckResult{
			Name:    name,
			Status:  Fail,
			Detail:  "API client not configured",
			FixHint: "clashctl start",
		}
	}
	ver, err := d.in.API.Version(ctx)
	if err != nil {
		detail := err.Error()
		fixHint := "clashctl start"
		if sockPath := d.resolvedSocketPath(nil); sockPath != "" {
			if _, statErr := os.Stat(sockPath); statErr == nil {
				detail = fmt.Sprintf("%s (stale socket %s present)", detail, sockPath)
				fixHint = "clashctl doctor --fix && clashctl start"
			}
		}
		return CheckResult{
			Name:    name,
			Status:  Fail,
			Detail:  detail,
			FixHint: fixHint,
		}
	}
	return CheckResult{
		Name:   name,
		Status: OK,
		Detail: fmt.Sprintf("reachable (version %s)", ver),
	}
}

func (d *Doctor) checkProxyPort(ctx context.Context, cfg *config.Config, corePID int) CheckResult {
	const name = "proxy port"
	port := cfg.Core.MixedPort
	if port <= 0 {
		port = 7897
	}

	owner, err := d.sys.CheckPortConflict(ctx, port)
	if err != nil {
		return CheckResult{
			Name:    name,
			Status:  Fail,
			Detail:  err.Error(),
			FixHint: "check core.mixed_port in config.yaml",
		}
	}
	if owner == nil {
		return CheckResult{
			Name:    name,
			Status:  Fail,
			Detail:  fmt.Sprintf("127.0.0.1:%d is not listening", port),
			FixHint: "clashctl start",
		}
	}
	if owner.IsClashVerge {
		return CheckResult{
			Name:    name,
			Status:  Fail,
			Detail:  fmt.Sprintf("127.0.0.1:%d occupied by Clash Verge (%s, pid %d)", port, owner.Command, owner.PID),
			FixHint: "quit Clash Verge.app",
		}
	}
	cmdLower := strings.ToLower(owner.Command)
	isMihomoCmd := strings.Contains(cmdLower, "mihomo")
	if owner.PID > 0 && !isMihomoCmd && (corePID <= 0 || owner.PID != corePID) {
		return CheckResult{
			Name:    name,
			Status:  Fail,
			Detail:  fmt.Sprintf("127.0.0.1:%d occupied by %s (pid %d)", port, owner.Command, owner.PID),
			FixHint: fmt.Sprintf("stop pid %d or change core.mixed_port", owner.PID),
		}
	}
	if owner.PID == 0 && corePID <= 0 {
		return CheckResult{
			Name:    name,
			Status:  Warn,
			Detail:  fmt.Sprintf("127.0.0.1:%d is listening (owner unknown)", port),
			FixHint: fmt.Sprintf("check listener on port %d with lsof", port),
		}
	}
	return CheckResult{
		Name:   name,
		Status: OK,
		Detail: fmt.Sprintf("127.0.0.1:%d listening", port),
	}
}

func (d *Doctor) checkRuntimeConfig(ctx context.Context, cfg *config.Config, bin string) CheckResult {
	const name = "runtime config"
	runtimeCfg := cfg.Core.Config
	if strings.TrimSpace(runtimeCfg) == "" {
		runtimeCfg = d.in.Paths.RuntimeConfig
	}
	workdir := cfg.Core.Workdir
	if strings.TrimSpace(workdir) == "" {
		workdir = d.in.Paths.RuntimeDir
	}

	if _, err := os.Stat(runtimeCfg); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return CheckResult{
				Name:    name,
				Status:  Fail,
				Detail:  fmt.Sprintf("%s not found", runtimeCfg),
				FixHint: "clashctl restart",
			}
		}
		return CheckResult{
			Name:    name,
			Status:  Fail,
			Detail:  fmt.Sprintf("stat %s: %v", runtimeCfg, err),
			FixHint: "check permissions on " + runtimeCfg,
		}
	}

	if bin == "" {
		return CheckResult{
			Name:    name,
			Status:  Warn,
			Detail:  fmt.Sprintf("%s exists, skipped mihomo -t (core binary missing)", runtimeCfg),
			FixHint: "brew install mihomo",
		}
	}

	if err := d.sys.ValidateConfig(ctx, bin, workdir, runtimeCfg); err != nil {
		return CheckResult{
			Name:    name,
			Status:  Fail,
			Detail:  err.Error(),
			FixHint: "fix profile/enhancements and run clashctl restart",
		}
	}
	return CheckResult{
		Name:   name,
		Status: OK,
		Detail: fmt.Sprintf("%s valid", runtimeCfg),
	}
}

func (d *Doctor) checkGeoData(cfg *config.Config) CheckResult {
	const name = "geo data"
	runtimeDir := ""
	if cfg != nil {
		runtimeDir = strings.TrimSpace(cfg.Core.Workdir)
	}
	if runtimeDir == "" {
		runtimeDir = d.in.Paths.RuntimeDir
	}

	files := []string{"Country.mmdb", "geoip.dat", "geosite.dat"}
	var missing []string
	for _, f := range files {
		p := filepath.Join(runtimeDir, f)
		info, err := os.Stat(p)
		if err != nil || info.IsDir() || info.Size() == 0 {
			missing = append(missing, f)
		}
	}

	if len(missing) > 0 {
		return CheckResult{
			Name:    name,
			Status:  Warn,
			Detail:  fmt.Sprintf("missing in %s: %s", runtimeDir, strings.Join(missing, ", ")),
			FixHint: fmt.Sprintf("start core to auto-download or copy %s into %s", strings.Join(missing, ", "), runtimeDir),
		}
	}
	if st, err := autonomy.LoadState(d.in.Paths.AutonomyStateFile); err == nil && st != nil && st.GeoData.LastOutcome == "failed" {
		return CheckResult{
			Name:    name,
			Status:  Warn,
			Detail:  fmt.Sprintf("files present, but last background refresh failed: %s", st.GeoData.LastError),
			FixHint: "clashctl providers update --type all or check clashctl log --autonomy",
		}
	}
	return CheckResult{
		Name:   name,
		Status: OK,
		Detail: "Country.mmdb, geoip.dat, geosite.dat present",
	}
}

func (d *Doctor) checkSystemProxy(ctx context.Context, cfg *config.Config) CheckResult {
	const name = "system proxy"
	if d.in.Proxy == nil {
		return CheckResult{
			Name:    name,
			Status:  Warn,
			Detail:  "proxy inspector not configured",
			FixHint: "clashctl on",
		}
	}

	services, err := d.in.Proxy.Inspect(ctx)
	if err != nil {
		return CheckResult{
			Name:    name,
			Status:  Warn,
			Detail:  err.Error(),
			FixHint: "clashctl on",
		}
	}

	port := cfg.Core.MixedPort
	if port <= 0 {
		port = 7897
	}

	var enabledServices []string
	var mismatches []string
	for _, svc := range services {
		if !svc.Enabled {
			continue
		}
		enabledServices = append(enabledServices, svc.Service)
		if svc.HTTPPort == 0 && svc.HTTPSPort == 0 && svc.SOCKSPort == 0 {
			mismatches = append(mismatches, fmt.Sprintf("%s has no proxy port set", svc.Service))
			continue
		}
		if (svc.HTTPPort > 0 && svc.HTTPPort != port) ||
			(svc.HTTPSPort > 0 && svc.HTTPSPort != port) ||
			(svc.SOCKSPort > 0 && svc.SOCKSPort != port) {
			mismatches = append(mismatches, fmt.Sprintf("%s uses %d/%d/%d", svc.Service, svc.HTTPPort, svc.HTTPSPort, svc.SOCKSPort))
		}
	}

	if len(enabledServices) == 0 {
		detail := "system proxy is disabled"
		if st, stErr := autonomy.LoadState(d.in.Paths.AutonomyStateFile); stErr == nil && st != nil && st.DesiredProxy == autonomy.DesiredProxyOff {
			detail = "system proxy is disabled (paused by user via off/TUI)"
		}
		return CheckResult{
			Name:    name,
			Status:  Warn,
			Detail:  detail,
			FixHint: "clashctl on",
		}
	}
	if len(mismatches) > 0 {
		return CheckResult{
			Name:    name,
			Status:  Warn,
			Detail:  fmt.Sprintf("proxy port mismatch (expected %d): %s", port, strings.Join(mismatches, "; ")),
			FixHint: "clashctl on",
		}
	}
	if st, stErr := autonomy.LoadState(d.in.Paths.AutonomyStateFile); stErr == nil && st != nil && len(st.Guard.SkippedConflicts) > 0 {
		return CheckResult{
			Name:    name,
			Status:  Warn,
			Detail:  fmt.Sprintf("enabled on %s (port %d), guard skipped third-party proxy: %s", strings.Join(enabledServices, ", "), port, formatConflictSummary(st.Guard.SkippedConflicts)),
			FixHint: "quit third-party proxy if unintended, or inspect clashctl log --autonomy",
		}
	}
	return CheckResult{
		Name:   name,
		Status: OK,
		Detail: fmt.Sprintf("enabled on %s (port %d)", strings.Join(enabledServices, ", "), port),
	}
}

func (d *Doctor) checkLaunchdService(ctx context.Context) CheckResult {
	const name = "launchd service"
	userPlist := d.in.Paths.PlistPath
	sysPlist := d.in.Paths.SystemPlistPathForLabel("")
	if cfgLabel := ""; d.in.Config != nil && d.in.Config.Service.Label != "" {
		cfgLabel = d.in.Config.Service.Label
		userPlist = d.in.Paths.PlistPathForLabel(cfgLabel)
		sysPlist = d.in.Paths.SystemPlistPathForLabel(cfgLabel)
	}
	if sysPlist != "" && userPlist != "" && fileExists(userPlist) && fileExists(sysPlist) {
		return CheckResult{
			Name:    name,
			Status:  Warn,
			Detail:  fmt.Sprintf("both user LaunchAgent (%s) and system LaunchDaemon (%s) exist", userPlist, sysPlist),
			FixHint: "keep one mode: clashctl service disable (or sudo clashctl service disable --system)",
		}
	}
	if d.in.Service == nil {
		return CheckResult{
			Name:    name,
			Status:  Warn,
			Detail:  "service inspector not configured",
			FixHint: "clashctl service enable",
		}
	}
	if !d.in.Service.PlistExists() {
		if sysPlist != "" && fileExists(sysPlist) {
			return CheckResult{
				Name:   name,
				Status: OK,
				Detail: fmt.Sprintf("system LaunchDaemon plist installed (%s)", sysPlist),
			}
		}
		return CheckResult{
			Name:    name,
			Status:  Warn,
			Detail:  "launchd plist not installed",
			FixHint: "clashctl service enable",
		}
	}
	if !d.in.Service.IsLoaded(ctx) {
		return CheckResult{
			Name:    name,
			Status:  Warn,
			Detail:  "launchd plist installed but service is not loaded",
			FixHint: "clashctl service enable",
		}
	}
	return CheckResult{
		Name:   name,
		Status: OK,
		Detail: "user LaunchAgent plist installed and loaded",
	}
}

func fileExists(path string) bool {
	info, err := os.Stat(path)
	return err == nil && !info.IsDir()
}

func (d *Doctor) checkProfileAndScripts() CheckResult {
	const name = "profile & scripts"
	profilesFile := d.in.Paths.ProfilesFile
	if _, err := os.Stat(profilesFile); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return CheckResult{
				Name:    name,
				Status:  Warn,
				Detail:  fmt.Sprintf("%s not found", profilesFile),
				FixHint: "clashctl profile add <name> <url>",
			}
		}
		return CheckResult{
			Name:    name,
			Status:  Fail,
			Detail:  fmt.Sprintf("stat %s: %v", profilesFile, err),
			FixHint: "check permissions on " + profilesFile,
		}
	}

	pf, err := config.LoadProfiles(profilesFile)
	if err != nil {
		return CheckResult{
			Name:    name,
			Status:  Fail,
			Detail:  err.Error(),
			FixHint: "fix syntax in " + profilesFile,
		}
	}

	cur, err := pf.CurrentProfile()
	if err != nil {
		return CheckResult{
			Name:    name,
			Status:  Fail,
			Detail:  err.Error(),
			FixHint: "clashctl profile use <name>",
		}
	}

	profilePath := resolveExistingOrDefault(cur.File, d.in.Paths.ProfilesDir, d.in.Paths.ConfigDir)
	if profilePath == "" {
		return CheckResult{
			Name:    name,
			Status:  Fail,
			Detail:  fmt.Sprintf("current profile %q has empty file path", cur.Name),
			FixHint: "clashctl profile update",
		}
	}
	if _, err := os.Stat(profilePath); err != nil {
		return CheckResult{
			Name:    name,
			Status:  Fail,
			Detail:  fmt.Sprintf("current profile %q file %s missing: %v", cur.Name, profilePath, err),
			FixHint: "clashctl profile update",
		}
	}

	if strings.TrimSpace(cur.Option.Script) != "" {
		scriptPath := resolveExistingOrDefault(cur.Option.Script, d.in.Paths.ProfilesDir, d.in.Paths.ConfigDir)
		data, err := os.ReadFile(scriptPath)
		if err != nil {
			return CheckResult{
				Name:    name,
				Status:  Warn,
				Detail:  fmt.Sprintf("profile %q script %s unreadable: %v", cur.Name, scriptPath, err),
				FixHint: "restore script or clear option.script in profiles.yaml",
			}
		}
		if !enhance.IsTrivialScript(string(data)) {
			return CheckResult{
				Name:    name,
				Status:  Warn,
				Detail:  fmt.Sprintf("profile %q uses non-trivial JS script %s (JS scripts are not executed by clashctl)", cur.Name, scriptPath),
				FixHint: "migrate JS logic to YAML merge/rules/proxies/groups",
			}
		}
	}

	if globalScript, ok := findGlobalScript(d.in.Paths.ProfilesDir, d.in.Paths.ConfigDir); ok {
		data, err := os.ReadFile(globalScript)
		if err == nil && !enhance.IsTrivialScript(string(data)) {
			return CheckResult{
				Name:    name,
				Status:  Warn,
				Detail:  fmt.Sprintf("non-trivial %s found (JS scripts are not executed by clashctl)", globalScript),
				FixHint: "migrate JS logic to YAML merge/rules/proxies/groups",
			}
		}
	}

	if st, stErr := autonomy.LoadState(d.in.Paths.AutonomyStateFile); stErr == nil && st != nil {
		if subSt, ok := st.Subscriptions[cur.Name]; ok && subSt.LastOutcome == "failed" {
			return CheckResult{
				Name:    name,
				Status:  Warn,
				Detail:  fmt.Sprintf("current profile %q (%s), last background update failed: %s", cur.Name, profilePath, subSt.LastError),
				FixHint: "clashctl profile update " + cur.Name,
			}
		}
	}

	return CheckResult{
		Name:   name,
		Status: OK,
		Detail: fmt.Sprintf("current profile %q (%s)", cur.Name, profilePath),
	}
}

func (d *Doctor) checkLogs() CheckResult {
	const name = "logs"
	logsDir := d.in.Paths.LogsDir
	info, err := os.Stat(logsDir)
	if err != nil {
		return CheckResult{
			Name:    name,
			Status:  Fail,
			Detail:  fmt.Sprintf("%s not accessible: %v", logsDir, err),
			FixHint: "clashctl init",
		}
	}
	if !info.IsDir() {
		return CheckResult{
			Name:    name,
			Status:  Fail,
			Detail:  fmt.Sprintf("%s is not a directory", logsDir),
			FixHint: fmt.Sprintf("remove %s and run clashctl init", logsDir),
		}
	}

	tmp, err := os.CreateTemp(logsDir, ".doctor-write-*")
	if err != nil {
		return CheckResult{
			Name:    name,
			Status:  Fail,
			Detail:  fmt.Sprintf("%s is not writable: %v", logsDir, err),
			FixHint: fmt.Sprintf("chmod u+w %s", logsDir),
		}
	}
	tmpPath := tmp.Name()
	_ = tmp.Close()
	_ = os.Remove(tmpPath)

	return CheckResult{
		Name:   name,
		Status: OK,
		Detail: fmt.Sprintf("%s writable", logsDir),
	}
}

func resolveExistingOrDefault(p string, dirs ...string) string {
	p = strings.TrimSpace(p)
	if p == "" {
		return ""
	}
	if expanded, err := config.ExpandPath(p); err == nil {
		p = expanded
	}
	if filepath.IsAbs(p) {
		return p
	}
	for _, dir := range dirs {
		if strings.TrimSpace(dir) == "" {
			continue
		}
		cand := filepath.Join(dir, p)
		if _, err := os.Stat(cand); err == nil {
			return cand
		}
	}
	if len(dirs) > 0 && strings.TrimSpace(dirs[0]) != "" {
		return filepath.Join(dirs[0], p)
	}
	return p
}

func findGlobalScript(dirs ...string) (string, bool) {
	for _, dir := range dirs {
		if strings.TrimSpace(dir) == "" {
			continue
		}
		for _, name := range []string{"Script.js", "script.js"} {
			cand := filepath.Join(dir, name)
			if info, err := os.Stat(cand); err == nil && !info.IsDir() {
				return cand, true
			}
		}
	}
	return "", false
}

func isSharedTempDir(dir string) bool {
	clean := filepath.Clean(dir)
	sysTmp := filepath.Clean(os.TempDir())
	return clean == "/tmp" || clean == "/private/tmp" || clean == sysTmp
}

// Fix applies deterministic, low-risk remediations (0700 directory permissions,
// missing standard dirs, stale socket/PID cleanup, and safe dead-port system
// proxy repair without overwriting active third-party proxies or starting an offline core),
// then re-runs all 12 diagnostic checks.
func (d *Doctor) Fix(ctx context.Context) ([]FixAction, []CheckResult) {
	var fixes []FixAction

	_, cfg := d.checkConfig()
	if cfg == nil {
		if d.in.Config != nil {
			cfg = d.in.Config
		} else {
			cfg = config.DefaultConfigWithPaths(d.in.Paths)
		}
	}

	// 1. Standard directories & 0700 secure directory permissions.
	for _, dir := range []string{
		d.in.Paths.ProfilesDir,
		d.in.Paths.RuntimeDir,
		d.in.Paths.BackupsDir,
		d.in.Paths.LogsDir,
	} {
		if strings.TrimSpace(dir) == "" {
			continue
		}
		if _, err := os.Stat(dir); errors.Is(err, os.ErrNotExist) {
			if err := os.MkdirAll(dir, 0o755); err != nil {
				fixes = append(fixes, FixAction{Target: dir, Status: "failed", Detail: err.Error()})
			} else {
				fixes = append(fixes, FixAction{Target: dir, Status: "fixed", Detail: "created missing directory"})
			}
		}
	}

	secureDirs := []string{d.in.Paths.ConfigDir, d.in.Paths.StateDir}
	sockPath := d.resolvedSocketPath(cfg)
	if sockPath != "" {
		sockDir := filepath.Clean(filepath.Dir(sockPath))
		if sockDir != "" && sockDir != filepath.Clean(d.in.Paths.StateDir) && !isSharedTempDir(sockDir) {
			secureDirs = append(secureDirs, sockDir)
		}
	}
	for _, dir := range secureDirs {
		if strings.TrimSpace(dir) == "" {
			continue
		}
		info, err := os.Stat(dir)
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				if mkErr := os.MkdirAll(dir, 0o700); mkErr != nil {
					fixes = append(fixes, FixAction{Target: dir, Status: "failed", Detail: mkErr.Error()})
				} else {
					fixes = append(fixes, FixAction{Target: dir, Status: "fixed", Detail: "created secure directory (0700)"})
				}
			}
			continue
		}
		if !info.IsDir() {
			fixes = append(fixes, FixAction{Target: dir, Status: "failed", Detail: "path exists and is not a directory"})
			continue
		}
		if info.Mode().Perm() != 0o700 {
			oldPerm := info.Mode().Perm()
			if chErr := os.Chmod(dir, 0o700); chErr != nil {
				fixes = append(fixes, FixAction{Target: dir, Status: "failed", Detail: chErr.Error()})
			} else {
				fixes = append(fixes, FixAction{Target: dir, Status: "fixed", Detail: fmt.Sprintf("chmod %04o -> 0700", oldPerm)})
			}
		}
	}

	if logsDir := d.in.Paths.LogsDir; strings.TrimSpace(logsDir) != "" {
		if info, err := os.Stat(logsDir); err == nil && info.IsDir() && info.Mode().Perm()&0o200 == 0 {
			if chErr := os.Chmod(logsDir, info.Mode().Perm()|0o700); chErr != nil {
				fixes = append(fixes, FixAction{Target: logsDir, Status: "failed", Detail: chErr.Error()})
			} else {
				fixes = append(fixes, FixAction{Target: logsDir, Status: "fixed", Detail: "restored owner write permission"})
			}
		}
	}

	// 2. Stale Unix socket & dead PID file cleanup.
	apiUp := false
	if d.in.API != nil {
		if _, err := d.in.API.Version(ctx); err == nil {
			apiUp = true
		}
	}
	if !apiUp && sockPath != "" {
		if _, err := os.Stat(sockPath); err == nil {
			if cleanErr := d.cleanStaleSocket(sockPath); cleanErr != nil {
				fixes = append(fixes, FixAction{Target: sockPath, Status: "skipped", Detail: cleanErr.Error()})
			} else {
				fixes = append(fixes, FixAction{Target: sockPath, Status: "fixed", Detail: "removed stale unix socket"})
			}
		}
	}
	if pidFile := d.in.Paths.PIDFile; strings.TrimSpace(pidFile) != "" {
		if data, err := os.ReadFile(pidFile); err == nil {
			pid, parseErr := strconv.Atoi(strings.TrimSpace(string(data)))
			if parseErr != nil || pid <= 0 || !d.processAlive(pid) {
				if rmErr := os.Remove(pidFile); rmErr != nil && !errors.Is(rmErr, os.ErrNotExist) {
					fixes = append(fixes, FixAction{Target: pidFile, Status: "failed", Detail: rmErr.Error()})
				} else {
					fixes = append(fixes, FixAction{Target: pidFile, Status: "fixed", Detail: "removed stale core.pid"})
				}
			}
		}
	}

	// 3. Safe system proxy drift remediation (only when core is online and desired_proxy != off).
	if action := d.fixSystemProxy(ctx, cfg, apiUp); action != nil {
		fixes = append(fixes, *action)
	}

	return fixes, d.RunAll(ctx)
}

func (d *Doctor) fixSystemProxy(ctx context.Context, cfg *config.Config, apiUp bool) *FixAction {
	if d.in.ProxyFixer == nil {
		return nil
	}
	port := cfg.Core.MixedPort
	if port <= 0 {
		port = 7897
	}
	statuses, err := d.in.ProxyFixer.Status(ctx)
	if err != nil {
		return &FixAction{Target: "system proxy", Status: "failed", Detail: err.Error()}
	}

	needsFix := false
	var foreign []string
	var foreignLocalPorts []int

	for _, st := range statuses {
		httpOK := st.HTTP.Enabled && st.HTTP.Server == "127.0.0.1" && st.HTTP.Port == port
		httpsOK := st.HTTPS.Enabled && st.HTTPS.Server == "127.0.0.1" && st.HTTPS.Port == port
		socksOK := !cfg.Proxy.Socks || (st.SOCKS.Enabled && st.SOCKS.Server == "127.0.0.1" && st.SOCKS.Port == port)
		if httpOK && httpsOK && socksOK {
			continue
		}
		needsFix = true
		for _, p := range []sysproxy.ProtoState{st.HTTP, st.HTTPS, st.SOCKS} {
			if !p.Enabled {
				continue
			}
			if p.Server != "" && p.Server != "127.0.0.1" {
				foreign = append(foreign, fmt.Sprintf("%s (%s:%d)", st.Name, p.Server, p.Port))
			} else if p.Server == "127.0.0.1" && p.Port > 0 && p.Port != port {
				foreignLocalPorts = append(foreignLocalPorts, p.Port)
			}
		}
	}
	if !needsFix {
		return nil
	}

	if st, stErr := autonomy.LoadState(d.in.Paths.AutonomyStateFile); stErr == nil && st != nil && st.DesiredProxy == autonomy.DesiredProxyOff {
		return &FixAction{Target: "system proxy", Status: "skipped", Detail: "paused by user (desired_proxy=off)"}
	}

	portOwner, portErr := d.sys.CheckPortConflict(ctx, port)
	if !apiUp || portErr != nil || portOwner == nil || portOwner.IsClashVerge {
		return &FixAction{Target: "system proxy", Status: "skipped", Detail: "mihomo core is offline; run clashctl start first"}
	}

	if len(foreign) > 0 {
		return &FixAction{Target: "system proxy", Status: "skipped", Detail: fmt.Sprintf("active non-local proxy detected (%s); refusing to overwrite", strings.Join(foreign, ", "))}
	}
	for _, p := range foreignLocalPorts {
		owner, err := d.sys.CheckPortConflict(ctx, p)
		if err == nil && owner != nil {
			desc := owner.Command
			if desc == "" {
				desc = fmt.Sprintf("pid %d", owner.PID)
			}
			return &FixAction{
				Target: "system proxy",
				Status: "skipped",
				Detail: fmt.Sprintf("127.0.0.1:%d occupied by active process (%s); refusing to overwrite", p, desc),
			}
		}
	}

	svcs, err := d.in.ProxyFixer.On(ctx)
	if err != nil {
		return &FixAction{Target: "system proxy", Status: "failed", Detail: err.Error()}
	}
	return &FixAction{
		Target: "system proxy",
		Status: "fixed",
		Detail: fmt.Sprintf("restored system proxy on %s (127.0.0.1:%d)", strings.Join(svcs, ", "), port),
	}
}

func (d *Doctor) resolvedSocketPath(cfg *config.Config) string {
	if cfg != nil && strings.TrimSpace(cfg.API.Socket) != "" {
		return cfg.API.Socket
	}
	if d.in.Config != nil && strings.TrimSpace(d.in.Config.API.Socket) != "" {
		return d.in.Config.API.Socket
	}
	return d.in.Paths.SocketPath
}

func formatConflictSummary(conflicts map[string]string) string {
	keys := make([]string, 0, len(conflicts))
	for k := range conflicts {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	parts := make([]string, 0, len(keys))
	for _, k := range keys {
		parts = append(parts, fmt.Sprintf("%s=%s", k, conflicts[k]))
	}
	return strings.Join(parts, "; ")
}

func defaultProcessAlive(pid int) bool {
	if pid <= 0 {
		return false
	}
	err := syscall.Kill(pid, 0)
	return err == nil || errors.Is(err, syscall.EPERM)
}
