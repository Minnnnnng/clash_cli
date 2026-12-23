package config

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
)

// FieldSpec describes a dot-separated configuration key, its owning section,
// optional enum choices, and validated getter/setter operations.
type FieldSpec struct {
	Key          string
	Section      string
	NeedsRestart bool
	Options      []string
	Get          func(*Config) any
	set          func(*Config, string) error
}

var fieldRegistry = []FieldSpec{
	{
		Key:          "core.binary",
		Section:      "core",
		NeedsRestart: true,
		Get:          func(c *Config) any { return c.Core.Binary },
		set:          func(c *Config, v string) error { c.Core.Binary = strings.TrimSpace(v); return nil },
	},
	{
		Key:          "core.workdir",
		Section:      "core",
		NeedsRestart: true,
		Get:          func(c *Config) any { return c.Core.Workdir },
		set:          func(c *Config, v string) error { c.Core.Workdir = strings.TrimSpace(v); return nil },
	},
	{
		Key:          "core.config",
		Section:      "core",
		NeedsRestart: true,
		Get:          func(c *Config) any { return c.Core.Config },
		set:          func(c *Config, v string) error { c.Core.Config = strings.TrimSpace(v); return nil },
	},
	{
		Key:          "core.mixed_port",
		Section:      "core",
		NeedsRestart: true,
		Get:          func(c *Config) any { return c.Core.MixedPort },
		set: func(c *Config, v string) error {
			n, err := parseIntRange(v, 1, 65535, "core.mixed_port")
			if err != nil {
				return err
			}
			c.Core.MixedPort = n
			return nil
		},
	},
	{
		Key:          "core.log_level",
		Section:      "core",
		NeedsRestart: true,
		Options:      []string{"debug", "info", "warning", "error", "silent"},
		Get:          func(c *Config) any { return c.Core.LogLevel },
		set: func(c *Config, v string) error {
			val, err := parseEnum(v, []string{"debug", "info", "warning", "error", "silent"}, "core.log_level")
			if err != nil {
				return err
			}
			c.Core.LogLevel = val
			return nil
		},
	},
	{
		Key:          "api.socket",
		Section:      "core",
		NeedsRestart: true,
		Get:          func(c *Config) any { return c.API.Socket },
		set:          func(c *Config, v string) error { c.API.Socket = strings.TrimSpace(v); return nil },
	},
	{
		Key:          "api.secret",
		Section:      "core",
		NeedsRestart: true,
		Get:          func(c *Config) any { return c.API.Secret },
		set:          func(c *Config, v string) error { c.API.Secret = v; return nil },
	},
	{
		Key:     "proxy.enabled",
		Section: "proxy",
		Get:     func(c *Config) any { return c.Proxy.Enabled },
		set: func(c *Config, v string) error {
			b, err := parseBool(v, "proxy.enabled")
			if err != nil {
				return err
			}
			c.Proxy.Enabled = b
			return nil
		},
	},
	{
		Key:     "proxy.socks",
		Section: "proxy",
		Get:     func(c *Config) any { return c.Proxy.Socks },
		set: func(c *Config, v string) error {
			b, err := parseBool(v, "proxy.socks")
			if err != nil {
				return err
			}
			c.Proxy.Socks = b
			return nil
		},
	},
	{
		Key:     "proxy.services",
		Section: "proxy",
		Get:     func(c *Config) any { return c.Proxy.Services },
		set: func(c *Config, v string) error {
			c.Proxy.Services = parseCSVList(v)
			return nil
		},
	},
	{
		Key:     "proxy.bypass",
		Section: "proxy",
		Get:     func(c *Config) any { return c.Proxy.Bypass },
		set: func(c *Config, v string) error {
			c.Proxy.Bypass = parseCSVList(v)
			return nil
		},
	},
	{
		Key:     "proxy.guard",
		Section: "proxy",
		Get:     func(c *Config) any { return c.Proxy.Guard },
		set: func(c *Config, v string) error {
			b, err := parseBool(v, "proxy.guard")
			if err != nil {
				return err
			}
			c.Proxy.Guard = b
			return nil
		},
	},
	{
		Key:     "proxy.guard_interval_sec",
		Section: "proxy",
		Get:     func(c *Config) any { return c.Proxy.GuardIntervalSec },
		set: func(c *Config, v string) error {
			n, err := parseIntRange(v, 5, 3600, "proxy.guard_interval_sec")
			if err != nil {
				return err
			}
			c.Proxy.GuardIntervalSec = n
			return nil
		},
	},
	{
		Key:     "proxy.auto_off_on_tun",
		Section: "proxy",
		Get:     func(c *Config) any { return c.Proxy.AutoOffOnTun },
		set: func(c *Config, v string) error {
			b, err := parseBool(v, "proxy.auto_off_on_tun")
			if err != nil {
				return err
			}
			c.Proxy.AutoOffOnTun = b
			return nil
		},
	},
	{
		Key:     "subscription.user_agent",
		Section: "subscription",
		Get:     func(c *Config) any { return c.Subscription.UserAgent },
		set: func(c *Config, v string) error {
			trimmed := strings.TrimSpace(v)
			if trimmed == "" {
				return fmt.Errorf("subscription.user_agent must not be empty")
			}
			c.Subscription.UserAgent = trimmed
			return nil
		},
	},
	{
		Key:     "subscription.proxy_mode",
		Section: "subscription",
		Options: []string{"auto", "direct", "force"},
		Get:     func(c *Config) any { return c.Subscription.ProxyMode },
		set: func(c *Config, v string) error {
			val, err := parseEnum(v, []string{"auto", "direct", "force"}, "subscription.proxy_mode")
			if err != nil {
				return err
			}
			c.Subscription.ProxyMode = val
			return nil
		},
	},
	{
		Key:     "subscription.timeout_sec",
		Section: "subscription",
		Get:     func(c *Config) any { return c.Subscription.TimeoutSec },
		set: func(c *Config, v string) error {
			n, err := parseIntRange(v, 1, 3600, "subscription.timeout_sec")
			if err != nil {
				return err
			}
			c.Subscription.TimeoutSec = n
			return nil
		},
	},
	{
		Key:     "subscription.auto_update",
		Section: "subscription",
		Get:     func(c *Config) any { return c.Subscription.AutoUpdate },
		set: func(c *Config, v string) error {
			b, err := parseBool(v, "subscription.auto_update")
			if err != nil {
				return err
			}
			c.Subscription.AutoUpdate = b
			return nil
		},
	},
	{
		Key:     "subscription.update_interval_min",
		Section: "subscription",
		Get:     func(c *Config) any { return c.Subscription.UpdateIntervalMin },
		set: func(c *Config, v string) error {
			n, err := strconv.Atoi(strings.TrimSpace(v))
			if err != nil {
				return fmt.Errorf("subscription.update_interval_min must be an integer: %w", err)
			}
			if n != 0 && (n < 15 || n > 43200) {
				return fmt.Errorf("subscription.update_interval_min %d out of range (0 or 15..43200)", n)
			}
			c.Subscription.UpdateIntervalMin = n
			return nil
		},
	},
	{
		Key:     "subscription.geo_auto_update",
		Section: "subscription",
		Get:     func(c *Config) any { return c.Subscription.GeoAutoUpdate },
		set: func(c *Config, v string) error {
			b, err := parseBool(v, "subscription.geo_auto_update")
			if err != nil {
				return err
			}
			c.Subscription.GeoAutoUpdate = b
			return nil
		},
	},
	{
		Key:     "subscription.geo_update_interval_hours",
		Section: "subscription",
		Get:     func(c *Config) any { return c.Subscription.GeoUpdateIntervalHours },
		set: func(c *Config, v string) error {
			n, err := parseIntRange(v, 1, 720, "subscription.geo_update_interval_hours")
			if err != nil {
				return err
			}
			c.Subscription.GeoUpdateIntervalHours = n
			return nil
		},
	},
	{
		Key:     "test.url",
		Section: "test",
		Get:     func(c *Config) any { return c.Test.URL },
		set: func(c *Config, v string) error {
			trimmed := strings.TrimSpace(v)
			if !strings.HasPrefix(trimmed, "http://") && !strings.HasPrefix(trimmed, "https://") {
				return fmt.Errorf("test.url must start with http:// or https://")
			}
			c.Test.URL = trimmed
			return nil
		},
	},
	{
		Key:     "test.timeout_ms",
		Section: "test",
		Get:     func(c *Config) any { return c.Test.TimeoutMs },
		set: func(c *Config, v string) error {
			n, err := parseIntRange(v, 100, 120000, "test.timeout_ms")
			if err != nil {
				return err
			}
			c.Test.TimeoutMs = n
			return nil
		},
	},
	{
		Key:     "test.concurrency",
		Section: "test",
		Get:     func(c *Config) any { return c.Test.Concurrency },
		set: func(c *Config, v string) error {
			n, err := parseIntRange(v, 1, 128, "test.concurrency")
			if err != nil {
				return err
			}
			c.Test.Concurrency = n
			return nil
		},
	},
	{
		Key:     "service.label",
		Section: "service",
		Get:     func(c *Config) any { return c.Service.Label },
		set: func(c *Config, v string) error {
			trimmed := strings.TrimSpace(v)
			if trimmed == "" {
				return fmt.Errorf("service.label must not be empty")
			}
			c.Service.Label = trimmed
			return nil
		},
	},
	{
		Key:     "service.auto_start",
		Section: "service",
		Get:     func(c *Config) any { return c.Service.AutoStart },
		set: func(c *Config, v string) error {
			b, err := parseBool(v, "service.auto_start")
			if err != nil {
				return err
			}
			c.Service.AutoStart = b
			return nil
		},
	},
	{
		Key:     "ui.theme",
		Section: "ui",
		Options: []string{"tokyo-night", "catppuccin", "one-dark"},
		Get:     func(c *Config) any { return c.UI.Theme },
		set: func(c *Config, v string) error {
			val, err := parseEnum(v, []string{"tokyo-night", "catppuccin", "one-dark"}, "ui.theme")
			if err != nil {
				return err
			}
			c.UI.Theme = val
			return nil
		},
	},
	{
		Key:     "ui.icons",
		Section: "ui",
		Options: []string{"auto", "nerd", "ascii", "none"},
		Get:     func(c *Config) any { return c.UI.Icons },
		set: func(c *Config, v string) error {
			val, err := parseEnum(v, []string{"auto", "nerd", "ascii", "none"}, "ui.icons")
			if err != nil {
				return err
			}
			c.UI.Icons = val
			return nil
		},
	},
}

