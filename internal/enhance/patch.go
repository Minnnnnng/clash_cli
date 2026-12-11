package enhance

import "fmt"

// ListPatch represents a Clash Verge list enhancement (rules, proxies, or proxy-groups).
type ListPatch struct {
	Prepend []any    `yaml:"prepend,omitempty"`
	Append  []any    `yaml:"append,omitempty"`
	Delete  []string `yaml:"delete,omitempty"`
}

// IsEmpty reports whether the ListPatch has no prepend, append, or delete entries.
func (p ListPatch) IsEmpty() bool {
	return len(p.Prepend) == 0 && len(p.Append) == 0 && len(p.Delete) == 0
}

// Apply applies the ListPatch to root[key]. For "rules", delete matches exact string
// entries. For "proxies" and "proxy-groups", delete matches the "name" field of map entries.
func (p ListPatch) Apply(root map[string]any, key string) error {
	if root == nil {
		return fmt.Errorf("cannot apply list patch to nil config map")
	}
	if p.IsEmpty() {
		return nil
	}

	var existing []any
	if raw, ok := root[key]; ok && raw != nil {
		list, ok := raw.([]any)
		if !ok {
			return fmt.Errorf("expected %q to be a list, got %T", key, raw)
		}
		existing = list
	}

	deleteSet := make(map[string]struct{}, len(p.Delete))
	for _, d := range p.Delete {
		deleteSet[d] = struct{}{}
	}

	matchByName := key != "rules"
	result := make([]any, 0, len(p.Prepend)+len(existing)+len(p.Append))
	for _, item := range p.Prepend {
		result = append(result, cloneValue(item))
	}
	for _, item := range existing {
		if len(deleteSet) > 0 && shouldDeleteItem(item, deleteSet, matchByName) {
			continue
		}
		result = append(result, item)
	}
	for _, item := range p.Append {
		result = append(result, cloneValue(item))
	}

	root[key] = result
	return nil
}

func shouldDeleteItem(item any, deleteSet map[string]struct{}, matchByName bool) bool {
	if !matchByName {
		s, ok := item.(string)
		if !ok {
			return false
		}
		_, found := deleteSet[s]
		return found
	}

	name, ok := extractEntryName(item)
	if !ok {
		return false
	}
	_, found := deleteSet[name]
	return found
}

func extractEntryName(item any) (string, bool) {
	switch m := item.(type) {
	case map[string]any:
		name, ok := m["name"].(string)
		return name, ok
	case map[any]any:
		name, ok := m["name"].(string)
		return name, ok
	default:
		return "", false
	}
}
