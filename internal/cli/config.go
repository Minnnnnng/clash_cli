package cli

import (
	"fmt"

	"clashctl/internal/config"
	"github.com/spf13/cobra"
)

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
			f, ok := config.LookupField(args[0])
			if !ok {
				return fmt.Errorf("unknown config key %q (run 'clashctl config list' for valid keys)", args[0])
			}
			val := f.Get(app.Config)
			if app.JSON {
				return app.writeJSON(map[string]any{
					"key":   f.Key,
					"value": val,
				})
			}
			fmt.Fprintln(app.Out, config.FormatValue(val))
			return nil
		},
	}

	setCmd := &cobra.Command{
		Use:   "set <key> <value>",
		Short: "Validate, update, and persist a configuration key in config.yaml",
		Args:  cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			f, err := app.Config.SetField(args[0], args[1])
			if err != nil {
				return err
			}
			if err := config.SaveConfig(app.Paths.ConfigFile, app.Config); err != nil {
				return err
			}
			val := f.Get(app.Config)
			if app.JSON {
				return app.writeJSON(map[string]any{
					"key":   f.Key,
					"value": val,
					"path":  app.Paths.ConfigFile,
				})
			}
			fmt.Fprintf(app.Out, "updated %s = %s (%s)\n", app.Style.Bold(f.Key), config.FormatValue(val), app.Paths.ConfigFile)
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
	fields := config.Fields()
	if app.JSON {
		out := make(map[string]any, len(fields))
		for _, f := range fields {
			out[f.Key] = f.Get(app.Config)
		}
		return app.writeJSON(out)
	}
	for _, f := range fields {
		fmt.Fprintf(app.Out, "%-26s %s\n", f.Key, config.FormatValue(f.Get(app.Config)))
	}
	return nil
}
