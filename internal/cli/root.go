package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"time"

	"clashctl/internal/config"
	"clashctl/internal/core"
	"clashctl/internal/doctor"
	"clashctl/internal/mihomo"
	"clashctl/internal/service"
	"clashctl/internal/sysproxy"
	"clashctl/internal/ui"
	"clashctl/internal/version"
	"github.com/spf13/cobra"
)

// App holds resolved runtime configuration and subsystem clients for CLI commands.
type App struct {
	Out        io.Writer
	ErrOut     io.Writer
	ConfigPath string
	NoColor    bool
	JSON       bool

	Paths    config.Paths
	Config   *config.Config
	Style    *ui.Style
	Client   mihomo.Client
	SysProxy *sysproxy.Manager
	Service  *service.Manager
	Core           *core.Manager
	Doctor         *doctor.Doctor
	FlushSystemDNS func(ctx context.Context) error
}

// NewRootCmd constructs the root clashctl Cobra command with all subcommands.
func NewRootCmd(out, errOut io.Writer, customApp *App) *cobra.Command {
	app := customApp
	if app == nil {
		app = &App{
			Out:    out,
			ErrOut: errOut,
		}
	}
	if app.Out == nil {
		app.Out = os.Stdout
	}
	if app.ErrOut == nil {
		app.ErrOut = os.Stderr
	}

	root := &cobra.Command{
		Use:   "clashctl",
		Short: "Standalone macOS CLI controller for mihomo (Clash Verge independent)",
		Long: `Standalone macOS CLI controller for mihomo (Clash Verge independent).

Quick start:
  clashctl dashboard   Launch the interactive 5-tab TUI control center
  clashctl status      Show system proxy, core mode/TUN, and active nodes
  clashctl doctor      Run 12-point health diagnostics (--fix for safe heals)`,
		Version:       version.Current().Short(),
		SilenceUsage:  true,
		SilenceErrors: true,
		PersistentPreRunE: func(cmd *cobra.Command, args []string) error {
			return app.init(cmd)
		},
	}
	root.SetOut(app.Out)
	root.SetErr(app.ErrOut)

	root.PersistentFlags().StringVar(&app.ConfigPath, "config", "", "path to clashctl config.yaml (default ~/.config/clashctl/config.yaml)")
	root.PersistentFlags().BoolVar(&app.NoColor, "no-color", false, "disable ANSI color output")
	root.PersistentFlags().BoolVar(&app.JSON, "json", false, "output structured JSON where supported")

	root.AddGroup(
		&cobra.Group{ID: "core", Title: "Core & Service:"},
		&cobra.Group{ID: "proxy", Title: "Proxy & Nodes:"},
		&cobra.Group{ID: "profiles", Title: "Profiles & Config:"},
		&cobra.Group{ID: "inspect", Title: "Observability & Diagnostics:"},
		&cobra.Group{ID: "setup", Title: "Setup & UI:"},
	)

	addGrouped := func(groupID string, cmds ...*cobra.Command) {
		for _, c := range cmds {
			if !c.Hidden {
				c.GroupID = groupID
			}
			root.AddCommand(c)
		}
	}

	addGrouped("core",
		newStartCmd(app),
		newStopCmd(app),
		newRestartCmd(app),
		newBootCmd(app),
		newServiceCmd(app),
	)
	addGrouped("proxy",
		newOnCmd(app),
		newOffCmd(app),
		newStatusCmd(app),
		newNodesCmd(app),
		newUseCmd(app),
		newTestCmd(app),
		newModeCmd(app),
		newTunCmd(app),
		newEnvCmd(app),
		newRunCmd(app),
	)
	addGrouped("profiles",
		newProfileCmd(app),
		newConfigCmd(app),
		newRuleCmd(app),
		newProvidersCmd(app),
		newExportCmd(app),
	)
	addGrouped("inspect",
		newDoctorCmd(app),
		newDNSCmd(app),
		newRulesCmd(app),
		newTraceCmd(app),
		newLogCmd(app),
		newConnectionsCmd(app),
		newKillCmd(app),
		newTrafficCmd(app),
	)
	addGrouped("setup",
		newInitCmd(app),
		newMigrateCmd(app),
		newDashboardCmd(app),
		newVersionCmd(app),
	)

	return root
}

