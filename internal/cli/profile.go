package cli

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	"clashctl/internal/config"
	"clashctl/internal/core"
	"clashctl/internal/obs"
	"clashctl/internal/profile"
	"clashctl/internal/ui"
	"github.com/spf13/cobra"
)

func newProfileManager(ctx context.Context, app *App) *profile.Manager {
	reloader := profileReloaderAdapter{client: app.Client}
	validator := func(tmpPath string) error {
		bin, err := config.ResolveBinary(app.Config.Core.Binary)
		if err != nil {
			// If mihomo is not installed yet during offline setup, fail loudly only if binary was explicitly set.
			if strings.TrimSpace(app.Config.Core.Binary) != "" {
				return err
			}
			return nil
		}
		workdir := app.Config.Core.Workdir
		if workdir == "" {
			workdir = app.Paths.RuntimeDir
		}
		return core.ValidateConfig(ctx, bin, workdir, tmpPath)
	}
	return profile.NewManager(app.Config, app.Paths, reloader, validator)
}

func newProfileCmd(app *App) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "profile",
		Short: "Manage profiles, remote subscriptions, diffs, and configuration backups",
	}

	var addUse bool
	var addProxy string
	var addInterval int
	addCmd := &cobra.Command{
		Use:   "add <name> <url|file>",
		Short: "Add a remote subscription URL or local Clash YAML file as a profile",
		Args:  cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			if addInterval != 0 {
				if err := config.ValidateProfileIntervalMin(addInterval); err != nil {
					return err
				}
				lowerSrc := strings.ToLower(strings.TrimSpace(args[1]))
				if !strings.HasPrefix(lowerSrc, "http://") && !strings.HasPrefix(lowerSrc, "https://") {
					return fmt.Errorf("--interval is only supported for remote subscription URLs")
				}
			}
			mgr := newProfileManager(cmd.Context(), app)
			p, err := mgr.Add(cmd.Context(), args[0], args[1], addUse, profile.DownloadOptions{
				ProxyMode: addProxy,
			})
			if err != nil {
				return err
			}
			if addInterval != 0 {
				if updated, err := mgr.SetInterval(p.Name, addInterval); err == nil {
					p = updated
				} else {
					return err
				}
			}
			fmt.Fprintf(app.Out, "added profile %q (%s -> %s)\n", p.Name, p.Type, p.File)
			return nil
		},
	}
	addCmd.Flags().BoolVar(&addUse, "use", false, "set the newly added profile as active")
	addCmd.Flags().StringVar(&addProxy, "proxy", "", "subscription download proxy mode (auto|direct|force)")
	addCmd.Flags().IntVar(&addInterval, "interval", 0, "auto-update interval in minutes (-1 to disable, 0 for global default, 15..43200)")

	var removeForce bool
	removeCmd := &cobra.Command{
		Use:     "remove <name>",
		Aliases: []string{"rm"},
		Short:   "Remove a profile and its YAML file",
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			mgr := newProfileManager(cmd.Context(), app)
			if err := mgr.Remove(cmd.Context(), args[0], removeForce); err != nil {
				return err
			}
			fmt.Fprintf(app.Out, "removed profile %q\n", args[0])
			return nil
		},
	}
	removeCmd.Flags().BoolVar(&removeForce, "force", false, "allow removing the active profile")

	listCmd := &cobra.Command{
		Use:     "list",
		Aliases: []string{"ls"},
		Short:   "List configured profiles and subscription usage metadata",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			mgr := newProfileManager(cmd.Context(), app)
			items, err := mgr.List()
			if err != nil {
				return err
			}
			if app.JSON {
				return app.writeJSON(items)
			}
			if len(items) == 0 {
				fmt.Fprintln(app.Out, app.Style.Dim("No profiles configured."))
				return nil
			}
			fmt.Fprintf(app.Out, "  %-16s %-8s %-19s %6s  %s\n", "NAME", "TYPE", "UPDATED", "NODES", "SOURCE")
			for _, it := range items {
				mark := " "
				nameDisp := ui.PadWidth(ui.Truncate(it.Name, 16), 16)
				if it.IsCurrent {
					mark = app.Style.Green("*")
					nameDisp = app.Style.Green(nameDisp)
				}
				updated := "-"
				if it.Updated > 0 {
					updated = time.Unix(it.Updated, 0).Format("2006-01-02 15:04:05")
				}
				src := it.File
				if it.URL != "" {
					src = it.URL
				}
				fmt.Fprintf(app.Out, "%s %s %-8s %-19s %6d  %s\n", mark, nameDisp, it.Type, updated, it.Nodes, src)
				if it.Type == "remote" {
					autoDesc := formatIntervalPolicy(it.EffectiveIntervalMin, it.IntervalSource)
					fmt.Fprintf(app.Out, "  %s\n", app.Style.Dim("auto-update: "+autoDesc))
				}
				if it.Extra.Total > 0 {
					used := it.Extra.Upload + it.Extra.Download
					exp := "-"
					if it.Extra.Expire > 0 {
						exp = time.Unix(it.Extra.Expire, 0).Format("2006-01-02")
					}
					fmt.Fprintf(app.Out, "  %s\n", app.Style.Dim(fmt.Sprintf("quota: %s / %s (expire %s)",
						obs.FormatBytes(used), obs.FormatBytes(it.Extra.Total), exp)))
				}
			}
			return nil
		},
	}

	var useIgnoreScript bool
	useCmd := &cobra.Command{
		Use:   "use <name>",
		Short: "Switch active profile, rebuild runtime config, and hot-reload if running",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			mgr := newProfileManager(cmd.Context(), app)
			if err := mgr.Use(cmd.Context(), args[0], useIgnoreScript); err != nil {
				return err
			}
			fmt.Fprintf(app.Out, "active profile -> %s\n", app.Style.Green(args[0]))
			return nil
		},
	}
	useCmd.Flags().BoolVar(&useIgnoreScript, "ignore-script", false, "proceed while ignoring non-trivial Script.js")

	var (
		updateAll          bool
		updateProxy        string
		updateIgnoreScript bool
		updateIfChanged    bool
	)
	updateCmd := &cobra.Command{
		Use:   "update [name]",
		Short: "Update remote subscription(s), validate, backup, and hot-reload with automatic rollback",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			mgr := newProfileManager(cmd.Context(), app)
			opts := profile.UpdateOptions{
				ProxyMode:       updateProxy,
				IgnoreScript:    updateIgnoreScript,
				SkipIfUnchanged: updateIfChanged,
			}
			var (
				results   []*profile.UpdateResult
				updateErr error
			)
			if updateAll {
				results, updateErr = mgr.UpdateAll(cmd.Context(), opts)
			} else {
				target := ""
				if len(args) == 1 {
					target = args[0]
				}
				var res *profile.UpdateResult
				res, updateErr = mgr.Update(cmd.Context(), target, opts)
				if res != nil {
					results = []*profile.UpdateResult{res}
				}
			}
			if app.JSON {
				type updateResultJSON struct {
					Name       string   `json:"name"`
					OldNodes   int      `json:"old_nodes"`
					NewNodes   int      `json:"new_nodes"`
					Reloaded   bool     `json:"reloaded"`
					Unchanged  bool     `json:"unchanged"`
					UsedProxy  bool     `json:"used_proxy"`
					BackupName string   `json:"backup_name"`
					Warnings   []string `json:"warnings"`
				}
				items := make([]updateResultJSON, 0, len(results))
				for _, r := range results {
					warnings := r.Warnings
					if warnings == nil {
						warnings = []string{}
					}
					items = append(items, updateResultJSON{
						Name:       r.Name,
						OldNodes:   r.OldNodes,
						NewNodes:   r.NewNodes,
						Reloaded:   r.Reloaded,
						Unchanged:  r.Unchanged,
						UsedProxy:  r.UsedProxy,
						BackupName: r.BackupName,
						Warnings:   warnings,
					})
				}
				payload := map[string]any{
					"results": items,
				}
				if updateErr != nil {
					payload["error"] = updateErr.Error()
				}
				if err := app.writeJSON(payload); err != nil {
					return err
				}
				return updateErr
			}
			for _, r := range results {
				proxyNote := ""
				if r.UsedProxy {
					proxyNote = " (via proxy)"
				}
				if r.Unchanged {
					fmt.Fprintf(app.Out, "profile %s: unchanged (%d nodes)%s\n",
						app.Style.Green(r.Name), r.NewNodes, proxyNote)
				} else {
					reloadNote := "saved (core not running)"
					if r.Reloaded {
						reloadNote = "reloaded"
					}
					fmt.Fprintf(app.Out, "profile %s: nodes %d -> %d, %s%s [backup: %s]\n",
						app.Style.Green(r.Name), r.OldNodes, r.NewNodes, reloadNote, proxyNote, r.BackupName)
				}
				for _, w := range r.Warnings {
					fmt.Fprintf(app.ErrOut, "%s %s\n", app.Style.Yellow("WARN:"), w)
				}
			}
			return updateErr
		},
	}
	updateCmd.Flags().BoolVar(&updateAll, "all", false, "update all remote profiles")
	updateCmd.Flags().StringVar(&updateProxy, "proxy", "", "download proxy mode (auto|direct|force)")
	updateCmd.Flags().BoolVar(&updateIgnoreScript, "ignore-script", false, "proceed while ignoring non-trivial Script.js")
	updateCmd.Flags().BoolVar(&updateIfChanged, "if-changed", false, "skip backup and core reload when downloaded and compiled configs are unchanged")

	var diffProfileName string
	diffCmd := &cobra.Command{
		Use:   "diff [backup-name]",
		Short: "Compare current profile against latest or specified backup",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			backupName := ""
			if len(args) == 1 {
				backupName = args[0]
			}
			res, err := profile.DiffProfile(app.Paths, diffProfileName, backupName)
			if err != nil {
				return err
			}
			if app.JSON {
				return app.writeJSON(map[string]any{
					"backup_name":    res.BackupName,
					"old_nodes":      res.OldNodes,
					"new_nodes":      res.NewNodes,
					"added_nodes":    nonNilStrings(res.AddedNodes),
					"removed_nodes":  nonNilStrings(res.RemovedNodes),
					"old_groups":     res.OldGroups,
					"new_groups":     res.NewGroups,
					"added_groups":   nonNilStrings(res.AddedGroups),
					"removed_groups": nonNilStrings(res.RemovedGroups),
					"old_rules":      res.OldRules,
					"new_rules":      res.NewRules,
				})
			}
			fmt.Fprintf(app.Out, "diff against backup %s:\n", app.Style.Bold(res.BackupName))
			fmt.Fprintf(app.Out, "  nodes:  %d -> %d (+%d / -%d)\n", res.OldNodes, res.NewNodes, len(res.AddedNodes), len(res.RemovedNodes))
			fmt.Fprintf(app.Out, "  groups: %d -> %d (+%d / -%d)\n", res.OldGroups, res.NewGroups, len(res.AddedGroups), len(res.RemovedGroups))
			fmt.Fprintf(app.Out, "  rules:  %d -> %d\n", res.OldRules, res.NewRules)
			for _, n := range res.AddedNodes {
				fmt.Fprintf(app.Out, "  %s %s\n", app.Style.Green("+ node:"), n)
			}
			for _, n := range res.RemovedNodes {
				fmt.Fprintf(app.Out, "  %s %s\n", app.Style.Red("- node:"), n)
			}
			for _, g := range res.AddedGroups {
				fmt.Fprintf(app.Out, "  %s %s\n", app.Style.Green("+ group:"), g)
			}
			for _, g := range res.RemovedGroups {
				fmt.Fprintf(app.Out, "  %s %s\n", app.Style.Red("- group:"), g)
			}
			return nil
		},
	}
	diffCmd.Flags().StringVar(&diffProfileName, "profile", "", "profile name to diff (default current)")

	var backupList bool
	backupCmd := &cobra.Command{
		Use:   "backup",
		Short: "Create a snapshot backup of current profiles and runtime config (or --list)",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if backupList {
				items, err := profile.ListBackups(app.Paths.BackupsDir)
				if err != nil {
					return err
				}
				if app.JSON {
					type backupJSON struct {
						Name      string `json:"name"`
						Path      string `json:"path"`
						CreatedAt string `json:"created_at"`
					}
					out := make([]backupJSON, 0, len(items))
					for _, b := range items {
						out = append(out, backupJSON{
							Name:      b.Name,
							Path:      b.Path,
							CreatedAt: b.CreatedAt.UTC().Format(time.RFC3339),
						})
					}
					return app.writeJSON(out)
				}
				if len(items) == 0 {
					fmt.Fprintln(app.Out, app.Style.Dim("No backups found."))
					return nil
				}
				for _, b := range items {
					fmt.Fprintf(app.Out, "%s  (%s)\n", b.Name, b.CreatedAt.Format("2006-01-02 15:04:05"))
				}
				return nil
			}
			pf, err := config.LoadProfiles(app.Paths.ProfilesFile)
			if err != nil {
				return err
			}
			activeFile := ""
			if cur, err := pf.CurrentProfile(); err == nil {
				activeFile = cur.File
			}
			info, err := profile.CreateBackup(app.Paths, activeFile)
			if err != nil {
				return err
			}
			if app.JSON {
				return app.writeJSON(map[string]string{
					"name":       info.Name,
					"path":       info.Path,
					"created_at": info.CreatedAt.UTC().Format(time.RFC3339),
				})
			}
			fmt.Fprintf(app.Out, "backup created: %s (%s)\n", info.Name, info.Path)
			return nil
		},
	}
	backupCmd.Flags().BoolVar(&backupList, "list", false, "list existing backups instead of creating one")

	restoreCmd := &cobra.Command{
		Use:   "restore <backup-name>",
		Short: "Restore profiles and runtime config from a backup snapshot",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			reloader := profileReloaderAdapter{client: app.Client}
			paths := app.Paths
			workdir := app.Config.Core.Workdir
			if workdir == "" {
				workdir = paths.RuntimeDir
			} else {
				paths.RuntimeDir = workdir
			}
			if app.Config.Core.Config != "" {
				paths.RuntimeConfig = app.Config.Core.Config
			}
			validator := func(tmpPath string) error {
				bin, err := config.ResolveBinary(app.Config.Core.Binary)
				if err != nil {
					if strings.TrimSpace(app.Config.Core.Binary) != "" {
						return err
					}
					return nil
				}
				return core.ValidateConfig(cmd.Context(), bin, workdir, tmpPath)
			}
			if err := profile.RestoreBackup(cmd.Context(), paths, args[0], validator, reloader); err != nil {
				return err
			}
			fmt.Fprintf(app.Out, "restored backup %q\n", args[0])
			return nil
		},
	}

	intervalCmd := &cobra.Command{
		Use:   "interval <name> [minutes|default|off]",
		Short: "Inspect or configure background auto-update interval for a remote profile",
		Args:  cobra.RangeArgs(1, 2),
		RunE: func(cmd *cobra.Command, args []string) error {
			mgr := newProfileManager(cmd.Context(), app)
			if len(args) == 2 {
				val, err := parseProfileIntervalArg(args[1])
				if err != nil {
					return err
				}
				p, err := mgr.SetInterval(args[0], val)
				if err != nil {
					return err
				}
				effMin, src, enabled := p.EffectiveUpdateIntervalMin(app.Config.Subscription)
				if app.JSON {
					return app.writeJSON(map[string]any{
						"name":                   p.Name,
						"type":                   p.Type,
						"option_interval_min":    p.Option.UpdateInterval,
						"effective_interval_min": effMin,
						"source":                 src,
						"enabled":                enabled,
					})
				}
				fmt.Fprintf(app.Out, "profile %s auto-update -> %s\n", app.Style.Green(p.Name), formatIntervalPolicy(effMin, src))
				return nil
			}

			pf, err := config.LoadProfiles(app.Paths.ProfilesFile)
			if err != nil {
				return err
			}
			p, idx := pf.Find(args[0])
			if idx < 0 {
				return fmt.Errorf("profile %q not found", args[0])
			}
			effMin, src, enabled := p.EffectiveUpdateIntervalMin(app.Config.Subscription)
			if app.JSON {
				return app.writeJSON(map[string]any{
					"name":                   p.Name,
					"type":                   p.Type,
					"option_interval_min":    p.Option.UpdateInterval,
					"effective_interval_min": effMin,
					"source":                 src,
					"enabled":                enabled,
				})
			}
			fmt.Fprintf(app.Out, "profile %s: %s (option.update_interval=%d)\n", p.Name, formatIntervalPolicy(effMin, src), p.Option.UpdateInterval)
			return nil
		},
	}

	renameCmd := &cobra.Command{
		Use:     "rename <old-name> <new-name>",
		Aliases: []string{"mv"},
		Short:   "Rename an existing profile without deleting or re-downloading it",
		Args:    cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			mgr := newProfileManager(cmd.Context(), app)
			p, err := mgr.Rename(args[0], args[1])
			if err != nil {
				return err
			}
			if app.JSON {
				return app.writeJSON(map[string]any{
					"old_name": strings.TrimSpace(args[0]),
					"name":     p.Name,
					"type":     p.Type,
					"file":     p.File,
				})
			}
			fmt.Fprintf(app.Out, "renamed profile %q -> %q\n", strings.TrimSpace(args[0]), p.Name)
			return nil
		},
	}

	cmd.AddCommand(addCmd, removeCmd, renameCmd, listCmd, useCmd, updateCmd, intervalCmd, diffCmd, backupCmd, restoreCmd)
	return cmd
}

func parseProfileIntervalArg(raw string) (int, error) {
	s := strings.ToLower(strings.TrimSpace(raw))
	switch s {
	case "default", "global":
		return 0, nil
	case "off", "disable", "disabled":
		return -1, nil
	}
	v, err := strconv.Atoi(s)
	if err != nil {
		return 0, fmt.Errorf("invalid interval %q (use minutes 15..43200, 'default', or 'off')", raw)
	}
	if err := config.ValidateProfileIntervalMin(v); err != nil {
		return 0, err
	}
	return v, nil
}

func formatIntervalPolicy(effMin int, source string) string {
	switch source {
	case "local":
		return "n/a (local)"
	case "global-off":
		return "off (global disabled)"
	case "off":
		return "off"
	case "default":
		return fmt.Sprintf("%dm (default)", effMin)
	case "profile":
		return fmt.Sprintf("%dm", effMin)
	default:
		return fmt.Sprintf("%dm", effMin)
	}
}

func nonNilStrings(in []string) []string {
	if in == nil {
		return []string{}
	}
	return in
}
