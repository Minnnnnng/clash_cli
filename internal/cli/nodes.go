package cli

import (
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	"clashctl/internal/core"
	"clashctl/internal/mihomo"
	"clashctl/internal/ui"
	"github.com/spf13/cobra"
)

func newNodesCmd(app *App) *cobra.Command {
	var filter string
	cmd := &cobra.Command{
		Use:   "nodes [group]",
		Short: "List nodes in a Selector group with rate multiplier and latest delay",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			pdata, err := app.Client.Proxies(cmd.Context())
			if err != nil {
				return fmt.Errorf("core not reachable (run clashctl start): %w", err)
			}
			group := mihomo.DefaultGroup(pdata)
			if len(args) == 1 {
				group = args[0]
			}
			if group == "" {
				return fmt.Errorf("no selector group found")
			}
			grp, ok := pdata.Proxies[group]
			if !ok || len(grp.All) == 0 {
				return fmt.Errorf("no such group: %s", group)
			}

			lowerFilter := strings.ToLower(strings.TrimSpace(filter))
			if app.JSON {
				type nodeJSON struct {
					ID       int    `json:"id"`
					Name     string `json:"name"`
					Display  string `json:"display"`
					Rate     string `json:"rate,omitempty"`
					Selected bool   `json:"selected"`
					DelayMs  *int   `json:"delay_ms,omitempty"`
				}
				items := make([]nodeJSON, 0, len(grp.All))
				for idx, name := range grp.All {
					if lowerFilter != "" && !strings.Contains(strings.ToLower(name), lowerFilter) {
						continue
					}
					disp, rate := ui.SplitRate(name)
					var delayPtr *int
					if info, exists := pdata.Proxies[name]; exists && len(info.History) > 0 {
						d := info.History[len(info.History)-1].Delay
						delayPtr = &d
					}
					items = append(items, nodeJSON{
						ID:       idx + 1,
						Name:     name,
						Display:  disp,
						Rate:     rate,
						Selected: grp.Now == name,
						DelayMs:  delayPtr,
					})
				}
				return app.writeJSON(map[string]any{
					"group": group,
					"now":   grp.Now,
					"nodes": items,
				})
			}

			for idx, name := range grp.All {
				if lowerFilter != "" && !strings.Contains(strings.ToLower(name), lowerFilter) {
					continue
				}
				disp, rate := ui.SplitRate(name)
				mark := " "
				if grp.Now == name {
					mark = app.Style.Green(">")
				}
				delayStr := "-"
				if info, exists := pdata.Proxies[name]; exists && len(info.History) > 0 {
					last := info.History[len(info.History)-1]
					delayStr = ui.FormatDelay(last.Delay, true)
				}
				fmt.Fprintf(app.Out, "%4d %s  %s %s %s\n",
					idx+1,
					mark,
					ui.PadWidth(disp, 34),
					app.Style.ColorRate(rate),
					app.Style.ColorDelay(delayStr),
				)
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&filter, "filter", "", "filter nodes by substring (case-insensitive)")
	return cmd
}

func newUseCmd(app *App) *cobra.Command {
	return &cobra.Command{
		Use:   "use [group] <ID|query>",
		Short: "Switch active node by 1-based ID, exact name, or unique substring",
		Args:  cobra.RangeArgs(1, 2),
		RunE: func(cmd *cobra.Command, args []string) error {
			pdata, err := app.Client.Proxies(cmd.Context())
			if err != nil {
				return fmt.Errorf("core not reachable: %w", err)
			}
			var group, query string
			if len(args) == 1 {
				group = mihomo.DefaultGroup(pdata)
				query = args[0]
			} else {
				group = args[0]
				query = args[1]
			}
			if group == "" {
				return fmt.Errorf("no selector group found")
			}
			grp, ok := pdata.Proxies[group]
			if !ok {
				return fmt.Errorf("no such group: %s", group)
			}
			if grp.Type != "Selector" {
				return fmt.Errorf("%s is %s, not selectable", group, grp.Type)
			}

			match, cands, err := mihomo.MatchNode(grp.All, query)
			if err != nil {
				if errors.Is(err, mihomo.ErrAmbiguous) {
					fmt.Fprintln(app.Out, "ambiguous match:")
					for _, c := range cands {
						fmt.Fprintf(app.Out, "  %s\n", c)
					}
					return fmt.Errorf("multiple nodes match %q in %s", query, group)
				}
				return fmt.Errorf("no node matches %q in %s", query, group)
			}

			if err := app.Client.PutProxy(cmd.Context(), group, match); err != nil {
				return fmt.Errorf("switch failed: %w", err)
			}

			// Read back to verify mihomo applied the selection.
			after, err := app.Client.Proxies(cmd.Context())
			if err != nil {
				return fmt.Errorf("verify switch readback: %w", err)
			}
			if afterGrp, exists := after.Proxies[group]; !exists || afterGrp.Now != match {
				actual := ""
				if exists {
					actual = afterGrp.Now
				}
				return fmt.Errorf("switch readback mismatch: group %s now=%q, want=%q", group, actual, match)
			}

			fmt.Fprintf(app.Out, "%s -> %s\n", group, app.Style.Green(match))
			return nil
		},
	}
}

func newTestCmd(app *App) *cobra.Command {
	var (
		top         int
		concurrency int
		timeout     time.Duration
	)
	cmd := &cobra.Command{
		Use:   "test [group]",
		Short: "Concurrently test node latencies in a group and show fastest results",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if concurrency < 1 {
				concurrency = 1
			}
			if timeout <= 0 {
				timeout = time.Duration(app.Config.Test.TimeoutMs) * time.Millisecond
			}
			testURL := app.Config.Test.URL
			if testURL == "" {
				testURL = "http://www.gstatic.com/generate_204"
			}

			pdata, err := app.Client.Proxies(cmd.Context())
			if err != nil {
				return fmt.Errorf("core not reachable: %w", err)
			}
			group := mihomo.DefaultGroup(pdata)
			if len(args) == 1 {
				group = args[0]
			}
			if group == "" {
				return fmt.Errorf("no selector group found")
			}
			grp, ok := pdata.Proxies[group]
			if !ok || len(grp.All) == 0 {
				return fmt.Errorf("no such group: %s", group)
			}

			if !app.JSON {
				fmt.Fprintf(app.Out, "== %s: %d nodes (concurrency %d, timeout %s)\n", group, len(grp.All), concurrency, timeout)
				fmt.Fprintf(app.Out, "%s\n", app.Style.Dim(fmt.Sprintf("%4s  %s  rate    delay", "ID", ui.PadWidth("node", 34))))
			}

			type testJob struct {
				idx  int
				name string
			}
			type testResult struct {
				idx       int
				name      string
				disp      string
				rate      string
				isCurrent bool
				delay     int
				ok        bool
			}

			jobs := make(chan testJob)
			results := make(chan testResult, len(grp.All))

			var wg sync.WaitGroup
			timeoutMs := int(timeout.Milliseconds())
			for w := 0; w < concurrency; w++ {
				wg.Add(1)
				go func() {
					defer wg.Done()
					for job := range jobs {
						if cmd.Context().Err() != nil {
							return
						}
						disp, rate := ui.SplitRate(job.name)
						d, err := app.Client.Delay(cmd.Context(), job.name, testURL, timeoutMs)
						if cmd.Context().Err() != nil {
							return
						}
						results <- testResult{
							idx:       job.idx,
							name:      job.name,
							disp:      disp,
							rate:      rate,
							isCurrent: grp.Now == job.name,
							delay:     d,
							ok:        err == nil && d > 0,
						}
					}
				}()
			}

			go func() {
				defer close(jobs)
				for i, n := range grp.All {
					select {
					case <-cmd.Context().Done():
						return
					case jobs <- testJob{idx: i + 1, name: n}:
					}
				}
			}()

			go func() {
				wg.Wait()
				close(results)
			}()

			var (
				allResults []testResult
				passed     []testResult
			)
			for res := range results {
				if res.ok {
					passed = append(passed, res)
				}
				if app.JSON {
					allResults = append(allResults, res)
					continue
				}
				nf := app.Style.NameField(res.disp, res.isCurrent, 34)
				rc := app.Style.ColorRate(res.rate)
				delayText := "FAIL"
				if res.ok {
					delayText = fmt.Sprintf("%dms", res.delay)
				}
				dc := app.Style.ColorDelay(delayText)
				fmt.Fprintf(app.Out, "%4d  %s %s %s\n", res.idx, nf, rc, dc)
			}

			if cmd.Context().Err() != nil {
				return cmd.Context().Err()
			}

			if len(passed) > 0 {
				sort.Slice(passed, func(i, j int) bool {
					if passed[i].delay == passed[j].delay {
						return passed[i].idx < passed[j].idx
					}
					return passed[i].delay < passed[j].delay
				})
			}

			if app.JSON {
				sort.Slice(allResults, func(i, j int) bool {
					return allResults[i].idx < allResults[j].idx
				})
				type testNodeJSON struct {
					ID       int    `json:"id"`
					Name     string `json:"name"`
					Display  string `json:"display"`
					Rate     string `json:"rate,omitempty"`
					Selected bool   `json:"selected"`
					DelayMs  *int   `json:"delay_ms,omitempty"`
					OK       bool   `json:"ok"`
				}
				toNodeJSON := func(r testResult) testNodeJSON {
					var delayPtr *int
					if r.ok {
						d := r.delay
						delayPtr = &d
					}
					return testNodeJSON{
						ID:       r.idx,
						Name:     r.name,
						Display:  r.disp,
						Rate:     r.rate,
						Selected: r.isCurrent,
						DelayMs:  delayPtr,
						OK:       r.ok,
					}
				}
				jsonResults := make([]testNodeJSON, 0, len(allResults))
				for _, r := range allResults {
					jsonResults = append(jsonResults, toNodeJSON(r))
				}
				fastestCount := 0
				if top > 0 && len(passed) > 0 {
					fastestCount = top
					if len(passed) < fastestCount {
						fastestCount = len(passed)
					}
				}
				jsonFastest := make([]testNodeJSON, 0, fastestCount)
				for _, r := range passed[:fastestCount] {
					jsonFastest = append(jsonFastest, toNodeJSON(r))
				}
				return app.writeJSON(map[string]any{
					"group":      group,
					"test_url":   testURL,
					"timeout_ms": timeoutMs,
					"results":    jsonResults,
					"fastest":    jsonFastest,
				})
			}

			if len(passed) > 0 && top > 0 {
				limit := top
				if len(passed) < limit {
					limit = len(passed)
				}
				fmt.Fprintf(app.Out, "\n%s\n", app.Style.Bold(fmt.Sprintf("fastest %d:", limit)))
				for _, res := range passed[:limit] {
					nf := app.Style.NameField(res.disp, res.isCurrent, 34)
					rc := app.Style.ColorRate(res.rate)
					dc := app.Style.ColorDelay(fmt.Sprintf("%dms", res.delay))
					fmt.Fprintf(app.Out, "%4d  %s %s %s\n", res.idx, nf, rc, dc)
				}
			}
			return nil
		},
	}
	cmd.Flags().IntVar(&top, "top", 5, "number of fastest nodes to display in summary")
	cmd.Flags().IntVar(&concurrency, "concurrency", 0, "number of concurrent latency checks")
	cmd.Flags().DurationVar(&timeout, "timeout", 0, "per-node test timeout (e.g. 5s)")
	cmd.PreRun = func(cmd *cobra.Command, args []string) {
		if concurrency <= 0 {
			concurrency = app.Config.Test.Concurrency
		}
		if timeout <= 0 {
			timeout = time.Duration(app.Config.Test.TimeoutMs) * time.Millisecond
		}
	}
	return cmd
}

