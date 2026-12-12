package tui

import (
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
)

func TestSpinnerBrailleAndASCIICycle(t *testing.T) {
	s := NewBrailleSpinner(false)
	if s.Active() {
		t.Fatalf("new spinner should start inactive")
	}
	if s.Frame() != "⠋" {
		t.Fatalf("expected initial braille frame ⠋, got %q", s.Frame())
	}

	cmd := s.Start()
	if cmd == nil || !s.Active() {
		t.Fatalf("Start() should activate spinner and return tick cmd")
	}
	if dup := s.Start(); dup != nil {
		t.Fatalf("second Start() while active should be no-op returning nil")
	}

	// Step through full Braille cycle and verify wrap-around.
	for i := 1; i <= len(SpinnerBraille.Frames); i++ {
		next := s.Update(SpinnerTickMsg{ID: s.id, Tag: s.tag, At: time.Now()})
		if next == nil {
			t.Fatalf("expected next tick cmd at step %d", i)
		}
		want := SpinnerBraille.Frames[i%len(SpinnerBraille.Frames)]
		if s.Frame() != want {
			t.Fatalf("step %d: got frame %q, want %q", i, s.Frame(), want)
		}
	}

	if s.FrameAt(2) != SpinnerBraille.Frames[2] {
		t.Fatalf("FrameAt(2) = %q, want %q", s.FrameAt(2), SpinnerBraille.Frames[2])
	}
	if s.FrameAt(-1) != SpinnerBraille.Frames[len(SpinnerBraille.Frames)-1] {
		t.Fatalf("FrameAt(-1) = %q, want %q", s.FrameAt(-1), SpinnerBraille.Frames[len(SpinnerBraille.Frames)-1])
	}

	ascii := NewBrailleSpinner(true)
	if ascii.Frame() != "|" {
		t.Fatalf("expected initial ASCII frame |, got %q", ascii.Frame())
	}
	ascii.Activate()
	_ = ascii.Update(SpinnerTickMsg{ID: ascii.id, Tag: ascii.tag, At: time.Now()})
	if ascii.Frame() != "/" {
		t.Fatalf("expected second ASCII frame /, got %q", ascii.Frame())
	}
}

func TestSpinnerStopTagAndIDIsolation(t *testing.T) {
	s1 := NewBrailleSpinner(false)
	s2 := NewBrailleSpinner(false)
	if s1.id == s2.id {
		t.Fatalf("expected distinct spinner IDs, got %d", s1.id)
	}

	s1.Activate()
	s2.Activate()
	s1Tag := s1.tag

	// Tick belonging to s2 must not advance s1.
	if cmd := s1.Update(SpinnerTickMsg{ID: s2.id, Tag: s2.tag, At: time.Now()}); cmd != nil {
		t.Fatalf("expected s1 to ignore s2 tick")
	}
	if s1.Frame() != SpinnerBraille.Frames[0] {
		t.Fatalf("s1 frame changed on foreign tick: %q", s1.Frame())
	}

	// Stopping s1 invalidates stale ticks even if restarted later.
	s1.Stop()
	if s1.Active() {
		t.Fatalf("expected s1 inactive after Stop()")
	}
	if cmd := s1.Update(SpinnerTickMsg{ID: s1.id, Tag: s1Tag, At: time.Now()}); cmd != nil {
		t.Fatalf("expected stale tick after Stop() to be ignored")
	}
	_ = s1.Start()
	if cmd := s1.Update(SpinnerTickMsg{ID: s1.id, Tag: s1Tag, At: time.Now()}); cmd != nil {
		t.Fatalf("expected stale pre-stop tag to be ignored after Start()")
	}
}

func TestSpinnerViewBadgeAndText(t *testing.T) {
	s := NewBrailleSpinner(false)
	plain := lipgloss.NewStyle()

	badge := s.ViewBadge(6, plain)
	if badge != "[ ⠋ ] " {
		t.Fatalf("ViewBadge(6) = %q, want %q", badge, "[ ⠋ ] ")
	}
	if w := lipgloss.Width(badge); w != 6 {
		t.Fatalf("ViewBadge(6) visual width = %d, want 6", w)
	}

	compact := s.ViewBadge(1, plain)
	if compact != "⠋" {
		t.Fatalf("ViewBadge(1) = %q, want %q", compact, "⠋")
	}

	txt := s.ViewText("Checking", plain)
	if txt != "⠋ Checking" {
		t.Fatalf("ViewText = %q, want %q", txt, "⠋ Checking")
	}

	// Non-spinner messages are ignored cleanly.
	if cmd := s.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'a'}}); cmd != nil {
		t.Fatalf("expected nil cmd for non-spinner message")
	}
}
