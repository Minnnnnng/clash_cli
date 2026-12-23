package config

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"

	"gopkg.in/yaml.v3"
)

// Config represents ~/.config/clashctl/config.yaml.
type Config struct {
	Core         CoreConfig         `yaml:"core"`
	API          APIConfig          `yaml:"api"`
	Proxy        ProxyConfig        `yaml:"proxy"`
	Subscription SubscriptionConfig `yaml:"subscription"`
	Test         TestConfig         `yaml:"test"`
	Service      ServiceConfig      `yaml:"service"`
	UI           UIConfig           `yaml:"ui,omitempty"`
}

// UIConfig configures interactive TUI appearance preferences.
type UIConfig struct {
	Theme string `yaml:"theme,omitempty"`
	Icons string `yaml:"icons,omitempty"`
}

// CoreConfig configures the mihomo core binary and runtime files.
type CoreConfig struct {
	Binary    string `yaml:"binary"`
	Workdir   string `yaml:"workdir"`
	Config    string `yaml:"config"`
	MixedPort int    `yaml:"mixed_port"`
	LogLevel  string `yaml:"log_level"`
}

// APIConfig configures the mihomo Unix socket controller.
type APIConfig struct {
	Socket string `yaml:"socket"`
	Secret string `yaml:"secret"`
}

// ProxyConfig configures macOS system proxy behavior.
type ProxyConfig struct {
	Enabled          bool     `yaml:"enabled"`
	Socks            bool     `yaml:"socks"`
	Services         []string `yaml:"services"`
	Bypass           []string `yaml:"bypass"`
	Guard            bool     `yaml:"guard"`
	GuardIntervalSec int      `yaml:"guard_interval_sec"`
	AutoOffOnTun     bool     `yaml:"auto_off_on_tun"`
}

// SubscriptionConfig configures remote subscription downloads and periodic updates.
type SubscriptionConfig struct {
	UserAgent              string `yaml:"user_agent"`
	ProxyMode              string `yaml:"proxy_mode"`
	TimeoutSec             int    `yaml:"timeout_sec"`
	AutoUpdate             bool   `yaml:"auto_update"`
	UpdateIntervalMin      int    `yaml:"update_interval_min"`
	GeoAutoUpdate          bool   `yaml:"geo_auto_update"`
	GeoUpdateIntervalHours int    `yaml:"geo_update_interval_hours"`
}

// TestConfig configures concurrent latency testing.
type TestConfig struct {
	URL         string `yaml:"url"`
	TimeoutMs   int    `yaml:"timeout_ms"`
	Concurrency int    `yaml:"concurrency"`
}

// ServiceConfig configures launchd service metadata.
type ServiceConfig struct {
	Label     string `yaml:"label"`
	AutoStart bool   `yaml:"auto_start"`
}

// DefaultConfig returns a Config initialized with recommended defaults and expanded paths.
func DefaultConfig() (*Config, error) {
	paths, err := DefaultPaths()
	if err != nil {
		return nil, err
	}
	return DefaultConfigWithPaths(paths), nil
}

// DefaultConfigWithPaths returns a Config initialized with the provided Paths.
func DefaultConfigWithPaths(p Paths) *Config {
	return &Config{
		Core: CoreConfig{
			Binary:    "",
			Workdir:   p.RuntimeDir,
			Config:    p.RuntimeConfig,
			MixedPort: 7897,
			LogLevel:  "info",
		},
		API: APIConfig{
			Socket: p.SocketPath,
			Secret: "",
		},
		Proxy: ProxyConfig{
			Enabled:  true,
			Socks:    true,
			Services: []string{},
			Bypass: []string{
				"127.0.0.1",
				"localhost",
				"*.local",
				"192.168.0.0/16",
				"10.0.0.0/8",
			},
			Guard:            true,
			GuardIntervalSec: 30,
			AutoOffOnTun:     false,
		},
		Subscription: SubscriptionConfig{
			UserAgent:              "clash-verge/v2.4.2",
			ProxyMode:              "auto",
			TimeoutSec:             60,
			AutoUpdate:             true,
			UpdateIntervalMin:      1440,
			GeoAutoUpdate:          false,
			GeoUpdateIntervalHours: 168,
		},
		Test: TestConfig{
			URL:         "http://www.gstatic.com/generate_204",
			TimeoutMs:   5000,
			Concurrency: 8,
		},
		Service: ServiceConfig{
			Label:     "local.clashctl",
			AutoStart: true,
		},
		UI: UIConfig{
			Theme: "tokyo-night",
			Icons: "auto",
		},
	}
}

// LoadConfig reads config.yaml if it exists, otherwise returns defaults.
func LoadConfig(path string) (*Config, error) {
	paths, err := DefaultPaths()
	if err != nil {
		return nil, err
	}
	return LoadConfigWithPaths(path, paths)
}

// LoadConfigWithPaths reads config.yaml if it exists, using paths as the default path base.
func LoadConfigWithPaths(path string, paths Paths) (*Config, error) {
	cfg := DefaultConfigWithPaths(paths)
	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return cfg, cfg.NormalizeAndValidate()
		}
		return nil, fmt.Errorf("read config %s: %w", path, err)
	}
	if err := yaml.Unmarshal(data, cfg); err != nil {
		return nil, fmt.Errorf("parse config %s: %w", path, err)
	}
	if err := cfg.NormalizeAndValidate(); err != nil {
		return nil, fmt.Errorf("invalid config %s: %w", path, err)
	}
	return cfg, nil
}

