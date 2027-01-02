package ui

import (
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
)

const longErr = "operation error Lambda: ListFunctions, https response error StatusCode: 403, " +
	"RequestID: 1f2e3d4c-aaaa-bbbb-cccc-0123456789ab, api error AccessDeniedException: " +
	"User arn:aws:iam::123456789012:user/dev is not authorized to perform lambda:ListFunctions END"

// squash drops all whitespace so a wrapped message (lipgloss may also break
// at hyphens) can be matched whole.
func squash(s string) string {
	return strings.Join(strings.Fields(ansi.Strip(s)), "")
}

func TestErrorModal(t *testing.T) {
	m := newTestApp()

	// With no error, '!' does nothing and the footer doesn't advertise it.
	m, _ = m.Update(runes("!"))
	if m.(App).showErr {
		t.Fatal("'!' opened the error modal with no error set")
	}
	if strings.Contains(m.(App).View(), "full error") {
		t.Fatal("footer advertises '!' with no error")
	}

	app := m.(App)
	app.lastErr = longErr
	m = app

	v := ansi.Strip(m.(App).View())
	if !strings.Contains(v, "! for full") || !strings.Contains(v, "full error") {
		t.Fatalf("truncated status error should hint at '!':\n%s", v)
	}
	if strings.Contains(squash(v), "END") {
		t.Fatal("status bar should be truncating this error")
	}

	m, _ = m.Update(runes("!"))
	if !m.(App).showErr {
		t.Fatal("'!' did not open the error modal")
	}
	if got := squash(m.(App).View()); !strings.Contains(got, squash(longErr)) {
		t.Fatalf("modal should show the whole error, wrapped:\n%s", m.(App).View())
	}

	// Keys other than the close keys are swallowed (no tab switch).
	m, _ = m.Update(runes("2"))
	if !m.(App).showErr || m.(App).mode != ModeLambda {
		t.Fatal("modal should own input while open")
	}
	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyEsc})
	if m.(App).showErr {
		t.Fatal("esc did not close the error modal")
	}
}
