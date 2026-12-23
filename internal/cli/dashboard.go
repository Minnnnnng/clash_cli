package cli

import (
	"context"
	"os"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/spf13/cobra"

	"clashctl/internal/config"
	"clashctl/internal/core"
	"clashctl/internal/tui"
	"clashctl/internal/version"
)

func newDashboardCmd(app *App) *cobra.Command {
	var (
		interval      time.Duration
		probeInterval time.Duration
		tabName       string
		asciiIcons    bool
	)
	cmd := &cobra.Command{
		Use:     "dashboard",
		Aliases: []string{"dash", "ui"},
		Short:   "Launch interactive Vim-style TUI control center",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			tab, err := tui.ParseTab(tabName)
			if err != nil {
				return err
			}
			noColor := app.NoColor || os.Getenv("NO_COLOR") != ""
			verInfo := version.Current()
			opts := tui.Options{
				ClashctlVersion:   verInfo.Version,
				ClashctlCommit:    verInfo.Commit,
				ClashctlBuildDate: verInfo.BuildDate,
				MixedPort:         app.Config.Core.MixedPort,
				RefreshInterval: interval,
				ProbeInterval:   probeInterval,
				InitialTab:      tab,
				NoColor:         noColor,
				ASCIIIcons:      asciiIcons,
			}
			deps := tui.Deps{
				Client:            app.Client,
				SysProxy:          app.SysProxy,
				Core:              app.Core,
				Service:           app.Service,
				Profile:           newProfileManager(cmd.Context(), app),
				Doctor:            app.Doctor,
				Config:            app.Config,
				Paths:             app.Paths,
				ResolveSelfBinary: resolveSelfBinary,
				FlushSystemDNS:    app.FlushSystemDNS,
				ValidateConfig: func(ctx context.Context, tmpPath string) error {
					bin, err := config.ResolveBinary(app.Config.Core.Binary)
					if err != nil {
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
				},
			}
			m := tui.NewApp(cmd.Context(), opts, deps)
			p := tea.NewProgram(
				m,
				tea.WithAltScreen(),
				tea.WithMouseCellMotion(),
				tea.WithOutput(app.Out),
				tea.WithContext(cmd.Context()),
			)
			_, err = p.Run()
			return err
		},
	}
	cmd.Flags().DurationVar(&interval, "interval", time.Second, "metrics refresh interval")
	cmd.Flags().DurationVar(&probeInterval, "probe-interval", 10*time.Second, "site latency probe interval")
	cmd.Flags().StringVar(&tabName, "tab", "overview", "initial TUI tab (overview|proxies|profiles|inspect|settings)")
	cmd.Flags().BoolVar(&asciiIcons, "ascii-icons", false, "force plain ASCII markers (default: auto-detect terminal; CLASHCTL_NERD_ICONS=1 forces Nerd Font)")
	return cmd
}
