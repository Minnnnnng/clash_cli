package cli

import (
	"errors"
	"fmt"
	"os"
	"time"

	"clashctl/internal/config"
	"clashctl/internal/obs"
	"github.com/spf13/cobra"
)

func newLogCmd(app *App) *cobra.Command {
	var (
		follow      bool
		lines       int
		level       string
		grep        string
		file        string
		autonomyLog bool
	)
	cmd := &cobra.Command{
		Use:   "log",
		Short: "View core.log / autonomy.log tail or stream live mihomo logs (-f)",
		Long: `Inspect logs in three mutually exclusive modes:
  clashctl log             Read trailing lines from core.log
  clashctl log --autonomy  Read background autonomy audit log (cannot combine with -f)
  clashctl log -f          Stream live logs from the mihomo Unix socket`,
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if autonomyLog && follow {
				return fmt.Errorf("--autonomy cannot be combined with --follow")
			}
			if !follow {
				targetLog := app.Paths.CoreLog
				if autonomyLog {
					targetLog = app.Paths.AutonomyLog
				}
				entries, err := obs.ReadLogFile(targetLog, lines, level, grep)
				if err != nil {
					if autonomyLog && errors.Is(err, os.ErrNotExist) {
						entries = []string{}
					} else {
						return err
					}
				}
				if app.JSON {
					return app.writeJSON(map[string]any{
						"path":  targetLog,
						"lines": entries,
					})
				}
				for _, line := range entries {
					fmt.Fprintln(app.Out, line)
				}
				return nil
			}

			var fileOut *os.File
			if file != "" {
				exp, err := config.ExpandPath(file)
				if err != nil {
					return err
				}
				f, err := os.OpenFile(exp, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
				if err != nil {
					return fmt.Errorf("open log output file %s: %w", exp, err)
				}
				defer f.Close()
				fileOut = f
			}
			streamLevel := level
			if streamLevel == "" {
				streamLevel = "info"
			}
			return obs.StreamLogs(cmd.Context(), app.Client, streamLevel, grep, app.Out, fileOut, app.Style)
		},
	}
	cmd.Flags().BoolVarP(&follow, "follow", "f", false, "stream live logs from mihomo Unix socket")
	cmd.Flags().IntVarP(&lines, "lines", "n", 50, "number of trailing log lines to display")
	cmd.Flags().StringVar(&level, "level", "", "minimum log level filter (debug|info|warning|error; default all for file, info for -f)")
	cmd.Flags().StringVar(&grep, "grep", "", "case-insensitive substring filter")
	cmd.Flags().StringVar(&file, "file", "", "tee streamed logs to a local file")
	cmd.Flags().BoolVar(&autonomyLog, "autonomy", false, "read background autonomy audit log (autonomy.log)")
	return cmd
}

func newConnectionsCmd(app *App) *cobra.Command {
	var (
		watch    bool
		interval time.Duration
		sortBy   string
		wide     bool
		network  string
		filter   string
	)
	cmd := &cobra.Command{
		Use:     "connections",
		Aliases: []string{"conn"},
		Short:   "List or watch active mihomo connections",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if watch {
				return obs.WatchConnections(cmd.Context(), app.Client, interval, sortBy, wide, app.Out, app.Style)
			}
			resp, err := app.Client.Connections(cmd.Context())
			if err != nil {
				return err
			}
			if network != "" || filter != "" {
				filtered := *resp
				filtered.Connections = obs.FilterConnections(resp.Connections, network, filter)
				resp = &filtered
			}
			if app.JSON {
				return app.writeJSON(resp)
			}
			obs.RenderConnections(app.Out, resp, sortBy, wide, time.Now(), app.Style)
			return nil
		},
	}
	cmd.Flags().BoolVarP(&watch, "watch", "w", false, "continuously refresh active connections")
	cmd.Flags().DurationVar(&interval, "interval", time.Second, "refresh interval when --watch is enabled")
	cmd.Flags().StringVar(&sortBy, "sort", "traffic", "sort order (traffic|time|host)")
	cmd.Flags().BoolVar(&wide, "wide", false, "show full connection IDs")
	cmd.Flags().StringVar(&network, "network", "", "filter by network protocol (tcp|udp|all)")
	cmd.Flags().StringVar(&filter, "filter", "", "filter by host, IP, rule, or chain substring")
	return cmd
}

func newKillCmd(app *App) *cobra.Command {
	var (
		domain string
		all    bool
	)
	cmd := &cobra.Command{
		Use:   "kill [connection-id]",
		Short: "Close active connection(s) by ID/prefix, --domain, or --all",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			id := ""
			if len(args) == 1 {
				id = args[0]
			}
			if id == "" && domain == "" && !all {
				return fmt.Errorf("specify a connection ID, --domain, or --all")
			}
			killed, err := obs.KillConnections(cmd.Context(), app.Client, id, domain, all)
			if err != nil {
				return err
			}
			fmt.Fprintf(app.Out, "closed %d connection(s)\n", killed)
			return nil
		},
	}
	cmd.Flags().StringVar(&domain, "domain", "", "close connections matching host or destination IP")
	cmd.Flags().BoolVar(&all, "all", false, "close all active connections")
	return cmd
}

func newTrafficCmd(app *App) *cobra.Command {
	var watch bool
	cmd := &cobra.Command{
		Use:   "traffic",
		Short: "Show current or live upload/download traffic rates",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if app.JSON {
				if watch {
					return fmt.Errorf("--json is not supported with --watch")
				}
				snap, err := obs.FetchTrafficSnapshot(cmd.Context(), app.Client)
				if err != nil {
					return err
				}
				return app.writeJSON(snap)
			}
			return obs.ShowTraffic(cmd.Context(), app.Client, watch, app.Out, app.Style)
		},
	}
	cmd.Flags().BoolVarP(&watch, "watch", "w", false, "stream live upload/download speeds")
	return cmd
}

func newProvidersCmd(app *App) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "providers",
		Short: "Inspect and refresh proxy-providers and rule-providers",
	}

	var listType string
	listCmd := &cobra.Command{
		Use:     "list",
		Aliases: []string{"ls"},
		Short:   "List proxy and rule providers",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			rows, err := obs.ListProviders(cmd.Context(), app.Client, listType)
			if err != nil {
				return err
			}
			if app.JSON {
				return app.writeJSON(rows)
			}
			obs.RenderProviders(app.Out, rows, app.Style)
			return nil
		},
	}
	listCmd.Flags().StringVar(&listType, "type", "all", "provider kind (all|proxy|rule)")

	var updateType string
	updateCmd := &cobra.Command{
		Use:   "update [name]",
		Short: "Refresh a specific provider or all providers of the selected type",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			name := ""
			if len(args) == 1 {
				name = args[0]
			}
			results, err := obs.UpdateProviders(cmd.Context(), app.Client, name, updateType)
			if err != nil {
				return err
			}
			var failed int
			for _, r := range results {
				if r.Err != nil {
					failed++
					fmt.Fprintf(app.ErrOut, "%s %s (%s): %v\n", app.Style.Red("FAIL"), r.Name, r.Kind, r.Err)
				} else {
					fmt.Fprintf(app.Out, "%s %s (%s)\n", app.Style.Green("OK"), r.Name, r.Kind)
				}
			}
			if failed > 0 {
				return fmt.Errorf("%d provider update(s) failed", failed)
			}
			return nil
		},
	}
	updateCmd.Flags().StringVar(&updateType, "type", "all", "provider kind (all|proxy|rule)")

	cmd.AddCommand(listCmd, updateCmd)
	return cmd
}
