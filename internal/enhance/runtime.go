package enhance

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"clashctl/internal/config"
	"gopkg.in/yaml.v3"
)

// Options configures runtime configuration assembly for BuildRuntimeConfig.
type Options struct {
	ProfilesDir  string
	IgnoreScript bool
}

// BuildRuntimeConfig loads the profile YAML, validates or warns on Verge JS scripts,
// applies ListPatch and Merge.yaml enhancements, injects clashctl control-plane
// settings, and marshals the resulting runtime configuration as YAML.
func BuildRuntimeConfig(cfg *config.Config, prof *config.Profile, opts Options) ([]byte, []string, error) {
	if cfg == nil {
		return nil, nil, fmt.Errorf("config must not be nil")
	}
	if prof == nil {
		return nil, nil, fmt.Errorf("profile must not be nil")
	}
	if strings.TrimSpace(prof.File) == "" {
		return nil, nil, fmt.Errorf("profile %q has empty file path", prof.Name)
	}
	if strings.TrimSpace(opts.ProfilesDir) == "" {
		return nil, nil, fmt.Errorf("profiles directory must not be empty")
	}

	warnings, err := checkScripts(opts, prof.Option.Script)
	if err != nil {
		return nil, nil, err
	}

	profilePath := filepath.Join(opts.ProfilesDir, prof.File)
	cfgMap, err := loadYAMLMap(profilePath)
	if err != nil {
		return nil, nil, fmt.Errorf("load profile %q (%s): %w", prof.Name, profilePath, err)
	}

	listPatches := []struct {
		ref       string
		targetKey string
		label     string
	}{
		{ref: prof.Option.Rules, targetKey: "rules", label: "rules"},
		{ref: prof.Option.Proxies, targetKey: "proxies", label: "proxies"},
		{ref: prof.Option.Groups, targetKey: "proxy-groups", label: "groups"},
	}
	for _, lp := range listPatches {
		if strings.TrimSpace(lp.ref) == "" {
			continue
		}
		patchPath, ok, err := resolveEnhancementFile(opts.ProfilesDir, lp.ref, ".yaml")
		if err != nil {
			return nil, nil, fmt.Errorf("resolve %s enhancement %q: %w", lp.label, lp.ref, err)
		}
		if !ok {
			return nil, nil, fmt.Errorf("%s enhancement file %q not found in %s", lp.label, lp.ref, opts.ProfilesDir)
		}
		patch, err := loadListPatch(patchPath)
		if err != nil {
			return nil, nil, fmt.Errorf("load %s enhancement %s: %w", lp.label, patchPath, err)
		}
		if err := patch.Apply(cfgMap, lp.targetKey); err != nil {
			return nil, nil, fmt.Errorf("apply %s enhancement %s: %w", lp.label, patchPath, err)
		}
	}

	globalMergePath := filepath.Join(opts.ProfilesDir, "Merge.yaml")
	if exists, err := regularFileExists(globalMergePath); err != nil {
		return nil, nil, fmt.Errorf("check global Merge.yaml: %w", err)
	} else if exists {
		overlay, err := loadYAMLMap(globalMergePath)
		if err != nil {
			return nil, nil, fmt.Errorf("load global Merge.yaml: %w", err)
		}
		warnings = append(warnings, detectDNSOverrideWarnings("Merge.yaml", cfgMap, overlay)...)
		cfgMap = ApplyMerge(cfgMap, overlay)
	}

	if strings.TrimSpace(prof.Option.Merge) != "" {
		profMergePath, ok, err := resolveEnhancementFile(opts.ProfilesDir, prof.Option.Merge, ".yaml")
		if err != nil {
			return nil, nil, fmt.Errorf("resolve profile merge %q: %w", prof.Option.Merge, err)
		}
		if !ok {
			return nil, nil, fmt.Errorf("profile merge file %q not found in %s", prof.Option.Merge, opts.ProfilesDir)
		}
		overlay, err := loadYAMLMap(profMergePath)
		if err != nil {
			return nil, nil, fmt.Errorf("load profile merge %s: %w", profMergePath, err)
		}
		warnings = append(warnings, detectDNSOverrideWarnings(filepath.Base(profMergePath), cfgMap, overlay)...)
		cfgMap = ApplyMerge(cfgMap, overlay)
	}

	// Apply user-managed declarative rules patch last so `clashctl rule add` survives subscription updates.
	managedRulesPath := filepath.Join(opts.ProfilesDir, "clashctl-rules.yaml")
	if exists, err := regularFileExists(managedRulesPath); err != nil {
		return nil, nil, fmt.Errorf("check managed rules patch %s: %w", managedRulesPath, err)
	} else if exists {
		patch, err := loadListPatch(managedRulesPath)
		if err != nil {
			return nil, nil, fmt.Errorf("load managed rules patch %s: %w", managedRulesPath, err)
		}
		if err := patch.Apply(cfgMap, "rules"); err != nil {
			return nil, nil, fmt.Errorf("apply managed rules patch %s: %w", managedRulesPath, err)
		}
	}

	forceControlPlane(cfgMap, cfg)

	out, err := yaml.Marshal(cfgMap)
	if err != nil {
		return nil, nil, fmt.Errorf("marshal runtime config: %w", err)
	}
	return out, warnings, nil
}

