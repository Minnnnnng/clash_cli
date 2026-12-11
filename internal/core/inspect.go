package core

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

const (
	localDialTimeout = 300 * time.Millisecond
	lsofTimeout      = 2 * time.Second
)

type dialUnixFunc func(sockPath string, timeout time.Duration) error
type dialTCPFunc func(ctx context.Context, addr string, timeout time.Duration) error
type runCmdFunc func(ctx context.Context, name string, args ...string) ([]byte, error)

func defaultDialUnix(sockPath string, timeout time.Duration) error {
	conn, err := net.DialTimeout("unix", sockPath, timeout)
	if err != nil {
		return err
	}
	return conn.Close()
}

func defaultDialTCP(ctx context.Context, addr string, timeout time.Duration) error {
	dialer := net.Dialer{Timeout: timeout}
	conn, err := dialer.DialContext(ctx, "tcp", addr)
	if err != nil {
		return err
	}
	return conn.Close()
}

func defaultRunCmd(ctx context.Context, name string, args ...string) ([]byte, error) {
	return exec.CommandContext(ctx, name, args...).Output()
}

// ValidateConfig runs "<binary> -t -d <workdir> -f <configPath>" and returns
// the tail of combined output if validation fails.
func ValidateConfig(ctx context.Context, binary, workdir, configPath string) error {
	if strings.TrimSpace(binary) == "" {
		return fmt.Errorf("core binary path must not be empty")
	}
	if strings.TrimSpace(configPath) == "" {
		return fmt.Errorf("config path must not be empty")
	}

	args := []string{"-t"}
	if strings.TrimSpace(workdir) != "" {
		args = append(args, "-d", workdir)
	}
	args = append(args, "-f", configPath)

	cmd := exec.CommandContext(ctx, binary, args...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		tail := tailOutput(string(out), 10, 1024)
		if tail != "" {
			return fmt.Errorf("mihomo config validation failed: %w: %s", err, tail)
		}
		return fmt.Errorf("mihomo config validation failed: %w", err)
	}
	return nil
}

// CheckPortConflict checks whether 127.0.0.1:<port> is already accepting connections.
// If the port is closed, it returns nil, nil. If open, it attempts to inspect the
// listening process via lsof, gracefully handling missing or failing lsof.
func CheckPortConflict(ctx context.Context, port int) (*PortOwner, error) {
	return checkPortConflictWith(ctx, port, defaultDialTCP, defaultRunCmd)
}

func checkPortConflictWith(ctx context.Context, port int, dial dialTCPFunc, run runCmdFunc) (*PortOwner, error) {
	if port < 1 || port > 65535 {
		return nil, fmt.Errorf("port %d out of range (1..65535)", port)
	}

	addr := net.JoinHostPort("127.0.0.1", strconv.Itoa(port))
	if err := dial(ctx, addr, localDialTimeout); err != nil {
		return nil, nil
	}

	owner := &PortOwner{}
	lsofCtx, cancel := context.WithTimeout(ctx, lsofTimeout)
	defer cancel()

	out, err := run(lsofCtx, "lsof", "-nP", fmt.Sprintf("-iTCP:%d", port), "-sTCP:LISTEN", "-F", "pcu")
	if err != nil {
		// Port is open even if lsof is unavailable or lacks permission.
		return owner, nil
	}
	parsed := parseLsofOutput(string(out))
	if parsed != nil {
		return parsed, nil
	}
	return owner, nil
}

// CleanStaleSocket removes sockPath if it exists and refuses connections.
// If the socket does not exist, it returns nil. If it is actively accepting
// connections, it returns an error without removing it.
func CleanStaleSocket(sockPath string) error {
	return cleanStaleSocketWith(sockPath, defaultDialUnix)
}

func cleanStaleSocketWith(sockPath string, dial dialUnixFunc) error {
	if strings.TrimSpace(sockPath) == "" {
		return nil
	}
	if _, err := os.Stat(sockPath); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return fmt.Errorf("stat unix socket %s: %w", sockPath, err)
	}

	if err := dial(sockPath, localDialTimeout); err == nil {
		return fmt.Errorf("unix socket %s is still active", sockPath)
	}

	if err := os.Remove(sockPath); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("remove stale unix socket %s: %w", sockPath, err)
	}
	return nil
}

