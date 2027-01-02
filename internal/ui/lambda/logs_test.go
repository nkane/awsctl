package lambda

import (
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"

	awsx "github.com/nkane/awsctl/internal/aws"
)

func TestLogsWindowCycle(t *testing.T) {
	m := NewLogs(nil, "fn")
	m.SetSize(120, 20)
	m.events = []awsx.LogEvent{{Timestamp: 1, Message: "old"}}

	for i, want := range []struct {
		label string
		d     time.Duration
	}{{"5m", 5 * time.Minute}, {"15m", 15 * time.Minute}, {"1h", time.Hour}, {"6h", 6 * time.Hour}, {"24h", 24 * time.Hour}, {"5m", 5 * time.Minute}} {
		if i > 0 {
			var cmd tea.Cmd
			m, cmd = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("t")})
			if cmd == nil || !m.loading {
				t.Fatalf("step %d: t should refetch", i)
			}
			if len(m.events) != 0 {
				t.Fatalf("step %d: buffer should be cleared", i)
			}
		}
		if m.Window() != want.label {
			t.Fatalf("step %d: window %q, want %q", i, m.Window(), want.label)
		}
		gotAgo := time.Since(time.UnixMilli(m.lastSeen))
		if gotAgo < want.d || gotAgo > want.d+5*time.Second {
			t.Fatalf("step %d: cursor %s ago, want ~%s", i, gotAgo, want.d)
		}
		if v := ansi.Strip(m.View()); !strings.Contains(v, "last "+want.label) {
			t.Fatalf("step %d: header missing window:\n%s", i, v)
		}
	}
}

func TestLogsFilterKeepsWindow(t *testing.T) {
	m := NewLogs(nil, "fn")
	m.SetSize(120, 20)
	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("t")}) // 15m
	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("/")})
	m.filter.SetValue("ERROR")
	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if m.pattern != "ERROR" || m.Window() != "15m" {
		t.Fatalf("pattern=%q window=%q", m.pattern, m.Window())
	}
	if ago := time.Since(time.UnixMilli(m.lastSeen)); ago < 15*time.Minute {
		t.Fatalf("filter should refetch the 15m window, cursor %s ago", ago)
	}
}