// NormalizeAndValidate expands ~ paths and validates ports and socket limits.
func (c *Config) NormalizeAndValidate() error {
	var err error
	if c.Core.Binary != "" {
		c.Core.Binary, err = ExpandPath(c.Core.Binary)
		if err != nil {
			return err
		}
	}
	if c.Core.Workdir != "" {
		c.Core.Workdir, err = ExpandPath(c.Core.Workdir)
		if err != nil {
			return err
		}
	}
	if c.Core.Config != "" {
		c.Core.Config, err = ExpandPath(c.Core.Config)
		if err != nil {
			return err
		}
	}
	if c.API.Socket != "" {
		c.API.Socket, err = ExpandPath(c.API.Socket)
		if err != nil {
			return err
		}
	}
	if c.Core.MixedPort < 1 || c.Core.MixedPort > 65535 {
		return fmt.Errorf("core.mixed_port %d out of range (1..65535)", c.Core.MixedPort)
	}
	if err := ValidateSocketPath(c.API.Socket); err != nil {
		return err
	}
	if c.Core.LogLevel == "" {
		c.Core.LogLevel = "info"
	}
	if c.Proxy.GuardIntervalSec == 0 {
		c.Proxy.GuardIntervalSec = 30
	}
	if c.Proxy.GuardIntervalSec < 5 || c.Proxy.GuardIntervalSec > 3600 {
		return fmt.Errorf("proxy.guard_interval_sec %d out of range (5..3600)", c.Proxy.GuardIntervalSec)
	}
	if c.Subscription.UpdateIntervalMin < 0 ||
		(c.Subscription.UpdateIntervalMin > 0 && c.Subscription.UpdateIntervalMin < 15) ||
		c.Subscription.UpdateIntervalMin > 43200 {
		return fmt.Errorf("subscription.update_interval_min %d out of range (0 or 15..43200)", c.Subscription.UpdateIntervalMin)
	}
	if c.Subscription.GeoUpdateIntervalHours == 0 {
		c.Subscription.GeoUpdateIntervalHours = 168
	}
	if c.Subscription.GeoUpdateIntervalHours < 1 || c.Subscription.GeoUpdateIntervalHours > 720 {
		return fmt.Errorf("subscription.geo_update_interval_hours %d out of range (1..720)", c.Subscription.GeoUpdateIntervalHours)
	}
	if c.Service.Label == "" {
		c.Service.Label = "local.clashctl"
	}
	switch c.UI.Theme {
	case "", "tokyo-night", "catppuccin", "one-dark":
		if c.UI.Theme == "" {
			c.UI.Theme = "tokyo-night"
		}
	default:
		return fmt.Errorf("ui.theme %q unsupported (expected tokyo-night|catppuccin|one-dark)", c.UI.Theme)
	}
	switch c.UI.Icons {
	case "", "auto", "nerd", "ascii", "none":
		if c.UI.Icons == "" {
			c.UI.Icons = "auto"
		}
	default:
		return fmt.Errorf("ui.icons %q unsupported (expected auto|nerd|ascii|none)", c.UI.Icons)
	}
	return nil
}

// SaveConfig atomically writes Config to path as YAML.
func SaveConfig(path string, cfg *Config) error {
	if cfg == nil {
		return fmt.Errorf("config must not be nil")
	}
	if err := cfg.NormalizeAndValidate(); err != nil {
		return err
	}
	data, err := yaml.Marshal(cfg)
	if err != nil {
		return fmt.Errorf("marshal config: %w", err)
	}
	return writeFileAtomic(path, data, 0o600)
}

// ResolveBinary locates the mihomo executable, preferring configured if non-empty.
func ResolveBinary(configured string) (string, error) {
	if configured != "" {
		p, err := ExpandPath(configured)
		if err != nil {
			return "", err
		}
		if err := checkExecutable(p); err != nil {
			return "", fmt.Errorf("configured core binary %s: %w", p, err)
		}
		return p, nil
	}

	if p, err := exec.LookPath("mihomo"); err == nil {
		if checkExecutable(p) == nil {
			return p, nil
		}
	}

	candidates := []string{
		"/opt/homebrew/bin/mihomo",
		"/opt/homebrew/opt/mihomo/bin/mihomo",
		"/usr/local/bin/mihomo",
	}
	for _, c := range candidates {
		if checkExecutable(c) == nil {
			return c, nil
		}
	}
	return "", fmt.Errorf("mihomo binary not found in PATH or Homebrew locations (install via: brew install mihomo)")
}

func checkExecutable(path string) error {
	info, err := os.Stat(path)
	if err != nil {
		return err
	}
	if info.IsDir() {
		return fmt.Errorf("is a directory")
	}
	if info.Mode()&0o111 == 0 {
		return fmt.Errorf("not executable")
	}
	return nil
}

func writeFileAtomic(path string, data []byte, perm os.FileMode) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("create parent dir %s: %w", dir, err)
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, perm); err != nil {
		return fmt.Errorf("write temp file %s: %w", tmp, err)
	}
	if err := os.Chmod(tmp, perm); err != nil {
		_ = os.Remove(tmp)
		return fmt.Errorf("chmod temp file %s: %w", tmp, err)
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return fmt.Errorf("rename temp file %s: %w", path, err)
	}
	return nil
}
