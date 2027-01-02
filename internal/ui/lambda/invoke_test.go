package lambda

import (
	"os"
	"path/filepath"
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

func TestSaveResponse(t *testing.T) {
	dir := t.TempDir()
	now := time.Date(2027, 1, 2, 3, 4, 5, 0, time.UTC)
	r := &awsx.InvokeResult{
		Payload:   []byte(`{"b":1,"a":[true]}`),
		LogResult: "U1RBUlQgUmVxdWVzdElkOiBhYmMKRU5E", // "START RequestId: abc\nEND"
	}
	paths, err := saveResponse(dir, "arn:aws:lambda:us-east-1:1:function:fn", r, now)
	if err != nil {
		t.Fatal(err)
	}
	base := filepath.Join(dir, "awsctl-invoke-arn_aws_lambda_us-east-1_1_function_fn-20270102-030405")
	if len(paths) != 2 || paths[0] != base+".json" || paths[1] != base+".log" {
		t.Fatalf("paths = %v", paths)
	}
	js, _ := os.ReadFile(paths[0])
	if string(js) != "{\n  \"a\": [\n    true\n  ],\n  \"b\": 1\n}\n" {
		t.Fatalf("payload file:\n%s", js)
	}
	logs, _ := os.ReadFile(paths[1])
	if string(logs) != "START RequestId: abc\nEND" {
		t.Fatalf("log file: %q", logs)
	}

	// Non-JSON payload and no log tail: one raw file.
	paths, err = saveResponse(dir, "fn2", &awsx.InvokeResult{Payload: []byte("plain text")}, now)
	if err != nil || len(paths) != 1 {
		t.Fatalf("paths=%v err=%v", paths, err)
	}
	if b, _ := os.ReadFile(paths[0]); string(b) != "plain text\n" {
		t.Fatalf("raw payload: %q", b)
	}
}

func TestSaveKeyOnlyFromResponsePane(t *testing.T) {
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	t.Setenv("HOME", t.TempDir())
	m := NewInvoke(nil, "fn")
	m.SetSize(100, 30)
	m.editor.SetValue("")
	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("s")})
	if m.editor.Value() != "s" || m.flash != "" {
		t.Fatalf("in the editor 's' is text: editor=%q flash=%q", m.editor.Value(), m.flash)
	}
	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyTab})
	m, cmd := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("s")})
	if cmd != nil || !strings.Contains(m.flash, "nothing to save") {
		t.Fatalf("no result yet: flash=%q", m.flash)
	}
	m.lastResult = &awsx.InvokeResult{Payload: []byte(`{}`)}
	if _, cmd = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("s")}); cmd == nil {
		t.Fatal("s on the response pane should save")
	}
	m, _ = m.Update(savedMsg{paths: []string{"/d/x.json", "/d/x.log"}})
	if v := ansi.Strip(m.View()); !strings.Contains(v, "saved /d/x.json (+ .log)") {
		t.Fatalf("flash not shown:\n%s", v)
	}
}
