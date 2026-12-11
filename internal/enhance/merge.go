package enhance

type listMutationTarget struct {
	prependKey string
	appendKey  string
	targetKey  string
}

var vergeListMutations = []listMutationTarget{
	{prependKey: "prepend-rules", appendKey: "append-rules", targetKey: "rules"},
	{prependKey: "prepend-proxies", appendKey: "append-proxies", targetKey: "proxies"},
	{prependKey: "prepend-proxy-groups", appendKey: "append-proxy-groups", targetKey: "proxy-groups"},
}

var specialMergeKeys = map[string]struct{}{
	"prepend-rules":        {},
	"append-rules":         {},
	"prepend-proxies":      {},
	"append-proxies":       {},
	"prepend-proxy-groups": {},
	"append-proxy-groups":  {},
}

// ApplyMerge recursively merges overlay onto base while preserving exact key casing.
// Special Clash Verge keys (prepend-*/append-* for rules, proxies, proxy-groups)
// modify their corresponding target lists without appearing in the returned map.
func ApplyMerge(base, overlay map[string]any) map[string]any {
	out := make(map[string]any, len(base))
	for k, v := range base {
		if _, isSpecial := specialMergeKeys[k]; isSpecial {
			continue
		}
		out[k] = cloneValue(v)
	}

	for k, overlayVal := range overlay {
		if _, isSpecial := specialMergeKeys[k]; isSpecial {
			continue
		}
		baseVal, exists := out[k]
		if exists {
			baseMap, baseIsMap := baseVal.(map[string]any)
			overlayMap, overlayIsMap := overlayVal.(map[string]any)
			if baseIsMap && overlayIsMap {
				out[k] = ApplyMerge(baseMap, overlayMap)
				continue
			}
		}
		out[k] = cloneValue(overlayVal)
	}

	for _, spec := range vergeListMutations {
		prepend := extractAnySlice(overlay[spec.prependKey])
		appendItems := extractAnySlice(overlay[spec.appendKey])
		if len(prepend) == 0 && len(appendItems) == 0 {
			continue
		}

		existing := extractAnySlice(out[spec.targetKey])
		merged := make([]any, 0, len(prepend)+len(existing)+len(appendItems))
		for _, item := range prepend {
			merged = append(merged, cloneValue(item))
		}
		merged = append(merged, existing...)
		for _, item := range appendItems {
			merged = append(merged, cloneValue(item))
		}
		out[spec.targetKey] = merged
	}

	return out
}

func extractAnySlice(v any) []any {
	if v == nil {
		return nil
	}
	s, ok := v.([]any)
	if !ok {
		return nil
	}
	return s
}

func cloneValue(v any) any {
	switch val := v.(type) {
	case map[string]any:
		cp := make(map[string]any, len(val))
		for k, elem := range val {
			cp[k] = cloneValue(elem)
		}
		return cp
	case []any:
		cp := make([]any, len(val))
		for i, elem := range val {
			cp[i] = cloneValue(elem)
		}
		return cp
	default:
		return val
	}
}
