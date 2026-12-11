package migrate

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"unicode"

	"clashctl/internal/config"
	"clashctl/internal/enhance"
	"gopkg.in/yaml.v3"
)

const clashVergeAppDir = "io.github.clash-verge-rev.clash-verge-rev"

var dataFilesToCopy = []string{
	"cache.db",
	"Country.mmdb",
	"geoip.dat",
	"geosite.dat",
	"ASN.mmdb",
}

// Options configures a read-only migration from Clash Verge Rev into clashctl.
type Options struct {
	SourceDir    string
	Paths        config.Paths
	IgnoreScript bool
	Validator    func(tmpPath string) error
}

// Report summarizes the results and warnings produced by FromClashVerge.
type Report struct {
	MigratedProfiles int
	CurrentProfile   string
	CopiedDataFiles  []string
	Warnings         []string
	MixedPort        int
}

type vergeProfilesFile struct {
	Current  string         `yaml:"current"`
	Items    []vergeProfile `yaml:"items"`
	Profiles []vergeProfile `yaml:"profiles"`
}

type vergeProfile struct {
	UID     string               `yaml:"uid"`
	Type    string               `yaml:"type"`
	Name    string               `yaml:"name"`
	File    string               `yaml:"file"`
	URL     string               `yaml:"url"`
	Updated int64                `yaml:"updated"`
	Extra   config.ProfileExtra  `yaml:"extra"`
	Option  config.ProfileOption `yaml:"option"`
}

// DefaultClashVergeDir returns the default Clash Verge Rev data directory on macOS.
func DefaultClashVergeDir() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("resolve home directory: %w", err)
	}
	return filepath.Join(home, "Library", "Application Support", clashVergeAppDir), nil
}

