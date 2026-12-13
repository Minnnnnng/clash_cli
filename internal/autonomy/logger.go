package autonomy

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// MaxAutonomyLogBytes caps autonomy.log size at 2 MiB before rotating to autonomy.log.1.
const MaxAutonomyLogBytes int64 = 2 << 20

// Logger writes timestamped, size-bounded audit entries to autonomy.log.
type Logger struct {
	mu       sync.Mutex
	path     string
	maxBytes int64
	clock    func() time.Time
}

// NewLogger constructs a Logger writing to path with a 2 MiB rotation threshold.
func NewLogger(path string) *Logger {
	return NewLoggerWithLimit(path, MaxAutonomyLogBytes, time.Now)
}

// NewLoggerWithLimit constructs a Logger with custom rotation threshold and clock (for tests).
func NewLoggerWithLimit(path string, maxBytes int64, clock func() time.Time) *Logger {
	if maxBytes <= 0 {
		maxBytes = MaxAutonomyLogBytes
	}
	if clock == nil {
		clock = time.Now
	}
	return &Logger{
		path:     path,
		maxBytes: maxBytes,
		clock:    clock,
	}
}

// Infof writes an [INFO] line to autonomy.log.
func (l *Logger) Infof(format string, args ...any) {
	l.write("INFO", format, args...)
}

// Warnf writes a [WARNING] line to autonomy.log.
func (l *Logger) Warnf(format string, args ...any) {
	l.write("WARNING", format, args...)
}

// Errorf writes an [ERROR] line to autonomy.log.
func (l *Logger) Errorf(format string, args ...any) {
	l.write("ERROR", format, args...)
}

func (l *Logger) write(level, format string, args ...any) {
	if l == nil || strings.TrimSpace(l.path) == "" {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()

	dir := filepath.Dir(l.path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return
	}
	if info, err := os.Stat(l.path); err == nil && !info.IsDir() && info.Size() >= l.maxBytes {
		_ = os.Rename(l.path, l.path+".1")
	}

	f, err := os.OpenFile(l.path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return
	}
	defer f.Close()

	ts := l.clock().UTC().Format(time.RFC3339)
	msg := fmt.Sprintf(format, args...)
	msg = strings.ReplaceAll(msg, "\n", " ")
	_, _ = fmt.Fprintf(f, "%s [%s] %s\n", ts, level, msg)
}
