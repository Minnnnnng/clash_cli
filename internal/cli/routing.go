package cli

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"clashctl/internal/config"
	"clashctl/internal/enhance"
	"clashctl/internal/mihomo"
	"clashctl/internal/profile"
	"github.com/spf13/cobra"
	"gopkg.in/yaml.v3"
)

func newRulesCmd(app *App) *cobra.Command {
	var filter string
	cmd := &cobra.Command{
		Use:    "rules",
		Hidden: true,
		Short:  "[Deprecated: use 'clashctl rule list --runtime'] Inspect active runtime rules",
		Long:   "List active routing rules currently loaded in mihomo memory (read-only).\nDeprecated in favor of `clashctl rule list --runtime` (kept for backward compatibility).",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			return runRuntimeRulesList(cmd, app, filter)
		},
	}
	cmd.Flags().StringVar(&filter, "filter", "", "filter rules by substring (case-insensitive)")
	return cmd
}

func runRuntimeRulesList(cmd *cobra.Command, app *App, filter string) error {
	resp, err := app.Client.Rules(cmd.Context())
	if err != nil {
		return err
	}
	kw := strings.ToLower(strings.TrimSpace(filter))
	rules := make([]mihomo.RuleInfo, 0, len(resp.Rules))
	for _, r := range resp.Rules {
		if kw != "" {
			hay := strings.ToLower(r.Type + "," + r.Payload + "," + r.Proxy)
			if !strings.Contains(hay, kw) {
				continue
			}
		}
		rules = append(rules, r)
	}
	if app.JSON {
		return app.writeJSON(map[string]any{
			"count": len(rules),
			"rules": rules,
		})
	}
	if len(rules) == 0 {
		fmt.Fprintln(app.Out, "no matching rules")
		return nil
	}
	for i, r := range rules {
		fmt.Fprintf(app.Out, "%4d  %-16s %-32s -> %s\n", i+1, r.Type, r.Payload, app.Style.Green(r.Proxy))
	}
	return nil
}