// FromClashVerge migrates profiles, enhancement YAML files, Verge settings, and
// Geo/cache data files from opts.SourceDir into opts.Paths without modifying opts.SourceDir.
func FromClashVerge(opts Options) (*Report, error) {
	srcDir := strings.TrimSpace(opts.SourceDir)
	if srcDir == "" {
		var err error
		srcDir, err = DefaultClashVergeDir()
		if err != nil {
			return nil, err
		}
	}
	info, err := os.Stat(srcDir)
	if err != nil {
		return nil, fmt.Errorf("stat Clash Verge directory %s: %w", srcDir, err)
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("Clash Verge source %s is not a directory", srcDir)
	}

	if err := config.EnsureDirs(opts.Paths); err != nil {
		return nil, fmt.Errorf("ensure clashctl directories: %w", err)
	}

	vergeProfiles, err := readVergeProfiles(filepath.Join(srcDir, "profiles.yaml"))
	if err != nil {
		return nil, err
	}

	rawItems := vergeProfiles.Items
	if len(rawItems) == 0 {
		rawItems = vergeProfiles.Profiles
	}

	itemsByUID := make(map[string]vergeProfile, len(rawItems))
	for _, item := range rawItems {
		if item.UID != "" {
			itemsByUID[item.UID] = item
		}
	}

	report := &Report{}
	var nonTrivialScripts []string
	seenScripts := make(map[string]struct{})
	recordNonTrivial := func(label string) {
		if _, ok := seenScripts[label]; !ok {
			seenScripts[label] = struct{}{}
			nonTrivialScripts = append(nonTrivialScripts, label)
		}
	}

	// Check global Script.js in source directory (read-only).
	if globalScriptPath, ok := resolveExistingFile(srcDir, "Script.js"); ok {
		if raw, err := os.ReadFile(globalScriptPath); err != nil {
			report.Warnings = append(report.Warnings, fmt.Sprintf("failed to read global Script.js (%s): %v", globalScriptPath, err))
		} else if !enhance.IsTrivialScript(string(raw)) {
			recordNonTrivial("Script.js")
			report.Warnings = append(report.Warnings, fmt.Sprintf("non-trivial global Script.js (%s) will not be executed; translate logic to Merge.yaml", globalScriptPath))
		}
	}

	// Check per-profile scripts before mutating destination files so --ignore-script=false aborts cleanly.
	for _, entry := range rawItems {
		typ := strings.ToLower(strings.TrimSpace(entry.Type))
		if typ != "remote" && typ != "local" {
			continue
		}
		if strings.TrimSpace(entry.Option.Script) == "" {
			continue
		}
		if scriptPath, found := resolveVergeRef(srcDir, itemsByUID, entry.Option.Script, ".js"); found {
			if raw, err := os.ReadFile(scriptPath); err != nil {
				report.Warnings = append(report.Warnings, fmt.Sprintf("profile %q: failed to read script %q: %v", entry.Name, entry.Option.Script, err))
			} else if !enhance.IsTrivialScript(string(raw)) {
				recordNonTrivial(entry.Option.Script)
				report.Warnings = append(report.Warnings, fmt.Sprintf("profile %q uses non-trivial script %q which will not be executed; translate logic to merge.yaml", entry.Name, entry.Option.Script))
			}
		}
	}

	if len(nonTrivialScripts) > 0 && !opts.IgnoreScript {
		return nil, fmt.Errorf(
			"non-trivial Clash Verge JavaScript enhancement detected (%s); translate logic to Merge.yaml or re-run with --ignore-script",
			strings.Join(nonTrivialScripts, ", "),
		)
	}

	// Copy global Merge.yaml if present.
	if globalMergePath, ok := resolveExistingFile(srcDir, "Merge.yaml"); ok {
		dest := filepath.Join(opts.Paths.ProfilesDir, "Merge.yaml")
		if err := copyFileReadOnly(globalMergePath, dest, 0o600); err != nil {
			return nil, fmt.Errorf("copy global Merge.yaml: %w", err)
		}
	}

	usedNames := make(map[string]struct{})
	copiedEnhancements := make(map[string]string) // srcPath -> destFilename
	usedEnhNames := make(map[string]string)       // lower(destFilename) -> srcPath

	var migrated []config.Profile
	uidToName := make(map[string]string)

	for _, entry := range rawItems {
		typ := strings.ToLower(strings.TrimSpace(entry.Type))
		if typ != "remote" && typ != "local" {
			continue
		}

		name := uniqueProfileName(entry.Name, entry.UID, usedNames)
		destFile := name + ".yaml"

		srcProfilePath, ok := resolveProfileYAML(srcDir, entry)
		if !ok {
			return nil, fmt.Errorf("source YAML for profile %q (uid=%q) not found in %s", entry.Name, entry.UID, srcDir)
		}
		if err := copyFileReadOnly(srcProfilePath, filepath.Join(opts.Paths.ProfilesDir, destFile), 0o600); err != nil {
			return nil, fmt.Errorf("copy profile %q: %w", name, err)
		}

		opt := config.ProfileOption{
			UpdateInterval: entry.Option.UpdateInterval,
		}

		copyOptRef := func(ref, kind string) (string, error) {
			if strings.TrimSpace(ref) == "" {
				return "", nil
			}
			srcPath, found := resolveVergeRef(srcDir, itemsByUID, ref, ".yaml")
			if !found {
				report.Warnings = append(report.Warnings, fmt.Sprintf("profile %q: referenced %s file %q not found; skipping", name, kind, ref))
				return "", nil
			}
			destName, err := copySharedEnhancement(srcPath, opts.Paths.ProfilesDir, copiedEnhancements, usedEnhNames)
			if err != nil {
				return "", fmt.Errorf("copy %s file for profile %q: %w", kind, name, err)
			}
			return destName, nil
		}

		if opt.Merge, err = copyOptRef(entry.Option.Merge, "merge"); err != nil {
			return nil, err
		}
		if opt.Rules, err = copyOptRef(entry.Option.Rules, "rules"); err != nil {
			return nil, err
		}
		if opt.Proxies, err = copyOptRef(entry.Option.Proxies, "proxies"); err != nil {
			return nil, err
		}
		if opt.Groups, err = copyOptRef(entry.Option.Groups, "groups"); err != nil {
			return nil, err
		}

		migrated = append(migrated, config.Profile{
			Name:    name,
			UID:     entry.UID,
			Type:    typ,
			URL:     entry.URL,
			File:    destFile,
			Updated: entry.Updated,
			Extra:   entry.Extra,
			Option:  opt,
		})
		if entry.UID != "" {
			uidToName[entry.UID] = name
		}
	}

	if len(migrated) == 0 {
		return nil, fmt.Errorf("no remote or local profiles found in %s", filepath.Join(srcDir, "profiles.yaml"))
	}

	currentName := ""
	if vergeProfiles.Current != "" {
		if mapped, ok := uidToName[vergeProfiles.Current]; ok {
			currentName = mapped
		} else {
			report.Warnings = append(report.Warnings, fmt.Sprintf("active profile UID %q not found among migrated profiles; defaulting to %q", vergeProfiles.Current, migrated[0].Name))
		}
	}
	if currentName == "" {
		currentName = migrated[0].Name
	}

	cfg := config.DefaultConfigWithPaths(opts.Paths)
	if err := applyVergeSettings(filepath.Join(srcDir, "verge.yaml"), cfg); err != nil {
		return nil, err
	}

	for _, name := range dataFilesToCopy {
		srcData := filepath.Join(srcDir, name)
		st, err := os.Stat(srcData)
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				continue
			}
			return nil, fmt.Errorf("stat data file %s: %w", srcData, err)
		}
		if st.IsDir() {
			continue
		}
		destData := filepath.Join(opts.Paths.RuntimeDir, name)
		if err := copyFileReadOnly(srcData, destData, 0o644); err != nil {
			return nil, fmt.Errorf("copy data file %s: %w", name, err)
		}
		report.CopiedDataFiles = append(report.CopiedDataFiles, name)
	}

	if err := config.SaveConfig(opts.Paths.ConfigFile, cfg); err != nil {
		return nil, fmt.Errorf("save migrated config: %w", err)
	}

	profilesFile := &config.ProfilesFile{
		Current:  currentName,
		Profiles: migrated,
	}
	if err := config.SaveProfiles(opts.Paths.ProfilesFile, profilesFile); err != nil {
		return nil, fmt.Errorf("save migrated profiles: %w", err)
	}

	activeProf, err := profilesFile.CurrentProfile()
	if err != nil {
		return nil, fmt.Errorf("resolve active migrated profile: %w", err)
	}

	runtimeBytes, buildWarnings, err := enhance.BuildRuntimeConfig(cfg, activeProf, enhance.Options{
		ProfilesDir:  opts.Paths.ProfilesDir,
		IgnoreScript: opts.IgnoreScript,
	})
	if err != nil {
		return nil, fmt.Errorf("build initial runtime config: %w", err)
	}
	report.Warnings = append(report.Warnings, buildWarnings...)

	if err := enhance.WriteRuntimeConfigAtomic(opts.Paths.RuntimeConfig, runtimeBytes, opts.Validator); err != nil {
		return nil, fmt.Errorf("write runtime config: %w", err)
	}

	report.MigratedProfiles = len(migrated)
	report.CurrentProfile = currentName
	report.MixedPort = cfg.Core.MixedPort
	return report, nil
}

