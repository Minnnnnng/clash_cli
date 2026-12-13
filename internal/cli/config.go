package cli

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	"clashctl/internal/config"
	"github.com/spf13/cobra"
)

type configField struct {
	key string
	get func(*config.Config) any
	set func(*config.Config, string) error
}

var configFields = []configField{
	{
		key: "core.binary",
		get: func(c *config.Config) any { return c.Core.Binary },
		set: func(c *config.Config, v string) error { c.Core.Binary = strings.TrimSpace(v); return nil },
	},
	{
		key: "core.workdir",
		get: func(c *config.Config) any { return c.Core.Workdir },
		set: func(c *config.Config, v string) error { c.Core.Workdir = strings.TrimSpace(v); return nil },
	},
	{
		key: "core.config",
		get: func(c *config.Config) any { return c.Core.Config },
		set: func(c *config.Config, v string) error { c.Core.Config = strings.TrimSpace(v); return nil },
	},
	{
		key: "core.mixed_port",
		get: func(c *config.Config) any { return c.Core.MixedPort },
		set: func(c *config.Config, v string) error {
			n, err := parseIntRange(v, 1, 65535, "core.mixed_port")
			if err != nil {
				return err
			}
			c.Core.MixedPort = n
			return nil
		},
	},
	{
		key: "core.log_level",
		get: func(c *config.Config) any { return c.Core.LogLevel },
		set: func(c *config.Config, v string) error {
			val, err := parseEnum(v, []string{"debug", "info", "warning", "error", "silent"}, "core.log_level")
			if err != nil {
				return err
			}
			c.Core.LogLevel = val
			return nil
		},
	},
	{
		key: "api.socket",
		get: func(c *config.Config) any { return c.API.Socket },
		set: func(c *config.Config, v string) error { c.API.Socket = strings.TrimSpace(v); return nil },
	},
	{
		key: "api.secret",
		get: func(c *config.Config) any { return c.API.Secret },
		set: func(c *config.Config, v string) error { c.API.Secret = v; return nil },
	},
	{
		key: "proxy.enabled",
		get: func(c *config.Config) any { return c.Proxy.Enabled },
		set: func(c *config.Config, v string) error {
			b, err := strconv.ParseBool(strings.TrimSpace(v))
			if err != nil {
				return fmt.Errorf("proxy.enabled must be true or false: %w", err)
			}
			c.Proxy.Enabled = b
			return nil
		},
	},
	{
		key: "proxy.socks",
		get: func(c *config.Config) any { return c.Proxy.Socks },
		set: func(c *config.Config, v string) error {
			b, err := strconv.ParseBool(strings.TrimSpace(v))
			if err != nil {
				return fmt.Errorf("proxy.socks must be true or false: %w", err)
			}
			c.Proxy.Socks = b
			return nil
		},
	},
	{
		key: "proxy.services",
		get: func(c *config.Config) any { return c.Proxy.Services },
		set: func(c *config.Config, v string) error {
			c.Proxy.Services = parseCSVList(v)
			return nil
		},
	},
	{
		key: "proxy.bypass",
		get: func(c *config.Config) any { return c.Proxy.Bypass },
		set: func(c *config.Config, v string) error {
			c.Proxy.Bypass = parseCSVList(v)
			return nil
		},
	},
	{
		key: "proxy.guard",
		get: func(c *config.Config) any { return c.Proxy.Guard },
		set: func(c *config.Config, v string) error {
			b, err := strconv.ParseBool(strings.TrimSpace(v))
			if err != nil {
				return fmt.Errorf("proxy.guard must be true or false: %w", err)
			}
			c.Proxy.Guard = b
			return nil
		},
	},
	{
		key: "proxy.guard_interval_sec",
		get: func(c *config.Config) any { return c.Proxy.GuardIntervalSec },
		set: func(c *config.Config, v string) error {
			n, err := parseIntRange(v, 5, 3600, "proxy.guard_interval_sec")
			if err != nil {
				return err
			}
			c.Proxy.GuardIntervalSec = n
			return nil
		},
	},
	{
		key: "subscription.user_agent",
		get: func(c *config.Config) any { return c.Subscription.UserAgent },
		set: func(c *config.Config, v string) error { c.Subscription.UserAgent = strings.TrimSpace(v); return nil },
	},
	{
		key: "subscription.proxy_mode",
		get: func(c *config.Config) any { return c.Subscription.ProxyMode },
		set: func(c *config.Config, v string) error {
			val, err := parseEnum(v, []string{"auto", "direct", "force"}, "subscription.proxy_mode")
			if err != nil {
				return err
			}
			c.Subscription.ProxyMode = val
			return nil
		},
	},
	{
		key: "subscription.timeout_sec",
		get: func(c *config.Config) any { return c.Subscription.TimeoutSec },
		set: func(c *config.Config, v string) error {
			n, err := parseIntRange(v, 1, 3600, "subscription.timeout_sec")
			if err != nil {
				return err
			}
			c.Subscription.TimeoutSec = n
			return nil
		},
	},
	{
		key: "subscription.auto_update",
		get: func(c *config.Config) any { return c.Subscription.AutoUpdate },
		set: func(c *config.Config, v string) error {
			b, err := strconv.ParseBool(strings.TrimSpace(v))
			if err != nil {
				return fmt.Errorf("subscription.auto_update must be true or false: %w", err)
			}
			c.Subscription.AutoUpdate = b
			return nil
		},
	},
	{
		key: "subscription.update_interval_min",
		get: func(c *config.Config) any { return c.Subscription.UpdateIntervalMin },
		set: func(c *config.Config, v string) error {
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
		key: "subscription.geo_auto_update",
		get: func(c *config.Config) any { return c.Subscription.GeoAutoUpdate },
		set: func(c *config.Config, v string) error {
			b, err := strconv.ParseBool(strings.TrimSpace(v))
			if err != nil {
				return fmt.Errorf("subscription.geo_auto_update must be true or false: %w", err)
			}
			c.Subscription.GeoAutoUpdate = b
			return nil
		},
	},
	{
		key: "subscription.geo_update_interval_hours",
		get: func(c *config.Config) any { return c.Subscription.GeoUpdateIntervalHours },
		set: func(c *config.Config, v string) error {
			n, err := parseIntRange(v, 1, 720, "subscription.geo_update_interval_hours")
			if err != nil {
				return err
			}
			c.Subscription.GeoUpdateIntervalHours = n
			return nil
		},
	},
	{
		key: "test.url",
		get: func(c *config.Config) any { return c.Test.URL },
		set: func(c *config.Config, v string) error {
			trimmed := strings.TrimSpace(v)
			if trimmed == "" {
				return fmt.Errorf("test.url must not be empty")
			}
			c.Test.URL = trimmed
			return nil
		},
	},
	{
		key: "test.timeout_ms",
		get: func(c *config.Config) any { return c.Test.TimeoutMs },
		set: func(c *config.Config, v string) error {
			n, err := parseIntRange(v, 100, 120000, "test.timeout_ms")
			if err != nil {
				return err
			}
			c.Test.TimeoutMs = n
			return nil
		},
	},
	{
		key: "test.concurrency",
		get: func(c *config.Config) any { return c.Test.Concurrency },
		set: func(c *config.Config, v string) error {
			n, err := parseIntRange(v, 1, 128, "test.concurrency")
			if err != nil {
				return err
			}
			c.Test.Concurrency = n
			return nil
		},
	},
	{
		key: "service.label",
		get: func(c *config.Config) any { return c.Service.Label },
		set: func(c *config.Config, v string) error {
			trimmed := strings.TrimSpace(v)
			if trimmed == "" {
				return fmt.Errorf("service.label must not be empty")
			}
			c.Service.Label = trimmed
			return nil
		},
	},
	{
		key: "service.auto_start",
		get: func(c *config.Config) any { return c.Service.AutoStart },
		set: func(c *config.Config, v string) error {
			b, err := strconv.ParseBool(strings.TrimSpace(v))
			if err != nil {
				return fmt.Errorf("service.auto_start must be true or false: %w", err)
			}
			c.Service.AutoStart = b
			return nil
		},
	},
	{
		key: "ui.theme",
		get: func(c *config.Config) any { return c.UI.Theme },
		set: func(c *config.Config, v string) error {
			val, err := parseEnum(v, []string{"tokyo-night", "catppuccin", "one-dark"}, "ui.theme")
			if err != nil {
				return err
			}
			c.UI.Theme = val
			return nil
		},
	},
}

func newConfigCmd(app *App) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "config",
		Short: "Inspect and update clashctl configuration (config.yaml)",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			return renderConfigList(app)
		},
	}

	listCmd := &cobra.Command{
		Use:     "list",
		Aliases: []string{"ls"},
		Short:   "List all configuration keys and current values",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			return renderConfigList(app)
		},
	}

	getCmd := &cobra.Command{
		Use:   "get <key>",
		Short: "Get a single configuration value by dot-separated key",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			f, ok := lookupConfigField(args[0])
			if !ok {
				return fmt.Errorf("unknown config key %q (run 'clashctl config list' for valid keys)", args[0])
			}
			val := f.get(app.Config)
			if app.JSON {
				return app.writeJSON(map[string]any{
					"key":   f.key,
					"value": val,
				})
			}
			fmt.Fprintln(app.Out, formatConfigValue(val))
			return nil
		},
	}

	setCmd := &cobra.Command{
		Use:   "set <key> <value>",
		Short: "Validate, update, and persist a configuration key in config.yaml",
		Args:  cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			f, ok := lookupConfigField(args[0])
			if !ok {
				return fmt.Errorf("unknown config key %q (run 'clashctl config list' for valid keys)", args[0])
			}
			if err := f.set(app.Config, args[1]); err != nil {
				return err
			}
			if err := config.SaveConfig(app.Paths.ConfigFile, app.Config); err != nil {
				return err
			}
			val := f.get(app.Config)
			if app.JSON {
				return app.writeJSON(map[string]any{
					"key":   f.key,
					"value": val,
					"path":  app.Paths.ConfigFile,
				})
			}
			fmt.Fprintf(app.Out, "updated %s = %s (%s)\n", app.Style.Bold(f.key), formatConfigValue(val), app.Paths.ConfigFile)
			return nil
		},
	}

	pathCmd := &cobra.Command{
		Use:   "path",
		Short: "Print the resolved config.yaml file path",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if app.JSON {
				return app.writeJSON(map[string]string{"path": app.Paths.ConfigFile})
			}
			fmt.Fprintln(app.Out, app.Paths.ConfigFile)
			return nil
		},
	}

	cmd.AddCommand(listCmd, getCmd, setCmd, pathCmd)
	return cmd
}

func renderConfigList(app *App) error {
	if app.JSON {
		out := make(map[string]any, len(configFields))
		for _, f := range configFields {
			out[f.key] = f.get(app.Config)
		}
		return app.writeJSON(out)
	}
	for _, f := range configFields {
		fmt.Fprintf(app.Out, "%-26s %s\n", f.key, formatConfigValue(f.get(app.Config)))
	}
	return nil
}

func lookupConfigField(key string) (configField, bool) {
	k := strings.ToLower(strings.TrimSpace(key))
	for _, f := range configFields {
		if f.key == k {
			return f, true
		}
	}
	return configField{}, false
}

func formatConfigValue(v any) string {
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
