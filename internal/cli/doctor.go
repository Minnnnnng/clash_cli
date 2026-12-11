package cli

import (
	"fmt"

	"clashctl/internal/doctor"
	"github.com/spf13/cobra"
)

func newDoctorCmd(app *App) *cobra.Command {
	return &cobra.Command{
		Use:   "doctor",
		Short: "Run 12-point health diagnostics and print actionable fix commands",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			results := app.Doctor.RunAll(cmd.Context())
			fails := 0
			warns := 0
			for _, res := range results {
				var badge string
				switch res.Status {
				case doctor.OK:
					badge = app.Style.Green("[OK]  ")
				case doctor.Warn:
					warns++
					badge = app.Style.Yellow("[WARN]")
				case doctor.Fail:
					fails++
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
}