func newDNSQueryCmd(app *App) *cobra.Command {
	var qtype string
	cmd := &cobra.Command{
		Use:   "query <domain>",
		Short: "Query mihomo internal DNS resolver for a domain",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			domain := strings.TrimSpace(args[0])
			resp, err := app.Client.DNSQuery(cmd.Context(), domain, qtype)
			if err != nil {
				return err
			}
			if app.JSON {
				return app.writeJSON(resp)
			}
			if len(resp.Answer) == 0 {
				fmt.Fprintf(app.Out, "no DNS answers for %s (%s)\n", domain, qtype)
				return nil
			}
			for _, ans := range resp.Answer {
				fmt.Fprintf(app.Out, "%s\tTTL=%d\t%s\n", ans.Name, ans.TTL, ans.Data)
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&qtype, "type", "A", "DNS record type (A|AAAA|CNAME|TXT)")
	return cmd
}

func newTraceCmd(app *App) *cobra.Command {
	var qtype string
	cmd := &cobra.Command{
		Use:   "trace <domain>",
		Short: "Trace DNS resolution, matching rules, and active connections for a domain",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			domain := strings.ToLower(strings.TrimSpace(args[0]))

			dnsResp, dnsErr := app.Client.DNSQuery(cmd.Context(), domain, qtype)
			rulesResp, rulesErr := app.Client.Rules(cmd.Context())
			connsResp, connsErr := app.Client.Connections(cmd.Context())

			var matchedRules []mihomo.RuleInfo
			if rulesErr == nil && rulesResp != nil {
				for _, r := range rulesResp.Rules {
					if ruleMatchesDomain(r, domain) {
						matchedRules = append(matchedRules, r)
					}
				}
			}

			var matchedConns []mihomo.Connection
			if connsErr == nil && connsResp != nil {
				for _, c := range connsResp.Connections {
					host := strings.ToLower(c.Metadata.Host)
					if host == domain || (host != "" && strings.Contains(host, domain)) {
						matchedConns = append(matchedConns, c)
					}
				}
			}

			if app.JSON {
				out := map[string]any{
					"domain":      domain,
					"rules":       matchedRules,
					"connections": matchedConns,
				}
				if dnsErr != nil {
					out["dns_error"] = dnsErr.Error()
				} else {
					out["dns"] = dnsResp
				}
				if rulesErr != nil {
					out["rules_error"] = rulesErr.Error()
				}
				if connsErr != nil {
					out["connections_error"] = connsErr.Error()
				}
				return app.writeJSON(out)
			}

			fmt.Fprintf(app.Out, "%s %s\n", app.Style.Bold("trace:"), domain)
			if dnsErr != nil {
				fmt.Fprintf(app.Out, "  dns:         %s\n", app.Style.Yellow(dnsErr.Error()))
			} else if dnsResp != nil && len(dnsResp.Answer) > 0 {
				ips := make([]string, 0, len(dnsResp.Answer))
				for _, a := range dnsResp.Answer {
					ips = append(ips, a.Data)
				}
				fmt.Fprintf(app.Out, "  dns:         %s\n", strings.Join(ips, ", "))
			} else {
				fmt.Fprintln(app.Out, "  dns:         (no answer)")
			}

			if rulesErr != nil {
				fmt.Fprintf(app.Out, "  rules:       %s\n", app.Style.Yellow(rulesErr.Error()))
			} else if len(matchedRules) == 0 {
				fmt.Fprintln(app.Out, "  rules:       (no direct rule match; falls through to MATCH)")
			} else {
				fmt.Fprintf(app.Out, "  rules (%d):\n", len(matchedRules))
				limit := len(matchedRules)
				if limit > 5 {
					limit = 5
				}
				for _, r := range matchedRules[:limit] {
					fmt.Fprintf(app.Out, "    %s,%s -> %s\n", r.Type, r.Payload, app.Style.Green(r.Proxy))
				}
			}

			if connsErr != nil {
				fmt.Fprintf(app.Out, "  connections: %s\n", app.Style.Yellow(connsErr.Error()))
			} else if len(matchedConns) == 0 {
				fmt.Fprintln(app.Out, "  connections: 0 active")
			} else {
				fmt.Fprintf(app.Out, "  connections (%d):\n", len(matchedConns))
				limit := len(matchedConns)
				if limit > 5 {
					limit = 5
				}
				for _, c := range matchedConns[:limit] {
					fmt.Fprintf(app.Out, "    %s %s:%s [%s]\n",
						strings.ToUpper(c.Metadata.Network),
						c.Metadata.Host,
						c.Metadata.DestinationPort,
						strings.Join(c.Chains, " -> "),
					)
				}
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&qtype, "type", "A", "DNS record type (A|AAAA)")
	return cmd
}

func ruleMatchesDomain(r mihomo.RuleInfo, domain string) bool {
	payload := strings.ToLower(strings.TrimSpace(r.Payload))
	switch strings.ToUpper(r.Type) {
	case "DOMAIN":
		return payload == domain
	case "DOMAIN-SUFFIX":
		return domain == payload || strings.HasSuffix(domain, "."+payload)
	case "DOMAIN-KEYWORD":
		return payload != "" && strings.Contains(domain, payload)
	case "MATCH":
		return true
	default:
		return payload != "" && strings.Contains(payload, domain)
	}
}

func newRuleCmd(app *App) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "rule",
		Short: "Manage persistent rule overrides or inspect runtime rules (--runtime)",
		Long:  "Manage user-defined declarative rule overrides saved in clashctl-rules.yaml (survives subscription updates).\nUse `clashctl rule list --runtime` to inspect active routing rules loaded in mihomo memory.",
	}

	var runtimeMode bool
	var runtimeFilter string
	listCmd := &cobra.Command{
		Use:     "list",
		Aliases: []string{"ls"},
		Short:   "List managed rule overrides (or active runtime rules with --runtime)",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if runtimeMode {
				return runRuntimeRulesList(cmd, app, runtimeFilter)
			}
			patch, err := loadManagedRulesPatch(app.Paths.RulesPatchFile)
			if err != nil {
				return err
			}
			if app.JSON {
				return app.writeJSON(map[string]any{
					"path":    app.Paths.RulesPatchFile,
					"prepend": patch.Prepend,
					"append":  patch.Append,
				})
			}
			if len(patch.Prepend) == 0 && len(patch.Append) == 0 {
				fmt.Fprintln(app.Out, "no managed rules (add via: clashctl rule add DOMAIN-SUFFIX,example.com,DIRECT)")
				return nil
			}
			if len(patch.Prepend) > 0 {
				fmt.Fprintln(app.Out, app.Style.Bold("prepend:"))
				for i, r := range patch.Prepend {
					fmt.Fprintf(app.Out, "  %2d  %s\n", i+1, r)
				}
			}
			if len(patch.Append) > 0 {
				fmt.Fprintln(app.Out, app.Style.Bold("append:"))
				for i, r := range patch.Append {
					fmt.Fprintf(app.Out, "  %2d  %s\n", i+1, r)
				}
			}
			return nil
		},
	}
	listCmd.Flags().BoolVar(&runtimeMode, "runtime", false, "inspect active routing rules currently loaded in mihomo (read-only)")
	listCmd.Flags().StringVar(&runtimeFilter, "filter", "", "filter runtime rules by substring (requires --runtime)")

	var appendMode bool
	var noReload bool
	addCmd := &cobra.Command{
		Use:   "add <rule>",
		Short: "Add a declarative rule override and hot-reload (e.g. DOMAIN-SUFFIX,openai.com,PROXY)",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			rule := strings.TrimSpace(args[0])
			if err := validateRuleSyntax(rule); err != nil {
				return err
			}
			patch, err := loadManagedRulesPatch(app.Paths.RulesPatchFile)
			if err != nil {
				return err
			}
			position := "prepend"
			if appendMode {
				position = "append"
				if !slices.Contains(patch.Append, rule) {
					patch.Append = append(patch.Append, rule)
				}
			} else {
				if !slices.Contains(patch.Prepend, rule) {
					patch.Prepend = append([]string{rule}, patch.Prepend...)
				}
			}
			if err := saveManagedRulesPatch(app.Paths.RulesPatchFile, patch); err != nil {
				return err
			}
			reloaded := false
			if !noReload {
				if err := applyAndReloadRules(cmd.Context(), app); err != nil {
					return err
				}
				reloaded = true
			}
			if app.JSON {
				return app.writeJSON(map[string]any{
					"rule":     rule,
					"position": position,
					"path":     app.Paths.RulesPatchFile,
					"reloaded": reloaded,
				})
			}
			fmt.Fprintf(app.Out, "%s added %s rule: %s\n", app.Style.Green("OK"), position, rule)
			return nil
		},
	}
	addCmd.Flags().BoolVar(&appendMode, "append", false, "append rule instead of prepending")
	addCmd.Flags().BoolVar(&noReload, "no-reload", false, "save rule without rebuilding/reloading runtime config")

	var removeNoReload bool
	removeCmd := &cobra.Command{
		Use:     "remove <rule|index>",
		Aliases: []string{"rm"},
		Short:   "Remove a rule override by exact text or 1-based prepend index",
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			target := strings.TrimSpace(args[0])
			patch, err := loadManagedRulesPatch(app.Paths.RulesPatchFile)
			if err != nil {
				return err
			}
			removed := ""
			if idx, err := strconv.Atoi(target); err == nil && idx >= 1 && idx <= len(patch.Prepend) {
				removed = patch.Prepend[idx-1]
				patch.Prepend = slices.Delete(patch.Prepend, idx-1, idx)
			} else if i := slices.Index(patch.Prepend, target); i >= 0 {
				removed = patch.Prepend[i]
				patch.Prepend = slices.Delete(patch.Prepend, i, i+1)
			} else if i := slices.Index(patch.Append, target); i >= 0 {
				removed = patch.Append[i]
				patch.Append = slices.Delete(patch.Append, i, i+1)
			} else {
				return fmt.Errorf("rule %q not found in %s", target, app.Paths.RulesPatchFile)
			}
			if err := saveManagedRulesPatch(app.Paths.RulesPatchFile, patch); err != nil {
				return err
			}
			reloaded := false
			if !removeNoReload {
				if err := applyAndReloadRules(cmd.Context(), app); err != nil {
					return err
				}
				reloaded = true
			}
			if app.JSON {
				return app.writeJSON(map[string]any{
					"removed":  removed,
					"path":     app.Paths.RulesPatchFile,
					"reloaded": reloaded,
				})
			}
			fmt.Fprintf(app.Out, "%s removed rule: %s\n", app.Style.Yellow("OK"), removed)
			return nil
		},
	}
	removeCmd.Flags().BoolVar(&removeNoReload, "no-reload", false, "save change without rebuilding/reloading runtime config")

	cmd.AddCommand(listCmd, addCmd, removeCmd)
	return cmd
}

