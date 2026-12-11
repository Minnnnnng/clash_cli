package enhance

import (
	"strings"
	"unicode"

	"gopkg.in/yaml.v3"
)

var trivialScriptForms = map[string]struct{}{
	"functionmain(config){returnconfig;}":             {},
	"functionmain(config){returnconfig}":              {},
	"functionmain(config,profileName){returnconfig;}": {},
	"functionmain(config,profileName){returnconfig}":  {},
	"constmain=(config)=>config;":                     {},
	"constmain=(config)=>config":                      {},
	"constmain=(config,profileName)=>config;":         {},
	"constmain=(config,profileName)=>config":          {},
	"constmain=(config)=>{returnconfig;}":             {},
	"constmain=(config)=>{returnconfig}":              {},
	"constmain=(config,profileName)=>{returnconfig;}": {},
	"constmain=(config,profileName)=>{returnconfig}":  {},
}

// IsTrivialScript reports whether a Clash Verge JS script is empty or equal
// to a default pass-through template after stripping // and /* */ comments and whitespace.
func IsTrivialScript(content string) bool {
	normalized := strings.ReplaceAll(content, "\r\n", "\n")
	stripped := stripJSComments(normalized)
	compact := strings.Map(func(r rune) rune {
		if unicode.IsSpace(r) {
			return -1
		}
		return r
	}, stripped)

	if compact == "" {
		return true
	}
	_, isTrivial := trivialScriptForms[compact]
	return isTrivial
}

func stripJSComments(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); {
		if i+1 < len(s) && s[i] == '/' && s[i+1] == '*' {
			end := strings.Index(s[i+2:], "*/")
			if end < 0 {
				break
			}
			i = i + 2 + end + 2
			continue
		}
		if i+1 < len(s) && s[i] == '/' && s[i+1] == '/' {
			nl := strings.IndexByte(s[i+2:], '\n')
			if nl < 0 {
				break
			}
			i = i + 2 + nl + 1
			continue
		}
		b.WriteByte(s[i])
		i++
	}
	return b.String()
}

// IsTrivialYAML reports whether an enhancement YAML file is empty, comments-only,
// or matches the default Clash Verge template (empty prepend/append/delete lists
// and/or profile.store-selected: true).
func IsTrivialYAML(content string) bool {
	if strings.TrimSpace(content) == "" {
		return true
	}

	var node any
	if err := yaml.Unmarshal([]byte(content), &node); err != nil {
		return false
	}
	if node == nil {
		return true
	}

	m, ok := node.(map[string]any)
	if !ok {
		return false
	}

	for k, v := range m {
		switch k {
		case "prepend", "append", "delete",
			"prepend-rules", "append-rules",
			"prepend-proxies", "append-proxies",
			"prepend-proxy-groups", "append-proxy-groups":
			if !isEmptyListOrNil(v) {
				return false
			}
		case "profile":
			if !isTrivialProfileMap(v) {
				return false
			}
		default:
			return false
		}
	}
	return true
}

func isEmptyListOrNil(v any) bool {
	if v == nil {
		return true
	}
	list, ok := v.([]any)
	return ok && len(list) == 0
}

func isTrivialProfileMap(v any) bool {
	if v == nil {
		return true
	}
	pm, ok := v.(map[string]any)
	if !ok {
		return false
	}
	for k, val := range pm {
		if k != "store-selected" {
			return false
		}
		b, ok := val.(bool)
		if !ok || !b {
			return false
		}
	}
	return true
}