func readVergeProfiles(path string) (*vergeProfilesFile, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read Verge profiles %s: %w", path, err)
	}
	var vp vergeProfilesFile
	if err := yaml.Unmarshal(data, &vp); err != nil {
		return nil, fmt.Errorf("parse Verge profiles %s: %w", path, err)
	}
	return &vp, nil
}

func applyVergeSettings(vergeYAMLPath string, cfg *config.Config) error {
	data, err := os.ReadFile(vergeYAMLPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return fmt.Errorf("read verge.yaml (%s): %w", vergeYAMLPath, err)
	}
	var raw map[string]any
	if err := yaml.Unmarshal(data, &raw); err != nil {
		return fmt.Errorf("parse verge.yaml (%s): %w", vergeYAMLPath, err)
	}
	if raw == nil {
		return nil
	}

	if v, ok := raw["verge_mixed_port"]; ok {
		if port, ok := parsePort(v); ok {
			cfg.Core.MixedPort = port
		}
	}
	if v, ok := raw["system_proxy_bypass"]; ok {
		if bypass := parseBypassList(v); len(bypass) > 0 {
			cfg.Proxy.Bypass = bypass
		}
	}
	return nil
}

func parsePort(v any) (int, bool) {
	switch p := v.(type) {
	case int:
		return p, p >= 1 && p <= 65535
	case int64:
		return int(p), p >= 1 && p <= 65535
	case uint64:
		return int(p), p >= 1 && p <= 65535
	default:
		return 0, false
	}
}

func parseBypassList(v any) []string {
	switch val := v.(type) {
	case string:
		parts := strings.FieldsFunc(val, func(r rune) bool {
			return r == ',' || r == '\n' || r == '\r' || r == ';'
		})
		return cleanNonEmptyStrings(parts)
	case []string:
		return cleanNonEmptyStrings(val)
	case []any:
		raw := make([]string, 0, len(val))
		for _, elem := range val {
			if s, ok := elem.(string); ok {
				raw = append(raw, s)
			}
		}
		return cleanNonEmptyStrings(raw)
	default:
		return nil
	}
}

func cleanNonEmptyStrings(items []string) []string {
	out := make([]string, 0, len(items))
	for _, s := range items {
		s = strings.TrimSpace(s)
		if s != "" {
			out = append(out, s)
		}
	}
	return out
}

