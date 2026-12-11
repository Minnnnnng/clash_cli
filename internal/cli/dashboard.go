package cli

import (
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/spf13/cobra"

	"clashctl/internal/dashboard"
)

func newDashboardCmd(app *App) *cobra.Command {
	var (
		interval      time.Duration
		probeInterval time.Duration
	)
	cmd := &cobra.Command{
		Use:     "dashboard",
		Aliases: []string{"dash"},
		Short:   "Launch interactive real-time monitoring dashboard",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			opts := dashboard.Options{
				ClashctlVersion: Version,
				MixedPort:       app.Config.Core.MixedPort,
				RefreshInterval: interval,
				ProbeInterval:   probeInterval,
			}
			deps := dashboard.Deps{
				Client:   app.Client,
				SysProxy: app.SysProxy,
				Doctor:   app.Doctor,
			}
			m := dashboard.NewModel(cmd.Context(), opts, deps)
			p := tea.NewProgram(
				m,
				tea.WithAltScreen(),
				tea.WithOutput(app.Out),
				tea.WithContext(cmd.Context()),
			)
			_, err := p.Run()
			return err
		},
	}
	cmd.Flags().DurationVar(&interval, "interval", time.Second, "metrics refresh interval")
	cmd.Flags().DurationVar(&probeInterval, "probe-interval", 10*time.Second, "site latency probe interval")
	return cmd
}
