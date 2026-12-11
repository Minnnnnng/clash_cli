package profile

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"clashctl/internal/config"
)

// MaxBackups is the maximum number of backup snapshots retained on disk.
const MaxBackups = 10

const backupTimeLayout = "20060102-150405.000"

// BackupInfo describes a single configuration backup snapshot.
type BackupInfo struct {
	Name      string
	Path      string
	CreatedAt time.Time
}

// CreateBackup snapshots profiles.yaml, activeProfileFile (if non-empty and present),
// runtime/config.yaml (if present), and best-effort runtime/cache.db into a timestamped
// directory under paths.BackupsDir, then prunes backups beyond MaxBackups.
func CreateBackup(paths config.Paths, activeProfileFile string) (*BackupInfo, error) {
	if strings.TrimSpace(paths.BackupsDir) == "" {
		return nil, fmt.Errorf("backups directory must not be empty")
	}
	if err := os.MkdirAll(paths.BackupsDir, 0o755); err != nil {
		return nil, fmt.Errorf("create backups directory %s: %w", paths.BackupsDir, err)
	}

	name, backupDir, createdAt, err := reserveBackupDir(paths.BackupsDir)
	if err != nil {
		return nil, err
	}

	cleanup := true
	defer func() {
		if cleanup {
			_ = os.RemoveAll(backupDir)
		}
	}()

	if paths.ProfilesFile != "" {
		if err := copyFileIfExists(paths.ProfilesFile, filepath.Join(backupDir, "profiles.yaml"), 0o600); err != nil {
			return nil, fmt.Errorf("backup profiles.yaml: %w", err)
		}
	}

	if strings.TrimSpace(activeProfileFile) != "" {
		srcProfile := activeProfileFile
		relName := filepath.Base(activeProfileFile)
		if !filepath.IsAbs(activeProfileFile) {
			srcProfile = filepath.Join(paths.ProfilesDir, activeProfileFile)
			relName = filepath.Clean(activeProfileFile)
		}
		dstProfile := filepath.Join(backupDir, "profiles", relName)
		if err := copyFileIfExists(srcProfile, dstProfile, 0o600); err != nil {
			return nil, fmt.Errorf("backup active profile %s: %w", srcProfile, err)
		}
	}

	if paths.RuntimeConfig != "" {
		if err := copyFileIfExists(paths.RuntimeConfig, filepath.Join(backupDir, "runtime", "config.yaml"), 0o600); err != nil {
			return nil, fmt.Errorf("backup runtime config: %w", err)
		}
	}

	// Best-effort copy of cache.db: never fail a backup if cache.db is missing or locked.
	if paths.RuntimeDir != "" {
		srcCache := filepath.Join(paths.RuntimeDir, "cache.db")
		dstCache := filepath.Join(backupDir, "runtime", "cache.db")
		_ = copyFileIfExists(srcCache, dstCache, 0o600)
	}

	cleanup = false

	if err := pruneOldBackups(paths.BackupsDir, MaxBackups); err != nil {
		return nil, fmt.Errorf("prune old backups: %w", err)
	}

	return &BackupInfo{
		Name:      name,
		Path:      backupDir,
		CreatedAt: createdAt,
	}, nil
}

// ListBackups returns all backups in backupsDir sorted newest-first.
func ListBackups(backupsDir string) ([]BackupInfo, error) {
	if strings.TrimSpace(backupsDir) == "" {
		return nil, fmt.Errorf("backups directory must not be empty")
	}

	entries, err := os.ReadDir(backupsDir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, fmt.Errorf("read backups directory %s: %w", backupsDir, err)
	}

	backups := make([]BackupInfo, 0, len(entries))
	for _, entry := range entries {
		if !entry.IsDir() || strings.HasPrefix(entry.Name(), ".") {
			continue
		}

		createdAt, ok := parseBackupTimestamp(entry.Name())
		if !ok {
			info, err := entry.Info()
			if err != nil {
				continue
			}
			createdAt = info.ModTime()
		}

		backups = append(backups, BackupInfo{
			Name:      entry.Name(),
			Path:      filepath.Join(backupsDir, entry.Name()),
			CreatedAt: createdAt,
		})
	}

	sort.Slice(backups, func(i, j int) bool {
		if !backups[i].CreatedAt.Equal(backups[j].CreatedAt) {
			return backups[i].CreatedAt.After(backups[j].CreatedAt)
		}
		return backups[i].Name > backups[j].Name
	})
	return backups, nil
}

