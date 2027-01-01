package ui

import (
	"strings"
	"testing"

	"github.com/charmbracelet/bubbles/key"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/nkane/awsctl/internal/ui/core"
)

// tallScreen renders more and wider lines than it is given, like a screen
// whose viewport math is off by one or whose content has long log lines.
type tallScreen struct{ hints []key.Binding }

func (s *tallScreen) Init() tea.Cmd                         { return nil }
func (s *tallScreen) Update(tea.Msg) (core.Screen, tea.Cmd) { return s, nil }
func (s *tallScreen) Title() string                         { return "tall" }
func (s *tallScreen) KeyHints() []key.Binding               { return s.hints }
func (s *tallScreen) SetSize(int, int)                      {}
func (s *tallScreen) View() string {
	lines := make([]string, 80)
	for i := range lines {
		lines[i] = strings.Repeat("x", 300)
	}
	return strings.Join(lines, "\n")
}

// TestViewClipsOversizedScreen verifies a screen that overflows its content
// box cannot push the header off the top or grow the frame past the terminal.
func TestViewClipsOversizedScreen(t *testing.T) {
	for _, size := range []struct{ w, h int }{{100, 30}, {80, 12}, {140, 50}} {
		m := NewApp(Options{Logger: newTestLogger()})
		mm, _ := m.Update(tea.WindowSizeMsg{Width: size.w, Height: size.h})
		app := mm.(App)
		app.push(&tallScreen{})
		v := app.View()
		if got := lipgloss.Height(v); got != size.h {
			t.Fatalf("%dx%d: view height = %d, want %d", size.w, size.h, got, size.h)
		}
		if got := lipgloss.Width(v); got > size.w {
			t.Fatalf("%dx%d: view width = %d, want <= %d", size.w, size.h, got, size.w)
		}
		if first := strings.SplitN(v, "\n", 2)[0]; !strings.Contains(first, "awsctl") {
			t.Fatalf("%dx%d: header not on first line: %q", size.w, size.h, first)
		}
	}
}

// TestHintFooterDedupesGlobals verifies a screen that already advertises
// esc/?/q does not get the global copies appended again.
func TestHintFooterDedupesGlobals(t *testing.T) {
	m := NewApp(Options{Logger: newTestLogger()})
	mm, _ := m.Update(tea.WindowSizeMsg{Width: 200, Height: 30})
	app := mm.(App)
	app.push(&tallScreen{hints: []key.Binding{core.Hint("ctrl+r", "run"), core.Hint("esc", "back")}})
	footer := app.hintView()
	if n := strings.Count(footer, "esc"); n != 1 {
		t.Fatalf("footer mentions esc %d times, want 1: %q", n, footer)
	}
	for _, want := range []string{"ctrl+r", "?", "q"} {
		if !strings.Contains(footer, want) {
			t.Fatalf("footer missing %q: %q", want, footer)
		}
	}
}
