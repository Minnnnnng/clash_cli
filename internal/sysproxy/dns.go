package sysproxy

import (
	"context"
	"clashctl/internal/config"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// DNSBackup stores per-service macOS DNS server snapshots captured before enabling TUN.
type DNSBackup struct {
	CapturedAt string              `json:"captured_at"`
	Services   map[string][]string `json:"services"`
}

// CaptureDNS queries current DNS servers for target network services and saves them atomically to backupPath.
// Existing backup files are preserved to avoid overwriting original DNS state on repeated `tun on` calls.
func CaptureDNS(ctx context.Context, runner CmdRunner, services []string, backupPath string) (*DNSBackup, error) {
	if runner == nil {
		runner = ExecRunner{}
	}
	if existing, err := LoadDNSBackup(backupPath); err == nil && existing != nil && len(existing.Services) > 0 {
		return existing, nil
	}
	if len(services) == 0 {
		mgr := NewManager(config.ProxyConfig{}, 0, runner)
		var err error
		services, err = mgr.Services(ctx)
		if err != nil {
			return nil, err
		}
	}

	snap := &DNSBackup{
		CapturedAt: time.Now().UTC().Format(time.RFC3339),
		Services:   make(map[string][]string, len(services)),
	}
	for _, svc := range services {
		out, err := runner.Run(ctx, "networksetup", "-getdnsservers", svc)
		if err != nil {
			return nil, fmt.Errorf("get dns servers for %q: %w", svc, err)
		}
		snap.Services[svc] = parseDNSServersOutput(string(out))
	}

	if err := saveDNSBackup(backupPath, snap); err != nil {
		return nil, err
	}
	return snap, nil
}

// RestoreDNS restores macOS DNS servers from backupPath and removes the backup file once all services succeed.
func RestoreDNS(ctx context.Context, runner CmdRunner, backupPath string) ([]string, error) {
	if runner == nil {
		runner = ExecRunner{}
	}
	snap, err := LoadDNSBackup(backupPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}
	if snap == nil || len(snap.Services) == 0 {
		_ = os.Remove(backupPath)
		return nil, nil
	}

	names := make([]string, 0, len(snap.Services))
	for name := range snap.Services {
		names = append(names, name)
	}
	sort.Strings(names)

	var restored []string
	var errs []string
	for _, svc := range names {
		servers := snap.Services[svc]
		args := []string{"-setdnsservers", svc}
		if len(servers) == 0 {
			args = append(args, "Empty")
		} else {
			args = append(args, servers...)
		}
		if _, err := runner.Run(ctx, "networksetup", args...); err != nil {
			errs = append(errs, fmt.Sprintf("%s: %v", svc, err))
			continue
		}
		restored = append(restored, svc)
	}

	if len(errs) > 0 {
		return restored, fmt.Errorf("restore dns failed: %s", strings.Join(errs, "; "))
	}
	_ = os.Remove(backupPath)
	return restored, nil
}

// LoadDNSBackup reads a persisted DNSBackup from disk.
func LoadDNSBackup(backupPath string) (*DNSBackup, error) {
	data, err := os.ReadFile(backupPath)
	if err != nil {
		return nil, err
	}
	var snap DNSBackup
	if err := json.Unmarshal(data, &snap); err != nil {
		return nil, fmt.Errorf("parse dns backup %s: %w", backupPath, err)
	}
	return &snap, nil
}

func saveDNSBackup(backupPath string, snap *DNSBackup) error {
	if strings.TrimSpace(backupPath) == "" {
		return fmt.Errorf("dns backup path must not be empty")
	}
	data, err := json.MarshalIndent(snap, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal dns backup: %w", err)
	}
	dir := filepath.Dir(backupPath)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("create dns backup dir %s: %w", dir, err)
	}
	tmp := backupPath + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return fmt.Errorf("write temp dns backup %s: %w", tmp, err)
	}
	if err := os.Rename(tmp, backupPath); err != nil {
		_ = os.Remove(tmp)
		return fmt.Errorf("replace dns backup %s: %w", backupPath, err)
	}
	return nil
}

func parseDNSServersOutput(out string) []string {
	trimmed := strings.TrimSpace(out)
	if trimmed == "" || strings.Contains(strings.ToLower(trimmed), "there aren't any dns servers") {
		return nil
	}
	lines := strings.Split(trimmed, "\n")
	servers := make([]string, 0, len(lines))
	for _, line := range lines {
		s := strings.TrimSpace(line)
		if s != "" {
			servers = append(servers, s)
		}
	}
	return servers
}