// RestoreBackup validates the backed-up runtime config (if present and validator != nil),
// atomically restores profiles.yaml, backed-up profile YAMLs, runtime/config.yaml, and
// best-effort cache.db, and hot-reloads via reloader when running.
func RestoreBackup(ctx context.Context, paths config.Paths, backupName string, validator func(tmpPath string) error, reloader Reloader) error {
	backup, err := resolveBackup(paths.BackupsDir, backupName)
	if err != nil {
		return err
	}

	backedRuntimeCfg := filepath.Join(backup.Path, "runtime", "config.yaml")
	runtimeData, runtimeExists, err := readFileIfExists(backedRuntimeCfg)
	if err != nil {
		return fmt.Errorf("read backed-up runtime config %s: %w", backedRuntimeCfg, err)
	}

	if runtimeExists && validator != nil {
		if err := validateDataWithTemp(paths.RuntimeDir, runtimeData, validator); err != nil {
			return fmt.Errorf("validate backed-up runtime config: %w", err)
		}
	}

	backedProfilesFile := filepath.Join(backup.Path, "profiles.yaml")
	if data, exists, err := readFileIfExists(backedProfilesFile); err != nil {
		return fmt.Errorf("read backed-up profiles.yaml: %w", err)
	} else if exists {
		if err := writeFileAtomic(paths.ProfilesFile, data, 0o600); err != nil {
			return fmt.Errorf("restore profiles.yaml: %w", err)
		}
	}

	backedProfilesDir := filepath.Join(backup.Path, "profiles")
	if err := restoreProfileDir(backedProfilesDir, paths.ProfilesDir); err != nil {
		return err
	}

	if runtimeExists {
		if err := writeFileAtomic(paths.RuntimeConfig, runtimeData, 0o600); err != nil {
			return fmt.Errorf("restore runtime config: %w", err)
		}
	}

	// Best-effort restore of cache.db.
	if paths.RuntimeDir != "" {
		backedCache := filepath.Join(backup.Path, "runtime", "cache.db")
		if cacheData, exists, err := readFileIfExists(backedCache); err == nil && exists {
			_ = writeFileAtomic(filepath.Join(paths.RuntimeDir, "cache.db"), cacheData, 0o600)
		}
	}

	if reloader != nil && reloader.IsRunning(ctx) {
		if err := reloader.PutConfigs(ctx, paths.RuntimeConfig, true); err != nil {
			return fmt.Errorf("reload restored config: %w", err)
		}
	}
	return nil
}

func reserveBackupDir(backupsDir string) (string, string, time.Time, error) {
	ts := time.Now()
	for i := 0; i < 1000; i++ {
		name := ts.Format(backupTimeLayout)
		dir := filepath.Join(backupsDir, name)
		err := os.Mkdir(dir, 0o755)
		if err == nil {
			return name, dir, ts, nil
		}
		if errors.Is(err, os.ErrExist) {
			ts = ts.Add(time.Millisecond)
			continue
		}
		return "", "", time.Time{}, fmt.Errorf("create backup directory %s: %w", dir, err)
	}
	return "", "", time.Time{}, fmt.Errorf("failed to allocate unique backup directory in %s", backupsDir)
}

func parseBackupTimestamp(name string) (time.Time, bool) {
	if t, err := time.ParseInLocation(backupTimeLayout, name, time.Local); err == nil {
		return t, true
	}
	if t, err := time.ParseInLocation("20060102-150405", name, time.Local); err == nil {
		return t, true
	}
	return time.Time{}, false
}

func pruneOldBackups(backupsDir string, keep int) error {
	backups, err := ListBackups(backupsDir)
	if err != nil {
		return err
	}
	if len(backups) <= keep {
		return nil
	}
	for _, old := range backups[keep:] {
		if err := os.RemoveAll(old.Path); err != nil {
			return fmt.Errorf("remove old backup %s: %w", old.Path, err)
		}
	}
	return nil
}

