package lambda

import (
	"strings"
	"testing"

	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
)

func TestErrLineWraps(t *testing.T) {
	msg := "operation error ECS: ListClusters, https response error StatusCode: 501, " +
		"RequestID: abc, api error InternalFailure: not implemented TAIL"
	out := errLine(msg, 40)
	if w := lipgloss.Width(out); w > 40 {
		t.Fatalf("width %d > 40:\n%s", w, out)
	}
	if lipgloss.Height(out) < 3 {
		t.Fatalf("expected wrapping onto several lines:\n%s", out)
	}
	flat := strings.Join(strings.Fields(ansi.Strip(out)), "")
	if !strings.Contains(flat, strings.Join(strings.Fields("error: "+msg), "")) {
		t.Fatalf("text lost while wrapping:\n%s", out)
	}
	if got := ansi.Strip(errLine("x", 0)); got != "error: x" {
		t.Fatalf("width 0 should not wrap or pad: %q", got)
	}
}