// FindProcessOwner inspects running processes via "ps -axo pid=,user=,comm=" for
// a command containing nameSubstr (defaulting to "mihomo"). It returns 0, "", nil
// when no matching process is found.
func FindProcessOwner(ctx context.Context, nameSubstr string) (int, string, error) {
	return findProcessOwnerWith(ctx, nameSubstr, defaultRunCmd)
}

func findProcessOwnerWith(ctx context.Context, nameSubstr string, run runCmdFunc) (int, string, error) {
	if strings.TrimSpace(nameSubstr) == "" {
		nameSubstr = "mihomo"
	}

	out, err := run(ctx, "ps", "-axo", "pid=,user=,comm=")
	if err != nil {
		return 0, "", fmt.Errorf("list processes: %w", err)
	}
	pid, procUser := parsePSOutput(string(out), nameSubstr, os.Getpid())
	return pid, procUser, nil
}

func isPortOpen(ctx context.Context, port int) bool {
	if port < 1 || port > 65535 {
		return false
	}
	addr := net.JoinHostPort("127.0.0.1", strconv.Itoa(port))
	return defaultDialTCP(ctx, addr, localDialTimeout) == nil
}

func parseLsofOutput(out string) *PortOwner {
	var owner PortOwner
	var found bool

	for _, rawLine := range strings.Split(out, "\n") {
		line := strings.TrimSpace(rawLine)
		if len(line) < 2 {
			continue
		}
		tag, val := line[0], line[1:]
		switch tag {
		case 'p':
			if found && owner.PID > 0 {
				return finalizePortOwner(&owner)
			}
			if pid, err := strconv.Atoi(val); err == nil {
				owner.PID = pid
				found = true
			}
		case 'c':
			owner.Command = val
			found = true
		case 'u':
			owner.User = resolveUID(val)
			found = true
		case 'L':
			if owner.User == "" {
				owner.User = val
			}
			found = true
		}
	}
	if !found {
		return nil
	}
	return finalizePortOwner(&owner)
}

func finalizePortOwner(owner *PortOwner) *PortOwner {
	lower := strings.ToLower(owner.Command)
	if strings.Contains(lower, "verge-mihomo") || strings.Contains(lower, "clash-verge") {
		owner.IsClashVerge = true
	}
	return owner
}

func resolveUID(uid string) string {
	if u, err := user.LookupId(uid); err == nil && u.Username != "" {
		return u.Username
	}
	return uid
}

func parsePSOutput(out, nameSubstr string, selfPID int) (int, string) {
	needle := strings.ToLower(strings.TrimSpace(nameSubstr))
	for _, rawLine := range strings.Split(out, "\n") {
		line := strings.TrimSpace(rawLine)
		if line == "" {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) < 3 {
			continue
		}
		pid, err := strconv.Atoi(fields[0])
		if err != nil || pid <= 0 || pid == selfPID {
			continue
		}
		procUser := fields[1]
		comm := strings.Join(fields[2:], " ")
		lowerComm := strings.ToLower(comm)
		if needle == "mihomo" {
			if strings.Contains(lowerComm, "verge-mihomo") || strings.Contains(lowerComm, "clash-verge") {
				continue
			}
			base := strings.ToLower(filepath.Base(fields[2]))
			if base == "mihomo" {
				return pid, procUser
			}
			continue
		}
		if strings.Contains(lowerComm, needle) {
			return pid, procUser
		}
	}
	return 0, ""
}

func tailOutput(s string, maxLines, maxBytes int) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}
	lines := strings.Split(s, "\n")
	if len(lines) > maxLines {
		lines = lines[len(lines)-maxLines:]
	}
	joined := strings.TrimSpace(strings.Join(lines, "\n"))
	if len(joined) > maxBytes {
		joined = joined[len(joined)-maxBytes:]
	}
	return joined
}