type managedRulesPatch struct {
	Prepend []string `yaml:"prepend,omitempty"`
	Append  []string `yaml:"append,omitempty"`
}

func validateRuleSyntax(rule string) error {
	parts := strings.Split(rule, ",")
	if len(parts) < 2 {
		return fmt.Errorf("invalid rule %q (expected TYPE,PAYLOAD,TARGET or MATCH,TARGET)", rule)
	}
	for _, p := range parts {
		if strings.TrimSpace(p) == "" {
			return fmt.Errorf("invalid rule %q: empty segment", rule)
		}
	}
	return nil
}

func loadManagedRulesPatch(path string) (*managedRulesPatch, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return &managedRulesPatch{}, nil
		}
		return nil, fmt.Errorf("read rules patch %s: %w", path, err)
	}
	var p managedRulesPatch
	if err := yaml.Unmarshal(data, &p); err != nil {
		return nil, fmt.Errorf("parse rules patch %s: %w", path, err)
	}
	return &p, nil
}

func saveManagedRulesPatch(path string, p *managedRulesPatch) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return fmt.Errorf("create rules patch dir: %w", err)
	}
	data, err := yaml.Marshal(p)
	if err != nil {
		return fmt.Errorf("marshal rules patch: %w", err)
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return fmt.Errorf("write temp rules patch: %w", err)
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return fmt.Errorf("replace rules patch: %w", err)
	}
	return nil
}

func applyAndReloadRules(ctx context.Context, app *App) error {
	pf, err := config.LoadProfiles(app.Paths.ProfilesFile)
	if err != nil {
		return fmt.Errorf("load profiles for reload: %w", err)
	}
	cur, err := pf.CurrentProfile()
	if err != nil {
		return fmt.Errorf("current profile for reload: %w", err)
	}
	data, _, err := enhance.BuildRuntimeConfig(app.Config, cur, enhance.Options{
		ProfilesDir: app.Paths.ProfilesDir,
	})
	if err != nil {
		return fmt.Errorf("rebuild runtime config: %w", err)
	}
	if _, err := profile.CreateBackup(app.Paths, cur.File); err != nil {
		return fmt.Errorf("backup runtime config: %w", err)
	}
	if err := enhance.WriteRuntimeConfigAtomic(app.Paths.RuntimeConfig, data, nil); err != nil {
		return err
	}
	if err := app.Client.PutConfigs(ctx, app.Paths.RuntimeConfig, true); err != nil {
		return fmt.Errorf("hot-reload mihomo config: %w", err)
	}
	return nil
}
