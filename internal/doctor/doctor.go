package doctor

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"clashctl/internal/config"
	"clashctl/internal/core"
	"clashctl/internal/enhance"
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
	Paths   config.Paths
	Config  *config.Config
	API     APIClient
	Service ServiceInspector
	Proxy   ProxyInspector
	System  SystemInspector
}

// Doctor executes diagnostic checks against a clashctl installation.
type Doctor struct {
	in  Input
	sys SystemInspector
}

// New constructs a Doctor with the supplied Input, defaulting nil System to OS-backed helpers.
func New(in Input) *Doctor {
	sys := in.System
	if sys == nil {
		sys = defaultSystemInspector{}
	}
	return &Doctor{
		in:  in,
		sys: sys,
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
		return CheckResult{
			Name:    name,
			Status:  Fail,
			Detail:  err.Error(),
			FixHint: "clashctl start",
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
		return CheckResult{
			Name:    name,
			Status:  Warn,
			Detail:  "system proxy is disabled",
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
	return CheckResult{
		Name:   name,
		Status: OK,
		Detail: fmt.Sprintf("enabled on %s (port %d)", strings.Join(enabledServices, ", "), port),
	}
}

func (d *Doctor) checkLaunchdService(ctx context.Context) CheckResult {
	const name = "launchd service"
	if d.in.Service == nil {
		return CheckResult{
			Name:    name,
			Status:  Warn,
			Detail:  "service inspector not configured",
			FixHint: "clashctl service enable",
		}
	}
	if !d.in.Service.PlistExists() {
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
		Detail: "plist installed and loaded",
	}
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