// Fields returns a copy of all registered configuration field specs in canonical order.
func Fields() []FieldSpec {
	out := make([]FieldSpec, len(fieldRegistry))
	copy(out, fieldRegistry)
	return out
}

// LookupField finds a FieldSpec by case-insensitive dot-separated key.
func LookupField(key string) (FieldSpec, bool) {
	k := strings.ToLower(strings.TrimSpace(key))
	for _, f := range fieldRegistry {
		if f.Key == k {
			return f, true
		}
	}
	return FieldSpec{}, false
}

// Clone returns a deep copy of Config (including slice fields).
func (c *Config) Clone() *Config {
	if c == nil {
		return nil
	}
	cp := *c
	cp.Proxy.Services = append([]string(nil), c.Proxy.Services...)
	cp.Proxy.Bypass = append([]string(nil), c.Proxy.Bypass...)
	return &cp
}

// SetField validates and updates a single field atomically; on validation failure, c is unchanged.
func (c *Config) SetField(key, raw string) (FieldSpec, error) {
	if c == nil {
		return FieldSpec{}, fmt.Errorf("config must not be nil")
	}
	spec, ok := LookupField(key)
	if !ok {
		return FieldSpec{}, fmt.Errorf("unknown config key %q (run 'clashctl config list' for valid keys)", key)
	}
	candidate := c.Clone()
	if err := spec.set(candidate, raw); err != nil {
		return spec, err
	}
	if err := candidate.NormalizeAndValidate(); err != nil {
		return spec, err
	}
	*c = *candidate
	return spec, nil
}

