package ui

import (
	"fmt"
	"io"
	"os"
	"regexp"
	"strconv"
	"strings"

	"github.com/charmbracelet/x/term"
	"github.com/mattn/go-runewidth"
)

const (
	ansiRed    = "\x1b[31m"
	ansiGreen  = "\x1b[32m"
	ansiYellow = "\x1b[33m"
	ansiCyan   = "\x1b[36m"
	ansiBold   = "\x1b[1m"
	ansiDim    = "\x1b[2m"
	ansiReset  = "\x1b[0m"
)

var rateSuffixRe = regexp.MustCompile(`流量倍率:([0-9.]+)$`)

// Style renders terminal colors and aligned columns when writing to an interactive TTY.
type Style struct {
	enabled bool
}

// NewStyle builds a Style for w, enabling ANSI colors only when w is a character device
// TTY, noColor is false, and NO_COLOR is unset.
func NewStyle(w io.Writer, noColor bool) *Style {
	return &Style{
		enabled: !noColor && os.Getenv("NO_COLOR") == "" && isTTY(w),
	}
}

// ColorEnabled reports whether ANSI color output is active.
func (s *Style) ColorEnabled() bool {
	return s != nil && s.enabled
}

// IsTTY reports whether w is an interactive character device terminal.
func IsTTY(w io.Writer) bool {
	return isTTY(w)
}

func isTTY(w io.Writer) bool {
	f, ok := w.(*os.File)
	if !ok || f == nil {
		return false
	}
	info, err := f.Stat()
	if err != nil {
		return false
	}
	return info.Mode()&os.ModeCharDevice != 0
}

// NodeNameWidth computes a responsive node name column width for CLI tables based on
// the terminal width, ensuring a full table row never wraps. Non-TTY outputs keep a
// fixed default width of 34 for script stability.
//
// The widest row is the nodes-list layout: 4 (ID) + 1 (space) + 1 (mark) + 2 (gap)
// + name + 1 + 5 (rate) + 1 + 7 (delay) = 22 + name, so the name column gets
// termWidth - 21, leaving one column of slack.
func NodeNameWidth(w io.Writer) int {
	const defaultWidth = 34
	if !isTTY(w) {
		return defaultWidth
	}
	if raw := strings.TrimSpace(os.Getenv("COLUMNS")); raw != "" {
		if cols, err := strconv.Atoi(raw); err == nil && cols > 0 {
			return clampNameWidth(cols)
		}
	}
	return clampNameWidth(termWidth(w))
}

func clampNameWidth(cols int) int {
	nw := cols - 22
	if nw < 12 {
		return 12
	}
	if nw > 64 {
		return 64
	}
	return nw
}

// termWidth returns the number of columns of the terminal behind w, or 0 when
// undeterminable.
func termWidth(w io.Writer) int {
	f, ok := w.(*os.File)
	if !ok || f == nil {
		return 0
	}
	width, _, err := term.GetSize(f.Fd())
	if err != nil || width <= 0 {
		return 0
	}
	return width
}

func (s *Style) wrap(code, text string) string {
	if s == nil || !s.enabled {
		return text
	}
	return code + text + ansiReset
}

// Green wraps text in ANSI green when color is enabled.
func (s *Style) Green(text string) string { return s.wrap(ansiGreen, text) }

// Red wraps text in ANSI red when color is enabled.
func (s *Style) Red(text string) string { return s.wrap(ansiRed, text) }

// Yellow wraps text in ANSI yellow when color is enabled.
func (s *Style) Yellow(text string) string { return s.wrap(ansiYellow, text) }

// Cyan wraps text in ANSI cyan when color is enabled.
func (s *Style) Cyan(text string) string { return s.wrap(ansiCyan, text) }

// Bold wraps text in ANSI bold when color is enabled.
func (s *Style) Bold(text string) string { return s.wrap(ansiBold, text) }

// Dim wraps text in ANSI dim when color is enabled.
func (s *Style) Dim(text string) string { return s.wrap(ansiDim, text) }

// SplitRate extracts a trailing "流量倍率:<rate>" suffix from a node name,
// trimming a preceding "-" if present and defaulting rate to "-".
func SplitRate(name string) (disp, rate string) {
	loc := rateSuffixRe.FindStringSubmatchIndex(name)
	if loc == nil {
		return name, "-"
	}
	disp = strings.TrimSuffix(name[:loc[0]], "-")
	rate = name[loc[2]:loc[3]]
	return disp, rate
}

// PadWidth pads s with trailing spaces to reach cols display columns using go-runewidth.
// When s already fills or exceeds cols it is returned unchanged; column separators are
// provided by the caller's format string.
func PadWidth(s string, cols int) string {
	pad := cols - runewidth.StringWidth(s)
	if pad < 1 {
		return s
	}
	return s + strings.Repeat(" ", pad)
}

// Truncate cuts s to at most cols display columns using go-runewidth, appending an
// ellipsis when truncation occurs.
func Truncate(s string, cols int) string {
	if cols < 1 {
		cols = 1
	}
	if runewidth.StringWidth(s) <= cols {
		return s
	}
	return runewidth.Truncate(s, cols, "…")
}

// NameField formats a node display name padded to cols columns, truncating names that
// exceed the field with an ellipsis, highlighting active nodes with red text and a
// trailing red arrow separated by four spaces.
func (s *Style) NameField(disp string, isCurrent bool, cols int) string {
	if !isCurrent {
		return PadWidth(Truncate(disp, cols), cols)
	}
	const arrowGap = "    "
	const arrow = "←"
	// Reserve the arrow gap, the arrow and one trailing separator space.
	fit := cols - len(arrowGap) - runewidth.StringWidth(arrow) - 1
	if fit < 1 {
		fit = 1
	}
	disp = Truncate(disp, fit)
	pad := cols - runewidth.StringWidth(disp+arrowGap+arrow)
	if pad < 1 {
		pad = 1
	}
	return s.Red(disp) + arrowGap + s.Red(arrow) + strings.Repeat(" ", pad)
}

// FormatDelay converts a node latency value and history presence into "-", "FAIL", or "<n>ms".
func FormatDelay(delay int, hasHistory bool) string {
	if !hasHistory {
		return "-"
	}
	if delay <= 0 {
		return "FAIL"
	}
	return fmt.Sprintf("%dms", delay)
}

// ColorDelay right-aligns a delay label to 7 columns and colors it by latency threshold.
func (s *Style) ColorDelay(val string) string {
	if val == "" {
		val = "-"
	}
	padded := fmt.Sprintf("%7s", val)
	switch val {
	case "-":
		return s.Dim(padded)
	case "FAIL":
		return s.Red(padded)
	}
	n, err := strconv.Atoi(strings.TrimSuffix(val, "ms"))
	if err != nil {
		return s.Red(padded)
	}
	switch {
	case n <= 150:
		return s.Green(padded)
	case n <= 300:
		return s.Yellow(padded)
	default:
		return s.Red(padded)
	}
}

// ColorRate right-aligns a multiplier label to 5 columns and colors discounted or non-1x rates.
func (s *Style) ColorRate(rate string) string {
	if rate == "" {
		rate = "-"
	}
	padded := fmt.Sprintf("%5s", rate)
	switch {
	case rate == "-":
		return s.Dim(padded)
	case strings.HasPrefix(rate, "0."):
		return s.Cyan(padded)
	case rate != "1":
		return s.Yellow(padded)
	default:
		return padded
	}
}

// ColorTun formats TUN enabled state as colored "on" or "off".
func (s *Style) ColorTun(enabled bool) string {
	if enabled {
		return s.Green("on")
	}
	return s.Red("off")
}
