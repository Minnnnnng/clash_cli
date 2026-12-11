package mihomo

import (
	"errors"
	"sort"
	"strconv"
	"strings"
)

var (
	// ErrNotFound indicates no candidate node matched the query.
	ErrNotFound = errors.New("node not found")
	// ErrAmbiguous indicates multiple candidate nodes matched the query.
	ErrAmbiguous = errors.New("ambiguous node match")
)

// SelectorGroups returns Selector group names in config order using GLOBAL.all,
// falling back to alphabetically sorted Selector keys (excluding GLOBAL) when GLOBAL is absent or empty.
func SelectorGroups(resp *ProxiesResponse) []string {
	if resp == nil || len(resp.Proxies) == 0 {
		return nil
	}

	if global, ok := resp.Proxies["GLOBAL"]; ok && len(global.All) > 0 {
		ordered := make([]string, 0, len(global.All))
		for _, name := range global.All {
			if name == "GLOBAL" {
				continue
			}
			if p, exists := resp.Proxies[name]; exists && p.Type == "Selector" {
				ordered = append(ordered, name)
			}
		}
		if len(ordered) > 0 {
			return ordered
		}
	}

	var fallback []string
	for name, info := range resp.Proxies {
		if name != "GLOBAL" && info.Type == "Selector" {
			fallback = append(fallback, name)
		}
	}
	sort.Strings(fallback)
	return fallback
}

// DefaultGroup returns the primary Selector group name, or "" if none exist.
func DefaultGroup(resp *ProxiesResponse) string {
	groups := SelectorGroups(resp)
	if len(groups) == 0 {
		return ""
	}
	return groups[0]
}

// MatchNode resolves a node query against all using 1-based numeric index,
// exact name match, case-sensitive substring match, and case-insensitive substring match.
func MatchNode(all []string, query string) (string, []string, error) {
	if query == "" || len(all) == 0 {
		return "", nil, ErrNotFound
	}

	if isAllDigits(query) {
		idx, err := strconv.Atoi(query)
		if err != nil || idx < 1 || idx > len(all) {
			return "", nil, ErrNotFound
		}
		return all[idx-1], nil, nil
	}

	for _, name := range all {
		if name == query {
			return name, nil, nil
		}
	}

	var sensitive []string
	for _, name := range all {
		if strings.Contains(name, query) {
			sensitive = append(sensitive, name)
		}
	}
	if len(sensitive) == 1 {
		return sensitive[0], nil, nil
	}
	if len(sensitive) > 1 {
		return "", sensitive, ErrAmbiguous
	}

	lowerQuery := strings.ToLower(query)
	var insensitive []string
	for _, name := range all {
		if strings.Contains(strings.ToLower(name), lowerQuery) {
			insensitive = append(insensitive, name)
		}
	}
	if len(insensitive) == 1 {
		return insensitive[0], nil, nil
	}
	if len(insensitive) > 1 {
		return "", insensitive, ErrAmbiguous
	}

	return "", nil, ErrNotFound
}

func isAllDigits(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return len(s) > 0
}