// WriteRuntimeConfigAtomic writes data to targetPath via targetPath + ".tmp" (mode 0600),
// running validator (if non-nil) before renaming. Sibling files in the target directory
// (such as cache.db, *.mmdb, *.dat) are never removed or modified.
func WriteRuntimeConfigAtomic(targetPath string, data []byte, validator func(tmpPath string) error) error {
	if strings.TrimSpace(targetPath) == "" {
		return fmt.Errorf("target path must not be empty")
	}

	dir := filepath.Dir(targetPath)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("create runtime directory %s: %w", dir, err)
	}

	tmpPath := targetPath + ".tmp"
	if err := os.WriteFile(tmpPath, data, 0o600); err != nil {
		return fmt.Errorf("write temporary runtime config %s: %w", tmpPath, err)
	}
	if err := os.Chmod(tmpPath, 0o600); err != nil {
		_ = os.Remove(tmpPath)
		return fmt.Errorf("chmod temporary runtime config %s: %w", tmpPath, err)
	}

	if validator != nil {
		if err := validator(tmpPath); err != nil {
			_ = os.Remove(tmpPath)
			return fmt.Errorf("validate runtime config %s: %w", tmpPath, err)
		}
	}

	if err := os.Rename(tmpPath, targetPath); err != nil {
		_ = os.Remove(tmpPath)
		return fmt.Errorf("replace runtime config %s: %w", targetPath, err)
	}
	return nil
}

func checkScripts(opts Options, profileScript string) ([]string, error) {
	type scriptCandidate struct {
		label string
		path  string
	}
	var candidates []scriptCandidate

	globalScript := filepath.Join(opts.ProfilesDir, "Script.js")
	if exists, err := regularFileExists(globalScript); err != nil {
		return nil, fmt.Errorf("check global Script.js: %w", err)
	} else if exists {
		candidates = append(candidates, scriptCandidate{label: "Script.js", path: globalScript})
	}

	if strings.TrimSpace(profileScript) != "" {
		p, ok, err := resolveEnhancementFile(opts.ProfilesDir, profileScript, ".js")
		if err != nil {
			return nil, fmt.Errorf("resolve profile script %q: %w", profileScript, err)
		}
		if !ok {
			return nil, fmt.Errorf("profile script file %q not found in %s", profileScript, opts.ProfilesDir)
		}
		if filepath.Clean(p) != filepath.Clean(globalScript) {
			candidates = append(candidates, scriptCandidate{label: filepath.Base(p), path: p})
		}
	}

	var nonTrivial []string
	for _, c := range candidates {
		raw, err := os.ReadFile(c.path)
		if err != nil {
			return nil, fmt.Errorf("read script %s: %w", c.path, err)
		}
		if !IsTrivialScript(string(raw)) {
			nonTrivial = append(nonTrivial, c.label)
		}
	}

	if len(nonTrivial) == 0 {
		return nil, nil
	}

	if !opts.IgnoreScript {
		return nil, fmt.Errorf(
			"non-trivial JavaScript enhancement detected (%s); rewrite rules in merge.yaml or re-run with --ignore-script",
			strings.Join(nonTrivial, ", "),
		)
	}

	warnings := make([]string, 0, len(nonTrivial))
	for _, name := range nonTrivial {
		warnings = append(warnings, fmt.Sprintf("ignoring non-trivial script %q (clashctl does not execute JavaScript enhancements)", name))
	}
	return warnings, nil
}

