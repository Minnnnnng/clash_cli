package cli

import (
	"fmt"
	"os"
	"path/filepath"

	"clashctl/internal/service"
	"github.com/spf13/cobra"
)

func newStartCmd(app *App) *cobra.Command {
	return &cobra.Command{
		Use:   "start",
		Short: "Start the mihomo core process (via launchd if enabled, otherwise detached)",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := app.Core.Start(cmd.Context()); err != nil {
				return err
			}
			st, err := app.Core.Status(cmd.Context())
			if err == nil && st.PID > 0 {
				fmt.Fprintf(app.Out, "core up (pid %d)\n", st.PID)
			} else {
				fmt.Fprintln(app.Out, "core up")
			}
			return nil
		},
	}
}

func newStopCmd(app *App) *cobra.Command {
	return &cobra.Command{
		Use:   "stop",
		Short: "Stop the mihomo core process and disable clashctl system proxy",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := app.Core.Stop(cmd.Context()); err != nil {
				return err
			}
			fmt.Fprintln(app.Out, "core stopped; system proxy off")
			return nil
		},
	}
}

func newRestartCmd(app *App) *cobra.Command {
	return &cobra.Command{
		Use:   "restart",
		Short: "Rebuild/validate runtime config, restart core, and restore system proxy state",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := app.Core.Restart(cmd.Context()); err != nil {
				return err
			}
			fmt.Fprintln(app.Out, "core restarted")
			return nil
		},
	}
}

func newBootCmd(app *App) *cobra.Command {
	return &cobra.Command{
		Use:    "boot",
		Short:  "Internal launchd entrypoint that supervises mihomo in foreground",
		Hidden: true,
		Args:   cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			return app.Core.Boot(cmd.Context())
		},
	}
}

