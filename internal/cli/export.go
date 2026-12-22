package cli

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"strings"

	"clashctl/internal/config"
	"github.com/spf13/cobra"
	"gopkg.in/yaml.v3"
)

func newExportCmd(app *App) *cobra.Command {
	var (
		redactSecrets bool
		outputPath    string
	)
	cmd := &cobra.Command{
		Use:   "export",
		Short: "Export portable clashctl config, profile metadata, and managed rules for dotfiles",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			cfgCopy := app.Config.Clone()
			if redactSecrets && cfgCopy.API.Secret != "" {
				cfgCopy.API.Secret = "REDACTED"
			}

			var profiles []config.Profile
			if pf, err := config.LoadProfiles(app.Paths.ProfilesFile); err == nil && pf != nil {
				profiles = make([]config.Profile, len(pf.Profiles))
				copy(profiles, pf.Profiles)
				if redactSecrets {
					for i := range profiles {
						if profiles[i].URL != "" {
							profiles[i].URL = redactURL(profiles[i].URL)
						}
					}
				}
			} else if err != nil && !errors.Is(err, os.ErrNotExist) {
				return err
			}

			patch, err := loadManagedRulesPatch(app.Paths.RulesPatchFile)
			if err != nil {
				return err
			}

			bundle := map[string]any{
				"config":        cfgCopy,
				"profiles":      profiles,
				"managed_rules": patch,
				"redacted":      redactSecrets,
			}

			var encoded []byte
			if app.JSON {
				encoded, err = json.MarshalIndent(bundle, "", "  ")
				encoded = append(encoded, '\n')
			} else {
				encoded, err = yaml.Marshal(bundle)
			}
			if err != nil {
				return fmt.Errorf("marshal export bundle: %w", err)
			}

			if strings.TrimSpace(outputPath) != "" {
				exp, err := config.ExpandPath(outputPath)
				if err != nil {
					return err
				}
				if err := os.WriteFile(exp, encoded, 0o600); err != nil {
					return fmt.Errorf("write export file %s: %w", exp, err)
				}
				fmt.Fprintf(app.Out, "%s exported to %s (redacted=%v)\n", app.Style.Green("OK"), exp, redactSecrets)
				return nil
			}
			_, err = app.Out.Write(encoded)
			return err
		},
	}
	cmd.Flags().BoolVar(&redactSecrets, "redact-secrets", false, "redact api.secret and remote subscription URL tokens")
	cmd.Flags().StringVarP(&outputPath, "output", "o", "", "write exported bundle to file path instead of stdout")
	return cmd
}

func redactURL(raw string) string {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Scheme == "" || u.Host == "" {
		return "REDACTED"
	}
	if u.RawQuery != "" {
		u.RawQuery = "redacted=1"
	}
	if u.Path != "" && u.Path != "/" {
		u.Path = "/REDACTED"
	}
	u.User = nil
	return u.String()
}
