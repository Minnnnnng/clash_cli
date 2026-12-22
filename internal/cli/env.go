package cli

import (
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"

	"clashctl/internal/ui"
	"github.com/spf13/cobra"
)

var proxyEnvKeys = []string{
	"https_proxy",
	"http_proxy",
	"all_proxy",
	"HTTPS_PROXY",
	"HTTP_PROXY",
	"ALL_PROXY",
}

func newEnvCmd(app *App) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "env",
		Short: "Manage terminal proxy environment variables (http_proxy, https_proxy, all_proxy)",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			return runEnvStatus(app)
		},
	}

	cmd.AddCommand(
		newEnvStatusCmd(app),
		newEnvOnCmd(app),
		newEnvOffCmd(app),
		newEnvInitCmd(app),
	)
	return cmd
}

func newEnvStatusCmd(app *App) *cobra.Command {
	return &cobra.Command{
		Use:   "status",
		Short: "Show current terminal proxy environment variable status",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			return runEnvStatus(app)
		},
	}
}

func newEnvOnCmd(app *App) *cobra.Command {
	var shell string
	cmd := &cobra.Command{
		Use:   "on",
		Short: "Print shell export statements to enable terminal proxy",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			resolvedShell, err := resolveEnvShell(shell, os.Getenv)
			if err != nil {
				return err
			}
			port := app.Config.Core.MixedPort
			exports := buildEnvExports(port, resolvedShell)

			if app.JSON {
				return app.writeJSON(map[string]any{
					"active":     true,
					"mixed_port": port,
					"shell":      resolvedShell,
					"vars": map[string]string{
						"https_proxy": fmt.Sprintf("http://127.0.0.1:%d", port),
						"http_proxy":  fmt.Sprintf("http://127.0.0.1:%d", port),
						"all_proxy":   fmt.Sprintf("socks5://127.0.0.1:%d", port),
					},
					"script": exports,
				})
			}

			fmt.Fprintln(app.Out, exports)
			errStyle := ui.NewStyle(app.ErrOut, app.NoColor)
			fmt.Fprintf(app.ErrOut, "terminal proxy %s -> 127.0.0.1:%d (https_proxy, http_proxy, all_proxy)\n",
				errStyle.Green("on"), port)
			if isCharDevice(app.Out) {
				fmt.Fprintln(app.ErrOut, errStyle.Dim(`hint: run eval "$(clashctl env on)" or add eval "$(clashctl env init)" to ~/.zshrc`))
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&shell, "shell", "", "target shell (zsh, bash, sh, fish; auto-detected by default)")
	return cmd
}

func newEnvOffCmd(app *App) *cobra.Command {
	var shell string
	cmd := &cobra.Command{
		Use:   "off",
		Short: "Print shell unset statements to disable terminal proxy",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			resolvedShell, err := resolveEnvShell(shell, os.Getenv)
			if err != nil {
				return err
			}
			unsets := buildEnvUnsets(resolvedShell)

			if app.JSON {
				return app.writeJSON(map[string]any{
					"active":     false,
					"mixed_port": app.Config.Core.MixedPort,
					"shell":      resolvedShell,
					"unset":      proxyEnvKeys,
					"script":     unsets,
				})
			}

			fmt.Fprintln(app.Out, unsets)
			errStyle := ui.NewStyle(app.ErrOut, app.NoColor)
			fmt.Fprintf(app.ErrOut, "terminal proxy %s (unset https_proxy, http_proxy, all_proxy)\n",
				errStyle.Yellow("off"))
			if isCharDevice(app.Out) {
				fmt.Fprintln(app.ErrOut, errStyle.Dim(`hint: run eval "$(clashctl env off)" or add eval "$(clashctl env init)" to ~/.zshrc`))
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&shell, "shell", "", "target shell (zsh, bash, sh, fish; auto-detected by default)")
	return cmd
}

func newEnvInitCmd(app *App) *cobra.Command {
	var shell string
	var autoOn bool
	cmd := &cobra.Command{
		Use:   "init",
		Short: "Print shell integration script for ~/.zshrc, ~/.bashrc, or config.fish",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			resolvedShell, err := resolveEnvShell(shell, os.Getenv)
			if err != nil {
				return err
			}
			script := buildEnvInitScript(resolvedShell, autoOn)
			if app.JSON {
				return app.writeJSON(map[string]any{
					"shell":  resolvedShell,
					"auto":   autoOn,
					"script": script,
				})
			}
			fmt.Fprint(app.Out, script)
			return nil
		},
	}
	cmd.Flags().StringVar(&shell, "shell", "", "target shell (zsh, bash, sh, fish; auto-detected by default)")
	cmd.Flags().BoolVar(&autoOn, "auto", false, "enable terminal proxy automatically when starting a new shell")
	return cmd
}

func runEnvStatus(app *App) error {
	return runEnvStatusWithGetenv(app, os.Getenv)
}

func runEnvStatusWithGetenv(app *App, getenv func(string) string) error {
	port := app.Config.Core.MixedPort
	expectedHTTP := fmt.Sprintf("http://127.0.0.1:%d", port)
	expectedSocks := fmt.Sprintf("socks5://127.0.0.1:%d", port)

	vars := make(map[string]string)
	var mismatches []string

	for _, key := range proxyEnvKeys {
		val := strings.TrimSpace(getenv(key))
		if val == "" {
			continue
		}
		vars[key] = val
		switch strings.ToLower(key) {
		case "all_proxy":
			if val != expectedSocks && val != expectedHTTP {
				mismatches = append(mismatches, fmt.Sprintf("%s=%s", key, val))
			}
		default:
			if val != expectedHTTP {
				mismatches = append(mismatches, fmt.Sprintf("%s=%s", key, val))
			}
		}
	}

	active := len(vars) > 0
	if app.JSON {
		return app.writeJSON(map[string]any{
			"active":     active,
			"mixed_port": port,
			"vars":       vars,
			"mismatches": mismatches,
		})
	}

	if !active {
		fmt.Fprintf(app.Out, "terminal proxy: %s (run: clashctl env on, or setup: clashctl env init)\n", app.Style.Red("off"))
		return nil
	}

	if len(mismatches) > 0 {
		fmt.Fprintf(app.Out, "terminal proxy: %s\n",
			app.Style.Yellow(fmt.Sprintf("on (mismatch != mixed_port %d: %s)", port, strings.Join(mismatches, ", "))))
	} else {
		fmt.Fprintf(app.Out, "terminal proxy: %s (127.0.0.1:%d)\n", app.Style.Green("on"), port)
	}

	ordered := make([]string, 0, len(vars))
	for _, k := range proxyEnvKeys {
		if _, ok := vars[k]; ok {
			ordered = append(ordered, k)
		}
	}
	sort.Strings(ordered)
	for _, k := range ordered {
		fmt.Fprintf(app.Out, "  %s=%s\n", k, vars[k])
	}
	return nil
}

func resolveEnvShell(flagShell string, getenv func(string) string) (string, error) {
	s := strings.ToLower(strings.TrimSpace(flagShell))
	if s == "" {
		base := strings.ToLower(filepath.Base(strings.TrimSpace(getenv("SHELL"))))
		switch base {
		case "zsh", "bash", "fish", "sh":
			return base, nil
		default:
			return "sh", nil
		}
	}
	switch s {
	case "zsh", "bash", "fish", "sh":
		return s, nil
	default:
		return "", fmt.Errorf("unsupported shell %q (supported: zsh, bash, sh, fish)", flagShell)
	}
}

func buildEnvExports(port int, shell string) string {
	httpURL := fmt.Sprintf("http://127.0.0.1:%d", port)
	socksURL := fmt.Sprintf("socks5://127.0.0.1:%d", port)
	if shell == "fish" {
		return fmt.Sprintf("set -gx https_proxy %q\nset -gx http_proxy %q\nset -gx all_proxy %q", httpURL, httpURL, socksURL)
	}
	return fmt.Sprintf("export https_proxy=%q http_proxy=%q all_proxy=%q", httpURL, httpURL, socksURL)
}

func buildEnvUnsets(shell string) string {
	joined := strings.Join(proxyEnvKeys, " ")
	if shell == "fish" {
		return "set -e " + joined
	}
	return "unset " + joined
}

func buildEnvInitScript(shell string, autoOn bool) string {
	var b strings.Builder
	if shell == "fish" {
		b.WriteString(`function clashctl --wraps clashctl --description 'clashctl with terminal proxy env support'
    if test (count $argv) -ge 2; and test "$argv[1]" = "env"; and contains -- "$argv[2]" on off
        if contains -- --json $argv; or contains -- -h $argv; or contains -- --help $argv
            command clashctl $argv
        else
            eval (command clashctl $argv | string collect)
        end
    else
        command clashctl $argv
    end
end

function proxyon --description 'Enable terminal proxy via clashctl'
    clashctl env on
end

function proxyoff --description 'Disable terminal proxy via clashctl'
    clashctl env off
end
`)
		if autoOn {
			b.WriteString("\nclashctl env on\n")
		}
		return b.String()
	}

	b.WriteString(`clashctl() {
  if [ "$1" = "env" ] && { [ "$2" = "on" ] || [ "$2" = "off" ]; }; then
    for arg in "$@"; do
      case "$arg" in
        --json|-h|--help)
          command clashctl "$@"
          return $?
          ;;
      esac
    done
    eval "$(command clashctl "$@")"
  else
    command clashctl "$@"
  fi
}

proxyon() {
  clashctl env on
}

proxyoff() {
  clashctl env off
}
`)
	if autoOn {
		b.WriteString("\nclashctl env on\n")
	}
	return b.String()
}

func isCharDevice(w io.Writer) bool {
	f, ok := w.(*os.File)
	if !ok || f == nil {
		return false
	}
	info, err := f.Stat()
	if err != nil {
		return false
	}
	return info.Mode()&os.ModeCharDevice != 0
}

func newRunCmd(app *App) *cobra.Command {
	return &cobra.Command{
		Use:   "run -- <command...>",
		Short: "Execute a command with local proxy environment variables injected",
		Args:  cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			port := app.Config.Core.MixedPort
			httpURL := fmt.Sprintf("http://127.0.0.1:%d", port)
			socksURL := fmt.Sprintf("socks5://127.0.0.1:%d", port)
			noProxy := strings.Join(app.Config.Proxy.Bypass, ",")

			child := exec.CommandContext(cmd.Context(), args[0], args[1:]...)
			child.Stdin = os.Stdin
			child.Stdout = app.Out
			child.Stderr = app.ErrOut
			env := append([]string{}, os.Environ()...)
			env = append(env,
				"http_proxy="+httpURL,
				"https_proxy="+httpURL,
				"all_proxy="+socksURL,
				"HTTP_PROXY="+httpURL,
				"HTTPS_PROXY="+httpURL,
				"ALL_PROXY="+socksURL,
			)
			if noProxy != "" {
				env = append(env, "no_proxy="+noProxy, "NO_PROXY="+noProxy)
			}
			child.Env = env
			return child.Run()
		},
	}
}
