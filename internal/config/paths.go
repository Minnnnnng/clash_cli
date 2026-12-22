package config

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// MaxUnixSocketPathLen is macOS sockaddr_un.sun_path limit (104 bytes including NUL or up to 103 chars).
const MaxUnixSocketPathLen = 104

// Paths holds all resolved absolute filesystem paths used by clashctl.
type Paths struct {
	ConfigDir     string
	ConfigFile    string
	ProfilesFile  string
	ProfilesDir   string
	RuntimeDir    string
	RuntimeConfig string
	BackupsDir    string
	StateDir          string
	SocketPath        string
	PIDFile           string
	AutonomyStateFile string
	DNSBackupFile     string
	RulesPatchFile    string
	LogsDir           string
	CoreLog           string
	AutonomyLog       string
	PlistPath         string
}

// DefaultPaths returns the default absolute paths under the current user's home directory.
func DefaultPaths() (Paths, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return Paths{}, fmt.Errorf("resolve home directory: %w", err)
	}
	return PathsFromHome(home), nil
}

// PathsFromHome constructs all default paths rooted under the given home directory.
func PathsFromHome(home string) Paths {
	cfgDir := filepath.Join(home, ".config", "clashctl")
	stateDir := filepath.Join(home, ".local", "state", "clashctl")
	logsDir := filepath.Join(stateDir, "logs")
	runtimeDir := filepath.Join(cfgDir, "runtime")

	return Paths{
		ConfigDir:     cfgDir,
		ConfigFile:    filepath.Join(cfgDir, "config.yaml"),
		ProfilesFile:  filepath.Join(cfgDir, "profiles.yaml"),
		ProfilesDir:   filepath.Join(cfgDir, "profiles"),
		RuntimeDir:    runtimeDir,
		RuntimeConfig: filepath.Join(runtimeDir, "config.yaml"),
		BackupsDir:    filepath.Join(cfgDir, "backups"),
		StateDir:          stateDir,
		SocketPath:        filepath.Join(stateDir, "mihomo.sock"),
		PIDFile:           filepath.Join(stateDir, "core.pid"),
		AutonomyStateFile: filepath.Join(stateDir, "autonomy.json"),
		DNSBackupFile:     filepath.Join(stateDir, "dns-backup.json"),
		RulesPatchFile:    filepath.Join(cfgDir, "profiles", "clashctl-rules.yaml"),
		LogsDir:           logsDir,
		CoreLog:           filepath.Join(logsDir, "core.log"),
		AutonomyLog:       filepath.Join(logsDir, "autonomy.log"),
		PlistPath:         filepath.Join(home, "Library", "LaunchAgents", "local.clashctl.plist"),
	}
}

// ExpandPath expands leading "~" or "~/" to the user's home directory and cleans the path.
func ExpandPath(p string) (string, error) {
	p = strings.TrimSpace(p)
	if p == "" {
		return "", nil
	}
	if p == "~" || strings.HasPrefix(p, "~/") {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", fmt.Errorf("resolve home directory for %q: %w", p, err)
		}
		if p == "~" {
			return filepath.Clean(home), nil
		}
		return filepath.Clean(filepath.Join(home, p[2:])), nil
	}
	return filepath.Clean(p), nil
}

// ValidateSocketPath checks macOS sun_path length constraints (< 104 bytes) and non-emptiness.
func ValidateSocketPath(p string) error {
	if strings.TrimSpace(p) == "" {
		return fmt.Errorf("api socket path must not be empty")
	}
	if strings.HasPrefix(p, "~") {
		return fmt.Errorf("api socket path %q must be expanded to an absolute path", p)
	}
	if len(p) >= MaxUnixSocketPathLen {
		return fmt.Errorf("api socket path %q exceeds macOS sun_path limit (%d >= %d bytes)", p, len(p), MaxUnixSocketPathLen)
	}
	return nil
}

// PlistPathForLabel returns the plist file path for label under the LaunchAgents directory,
// falling back to p.PlistPath when label is empty.
func (p Paths) PlistPathForLabel(label string) string {
	trimmed := strings.TrimSpace(label)
	if trimmed == "" {
		return p.PlistPath
	}
	dir := filepath.Dir(p.PlistPath)
	if dir == "." || dir == "" {
		return trimmed + ".plist"
	}
	return filepath.Join(dir, trimmed+".plist")
}

// SystemPlistPathForLabel returns the LaunchDaemon plist path under /Library/LaunchDaemons.
func (p Paths) SystemPlistPathForLabel(label string) string {
	trimmed := strings.TrimSpace(label)
	if trimmed == "" {
		trimmed = "local.clashctl"
	}
	return filepath.Join("/Library/LaunchDaemons", trimmed+".plist")
}

// EnsureDirs creates required clashctl directories and enforces 0700 permissions on ConfigDir and StateDir.
func EnsureDirs(p Paths) error {
	stdDirs := []string{
		p.ProfilesDir,
		p.RuntimeDir,
		p.BackupsDir,
		p.LogsDir,
		filepath.Dir(p.PlistPath),
	}
	for _, d := range stdDirs {
		if d == "" {
			continue
		}
		if err := os.MkdirAll(d, 0o755); err != nil {
			return fmt.Errorf("create directory %s: %w", d, err)
		}
	}
	for _, secureDir := range []string{p.ConfigDir, p.StateDir} {
		if secureDir == "" {
			continue
		}
		if err := os.MkdirAll(secureDir, 0o700); err != nil {
			return fmt.Errorf("create directory %s: %w", secureDir, err)
		}
		if err := os.Chmod(secureDir, 0o700); err != nil {
			return fmt.Errorf("chmod directory %s: %w", secureDir, err)
		}
	}
	return nil
}
