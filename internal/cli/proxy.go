package cli

import (
	"fmt"
	"sort"
	"strings"

	"clashctl/internal/autonomy"
	"clashctl/internal/mihomo"
	"github.com/spf13/cobra"
)

func newOnCmd(app *App) *cobra.Command {
	return &cobra.Command{
		Use:   "on",
		Short: "Enable macOS system proxy pointing to mihomo mixed-port",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			svcs, err := app.SysProxy.On(cmd.Context())
			if err != nil {
				return err
			}
			_ = autonomy.SetDesiredProxy(app.Paths.AutonomyStateFile, true)
			for _, s := range svcs {
				fmt.Fprintf(app.Out, "proxy %s -> %s (127.0.0.1:%d)\n", app.Style.Green("on"), s, app.Config.Core.MixedPort)
			}
			return nil
		},
	}
}

func newOffCmd(app *App) *cobra.Command {
	return &cobra.Command{
		Use:   "off",
		Short: "Disable macOS system proxy entries set by clashctl",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			svcs, err := app.SysProxy.Off(cmd.Context())
			if err != nil {
				return err
			}
			_ = autonomy.SetDesiredProxy(app.Paths.AutonomyStateFile, false)
			if len(svcs) == 0 {
				fmt.Fprintln(app.Out, "no matching clashctl system proxy entries active")
				return nil
			}
			for _, s := range svcs {
				fmt.Fprintf(app.Out, "proxy %s -> %s\n", app.Style.Yellow("off"), s)
			}
			return nil
		},
	}
}

func newStatusCmd(app *App) *cobra.Command {
	var oneline bool
	cmd := &cobra.Command{
		Use:   "status",
		Short: "Show system proxy, core mode/TUN, and active proxy group selections",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if oneline {
				return runStatusOneline(cmd, app)
			}
			statuses, proxyErr := app.SysProxy.Status(cmd.Context())
			ver, verErr := app.Client.Version(cmd.Context())
			autonomySt, _ := autonomy.LoadState(app.Paths.AutonomyStateFile)

			if app.JSON {
				type proxySvcJSON struct {
					Service  string   `json:"service"`
					Enabled  []string `json:"enabled"`
					Mismatch []string `json:"mismatch,omitempty"`
				}
				out := map[string]any{
					"mixed_port": app.Config.Core.MixedPort,
					"autonomy":   buildAutonomyStatusJSON(app, autonomySt),
				}
				if proxyErr != nil {
					out["system_proxy_error"] = proxyErr.Error()
				} else {
					var active []proxySvcJSON
					port := app.Config.Core.MixedPort
					for _, st := range statuses {
						var protos, mismatches []string
						for _, p := range []struct {
							label   string
							enabled bool
							server  string
							pPort   int
						}{
							{label: "HTTP", enabled: st.HTTP.Enabled, server: st.HTTP.Server, pPort: st.HTTP.Port},
							{label: "HTTPS", enabled: st.HTTPS.Enabled, server: st.HTTPS.Server, pPort: st.HTTPS.Port},
							{label: "SOCKS", enabled: st.SOCKS.Enabled, server: st.SOCKS.Server, pPort: st.SOCKS.Port},
						} {
							if !p.enabled || p.server != "127.0.0.1" {
								continue
							}
							protos = append(protos, fmt.Sprintf("%s:%d", p.label, p.pPort))
							if p.pPort != port {
								mismatches = append(mismatches, fmt.Sprintf("%s=%d", p.label, p.pPort))
							}
						}
						if len(protos) > 0 {
							active = append(active, proxySvcJSON{Service: st.Name, Enabled: protos, Mismatch: mismatches})
						}
					}
					out["system_proxy"] = active
				}
				if verErr != nil {
					out["core"] = map[string]any{"online": false}
					return app.writeJSON(out)
				}
				cfgResp, err := app.Client.Configs(cmd.Context())
				if err != nil {
					return err
				}
				proxies, err := app.Client.Proxies(cmd.Context())
				if err != nil {
					return err
				}
				groups := make(map[string]string)
				for _, g := range mihomo.SelectorGroups(proxies) {
					groups[g] = proxies.Proxies[g].Now
				}
				out["core"] = map[string]any{
					"online":  true,
					"version": ver.Version,
					"mode":    cfgResp.Mode,
					"tun":     cfgResp.Tun.Enable,
				}
				out["groups"] = groups
				return app.writeJSON(out)
			}

			if proxyErr != nil {
				fmt.Fprintf(app.Out, "system proxy: %s (%v)\n", app.Style.Yellow("unavailable"), proxyErr)
			} else {
				port := app.Config.Core.MixedPort
				shown := false
				for _, st := range statuses {
					var protos []string
					var mismatches []string
					for _, p := range []struct {
						label   string
						enabled bool
						server  string
						pPort   int
					}{
						{label: "HTTP", enabled: st.HTTP.Enabled, server: st.HTTP.Server, pPort: st.HTTP.Port},
						{label: "HTTPS", enabled: st.HTTPS.Enabled, server: st.HTTPS.Server, pPort: st.HTTPS.Port},
						{label: "SOCKS", enabled: st.SOCKS.Enabled, server: st.SOCKS.Server, pPort: st.SOCKS.Port},
					} {
						if !p.enabled || p.server != "127.0.0.1" {
							continue
						}
						protos = append(protos, fmt.Sprintf("%s:%d", p.label, p.pPort))
						if p.pPort != port {
							mismatches = append(mismatches, fmt.Sprintf("%s=%d", p.label, p.pPort))
						}
					}
					if len(protos) == 0 {
						continue
					}
					shown = true
					stateText := app.Style.Green(strings.Join(protos, " "))
					if len(mismatches) > 0 {
						stateText = app.Style.Yellow(fmt.Sprintf("%s (mismatch != mixed_port %d: %s)", strings.Join(protos, " "), port, strings.Join(mismatches, ", ")))
					}
					fmt.Fprintf(app.Out, "system proxy [%s]: %s\n", st.Name, stateText)
				}
				if !shown {
					fmt.Fprintf(app.Out, "system proxy: %s (run: clashctl on)\n", app.Style.Red("not set"))
				}
			}

			if verErr != nil {
				fmt.Fprintf(app.Out, "core: %s (run: clashctl start)\n", app.Style.Red("down"))
				return nil
			}
			cfgResp, err := app.Client.Configs(cmd.Context())
			if err != nil {
				return err
			}
			fmt.Fprintf(app.Out, "core: %s (%s), mode: %s, tun: %s\n",
				app.Style.Green("up"),
				ver.Version,
				app.Style.Bold(cfgResp.Mode),
				app.Style.ColorTun(cfgResp.Tun.Enable),
			)

			proxies, err := app.Client.Proxies(cmd.Context())
			if err != nil {
				return err
			}
			for _, g := range mihomo.SelectorGroups(proxies) {
				fmt.Fprintf(app.Out, "  %s -> %s\n", g, app.Style.Green(proxies.Proxies[g].Now))
			}
			if notice := formatAutonomyAlert(autonomySt); notice != "" {
				fmt.Fprintf(app.Out, "autonomy: %s\n", app.Style.Yellow(notice))
			}
			return nil
		},
	}
	cmd.Flags().BoolVar(&oneline, "oneline", false, "output a compact single-line summary for status bars (SketchyBar/SwiftBar/tmux)")
	return cmd
}

