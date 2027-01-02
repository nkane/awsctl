package components

import (
	"strings"

	"github.com/charmbracelet/x/ansi"

	"github.com/charmbracelet/lipgloss"
)

// StatusBar renders the bottom status bar.
// It shows profile, region, mode (read or UNSAFE), and the last error if any.
type StatusBar struct {
	Profile string
	Region  string
	Unsafe  bool
	LastErr string
	Width   int
	Theme   StatusTheme
}

// StatusTheme is the subset of theme styles the status bar needs.
// Defined locally so this package has no import cycle on internal/ui.
type StatusTheme struct {
	Bar       lipgloss.Style
	Key       lipgloss.Style
	Val       lipgloss.Style
	UnsafeTag lipgloss.Style
	SafeTag   lipgloss.Style
	ErrorTag  lipgloss.Style
}

// View renders the status bar to a single line of width sb.Width.
func (sb StatusBar) View() string {
	mode := sb.Theme.SafeTag.Render("READ")
	if sb.Unsafe {
		mode = sb.Theme.UnsafeTag.Render("UNSAFE")
	}
	left := strings.Join([]string{
		mode,
		sb.Theme.Key.Render("profile:") + " " + sb.Theme.Val.Render(orDash(sb.Profile)),
		sb.Theme.Key.Render("region:") + " " + sb.Theme.Val.Render(orDash(sb.Region)),
	}, "  ")
	right := ""
	if sb.LastErr != "" {
		// Whatever the bar's padding/border leaves, minus one space of gap.
		avail := sb.Width - sb.Theme.Bar.GetHorizontalFrameSize() - lipgloss.Width(left) - 1
		right = sb.Theme.ErrorTag.Render(fitErr(sb.LastErr, avail))
	}
	gap := sb.Width - sb.Theme.Bar.GetHorizontalFrameSize() - lipgloss.Width(left) - lipgloss.Width(right)
	if gap < 1 {
		gap = 1
	}
	// Never wrap: on very narrow terminals cut the line rather than letting
	// the bar grow a second row and push the layout off by one.
	line := ansi.Truncate(left+strings.Repeat(" ", gap)+right, sb.Width-sb.Theme.Bar.GetHorizontalFrameSize(), "")
	return sb.Theme.Bar.Width(sb.Width).Render(line)
}

func orDash(s string) string {
	if s == "" {
		return "-"
	}
	return s
}

// fitErr renders "err: <msg>" in at most avail cells. When the message has
// to be cut it ends in "…" and, if there is room, points at the '!' modal.
func fitErr(msg string, avail int) string {
	const prefix, hint = "err: ", " (! for full)"
	msg = strings.Join(strings.Fields(msg), " ") // one line, no runs of spaces
	if ansi.StringWidth(prefix+msg) <= avail {
		return prefix + msg
	}
	if n := avail - len(prefix) - len(hint); n >= 10 {
		return prefix + ansi.Truncate(msg, n, "…") + hint
	}
	if n := avail - len(prefix); n >= 10 {
		return prefix + ansi.Truncate(msg, n, "…")
	}
	return "err (!)"
}
