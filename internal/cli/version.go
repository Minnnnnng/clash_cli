package cli

import (
	"fmt"

	"clashctl/internal/version"
	"github.com/spf13/cobra"
)

func newVersionCmd(app *App) *cobra.Command {
	return &cobra.Command{
		Use:   "version",
		Short: "Print clashctl build version, commit, and platform metadata",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			info := version.Current()
			if app.JSON {
				return app.writeJSON(info)
			}
			fmt.Fprintf(app.Out, "clashctl %s\n", info.Version)
			fmt.Fprintf(app.Out, "commit:   %s\n", info.Commit)
			fmt.Fprintf(app.Out, "built:    %s\n", info.BuildDate)
			fmt.Fprintf(app.Out, "go:       %s\n", info.GoVersion)
			fmt.Fprintf(app.Out, "platform: %s\n", info.Platform)
			return nil
		},
	}
}