func newServiceCmd(app *App) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "service",
		Short: "Manage launchd background service (local.clashctl)",
	}

	var enableSystem bool
	enableCmd := &cobra.Command{
		Use:   "enable",
		Short: "Install and bootstrap the launchd agent (or system LaunchDaemon with --system)",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			binPath, err := resolveSelfBinary()
			if err != nil {
				return err
			}
			label := app.Config.Service.Label
			if enableSystem {
				if os.Geteuid() != 0 {
					return fmt.Errorf("system LaunchDaemon requires root privileges; run: sudo clashctl service enable --system")
				}
				// Ensure user LaunchAgent does not conflict with system LaunchDaemon.
				if app.Service.IsLoaded(cmd.Context()) || app.Service.PlistExists() {
					_ = app.Service.Disable(cmd.Context())
				}
				sysMgr := service.NewSystemManager(label, app.Paths.SystemPlistPathForLabel(label), nil)
				runAtLoad := app.Config.Service.AutoStart
				pc := service.PlistConfig{
					Label:      label,
					BinaryPath: binPath,
					LogPath:    filepath.Join(app.Paths.LogsDir, "launchd.log"),
					RunAtLoad:  &runAtLoad,
				}
				if err := sysMgr.Enable(cmd.Context(), pc); err != nil {
					return err
				}
				fmt.Fprintf(app.Out, "system launchd daemon enabled (%s)\n", label)
				return nil
			}
			if service.DetectDualInstall(app.Paths.PlistPathForLabel(label), app.Paths.SystemPlistPathForLabel(label)) {
				return fmt.Errorf("system LaunchDaemon exists at %s; disable it first with: sudo clashctl service disable --system", app.Paths.SystemPlistPathForLabel(label))
			}
			if !app.Service.IsLoaded(cmd.Context()) {
				if err := app.Core.StopDirect(cmd.Context()); err != nil {
					return fmt.Errorf("stop existing core before enabling service: %w", err)
				}
			}
			runAtLoad := app.Config.Service.AutoStart
			pc := service.PlistConfig{
				Label:      label,
				BinaryPath: binPath,
				LogPath:    filepath.Join(app.Paths.LogsDir, "launchd.log"),
				RunAtLoad:  &runAtLoad,
			}
			if err := app.Service.Enable(cmd.Context(), pc); err != nil {
				return err
			}
			if runAtLoad {
				if err := app.Core.WaitReady(cmd.Context()); err != nil {
					return fmt.Errorf("service enabled but core not ready: %w", err)
				}
			}
			fmt.Fprintf(app.Out, "launchd service enabled (%s)\n", label)
			return nil
		},
	}
	enableCmd.Flags().BoolVar(&enableSystem, "system", false, "install system-level LaunchDaemon in /Library/LaunchDaemons (requires sudo)")

	var disableSystem bool
	disableCmd := &cobra.Command{
		Use:   "disable",
		Short: "Bootout and remove the launchd agent plist (or system LaunchDaemon with --system)",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			label := app.Config.Service.Label
			if disableSystem {
				if os.Geteuid() != 0 {
					return fmt.Errorf("removing system LaunchDaemon requires root privileges; run: sudo clashctl service disable --system")
				}
				sysMgr := service.NewSystemManager(label, app.Paths.SystemPlistPathForLabel(label), nil)
				if err := sysMgr.Disable(cmd.Context()); err != nil {
					return err
				}
				fmt.Fprintf(app.Out, "system launchd daemon disabled (%s)\n", label)
				return nil
			}
			if err := app.Service.Disable(cmd.Context()); err != nil {
				return err
			}
			fmt.Fprintf(app.Out, "launchd service disabled (%s)\n", label)
			return nil
		},
	}
	disableCmd.Flags().BoolVar(&disableSystem, "system", false, "remove system-level LaunchDaemon from /Library/LaunchDaemons (requires sudo)")

	cmd.AddCommand(
		enableCmd,
		disableCmd,
		&cobra.Command{
			Use:   "restart",
			Short: "Restart the launchd-managed core service",
			Args:  cobra.NoArgs,
			RunE: func(cmd *cobra.Command, args []string) error {
				return app.Core.Restart(cmd.Context())
			},
		},
		&cobra.Command{
			Use:   "status",
			Short: "Show launchd service installation, PID, port, and API status",
			Args:  cobra.NoArgs,
			RunE: func(cmd *cobra.Command, args []string) error {
				svcInfo, err := app.Service.Status(cmd.Context())
				if err != nil {
					return err
				}
				dual := service.DetectDualInstall(
					app.Paths.PlistPathForLabel(app.Config.Service.Label),
					app.Paths.SystemPlistPathForLabel(app.Config.Service.Label),
				)
				coreSt, _ := app.Core.Status(cmd.Context())

				if app.JSON {
					type serviceJSON struct {
						Label       string `json:"label"`
						Mode        string `json:"mode,omitempty"`
						PlistPath   string `json:"plist_path"`
						PlistExists bool   `json:"plist_exists"`
						Loaded      bool   `json:"loaded"`
						PID         int    `json:"pid"`
						DualInstall bool   `json:"dual_install,omitempty"`
					}
					type coreJSON struct {
						Running    bool   `json:"running"`
						PID        int    `json:"pid"`
						User       string `json:"user,omitempty"`
						Version    string `json:"version,omitempty"`
						PortOpen   bool   `json:"port_open"`
						SocketUp   bool   `json:"socket_up"`
						ViaLaunchd bool   `json:"via_launchd"`
					}
					mode := string(svcInfo.Mode)
					if mode == "" {
						mode = string(service.ModeUser)
					}
					out := struct {
						Service serviceJSON `json:"service"`
						Core    *coreJSON   `json:"core,omitempty"`
					}{
						Service: serviceJSON{
							Label:       svcInfo.Label,
							Mode:        mode,
							PlistPath:   svcInfo.PlistPath,
							PlistExists: svcInfo.PlistExists,
							Loaded:      svcInfo.Loaded,
							PID:         svcInfo.PID,
							DualInstall: dual,
						},
					}
					if coreSt != nil {
						out.Core = &coreJSON{
							Running:    coreSt.Running,
							PID:        coreSt.PID,
							User:       coreSt.User,
							Version:    coreSt.Version,
							PortOpen:   coreSt.PortOpen,
							SocketUp:   coreSt.SocketUp,
							ViaLaunchd: coreSt.ViaLaunchd,
						}
					}
					return app.writeJSON(out)
				}

				fmt.Fprintf(app.Out, "label:   %s\n", svcInfo.Label)
				if svcInfo.Mode != "" {
					fmt.Fprintf(app.Out, "mode:    %s\n", svcInfo.Mode)
				}
				fmt.Fprintf(app.Out, "plist:   %s (%v)\n", svcInfo.PlistPath, svcInfo.PlistExists)
				fmt.Fprintf(app.Out, "loaded:  %v\n", svcInfo.Loaded)
				if dual {
					fmt.Fprintf(app.Out, "warning: both LaunchAgent and LaunchDaemon plists exist\n")
				}
				if svcInfo.PID > 0 {
					fmt.Fprintf(app.Out, "svc pid: %d\n", svcInfo.PID)
				}
				if coreSt != nil {
					fmt.Fprintf(app.Out, "core:    running=%v pid=%d port=%v socket=%v\n",
						coreSt.Running, coreSt.PID, coreSt.PortOpen, coreSt.SocketUp)
					if coreSt.Version != "" {
						fmt.Fprintf(app.Out, "version: %s\n", coreSt.Version)
					}
				}
				return nil
			},
		},
	)
	return cmd
}

func resolveSelfBinary() (string, error) {
	exe, err := os.Executable()
	if err != nil {
		return "", fmt.Errorf("resolve executable path: %w", err)
	}
	resolved, err := filepath.EvalSymlinks(exe)
	if err != nil {
		return filepath.Abs(exe)
	}
	return filepath.Abs(resolved)
}
