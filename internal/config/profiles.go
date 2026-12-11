package config

import (
	"errors"
	"fmt"
	"os"

	"gopkg.in/yaml.v3"
)

// ProfilesFile represents ~/.config/clashctl/profiles.yaml.
type ProfilesFile struct {
	Current  string    `yaml:"current"`
	Profiles []Profile `yaml:"profiles"`
}

// Profile represents a single subscription or local Clash profile entry.
type Profile struct {
	Name    string        `yaml:"name"`
	UID     string        `yaml:"uid,omitempty"`
	Type    string        `yaml:"type"`
	URL     string        `yaml:"url,omitempty"`
	File    string        `yaml:"file"`
	Updated int64         `yaml:"updated,omitempty"`
	Extra   ProfileExtra  `yaml:"extra,omitempty"`
	Option  ProfileOption `yaml:"option,omitempty"`
}

// ProfileExtra stores subscription traffic/expiration metadata.
type ProfileExtra struct {
	Upload   int64 `yaml:"upload,omitempty"`
	Download int64 `yaml:"download,omitempty"`
	Total    int64 `yaml:"total,omitempty"`
	Expire   int64 `yaml:"expire,omitempty"`
}

// ProfileOption stores Clash Verge compatible enhancement chain references.
type ProfileOption struct {
	UpdateInterval int    `yaml:"update_interval,omitempty"`
	Merge          string `yaml:"merge,omitempty"`
	Rules          string `yaml:"rules,omitempty"`
	Proxies        string `yaml:"proxies,omitempty"`
	Groups         string `yaml:"groups,omitempty"`
	Script         string `yaml:"script,omitempty"`
}

// LoadProfiles reads profiles.yaml, returning an empty ProfilesFile if it does not exist.
func LoadProfiles(path string) (*ProfilesFile, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return &ProfilesFile{}, nil
		}
		return nil, fmt.Errorf("read profiles %s: %w", path, err)
	}
	var pf ProfilesFile
	if err := yaml.Unmarshal(data, &pf); err != nil {
		return nil, fmt.Errorf("parse profiles %s: %w", path, err)
	}
	return &pf, nil
}

// SaveProfiles atomically writes ProfilesFile to path.
func SaveProfiles(path string, pf *ProfilesFile) error {
	if pf == nil {
		return fmt.Errorf("profiles file must not be nil")
	}
	data, err := yaml.Marshal(pf)
	if err != nil {
		return fmt.Errorf("marshal profiles: %w", err)
	}
	return writeFileAtomic(path, data, 0o600)
}

// CurrentProfile returns the currently active Profile or an error if unset/not found.
func (pf *ProfilesFile) CurrentProfile() (*Profile, error) {
	if pf == nil || pf.Current == "" {
		return nil, fmt.Errorf("no current profile configured")
	}
	p, idx := pf.Find(pf.Current)
	if idx < 0 {
		return nil, fmt.Errorf("current profile %q not found in profiles.yaml", pf.Current)
	}
	return p, nil
}

// Find looks up a profile by Name (or UID fallback) and returns the pointer and slice index (-1 if not found).
func (pf *ProfilesFile) Find(name string) (*Profile, int) {
	if pf == nil || name == "" {
		return nil, -1
	}
	for i := range pf.Profiles {
		if pf.Profiles[i].Name == name {
			return &pf.Profiles[i], i
		}
	}
	for i := range pf.Profiles {
		if pf.Profiles[i].UID != "" && pf.Profiles[i].UID == name {
			return &pf.Profiles[i], i
		}
	}
	return nil, -1
}
