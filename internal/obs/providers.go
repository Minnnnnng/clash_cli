package obs

import (
	"cmp"
	"context"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"

	"clashctl/internal/mihomo"
	"clashctl/internal/ui"
)

// ProviderRow represents a normalized proxy or rule provider entry for display and updates.
type ProviderRow struct {
	Name        string
	Kind        string
	VehicleType string
	Behavior    string
	UpdatedAt   string
	Count       int
}

// UpdateResult captures the outcome of refreshing a single proxy or rule provider.
type UpdateResult struct {
	Name string
	Kind string
	Err  error
}

// ListProviders fetches providers matching kind ("all", "proxy", or "rule") and returns
// them sorted deterministically by Kind then Name.
func ListProviders(ctx context.Context, client mihomo.Client, kind string) ([]ProviderRow, error) {
	k, err := normalizeProviderKind(kind)
	if err != nil {
		return nil, err
	}

	var rows []ProviderRow
	if k == "all" || k == "proxy" {
		proxies, err := client.ProxyProviders(ctx)
		if err != nil {
			return nil, fmt.Errorf("fetch proxy providers: %w", err)
		}
		for mapKey, info := range proxies {
			name := info.Name
			if name == "" {
				name = mapKey
			}
			rows = append(rows, ProviderRow{
				Name:        name,
				Kind:        "proxy",
				VehicleType: info.VehicleType,
				Behavior:    "",
				UpdatedAt:   info.UpdatedAt,
				Count:       len(info.Proxies),
			})
		}
	}

	if k == "all" || k == "rule" {
		rules, err := client.RuleProviders(ctx)
		if err != nil {
			return nil, fmt.Errorf("fetch rule providers: %w", err)
		}
		for mapKey, info := range rules {
			name := info.Name
			if name == "" {
				name = mapKey
			}
			rows = append(rows, ProviderRow{
				Name:        name,
				Kind:        "rule",
				VehicleType: info.VehicleType,
				Behavior:    info.Behavior,
				UpdatedAt:   info.UpdatedAt,
				Count:       info.RuleCount,
			})
		}
	}

	slices.SortFunc(rows, func(a, b ProviderRow) int {
		if c := cmp.Compare(a.Kind, b.Kind); c != 0 {
			return c
		}
		return cmp.Compare(a.Name, b.Name)
	})
	return rows, nil
}

// RenderProviders prints providers as an aligned table.
func RenderProviders(w io.Writer, rows []ProviderRow, style *ui.Style) {
	if len(rows) == 0 {
		fmt.Fprintln(w, style.Dim("No providers found."))
		return
	}

	cols := []tableColumn{
		{header: "NAME"},
		{header: "KIND"},
		{header: "VEHICLE"},
		{header: "BEHAVIOR"},
		{header: "COUNT", rightAlign: true},
		{header: "UPDATED"},
	}

	tableRows := make([][]tableCell, 0, len(rows))
	for _, r := range rows {
		vehicle := fallbackDash(r.VehicleType)
		behavior := fallbackDash(r.Behavior)
		updated := fallbackDash(r.UpdatedAt)
		count := strconv.Itoa(r.Count)

		kindColored := r.Kind
		if r.Kind == "proxy" {
			kindColored = style.Cyan(r.Kind)
		} else if r.Kind == "rule" {
			kindColored = style.Yellow(r.Kind)
		}

		tableRows = append(tableRows, []tableCell{
			{plain: r.Name, colored: style.Bold(r.Name)},
			{plain: r.Kind, colored: kindColored},
			{plain: vehicle},
			{plain: behavior},
			{plain: count},
			{plain: updated, colored: style.Dim(updated)},
		})
	}
	writeAlignedTable(w, cols, tableRows, style)
}

// UpdateProviders refreshes either the named provider or all providers matching kind
// ("all", "proxy", or "rule"), recording each provider's outcome in UpdateResult.
func UpdateProviders(ctx context.Context, client mihomo.Client, name, kind string) ([]UpdateResult, error) {
	k, err := normalizeProviderKind(kind)
	if err != nil {
		return nil, err
	}

	rows, err := ListProviders(ctx, client, k)
	if err != nil {
		return nil, err
	}

	targets := rows
	if name != "" {
		targets = nil
		for _, r := range rows {
			if r.Name == name {
				targets = append(targets, r)
			}
		}
		if len(targets) == 0 {
			return nil, fmt.Errorf("provider %q (kind %s) not found", name, k)
		}
	}

	results := make([]UpdateResult, 0, len(targets))
	for _, t := range targets {
		var updateErr error
		switch t.Kind {
		case "proxy":
			updateErr = client.UpdateProxyProvider(ctx, t.Name)
		case "rule":
			updateErr = client.UpdateRuleProvider(ctx, t.Name)
		}
		results = append(results, UpdateResult{
			Name: t.Name,
			Kind: t.Kind,
			Err:  updateErr,
		})
	}
	return results, nil
}

func normalizeProviderKind(kind string) (string, error) {
	k := strings.ToLower(strings.TrimSpace(kind))
	if k == "" {
		return "all", nil
	}
	switch k {
	case "all", "proxy", "rule":
		return k, nil
	default:
		return "", fmt.Errorf("invalid provider kind %q: must be all, proxy, or rule", kind)
	}
}

func fallbackDash(s string) string {
	if strings.TrimSpace(s) == "" {
		return "-"
	}
	return s
}
