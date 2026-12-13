package autonomy

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"
)

const (
	// DesiredProxyOn indicates the user or config expects system proxy to remain active.
	DesiredProxyOn = "on"
	// DesiredProxyOff indicates the user explicitly disabled system proxy via off/TUI.
	DesiredProxyOff = "off"
)

var stateFileMu sync.Mutex

// State stores lightweight runtime autonomy state in ~/.local/state/clashctl/autonomy.json.
type State struct {
	SupervisorPID int                       `json:"supervisor_pid,omitempty"`
	UpdatedAt     int64                     `json:"updated_at,omitempty"`
	DesiredProxy  string                    `json:"desired_proxy,omitempty"`
	Guard         GuardState                `json:"guard,omitempty"`
	Subscriptions map[string]SubUpdateState `json:"subscriptions,omitempty"`
	GeoData       GeoUpdateState            `json:"geodata,omitempty"`
}

// GuardState records recent System Proxy Guard activity and anti-clobber skips.
type GuardState struct {
	LastCheckAt      int64             `json:"last_check_at,omitempty"`
	LastHealAt       int64             `json:"last_heal_at,omitempty"`
	HealedServices   []string          `json:"healed_services,omitempty"`
	SkippedConflicts map[string]string `json:"skipped_conflicts,omitempty"`
}

// SubUpdateState tracks background auto-update results and backoff per remote profile.
type SubUpdateState struct {
	LastAttemptAt int64  `json:"last_attempt_at,omitempty"`
	LastSuccessAt int64  `json:"last_success_at,omitempty"`
	LastOutcome   string `json:"last_outcome,omitempty"`
	FailureCount  int    `json:"failure_count,omitempty"`
	NextRetryAt   int64  `json:"next_retry_at,omitempty"`
	LastError     string `json:"last_error,omitempty"`
}

// GeoUpdateState tracks background GeoData refresh results and backoff.
type GeoUpdateState struct {
	LastAttemptAt int64  `json:"last_attempt_at,omitempty"`
	LastSuccessAt int64  `json:"last_success_at,omitempty"`
	LastOutcome   string `json:"last_outcome,omitempty"`
	FailureCount  int    `json:"failure_count,omitempty"`
	NextRetryAt   int64  `json:"next_retry_at,omitempty"`
	LastError     string `json:"last_error,omitempty"`
}

// BackoffDuration returns the exponential retry delay (5m -> 15m -> 60m cap) for failureCount.
func BackoffDuration(failureCount int) time.Duration {
	switch {
	case failureCount <= 1:
		return 5 * time.Minute
	case failureCount == 2:
		return 15 * time.Minute
	default:
		return 60 * time.Minute
	}
}

// LoadState reads autonomy.json from path, returning an empty initialized State if absent.
func LoadState(path string) (*State, error) {
	if strings.TrimSpace(path) == "" {
		return &State{}, nil
	}
	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return &State{}, nil
		}
		return nil, fmt.Errorf("read autonomy state %s: %w", path, err)
	}
	if len(strings.TrimSpace(string(data))) == 0 {
		return &State{}, nil
	}
	var st State
	if err := json.Unmarshal(data, &st); err != nil {
		return nil, fmt.Errorf("parse autonomy state %s: %w", path, err)
	}
	return &st, nil
}

// SaveState atomically writes st to path with 0600 permissions.
func SaveState(path string, st *State) error {
	if strings.TrimSpace(path) == "" {
		return nil
	}
	if st == nil {
		st = &State{}
	}
	stateFileMu.Lock()
	defer stateFileMu.Unlock()
	return saveStateLocked(path, st)
}

func saveStateLocked(path string, st *State) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("create autonomy state dir %s: %w", dir, err)
	}
	st.UpdatedAt = time.Now().Unix()
	data, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal autonomy state: %w", err)
	}
	data = append(data, '\n')

	tmpFile, err := os.CreateTemp(dir, ".autonomy-*.tmp")
	if err != nil {
		return fmt.Errorf("create temp autonomy state: %w", err)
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
		return fmt.Errorf("write temp autonomy state: %w", err)
	}
	if err := tmpFile.Chmod(0o600); err != nil {
		_ = tmpFile.Close()
		return fmt.Errorf("chmod temp autonomy state: %w", err)
	}
	if err := tmpFile.Close(); err != nil {
		return fmt.Errorf("close temp autonomy state: %w", err)
	}
	if err := os.Rename(tmpPath, path); err != nil {
		return fmt.Errorf("rename temp autonomy state to %s: %w", path, err)
	}
	cleanup = false
	return nil
}

// UpdateState loads path (falling back to empty State if unreadable/missing),
// applies fn, and atomically writes the result.
func UpdateState(path string, fn func(*State)) error {
	if strings.TrimSpace(path) == "" || fn == nil {
		return nil
	}
	stateFileMu.Lock()
	defer stateFileMu.Unlock()

	st, err := LoadState(path)
	if err != nil {
		st = &State{}
	}
	fn(st)
	return saveStateLocked(path, st)
}

// SetDesiredProxy persists desired_proxy ("on" or "off") in autonomy.json.
func SetDesiredProxy(path string, on bool) error {
	desired := DesiredProxyOff
	if on {
		desired = DesiredProxyOn
	}
	return UpdateState(path, func(st *State) {
		st.DesiredProxy = desired
	})
}

// IsSupervisorActive reports whether st records a live supervisor PID.
func IsSupervisorActive(st *State, aliveFn func(int) bool) bool {
	if st == nil || st.SupervisorPID <= 0 {
		return false
	}
	if aliveFn == nil {
		aliveFn = defaultProcessAlive
	}
	return aliveFn(st.SupervisorPID)
}

func defaultProcessAlive(pid int) bool {
	if pid <= 0 {
		return false
	}
	err := syscall.Kill(pid, 0)
	return err == nil || errors.Is(err, syscall.EPERM)
}