func resolveBackup(backupsDir, backupName string) (BackupInfo, error) {
	if strings.TrimSpace(backupName) == "" {
		backups, err := ListBackups(backupsDir)
		if err != nil {
			return BackupInfo{}, err
		}
		if len(backups) == 0 {
			return BackupInfo{}, fmt.Errorf("no backups found in %s", backupsDir)
		}
		return backups[0], nil
	}

	if filepath.Base(backupName) != backupName || backupName == "." || backupName == ".." {
		return BackupInfo{}, fmt.Errorf("invalid backup name %q", backupName)
	}

	dir := filepath.Join(backupsDir, backupName)
	info, err := os.Stat(dir)
	if err != nil {
		return BackupInfo{}, fmt.Errorf("locate backup %q: %w", backupName, err)
	}
	if !info.IsDir() {
		return BackupInfo{}, fmt.Errorf("backup %q is not a directory", backupName)
	}

	createdAt, ok := parseBackupTimestamp(backupName)
	if !ok {
		createdAt = info.ModTime()
	}
	return BackupInfo{
		Name:      backupName,
		Path:      dir,
		CreatedAt: createdAt,
	}, nil
}

func restoreProfileDir(srcDir, dstDir string) error {
	entries, err := os.ReadDir(srcDir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return fmt.Errorf("read backed-up profiles directory %s: %w", srcDir, err)
	}

	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		src := filepath.Join(srcDir, entry.Name())
		data, err := os.ReadFile(src)
		if err != nil {
			return fmt.Errorf("read backed-up profile %s: %w", src, err)
		}
		dst := filepath.Join(dstDir, entry.Name())
		if err := writeFileAtomic(dst, data, 0o600); err != nil {
			return fmt.Errorf("restore profile %s: %w", dst, err)
		}
	}
	return nil
}

func validateDataWithTemp(dir string, data []byte, validator func(tmpPath string) error) error {
	if validator == nil {
		return nil
	}
	if strings.TrimSpace(dir) == "" {
		dir = os.TempDir()
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("create validation directory %s: %w", dir, err)
	}
	tmpFile, err := os.CreateTemp(dir, ".validate-*.yaml")
	if err != nil {
		return fmt.Errorf("create temp validation file: %w", err)
	}
	tmpPath := tmpFile.Name()
	defer os.Remove(tmpPath)

	if _, err := tmpFile.Write(data); err != nil {
		_ = tmpFile.Close()
		return fmt.Errorf("write temp validation file: %w", err)
	}
	if err := tmpFile.Close(); err != nil {
		return fmt.Errorf("close temp validation file: %w", err)
	}
	return validator(tmpPath)
}

func copyFileIfExists(src, dst string, perm os.FileMode) error {
	data, exists, err := readFileIfExists(src)
	if err != nil || !exists {
		return err
	}
	return writeFileAtomic(dst, data, perm)
}

func readFileIfExists(path string) ([]byte, bool, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, false, nil
		}
		return nil, false, err
	}
	return data, true, nil
}

func writeFileAtomic(path string, data []byte, perm os.FileMode) error {
	if strings.TrimSpace(path) == "" {
		return fmt.Errorf("target path must not be empty")
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("create directory %s: %w", dir, err)
	}
	tmpFile, err := os.CreateTemp(dir, "."+filepath.Base(path)+".tmp-*")
	if err != nil {
		return fmt.Errorf("create temp file for %s: %w", path, err)
	}
	tmpPath := tmpFile.Name()

	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()

	if _, err := tmpFile.Write(data); err != nil {
		_ = tmpFile.Close()
		return fmt.Errorf("write temp file %s: %w", tmpPath, err)
	}
	if err := tmpFile.Chmod(perm); err != nil {
		_ = tmpFile.Close()
		return fmt.Errorf("chmod temp file %s: %w", tmpPath, err)
	}
	if err := tmpFile.Close(); err != nil {
		return fmt.Errorf("close temp file %s: %w", tmpPath, err)
	}
	if err := os.Rename(tmpPath, path); err != nil {
		return fmt.Errorf("rename temp file to %s: %w", path, err)
	}
	cleanup = false
	return nil
}
