package cli

import (
	"fmt"

	"clashctl/internal/sysproxy"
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

	restoreCmd := &cobra.Command{
		Use:   "restore",
		Short: "Restore macOS DNS servers backed up before enabling TUN",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			restored, err := sysproxy.RestoreDNS(cmd.Context(), nil, app.Paths.DNSBackupFile)
			if err != nil {
				return err
			}
			if app.JSON {
				return app.writeJSON(map[string]any{
					"restored": restored,
					"count":    len(restored),
				})
			}
			if len(restored) == 0 {
				fmt.Fprintln(app.Out, "no DNS backup found")
				return nil
			}
			fmt.Fprintf(app.Out, "%s restored DNS for %d service(s)\n", app.Style.Green("OK"), len(restored))
			return nil
		},
	}

	queryCmd := newDNSQueryCmd(app)

	cmd.AddCommand(flushCmd, restoreCmd, queryCmd)
	return cmd
}