func newModeCmd(app *App) *cobra.Command {
	return &cobra.Command{
		Use:   "mode [rule|r|global|g|direct|d]",
		Short: "Get or switch mihomo routing mode",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if len(args) == 0 {
				cfg, err := app.Client.Configs(cmd.Context())
				if err != nil {
					return err
				}
				if app.JSON {
					return app.writeJSON(map[string]string{"mode": cfg.Mode})
				}
				fmt.Fprintln(app.Out, cfg.Mode)
				return nil
			}
			var mode string
			switch strings.ToLower(args[0]) {
			case "rule", "r":
				mode = "rule"
			case "global", "g":
				mode = "global"
			case "direct", "d":
				mode = "direct"
			default:
				return fmt.Errorf("invalid mode %q (expected rule|global|direct)", args[0])
			}
			if err := app.Client.PatchMode(cmd.Context(), mode); err != nil {
				return err
			}
			if app.JSON {
				return app.writeJSON(map[string]string{"mode": mode})
			}
			fmt.Fprintf(app.Out, "mode -> %s\n", app.Style.Bold(mode))
			return nil
		},
	}
}

func newTunCmd(app *App) *cobra.Command {
	var allowNonRoot bool
	cmd := &cobra.Command{
		Use:   "tun [status|on|off]",
		Short: "Inspect or toggle mihomo TUN mode (verifies root core and confirms readback)",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if len(args) == 0 || args[0] == "status" {
				cfg, err := app.Client.Configs(cmd.Context())
				if err != nil {
					return err
				}
				if app.JSON {
					return app.writeJSON(map[string]bool{"tun": cfg.Tun.Enable})
				}
				fmt.Fprintf(app.Out, "tun: %s\n", app.Style.ColorTun(cfg.Tun.Enable))
				return nil
			}

			var target bool
			switch strings.ToLower(args[0]) {
			case "on":
				target = true
			case "off":
				target = false
			default:
				return fmt.Errorf("usage: clashctl tun [status|on|off]")
			}

			if target && !allowNonRoot {
				_, user, err := core.FindProcessOwner(cmd.Context(), "mihomo")
				if err == nil && user != "root" {
					return fmt.Errorf("tun requires a root core (mihomo runs as %q; macOS refuses utun without root). Fix: start core with sudo or a root helper", user)
				}
			}

			if err := app.Client.PatchTun(cmd.Context(), target); err != nil {
				return fmt.Errorf("tun switch failed: %w", err)
			}

			// mihomo silently rolls back TUN when interface creation fails despite HTTP 204.
			cfg, err := app.Client.Configs(cmd.Context())
			if err != nil {
				return fmt.Errorf("verify tun readback: %w", err)
			}
			if cfg.Tun.Enable != target {
				return fmt.Errorf("mihomo rejected tun %s (check %s)", args[0], app.Paths.CoreLog)
			}

			if app.JSON {
				return app.writeJSON(map[string]bool{"tun": cfg.Tun.Enable})
			}
			if target {
				fmt.Fprintf(app.Out, "tun -> %s (auto-route active; system proxy can be disabled via: clashctl off)\n", app.Style.Green("on"))
			} else {
				fmt.Fprintf(app.Out, "tun -> %s\n", app.Style.Yellow("off"))
			}
			return nil
		},
	}
	cmd.Flags().BoolVar(&allowNonRoot, "allow-non-root", false, "skip local process user root check (for testing)")
	_ = cmd.Flags().MarkHidden("allow-non-root")
	return cmd
}
