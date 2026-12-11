package obs

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"os"
	"strings"

	"clashctl/internal/mihomo"
	"clashctl/internal/ui"
)

const (
	defaultLogLines     = 50
	maxLogScannerBytes  = 1024 * 1024
	initLogScannerBytes = 64 * 1024
)

// ReadLogFile returns up to the last lines entries from path matching the optional
// case-insensitive level and grep substring filters. When lines <= 0, 50 is used.
func ReadLogFile(path string, lines int, level, grep string) ([]string, error) {
	if lines <= 0 {
		lines = defaultLogLines
	}

	f, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("open log file %s: %w", path, err)
	}
	defer f.Close()

	wantLevel := strings.TrimSpace(level)
	wantGrep := strings.ToLower(grep)

	ring := make([]string, lines)
	count := 0

	scanner := bufio.NewScanner(f)
	scanner.Buffer(make([]byte, initLogScannerBytes), maxLogScannerBytes)
	for scanner.Scan() {
		line := scanner.Text()
		if wantLevel != "" && !matchesLogLevel(line, wantLevel) {
			continue
		}
		if wantGrep != "" && !strings.Contains(strings.ToLower(line), wantGrep) {
			continue
		}
		ring[count%lines] = line
		count++
	}
	if err := scanner.Err(); err != nil {
		return nil, fmt.Errorf("read log file %s: %w", path, err)
	}

	if count == 0 {
		return []string{}, nil
	}
	if count <= lines {
		out := make([]string, count)
		copy(out, ring[:count])
		return out, nil
	}
	out := make([]string, lines)
	start := count % lines
	copy(out, ring[start:])
	copy(out[lines-start:], ring[:start])
	return out, nil
}

// StreamLogs streams live log events from client, filtering by grep, writing colored
// "[LEVEL] payload" lines to out and plain lines to fileOut until ctx is cancelled
// or the stream closes.
func StreamLogs(ctx context.Context, client mihomo.Client, level, grep string, out io.Writer, fileOut io.Writer, style *ui.Style) error {
	events, errs := client.Logs(ctx, level)
	wantGrep := strings.ToLower(grep)

	for events != nil || errs != nil {
		select {
		case <-ctx.Done():
			return nil
		case err, ok := <-errs:
			if !ok {
				errs = nil
				continue
			}
			if err != nil {
				if ctx.Err() != nil {
					return nil
				}
				return err
			}
		case ev, ok := <-events:
			if !ok {
				events = nil
				continue
			}
			if wantGrep != "" && !strings.Contains(strings.ToLower(ev.Payload), wantGrep) && !strings.Contains(strings.ToLower(ev.Type), wantGrep) {
				continue
			}
			lvl := strings.ToUpper(strings.TrimSpace(ev.Type))
			if lvl == "" {
				lvl = "INFO"
			}
			tag := "[" + lvl + "]"
			if out != nil {
				fmt.Fprintf(out, "%s %s\n", colorLogTag(tag, lvl, style), ev.Payload)
			}
			if fileOut != nil {
				fmt.Fprintf(fileOut, "%s %s\n", tag, ev.Payload)
			}
		}
	}
	return nil
}

func colorLogTag(tag, upperLevel string, style *ui.Style) string {
	switch normalizeLogLevel(upperLevel) {
	case "error", "fatal", "panic":
		return style.Red(tag)
	case "warning":
		return style.Yellow(tag)
	case "info":
		return style.Green(tag)
	case "debug", "trace":
		return style.Dim(tag)
	default:
		return tag
	}
}

func matchesLogLevel(line, wantLevel string) bool {
	want := normalizeLogLevel(wantLevel)
	if want == "" {
		return true
	}
	wantRank, wantKnown := logLevelRank(want)
	if extracted, ok := extractLogLevel(line); ok {
		norm := normalizeLogLevel(extracted)
		if wantKnown {
			if lineRank, lineKnown := logLevelRank(norm); lineKnown {
				return lineRank >= wantRank
			}
		}
		return norm == want
	}
	if wantKnown {
		return false
	}
	lower := strings.ToLower(line)
	return strings.Contains(lower, "["+want+"]")
}

func normalizeLogLevel(level string) string {
	l := strings.ToLower(strings.TrimSpace(level))
	switch l {
	case "warn":
		return "warning"
	case "err":
		return "error"
	default:
		return l
	}
}

func logLevelRank(norm string) (int, bool) {
	switch norm {
	case "trace":
		return 0, true
	case "debug":
		return 1, true
	case "info":
		return 2, true
	case "warning":
		return 3, true
	case "error":
		return 4, true
	case "fatal":
		return 5, true
	case "panic":
		return 6, true
	case "silent":
		return 7, true
	default:
		return 0, false
	}
}

func extractLogLevel(line string) (string, bool) {
	lower := strings.ToLower(line)

	// Logfmt: level=info or level="info"
	if idx := strings.Index(lower, "level="); idx >= 0 {
		rest := strings.TrimSpace(lower[idx+len("level="):])
		if strings.HasPrefix(rest, `"`) {
			rest = rest[1:]
			if end := strings.IndexByte(rest, '"'); end >= 0 {
				return rest[:end], true
			}
		}
		if end := strings.IndexAny(rest, " \t"); end >= 0 {
			rest = rest[:end]
		}
		if rest != "" {
			return rest, true
		}
	}

	// JSON event: "type":"info"
	if idx := strings.Index(lower, `"type":`); idx >= 0 {
		rest := strings.TrimSpace(lower[idx+len(`"type":`):])
		if strings.HasPrefix(rest, `"`) {
			rest = rest[1:]
			if end := strings.IndexByte(rest, '"'); end >= 0 {
				return rest[:end], true
			}
		}
	}

	// Bracketed prefix: [INFO] ... (optionally preceded by timestamp)
	fields := strings.Fields(lower)
	for i := 0; i < len(fields) && i < 2; i++ {
		tok := fields[i]
		if strings.HasPrefix(tok, "[") {
			if end := strings.IndexByte(tok, ']'); end > 1 {
				cand := tok[1:end]
				if isKnownLogLevelToken(cand) {
					return cand, true
				}
			}
		}
		// Logrus / plain prefix: INFO[0000], ERROR:, INFO
		trimmed := strings.TrimRight(tok, ":")
		if br := strings.IndexByte(trimmed, '['); br > 0 {
			trimmed = trimmed[:br]
		}
		if isKnownLogLevelToken(trimmed) {
			return trimmed, true
		}
	}
	return "", false
}

func isKnownLogLevelToken(s string) bool {
	switch s {
	case "trace", "debug", "info", "warn", "warning", "error", "err", "fatal", "panic", "silent":
		return true
	default:
		return false
	}
}
