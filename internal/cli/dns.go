package cli

import (
	"fmt"

	"github.com/spf13/cobra"
)

func newDNSCmd(app *App) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "dns",
		Short: "Inspect and manage mihomo FakeIP and local DNS caches",
	}

	flushCmd := &cobra.Command{
		Use:   "flush",
		Short: "Flush mihomo FakeIP cache and macOS user-space DNS cache",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := app.Client.FlushFakeIP(cmd.Context()); err != nil {
				return err
			}

			var sysWarning string
			if app.FlushSystemDNS != nil {
				if err := app.FlushSystemDNS(cmd.Context()); err != nil {
					sysWarning = err.Error()
				}
			}

			if app.JSON {
				payload := map[string]any{
					"fakeip_flushed":    true,
					"macos_dns_flushed": sysWarning == "",
				}
				if sysWarning != "" {
					payload["warning"] = sysWarning
				}
				return app.writeJSON(payload)
			}

			if sysWarning != "" {
				fmt.Fprintf(app.Out, "%s flushed mihomo FakeIP cache\n", app.Style.Green("OK"))
				fmt.Fprintf(app.ErrOut, "%s macOS DNS flush skipped: %s\n", app.Style.Yellow("WARN:"), sysWarning)
				return nil
			}
			fmt.Fprintf(app.Out, "%s flushed mihomo FakeIP cache and macOS user DNS cache\n", app.Style.Green("OK"))
			return nil
		},
	}

	cmd.AddCommand(flushCmd)
	return cmd
}