func resolveEnhancementFile(dir, ref, defaultExt string) (string, bool, error) {
	ref = strings.TrimSpace(ref)
	if ref == "" {
		return "", false, nil
	}

	exact := filepath.Join(dir, ref)
	if exists, err := regularFileExists(exact); err != nil {
		return "", false, err
	} else if exists {
		return exact, true, nil
	}

	if filepath.Ext(ref) == "" {
		withExt := filepath.Join(dir, ref+defaultExt)
		if exists, err := regularFileExists(withExt); err != nil {
			return "", false, err
		} else if exists {
			return withExt, true, nil
		}
	}

	return "", false, nil
}

func regularFileExists(path string) (bool, error) {
	info, err := os.Stat(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return false, nil
		}
		return false, err
	}
	if info.IsDir() {
		return false, fmt.Errorf("%s is a directory, expected file", path)
	}
	return true, nil
}

func loadYAMLMap(path string) (map[string]any, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var m map[string]any
	if err := yaml.Unmarshal(data, &m); err != nil {
		return nil, err
	}
	if m == nil {
		m = make(map[string]any)
	}
	return m, nil
}

func loadListPatch(path string) (ListPatch, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return ListPatch{}, err
	}
	var patch ListPatch
	if err := yaml.Unmarshal(data, &patch); err != nil {
		return ListPatch{}, err
	}
	return patch, nil
}

func detectDNSOverrideWarnings(source string, base, overlay map[string]any) []string {
	baseDNS, baseOK := base["dns"].(map[string]any)
	overlayDNS, overlayOK := overlay["dns"].(map[string]any)
	if !baseOK || !overlayOK {
		return nil
	}
	sensitiveKeys := []string{"nameserver", "nameserver-policy", "fake-ip-filter", "enhanced-mode"}
	var overridden []string
	for _, k := range sensitiveKeys {
		if _, inBase := baseDNS[k]; !inBase {
			continue
		}
		if _, inOverlay := overlayDNS[k]; inOverlay {
			overridden = append(overridden, k)
		}
	}
	if len(overridden) == 0 {
		return nil
	}
	return []string{fmt.Sprintf("%s overrides profile dns fields (%s); verify field-level merge intent", source, strings.Join(overridden, ", "))}
}

func forceControlPlane(cfgMap map[string]any, cfg *config.Config) {
	cfgMap["mixed-port"] = cfg.Core.MixedPort
	cfgMap["external-controller"] = ""
	cfgMap["external-controller-unix"] = cfg.API.Socket
	cfgMap["log-level"] = cfg.Core.LogLevel
	if cfg.API.Secret != "" {
		cfgMap["secret"] = cfg.API.Secret
	}

	var profileMap map[string]any
	if existing, ok := cfgMap["profile"].(map[string]any); ok {
		profileMap = make(map[string]any, len(existing)+1)
		for k, v := range existing {
			profileMap[k] = v
		}
	} else {
		profileMap = make(map[string]any, 1)
	}
	profileMap["store-selected"] = true
	cfgMap["profile"] = profileMap
}
