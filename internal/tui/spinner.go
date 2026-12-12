package tui

import (
	"sync/atomic"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
)

// SpinnerStyle defines the animation frames and tick cadence for a Spinner.
type SpinnerStyle struct {
	Frames   []string
	Interval time.Duration
}

var (
	// SpinnerBraille renders a Homebrew-style Braille dot-matrix loading animation.
	SpinnerBraille = SpinnerStyle{
		Frames:   []string{"⠋", "⠙", "⠹", "⠸", "⠼", "⠴", "⠦", "⠧", "⠇", "⠏"},
		Interval: 80 * time.Millisecond,
	}

	// SpinnerASCII renders an ASCII fallback spinner for terminals without Unicode support.
	SpinnerASCII = SpinnerStyle{
		Frames:   []string{"|", "/", "-", "\\"},
		Interval: 100 * time.Millisecond,
	}
)

var nextSpinnerID atomic.Int64

// SpinnerTickMsg advances the matching active Spinner instance by one frame.
type SpinnerTickMsg struct {
	ID  int
	Tag int
	At  time.Time
}

// Spinner is a decoupled, reusable Bubble Tea loading animation component.
type Spinner struct {
	id     int
	tag    int
	style  SpinnerStyle
	frame  int
	active bool
}

// NewSpinner constructs a Spinner with the given style, defaulting empty frames/interval to Braille.
func NewSpinner(style SpinnerStyle) Spinner {
	if len(style.Frames) == 0 {
		style.Frames = SpinnerBraille.Frames
	} else {
		frames := make([]string, len(style.Frames))
		copy(frames, style.Frames)
		style.Frames = frames
	}
	if style.Interval <= 0 {
		style.Interval = SpinnerBraille.Interval
	}
	return Spinner{
		id:    int(nextSpinnerID.Add(1)),
		style: style,
	}
}

// NewBrailleSpinner constructs a Braille dot-matrix spinner, or an ASCII spinner when ascii is true.
func NewBrailleSpinner(ascii bool) Spinner {
	if ascii {
		return NewSpinner(SpinnerASCII)
	}
	return NewSpinner(SpinnerBraille)
}

// Active reports whether the spinner animation is currently running.
func (s Spinner) Active() bool {
	return s.active
}

// Activate marks the spinner active without returning a tick command (useful in NewApp before Init).
func (s *Spinner) Activate() {
	s.active = true
	s.frame = 0
	s.tag++
}

// Start activates the spinner and returns its initial tick command. Calling Start on an already
// active spinner is a no-op returning nil so existing tick chains are not duplicated.
func (s *Spinner) Start() tea.Cmd {
	if s.active {
		return nil
	}
	s.Activate()
	return s.TickCmd()
}

// Stop deactivates the spinner and invalidates any in-flight tick messages.
func (s *Spinner) Stop() {
	s.active = false
	s.tag++
}

// TickCmd schedules the next SpinnerTickMsg for the current active tag.
func (s Spinner) TickCmd() tea.Cmd {
	if !s.active {
		return nil
	}
	id := s.id
	tag := s.tag
	interval := s.style.Interval
	return tea.Tick(interval, func(t time.Time) tea.Msg {
		return SpinnerTickMsg{ID: id, Tag: tag, At: t}
	})
}

// Update advances the frame on matching SpinnerTickMsg and returns the next tick command.
func (s *Spinner) Update(msg tea.Msg) tea.Cmd {
	tick, ok := msg.(SpinnerTickMsg)
	if !ok || !s.active || tick.ID != s.id || tick.Tag != s.tag {
		return nil
	}
	n := len(s.style.Frames)
	if n > 0 {
		s.frame = (s.frame + 1) % n
	}
	return s.TickCmd()
}

// Frame returns the glyph for the current animation frame.
func (s Spinner) Frame() string {
	return s.FrameAt(0)
}

// FrameAt returns the glyph at a relative frame offset, wrapping around the frame slice.
func (s Spinner) FrameAt(offset int) string {
	n := len(s.style.Frames)
	if n == 0 {
		return SpinnerBraille.Frames[0]
	}
	idx := ((s.frame + offset) % n + n) % n
	return s.style.Frames[idx]
}

// View renders the current spinner frame with the supplied Lipgloss style.
func (s Spinner) View(style lipgloss.Style) string {
	return style.Render(s.Frame())
}

// ViewBadge renders the current frame inside brackets (e.g. "[ ⠋ ]") padded to width columns.
func (s Spinner) ViewBadge(width int, style lipgloss.Style) string {
	raw := s.Frame()
	if width >= 5 {
		raw = "[ " + raw + " ]"
	}
	if width > 0 {
		raw = padRightVisual(raw, width)
	}
	return style.Render(raw)
}

// ViewText renders the current frame followed by a space and text with the supplied Lipgloss style.
func (s Spinner) ViewText(text string, style lipgloss.Style) string {
	return style.Render(s.Frame() + " " + text)
}
