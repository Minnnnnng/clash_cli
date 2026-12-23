package tui

import (
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/mattn/go-runewidth"

	"clashctl/internal/dashboard"
)

// textInput is a lightweight, rune-safe single-line text input widget with zero external dependencies.
type textInput struct {
	Value       string
	Cursor      int
	Placeholder string
	Focused     bool
}

func newTextInput(placeholder string) textInput {
	return textInput{Placeholder: placeholder}
}

func (ti *textInput) SetValue(v string) {
	ti.Value = v
	ti.Cursor = utf8.RuneCountInString(v)
}

func (ti *textInput) Focus() {
	ti.Focused = true
	ti.Cursor = utf8.RuneCountInString(ti.Value)
}

func (ti *textInput) Blur() {
	ti.Focused = false
}

// HandleKey processes a bubbletea KeyMsg and returns true if the input consumed it.
func (ti *textInput) HandleKey(msg tea.KeyMsg) bool {
	runes := []rune(ti.Value)
	if ti.Cursor < 0 {
		ti.Cursor = 0
	}
	if ti.Cursor > len(runes) {
		ti.Cursor = len(runes)
	}

	switch msg.Type {
	case tea.KeyRunes:
		ins := msg.Runes
		if len(ins) == 0 {
			return false
		}
		next := make([]rune, 0, len(runes)+len(ins))
		next = append(next, runes[:ti.Cursor]...)
		next = append(next, ins...)
		next = append(next, runes[ti.Cursor:]...)
		ti.Value = string(next)
		ti.Cursor += len(ins)
		return true

	case tea.KeySpace:
		next := make([]rune, 0, len(runes)+1)
		next = append(next, runes[:ti.Cursor]...)
		next = append(next, ' ')
		next = append(next, runes[ti.Cursor:]...)
		ti.Value = string(next)
		ti.Cursor++
		return true

	case tea.KeyBackspace:
		if ti.Cursor > 0 {
			next := append(runes[:ti.Cursor-1], runes[ti.Cursor:]...)
			ti.Value = string(next)
			ti.Cursor--
		}
		return true

	case tea.KeyDelete:
		if ti.Cursor < len(runes) {
			next := append(runes[:ti.Cursor], runes[ti.Cursor+1:]...)
			ti.Value = string(next)
		}
		return true

	case tea.KeyLeft, tea.KeyCtrlB:
		if ti.Cursor > 0 {
			ti.Cursor--
		}
		return true

	case tea.KeyRight, tea.KeyCtrlF:
		if ti.Cursor < len(runes) {
			ti.Cursor++
		}
		return true

	case tea.KeyHome, tea.KeyCtrlA:
		ti.Cursor = 0
		return true

	case tea.KeyEnd, tea.KeyCtrlE:
		ti.Cursor = len(runes)
		return true

	case tea.KeyCtrlU:
		ti.Value = ""
		ti.Cursor = 0
		return true

	case tea.KeyCtrlK:
		ti.Value = string(runes[:ti.Cursor])
		return true

	case tea.KeyCtrlW:
		if ti.Cursor == 0 {
			return true
		}
		i := ti.Cursor
		for i > 0 && unicode.IsSpace(runes[i-1]) {
			i--
		}
		for i > 0 && !unicode.IsSpace(runes[i-1]) {
			i--
		}
		next := append(runes[:i], runes[ti.Cursor:]...)
		ti.Value = string(next)
		ti.Cursor = i
		return true
	}

	return false
}

// View renders the text input with horizontal scrolling around the cursor so long URLs stay editable.
func (ti textInput) View(width int, theme Theme) string {
	if width <= 0 {
		width = 24
	}
	runes := []rune(ti.Value)
	if len(runes) == 0 && !ti.Focused {
		return theme.Dim.Render(truncateVisual(ti.Placeholder, width))
	}

	cur := clamp(ti.Cursor, 0, len(runes))
	if ti.Focused {
		if len(runes) == 0 {
			out := theme.Cyan.Reverse(true).Render(" ")
			if ti.Placeholder != "" && width > 2 {
				out += " " + theme.Dim.Render(truncateVisual(ti.Placeholder, width-2))
			}
			return out
		}
		// Compute a horizontal viewport that keeps the cursor visible.
		// Reserve 1 column for the trailing cursor cell when cursor == len(runes).
		avail := max(width-1, 1)
		start := 0
		// Walk backward from cursor to ensure cursor fits in avail columns.
		colsToCur := 0
		for i := 0; i < cur; i++ {
			colsToCur += runewidth.RuneWidth(runes[i])
		}
		for start < cur && colsToCur > avail {
			colsToCur -= runewidth.RuneWidth(runes[start])
			start++
		}
		// Include as many runes from start onward as fit within width.
		used := 0
		end := start
		for end < len(runes) {
			rw := runewidth.RuneWidth(runes[end])
			// Reserve 1 col if cursor is at the end of the string.
			limit := width
			if cur == len(runes) {
				limit = max(width-1, 1)
			}
			if used+rw > limit && end > cur {
				break
			}
			if used+rw > limit && end <= cur {
				break
			}
			used += rw
			end++
		}
		left := string(runes[start:cur])
		var curCell, right string
		if cur < len(runes) {
			if cur < end {
				curCell = theme.Cyan.Reverse(true).Render(string(runes[cur]))
				right = string(runes[cur+1 : end])
			} else {
				curCell = theme.Cyan.Reverse(true).Render(" ")
			}
		} else {
			curCell = theme.Cyan.Reverse(true).Render(" ")
		}
		if theme.NoColor {
			// In NoColor mode, show a visible '_' caret so tests/plain terminals see cursor position.
			if cur < len(runes) {
				return left + "_" + string(runes[cur:end])
			}
			return left + "_"
		}
		return left + curCell + right
	}
	return truncateVisual(ti.Value, width)
}

