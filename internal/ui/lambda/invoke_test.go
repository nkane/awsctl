package lambda

import (
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"

	awsx "github.com/nkane/awsctl/internal/aws"
)

func TestInvokeTypeCycle(t *testing.T) {
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	t.Setenv("HOME", t.TempDir())
	m := NewInvoke(nil, "fn")
	m.SetSize(100, 30)
	want := []string{"RequestResponse", "Event", "DryRun", "RequestResponse"}
	for i, w := range want {
		if i > 0 {
			m, _ = m.Update(tea.KeyMsg{Type: tea.KeyCtrlT})
		}
		if got := m.InvocationType(); got != w {
			t.Fatalf("step %d: type = %q, want %q", i, got, w)
		}
		if v := ansi.Strip(m.View()); !strings.Contains(v, "type "+w) {
			t.Fatalf("title should show %q:\n%s", w, v)
		}
	}
	// ctrl+t must not leak into the payload editor.
	if m.editor.Value() != "{}" {
		t.Fatalf("editor changed: %q", m.editor.Value())
	}
}

func TestFormatResponseByType(t *testing.T) {
	ev := ansi.Strip(formatResponse(&awsx.InvokeResult{InvocationType: awsx.InvokeEvent, StatusCode: 202}, time.Second))
	if !strings.Contains(ev, "QUEUED") || !strings.Contains(ev, "status=202") || strings.Contains(ev, "payload:") {
		t.Errorf("event summary:\n%s", ev)
	}
	dry := ansi.Strip(formatResponse(&awsx.InvokeResult{InvocationType: awsx.InvokeDryRun, StatusCode: 204}, time.Second))
	if !strings.Contains(dry, "DRY RUN OK") || !strings.Contains(dry, "did not run") {
		t.Errorf("dry run summary:\n%s", dry)
	}
	rr := ansi.Strip(formatResponse(&awsx.InvokeResult{
		InvocationType: awsx.InvokeRequestResponse, StatusCode: 200, Payload: []byte(`{"ok":true}`),
	}, time.Second))
	if !strings.Contains(rr, "OK") || !strings.Contains(rr, `"ok": true`) {
		t.Errorf("request/response:\n%s", rr)
	}
}
