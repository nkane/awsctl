package components

import (
	"strings"
	"testing"

	"github.com/charmbracelet/lipgloss"
)

func TestStatusBarStaysOneLine(t *testing.T) {
	long := strings.Repeat("AccessDeniedException: not authorized ", 10)
	for _, w := range []int{40, 80, 100, 200} {
		sb := StatusBar{Profile: "prod-admin", Region: "ap-southeast-2", LastErr: long, Width: w,
			Theme: StatusTheme{Bar: lipgloss.NewStyle().Padding(0, 1), SafeTag: lipgloss.NewStyle().Padding(0, 1)}}
		v := sb.View()
		if h := lipgloss.Height(v); h != 1 {
			t.Errorf("width %d: status bar is %d lines:\n%s", w, h, v)
		}
		if got := lipgloss.Width(v); got != w {
			t.Errorf("width %d: rendered width %d", w, got)
		}
	}
}

func TestFitErr(t *testing.T) {
	if got := fitErr("short", 40); got != "err: short" {
		t.Errorf("fits: %q", got)
	}
	if got := fitErr("line one\n  line two", 40); got != "err: line one line two" {
		t.Errorf("newlines should collapse: %q", got)
	}
	got := fitErr(strings.Repeat("x", 100), 40)
	if !strings.HasSuffix(got, "… (! for full)") || lipgloss.Width(got) > 40 {
		t.Errorf("truncated with hint: %q (width %d)", got, lipgloss.Width(got))
	}
	got = fitErr(strings.Repeat("x", 100), 20)
	if strings.Contains(got, "(!") || lipgloss.Width(got) > 20 || !strings.HasSuffix(got, "…") {
		t.Errorf("narrow drops hint: %q", got)
	}
	if got := fitErr(strings.Repeat("x", 100), 8); got != "err (!)" {
		t.Errorf("tiny: %q", got)
	}
}
