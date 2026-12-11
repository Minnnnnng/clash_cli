package profile

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"clashctl/internal/config"
)

// DiffResult summarizes node, group, and rule changes between a backup and a live profile.
type DiffResult struct {
	BackupName    string
	OldNodes      int
	NewNodes      int
	AddedNodes    []string
	RemovedNodes  []string
	OldGroups     int
	NewGroups     int
	AddedGroups   []string
	RemovedGroups []string
	OldRules      int
	NewRules      int
}

// DiffProfile compares the live current (or named) profile YAML against the latest
// backup or explicit backupName in paths.BackupsDir.
func DiffProfile(paths config.Paths, profileName, backupName string) (*DiffResult, error) {
	pf, err := config.LoadProfiles(paths.ProfilesFile)
	if err != nil {
		return nil, fmt.Errorf("load profiles: %w", err)
	}

	var prof *config.Profile
	if strings.TrimSpace(profileName) == "" {
		prof, err = pf.CurrentProfile()
		if err != nil {
			return nil, err
		}
	} else {
		var idx int
		prof, idx = pf.Find(profileName)
		if idx < 0 {
			return nil, fmt.Errorf("profile %q not found", profileName)
		}
	}

	backup, err := resolveBackup(paths.BackupsDir, backupName)
	if err != nil {
		return nil, err
	}

	newPath := filepath.Join(paths.ProfilesDir, prof.File)
	newData, err := os.ReadFile(newPath)
	if err != nil {
		return nil, fmt.Errorf("read current profile %s: %w", newPath, err)
	}

	oldPath := filepath.Join(backup.Path, "profiles", prof.File)
	oldData, err := os.ReadFile(oldPath)
	if err != nil && errors.Is(err, os.ErrNotExist) {
		if altFile, ok := findBackedUpProfileFile(backup.Path, prof.Name); ok {
			oldPath = filepath.Join(backup.Path, "profiles", altFile)
			oldData, err = os.ReadFile(oldPath)
		}
	}
	if err != nil {
		return nil, fmt.Errorf("read backed-up profile %s: %w", oldPath, err)
	}

	oldNodes, oldGroups, oldRules, oldNodeNames, oldGroupNames, err := CountSummary(oldData)
	if err != nil {
		return nil, fmt.Errorf("parse backed-up profile %s: %w", oldPath, err)
	}
	newNodes, newGroups, newRules, newNodeNames, newGroupNames, err := CountSummary(newData)
	if err != nil {
		return nil, fmt.Errorf("parse current profile %s: %w", newPath, err)
	}

	addedNodes, removedNodes := diffNameSlices(oldNodeNames, newNodeNames)
	addedGroups, removedGroups := diffNameSlices(oldGroupNames, newGroupNames)

	return &DiffResult{
		BackupName:    backup.Name,
		OldNodes:      oldNodes,
		NewNodes:      newNodes,
		AddedNodes:    addedNodes,
		RemovedNodes:  removedNodes,
		OldGroups:     oldGroups,
		NewGroups:     newGroups,
		AddedGroups:   addedGroups,
		RemovedGroups: removedGroups,
		OldRules:      oldRules,
		NewRules:      newRules,
	}, nil
}

func findBackedUpProfileFile(backupPath, profileName string) (string, bool) {
	pf, err := config.LoadProfiles(filepath.Join(backupPath, "profiles.yaml"))
	if err != nil {
		return "", false
	}
	p, idx := pf.Find(profileName)
	if idx < 0 || p.File == "" {
		return "", false
	}
	return p.File, true
}

func diffNameSlices(oldNames, newNames []string) (added, removed []string) {
	oldCounts := make(map[string]int, len(oldNames))
	for _, n := range oldNames {
		oldCounts[n]++
	}
	for _, n := range newNames {
		if oldCounts[n] > 0 {
			oldCounts[n]--
			continue
		}
		added = append(added, n)
	}

	newCounts := make(map[string]int, len(newNames))
	for _, n := range newNames {
		newCounts[n]++
	}
	for _, n := range oldNames {
		if newCounts[n] > 0 {
			newCounts[n]--
			continue
		}
		removed = append(removed, n)
	}
	return added, removed
}