func runStatusOneline(cmd *cobra.Command, app *App) error {
	ver, verErr := app.Client.Version(cmd.Context())
	if verErr != nil || ver == nil {
		fmt.Fprintln(app.Out, "clashctl: down")
		return nil
	}
	cfgResp, err := app.Client.Configs(cmd.Context())
	if err != nil {
		fmt.Fprintf(app.Out, "clashctl: up (mode:? port:%d)\n", app.Config.Core.MixedPort)
		return nil
	}
	node := "-"
	if proxies, pErr := app.Client.Proxies(cmd.Context()); pErr == nil && proxies != nil {
		if g := mihomo.DefaultGroup(proxies); g != "" {
			if now := proxies.Proxies[g].Now; now != "" {
				node = now
			}
		}
	}
	tunState := "off"
	if cfgResp.Tun.Enable {
		tunState = "on"
	}
	fmt.Fprintf(app.Out, "%s · %s · %d · tun:%s\n", node, cfgResp.Mode, app.Config.Core.MixedPort, tunState)
	return nil
}

func buildAutonomyStatusJSON(app *App, st *autonomy.State) map[string]any {
	if st == nil {
		st = &autonomy.State{}
	}
	failedSubs := make([]string, 0)
	for name, sub := range st.Subscriptions {
		if sub.LastOutcome == "failed" {
			failedSubs = append(failedSubs, name)
		}
	}
	sort.Strings(failedSubs)

	payload := map[string]any{
		"supervisor_active":    autonomy.IsSupervisorActive(st, nil),
		"supervisor_pid":       st.SupervisorPID,
		"desired_proxy":        st.DesiredProxy,
		"guard_enabled":        app.Config.Proxy.Guard,
		"last_guard_check_at":  st.Guard.LastCheckAt,
		"last_guard_heal_at":   st.Guard.LastHealAt,
		"skipped_conflicts":    st.Guard.SkippedConflicts,
		"failed_subscriptions": failedSubs,
	}
	if st.GeoData.LastOutcome == "failed" && st.GeoData.LastError != "" {
		payload["geodata_error"] = st.GeoData.LastError
	}
	return payload
}

func formatAutonomyAlert(st *autonomy.State) string {
	if st == nil {
		return ""
	}
	var parts []string
	if len(st.Guard.SkippedConflicts) > 0 {
		parts = append(parts, fmt.Sprintf("guard skipped %d third-party proxy service(s)", len(st.Guard.SkippedConflicts)))
	}
	var failed []string
	for name, sub := range st.Subscriptions {
		if sub.LastOutcome == "failed" {
			failed = append(failed, name)
		}
	}
	if len(failed) > 0 {
		sort.Strings(failed)
		parts = append(parts, fmt.Sprintf("subscription update failed (%s)", strings.Join(failed, ", ")))
	}
	if st.GeoData.LastOutcome == "failed" {
		parts = append(parts, "geodata refresh failed")
	}
	return strings.Join(parts, "; ")
}
