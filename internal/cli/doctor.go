package cli

import (
	"fmt"

	"clashctl/internal/doctor"
	"github.com/spf13/cobra"
)

func newDoctorCmd(app *App) *cobra.Command {
	var fix bool
	cmd := &cobra.Command{
		Use:   "doctor",
		Short: "Run 12-point health diagnostics (and optional deterministic --fix)",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			var (
				fixes   []doctor.FixAction
				results []doctor.CheckResult
			)
			if fix {
				fixes, results = app.Doctor.Fix(cmd.Context())
			} else {
				results = app.Doctor.RunAll(cmd.Context())
			}

			fails := 0
			warns := 0
			oks := 0
			for _, res := range results {
				switch res.Status {
				case doctor.OK:
					oks++
				case doctor.Warn:
					warns++
				case doctor.Fail:
					fails++
				}
			}
			if app.JSON {
				type jsonResult struct {
					Name    string `json:"name"`
					Status  string `json:"status"`
					Detail  string `json:"detail"`
					FixHint string `json:"fix_hint,omitempty"`
				}
				items := make([]jsonResult, len(results))
				for i, r := range results {
					items[i] = jsonResult{
						Name:    r.Name,
						Status:  r.Status.String(),
						Detail:  r.Detail,
						FixHint: r.FixHint,
					}
				}
				payload := map[string]any{
					"results": items,
					"ok":      oks,
					"warn":    warns,
					"fail":    fails,
				}
				if fix {
					if fixes == nil {
						fixes = []doctor.FixAction{}
					}
					payload["fixes"] = fixes
				}
				if err := app.writeJSON(payload); err != nil {
					return err
				}
				if fails > 0 {
					return fmt.Errorf("doctor found %d failure(s) and %d warning(s)", fails, warns)
				}
				return nil
			}
			if fix {
				if len(fixes) == 0 {
					fmt.Fprintln(app.Out, app.Style.Dim("No deterministic fixes needed."))
				} else {
					for _, fx := range fixes {
						var badge string
						switch fx.Status {
						case "fixed":
							badge = app.Style.Green("[FIXED]")
						case "skipped":
							badge = app.Style.Yellow("[SKIP] ")
						default:
							badge = app.Style.Red("[FAIL] ")
						}
						fmt.Fprintf(app.Out, "%s %-18s %s\n", badge, fx.Target+":", fx.Detail)
					}
				}
			}
			for _, res := range results {
				var badge string
				switch res.Status {
				case doctor.OK:
					badge = app.Style.Green("[OK]  ")
				case doctor.Warn:
					badge = app.Style.Yellow("[WARN]")
				case doctor.Fail:
					badge = app.Style.Red("[FAIL]")
				}
				fmt.Fprintf(app.Out, "%s %-18s %s\n", badge, res.Name+":", res.Detail)
				if res.FixHint != "" {
					fmt.Fprintf(app.Out, "       fix: %s\n", app.Style.Cyan(res.FixHint))
				}
			}
			if fails > 0 {
				return fmt.Errorf("doctor found %d failure(s) and %d warning(s)", fails, warns)
			}
			return nil
		},
	}
	cmd.Flags().BoolVar(&fix, "fix", false, "apply safe deterministic fixes (0700 dirs, stale socket/pid, dead-port proxy drift)")
	return cmd
}