// CycleOrToggleField toggles a boolean field or advances an enum field to its next option.
func (c *Config) CycleOrToggleField(key string) (FieldSpec, error) {
	return c.CycleOrToggleFieldStep(key, 1)
}

// CycleOrToggleFieldStep toggles a boolean field or cycles an enum field by step (+1 next, -1 prev).
func (c *Config) CycleOrToggleFieldStep(key string, step int) (FieldSpec, error) {
	if c == nil {
		return FieldSpec{}, fmt.Errorf("config must not be nil")
	}
	spec, ok := LookupField(key)
	if !ok {
		return FieldSpec{}, fmt.Errorf("unknown config key %q", key)
	}
	cur := spec.Get(c)
	if b, ok := cur.(bool); ok {
		return c.SetField(spec.Key, strconv.FormatBool(!b))
	}
	if len(spec.Options) > 0 {
		curStr, _ := cur.(string)
		n := len(spec.Options)
		if step == 0 {
			step = 1
		}
		idx := 0
		for i, opt := range spec.Options {
			if opt == curStr {
				idx = i
				break
			}
		}
		nextIdx := ((idx + step) % n + n) % n
		return c.SetField(spec.Key, spec.Options[nextIdx])
	}
	return spec, fmt.Errorf("config key %q is neither boolean nor enum", spec.Key)
}

// FormatValue formats a field value for CLI human-readable output.
func FormatValue(v any) string {
	switch x := v.(type) {
	case []string:
		if len(x) == 0 {
			return "[]"
		}
		return strings.Join(x, ",")
	case string:
		if x == "" {
			return `""`
		}
		return x
	default:
		return fmt.Sprintf("%v", x)
	}
}

func parseBool(raw, key string) (bool, error) {
	b, err := strconv.ParseBool(strings.TrimSpace(raw))
	if err != nil {
		return false, fmt.Errorf("%s must be true or false: %w", key, err)
	}
	return b, nil
}

func parseCSVList(raw string) []string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || trimmed == "[]" {
		return []string{}
	}
	parts := strings.Split(trimmed, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if s := strings.TrimSpace(p); s != "" {
			out = append(out, s)
		}
	}
	return out
}

func parseIntRange(raw string, minVal, maxVal int, key string) (int, error) {
	n, err := strconv.Atoi(strings.TrimSpace(raw))
	if err != nil {
		return 0, fmt.Errorf("%s must be an integer: %w", key, err)
	}
	if n < minVal || n > maxVal {
		return 0, fmt.Errorf("%s %d out of range (%d..%d)", key, n, minVal, maxVal)
	}
	return n, nil
}

func parseEnum(raw string, allowed []string, key string) (string, error) {
	val := strings.ToLower(strings.TrimSpace(raw))
	if !slices.Contains(allowed, val) {
		return "", fmt.Errorf("%s must be one of [%s], got %q", key, strings.Join(allowed, ", "), raw)
	}
	return val, nil
}