func uniqueProfileName(rawName, uid string, used map[string]struct{}) string {
	base := sanitizeName(rawName)
	if base == "" {
		base = sanitizeName(uid)
	}
	if base == "" {
		base = "profile"
	}

	candidate := base
	for i := 2; ; i++ {
		key := strings.ToLower(candidate)
		if _, exists := used[key]; !exists {
			used[key] = struct{}{}
			return candidate
		}
		candidate = fmt.Sprintf("%s-%d", base, i)
	}
}

func sanitizeName(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}
	var b strings.Builder
	b.Grow(len(s))
	lastDash := false
	for _, r := range s {
		if isSafeNameRune(r) {
			b.WriteRune(r)
			lastDash = false
			continue
		}
		if !lastDash && b.Len() > 0 {
			b.WriteByte('-')
			lastDash = true
		}
	}
	res := strings.Trim(b.String(), ".-")
	return res
}

func isSafeNameRune(r rune) bool {
	if unicode.IsSpace(r) || unicode.IsControl(r) {
		return false
	}
	switch r {
	case '/', '\\', ':', '*', '?', '"', '<', '>', '|':
		return false
	default:
		return true
	}
}

func resolveProfileYAML(srcDir string, entry vergeProfile) (string, bool) {
	var candidates []string
	if strings.TrimSpace(entry.File) != "" {
		candidates = append(candidates, entry.File)
	}
	if strings.TrimSpace(entry.UID) != "" {
		candidates = append(candidates, entry.UID+".yaml")
	}
	for _, c := range candidates {
		if p, ok := resolveExistingFile(srcDir, c); ok {
			return p, true
		}
	}
	return "", false
}

func resolveVergeRef(srcDir string, itemsByUID map[string]vergeProfile, ref, defaultExt string) (string, bool) {
	ref = strings.TrimSpace(ref)
	if ref == "" {
		return "", false
	}
	var candidates []string
	if item, ok := itemsByUID[ref]; ok && strings.TrimSpace(item.File) != "" {
		candidates = append(candidates, item.File)
	}
	candidates = append(candidates, ref)
	if filepath.Ext(ref) == "" {
		candidates = append(candidates, ref+defaultExt)
	}
	for _, c := range candidates {
		if p, ok := resolveExistingFile(srcDir, c); ok {
			return p, true
		}
	}
	return "", false
}

// resolveExistingFile checks <srcDir>/profiles/<rel> first (standard Clash Verge Rev layout),
// then falls back to <srcDir>/<rel>.
func resolveExistingFile(srcDir, rel string) (string, bool) {
	rel = strings.TrimSpace(rel)
	if rel == "" {
		return "", false
	}
	candidates := []string{
		filepath.Join(srcDir, "profiles", rel),
		filepath.Join(srcDir, rel),
	}
	for _, p := range candidates {
		st, err := os.Stat(p)
		if err == nil && !st.IsDir() {
			return p, true
		}
	}
	return "", false
}

func copySharedEnhancement(srcPath, profilesDir string, copied map[string]string, usedNames map[string]string) (string, error) {
	cleanSrc := filepath.Clean(srcPath)
	if destName, ok := copied[cleanSrc]; ok {
		return destName, nil
	}

	base := filepath.Base(cleanSrc)
	if filepath.Ext(base) == "" {
		base += ".yaml"
	}
	ext := filepath.Ext(base)
	stem := strings.TrimSuffix(base, ext)
	stem = sanitizeName(stem)
	if stem == "" {
		stem = "enhance"
	}

	destName := stem + ext
	for i := 2; ; i++ {
		key := strings.ToLower(destName)
		prevSrc, taken := usedNames[key]
		if !taken || prevSrc == cleanSrc {
			usedNames[key] = cleanSrc
			break
		}
		destName = fmt.Sprintf("%s-%d%s", stem, i, ext)
	}

	if err := copyFileReadOnly(cleanSrc, filepath.Join(profilesDir, destName), 0o600); err != nil {
		return "", err
	}
	copied[cleanSrc] = destName
	return destName, nil
}

func copyFileReadOnly(src, dst string, perm os.FileMode) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()

	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}

	tmp := dst + ".tmp"
	out, err := os.OpenFile(tmp, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, perm)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		_ = out.Close()
		_ = os.Remove(tmp)
		return err
	}
	if err := out.Close(); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	if err := os.Chmod(tmp, perm); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	if err := os.Rename(tmp, dst); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}