func scrollWindow(cursor, total, visible int) (start, end int) {
	if total <= 0 || visible <= 0 {
		return 0, 0
	}
	if total <= visible {
		return 0, total
	}
	cursor = clamp(cursor, 0, total-1)
	half := visible / 2
	start = cursor - half
	if start < 0 {
		start = 0
	}
	end = start + visible
	if end > total {
		end = total
		start = end - visible
	}
	return start, end
}

func clamp(v, lo, hi int) int {
	if hi < lo {
		return lo
	}
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

func renderQuotaBar(used, total int64, width int, theme Theme) string {
	if width <= 0 {
		width = 10
	}
	if total <= 0 {
		return theme.Dim.Render(strings.Repeat("░", width))
	}
	ratio := float64(used) / float64(total)
	if ratio < 0 {
		ratio = 0
	}
	if ratio > 1 {
		ratio = 1
	}
	filled := int(ratio * float64(width))
	if used > 0 && filled == 0 {
		filled = 1
	}
	bar := strings.Repeat("█", filled) + strings.Repeat("░", width-filled)
	switch {
	case ratio >= 0.9:
		return theme.Red.Render(bar)
	case ratio >= 0.7:
		return theme.Yellow.Render(bar)
	default:
		return theme.Green.Render(bar)
	}
}

func renderNodeDelayBar(delayMs int, tested, failed bool, width int, theme Theme) (bar, label string) {
	if width <= 0 {
		width = 8
	}
	if !tested && delayMs <= 0 && !failed {
		return theme.Dim.Render(strings.Repeat("░", width)), theme.Dim.Render("    -")
	}
	if failed || delayMs <= 0 {
		return theme.Red.Render(strings.Repeat("─", width)), theme.Red.Render("Timeout")
	}

	const maxLatencyMs = 400
	filled := int(float64(delayMs) / float64(maxLatencyMs) * float64(width))
	if filled < 1 {
		filled = 1
	}
	if filled > width {
		filled = width
	}
	rawBar := strings.Repeat("█", filled) + strings.Repeat("░", width-filled)
	text := fmt.Sprintf("%4dms", delayMs)

	switch {
	case delayMs < 100:
		return theme.Green.Render(rawBar), theme.Green.Render(text)
	case delayMs <= 250:
		return theme.Yellow.Render(rawBar), theme.Yellow.Render(text)
	default:
		return theme.Red.Render(rawBar), theme.Red.Render(text)
	}
}

func renderLatencyBar(p dashboard.ProbeResult, barWidth int, theme Theme) (bar, label string) {
	if barWidth <= 0 {
		barWidth = 10
	}
	if p.LatencyMs == 0 && !p.OK && p.Err == "" {
		return theme.Dim.Render(strings.Repeat("░", barWidth)), theme.Dim.Render("  ...")
	}
	if !p.OK {
		return theme.Red.Render(strings.Repeat("░", barWidth)), theme.Red.Render(" FAIL")
	}
	const maxLatencyMs = 400
	filled := int(float64(p.LatencyMs) / float64(maxLatencyMs) * float64(barWidth))
	if filled < 1 {
		filled = 1
	}
	if filled > barWidth {
		filled = barWidth
	}
	rawBar := strings.Repeat("█", filled) + strings.Repeat("░", barWidth-filled)
	text := fmt.Sprintf("%4dms", p.LatencyMs)
	switch {
	case p.LatencyMs < 100:
		return theme.Green.Render(rawBar), theme.Green.Render(text)
	case p.LatencyMs <= 250:
		return theme.Yellow.Render(rawBar), theme.Yellow.Render(text)
	default:
		return theme.Red.Render(rawBar), theme.Red.Render(text)
	}
}

func splitPaneLeftWidth(totalWidth int) int {
	leftW := max(totalWidth/3, 28)
	if leftW > 36 {
		leftW = 36
	}
	return leftW
}

func appendCardHints(lines []string, innerW, outerH int, hints string, theme Theme) []string {
	return appendCardHintsForBody(lines, innerW, max(outerH-4, 2), hints, theme)
}

func renderKeyHint(key, label string, theme Theme) string {
	return theme.Key.Render(key) + theme.Dim.Render(label)
}

func renderHintLine(raw string, maxW int, theme Theme) string {
	truncated := truncateVisual(raw, maxW)
	if truncated == "" {
		return ""
	}
	if theme.NoColor {
		return truncated
	}
	var b strings.Builder
	for i := 0; i < len(truncated); {
		openIdx := strings.IndexByte(truncated[i:], '[')
		if openIdx < 0 {
			b.WriteString(theme.Dim.Render(truncated[i:]))
			break
		}
		if openIdx > 0 {
			b.WriteString(theme.Dim.Render(truncated[i : i+openIdx]))
		}
		keyStart := i + openIdx
		closeIdx := strings.IndexByte(truncated[keyStart:], ']')
		if closeIdx < 0 {
			b.WriteString(theme.Key.Render(truncated[keyStart:]))
			break
		}
		keyEnd := keyStart + closeIdx + 1
		b.WriteString(theme.Key.Render(truncated[keyStart:keyEnd]))
		i = keyEnd
	}
	return b.String()
}

func appendCardHintsForBody(lines []string, innerW, bodyH int, hints string, theme Theme) []string {
	if strings.TrimSpace(hints) == "" {
		return lines
	}
	avail := max(bodyH, 2)
	for len(lines) < avail-1 {
		lines = append(lines, "")
	}
	if len(lines) > avail-1 {
		lines = lines[:avail-1]
	}
	return append(lines, renderHintLine(hints, innerW, theme))
}