func (a *App) writeJSON(v any) error {
	enc := json.NewEncoder(a.Out)
	enc.SetIndent("", "  ")
	return enc.Encode(v)
}

func (a *App) init(cmd *cobra.Command) error {
	if a.Style == nil {
		a.Style = ui.NewStyle(a.Out, a.NoColor)
	}
	if a.Paths.ConfigFile == "" {
		paths, err := config.DefaultPaths()
		if err != nil {
			return err
		}
		a.Paths = paths
	}
	if a.ConfigPath != "" {
		exp, err := config.ExpandPath(a.ConfigPath)
		if err != nil {
			return fmt.Errorf("expand config path: %w", err)
		}
		a.Paths.ConfigFile = exp
	}

	if isConfigExemptCmd(cmd) {
		return nil
	}

	if a.Config == nil {
		cfg, err := config.LoadConfigWithPaths(a.Paths.ConfigFile, a.Paths)
		if err != nil {
			if cmd != nil && cmd.Name() == "migrate" {
				cfg = config.DefaultConfigWithPaths(a.Paths)
			} else {
				return err
			}
		}
		a.Config = cfg
	}

	a.Paths.PlistPath = a.Paths.PlistPathForLabel(a.Config.Service.Label)
	if strings.TrimSpace(a.Config.Core.Workdir) != "" {
		a.Paths.RuntimeDir = a.Config.Core.Workdir
	}
	if strings.TrimSpace(a.Config.Core.Config) != "" {
		a.Paths.RuntimeConfig = a.Config.Core.Config
	}

	if a.Client == nil {
		a.Client = mihomo.NewUnixClient(a.Config.API.Socket, a.Config.API.Secret)
	}
	if a.SysProxy == nil {
		a.SysProxy = sysproxy.NewManager(a.Config.Proxy, a.Config.Core.MixedPort, nil)
	}
	if a.Service == nil {
		a.Service = service.NewManager(a.Config.Service.Label, a.Paths.PlistPath, nil)
	}
	if a.Core == nil {
		a.Core = core.NewManager(
			a.Config,
			a.Paths,
			apiVersionAdapter{client: a.Client},
			a.Service,
			proxyControllerAdapter{mgr: a.SysProxy, port: a.Config.Core.MixedPort},
			runtimeConfigBuilder{cfg: a.Config, paths: a.Paths},
		)
	}
	a.Core.SetAutonomyDeps(core.AutonomyDeps{
		GeoUpdater: a.Client.UpdateGeoData,
	})
	if a.Doctor == nil {
		a.Doctor = doctor.New(doctor.Input{
			Paths:      a.Paths,
			Config:     a.Config,
			API:        apiVersionAdapter{client: a.Client},
			Service:    a.Service,
			Proxy:      proxyInspectorAdapter{mgr: a.SysProxy},
			ProxyFixer: a.SysProxy,
		})
	}
	if a.FlushSystemDNS == nil {
		a.FlushSystemDNS = defaultFlushSystemDNS
	}
	return nil
}

func defaultFlushSystemDNS(ctx context.Context) error {
	if runtime.GOOS != "darwin" {
		return nil
	}
	callCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	out, err := exec.CommandContext(callCtx, "dscacheutil", "-flushcache").CombinedOutput()
	if err != nil {
		msg := strings.TrimSpace(string(out))
		if msg != "" {
			return fmt.Errorf("dscacheutil -flushcache: %w (%s)", err, msg)
		}
		return fmt.Errorf("dscacheutil -flushcache: %w", err)
	}
	return nil
}

func isConfigExemptCmd(cmd *cobra.Command) bool {
	for cur := cmd; cur != nil; cur = cur.Parent() {
		switch cur.Name() {
		case "init", "version", "help", "completion", "__complete", "__completeNoDesc":
			return true
		}
	}
	return false
}
