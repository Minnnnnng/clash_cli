package cli

import (
	"fmt"

	"clashctl/internal/config"
	"clashctl/internal/core"
	"clashctl/internal/migrate"
	"github.com/spf13/cobra"
)

func newMigrateCmd(app *App) *cobra.Command {
	var (
		from         string
		sourceDir    string
		ignoreScript bool
	)
	cmd := &cobra.Command{
		Use:   "migrate",
		Short: "Read-only migration of profiles, rules/merge overlays, and geo data from Clash Verge Rev",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if from != "clash-verge" {
				return fmt.Errorf("unsupported migration source %q (supported: clash-verge)", from)
			}
			var validator func(string) error
			if bin, err := config.ResolveBinary(app.Config.Core.Binary); err == nil {
				validator = func(tmpPath string) error {
					return core.ValidateConfig(cmd.Context(), bin, app.Paths.RuntimeDir, tmpPath)
				}
			}

			report, err := migrate.FromClashVerge(migrate.Options{
				SourceDir:    sourceDir,
				Paths:        app.Paths,
				IgnoreScript: ignoreScript,
				Validator:    validator,
			})
			if err != nil {
				return err
			}

			fmt.Fprintf(app.Out, "migrated %d profile(s); current=%q, mixed_port=%d\n",
				report.MigratedProfiles, report.CurrentProfile, report.MixedPort)
			if len(report.CopiedDataFiles) > 0 {
				fmt.Fprintf(app.Out, "copied data files: %v\n", report.CopiedDataFiles)
			}
			for _, w := range report.Warnings {
				fmt.Fprintf(app.ErrOut, "%s %s\n", app.Style.Yellow("WARN:"), w)
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&from, "from", "clash-verge", "migration source (clash-verge)")
	cmd.Flags().StringVar(&sourceDir, "source", "", "override source Clash Verge directory")
	cmd.Flags().BoolVar(&ignoreScript, "ignore-script", false, "proceed while ignoring non-trivial Script.js files")
	return cmd
}
