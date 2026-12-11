package cli

import (
	"errors"
	"fmt"
	"os"

	"clashctl/internal/config"
	"github.com/spf13/cobra"
)

func newInitCmd(app *App) *cobra.Command {
	var force bool
	cmd := &cobra.Command{
		Use:   "init",
		Short: "Initialize clashctl configuration directories, config.yaml, and profiles.yaml",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := config.EnsureDirs(app.Paths); err != nil {
				return err
			}

			createdCfg := false
			if force || fileMissing(app.Paths.ConfigFile) {
				cfg := config.DefaultConfigWithPaths(app.Paths)
				if err := config.SaveConfig(app.Paths.ConfigFile, cfg); err != nil {
					return fmt.Errorf("write config.yaml: %w", err)
				}
				createdCfg = true
			}

			createdProfiles := false
			if force || fileMissing(app.Paths.ProfilesFile) {
				if err := config.SaveProfiles(app.Paths.ProfilesFile, &config.ProfilesFile{}); err != nil {
					return fmt.Errorf("write profiles.yaml: %w", err)
				}
				createdProfiles = true
			}

			fmt.Fprintf(app.Out, "initialized directories under %s and %s\n", app.Paths.ConfigDir, app.Paths.StateDir)
			if createdCfg {
				fmt.Fprintf(app.Out, "  created %s\n", app.Paths.ConfigFile)
			} else {
				fmt.Fprintf(app.Out, "  kept    %s (use --force to overwrite)\n", app.Paths.ConfigFile)
			}
			if createdProfiles {
				fmt.Fprintf(app.Out, "  created %s\n", app.Paths.ProfilesFile)
			} else {
				fmt.Fprintf(app.Out, "  kept    %s (use --force to overwrite)\n", app.Paths.ProfilesFile)
			}
			fmt.Fprintln(app.Out, "next: run `clashctl migrate --from clash-verge` or `clashctl profile add <name> <url|file>`")
			return nil
		},
	}
	cmd.Flags().BoolVar(&force, "force", false, "overwrite existing config.yaml and profiles.yaml")
	return cmd
}

func fileMissing(path string) bool {
	_, err := os.Stat(path)
	return errors.Is(err, os.ErrNotExist)
}
