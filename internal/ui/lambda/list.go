// Package lambda renders the Lambda function list and detail screens.
package lambda

import (
	"context"
	"fmt"
	"io"
	"time"

	"github.com/charmbracelet/bubbles/list"
	"github.com/charmbracelet/bubbles/spinner"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	awsx "github.com/nkane/awsctl/internal/aws"
	"github.com/nkane/awsctl/internal/ui/core"
)

// fnItem adapts a FunctionSummary to bubbles/list.Item.
type fnItem struct {
	s awsx.FunctionSummary
	// restStyle, when set, colours the text after the state badge. The badge
	// ends in an SGR reset that would otherwise strip the delegate's own
	// description colour from the rest of the line (see stateDelegate).
	restStyle *lipgloss.Style
}

func (i fnItem) FilterValue() string { return i.s.Name }
func (i fnItem) Title() string       { return i.s.Name }
func (i fnItem) Description() string {
	rt := i.s.Runtime
	if rt == "" {
		rt = "-"
	}
	desc := fmt.Sprintf("%s · %dMB · %ds · %s", rt, i.s.Memory, i.s.Timeout, i.s.Handler)
	b := stateBadge(i.s.State)
	if b == "" {
		return desc
	}
	if i.restStyle != nil {
		desc = i.restStyle.Render(desc)
	}
	return b + " " + desc
}

// stateDelegate wraps the default delegate so the text after a coloured
// state badge keeps the normal / selected / dimmed description colour.
type stateDelegate struct{ list.DefaultDelegate }

func (d stateDelegate) Render(w io.Writer, m list.Model, index int, item list.Item) {
	fi, ok := item.(fnItem)
	if !ok || fi.s.State == "" {
		d.DefaultDelegate.Render(w, m, index, item)
		return
	}
	src := d.Styles.NormalDesc
	switch {
	case m.FilterState() == list.Filtering && m.FilterValue() == "":
		src = d.Styles.DimmedDesc
	case index == m.Index() && m.FilterState() != list.Filtering:
		src = d.Styles.SelectedDesc
	}
	rest := lipgloss.NewStyle().Foreground(src.GetForeground())
	fi.restStyle = &rest
	d.DefaultDelegate.Render(w, m, index, fi)
}

// stateBadge renders a colour-coded lifecycle state, or "" while unknown.
func stateBadge(state string) string {
	if state == "" {
		return ""
	}
	st, ok := stateStyles[state]
	if !ok {
		st = faintSty
	}
	return st.Render(state)
}

var stateStyles = map[string]lipgloss.Style{
	"Active":   lipgloss.NewStyle().Foreground(lipgloss.Color("42")),
	"Pending":  lipgloss.NewStyle().Foreground(lipgloss.Color("214")),
	"Failed":   lipgloss.NewStyle().Foreground(lipgloss.Color("203")).Bold(true),
	"Inactive": lipgloss.NewStyle().Foreground(lipgloss.Color("244")),
}

// statesMsg carries lifecycle states fetched after the list loads (#16).
// err is the first per-function failure; states holds every success.
type statesMsg struct {
	states map[string]string
	err    error
}

// statesCmd fetches State for the named functions in the background.
func statesCmd(client *awsx.LambdaClient, names []string) tea.Cmd {
	if client == nil || len(names) == 0 {
		return nil
	}
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		states, err := client.FunctionStates(ctx, names)
		return statesMsg{states: states, err: err}
	}
}

// loadedMsg carries fetched function summaries, or an error.
type loadedMsg struct {
	fns []awsx.FunctionSummary
	err error
}

// LoadCmd kicks off a background ListFunctions call.
func LoadCmd(client *awsx.LambdaClient) tea.Cmd {
	return func() tea.Msg {
		if client == nil {
			return loadedMsg{err: fmt.Errorf("aws config not loaded yet")}
		}
		ctx, cancel := context.WithTimeout(context.Background(), 30_000_000_000) // 30s
		defer cancel()
		fns, err := client.ListFunctions(ctx)
		return loadedMsg{fns: fns, err: err}
	}
}

// ListModel is the Lambda list screen.
type ListModel struct {
	client  *awsx.LambdaClient
	list    list.Model
	spinner spinner.Model
	loading bool
	err     string
	width   int
	height  int
	loaded  bool
}

// NewList constructs an empty list model. Call SetClient + Refresh once an
// AWS config has been resolved by the root app.
func NewList() ListModel {
	d := stateDelegate{list.NewDefaultDelegate()}
	l := list.New(nil, d, 0, 0)
	l.Title = "Lambda Functions"
	l.SetShowStatusBar(true)
	l.SetFilteringEnabled(true)
	l.SetShowHelp(true)

	sp := spinner.New()
	sp.Spinner = spinner.Dot

	return ListModel{list: l, spinner: sp}
}

// SetClient swaps in the AWS client (called when AWS config loads / changes).
func (m *ListModel) SetClient(c *awsx.LambdaClient) { m.client = c }

// Refresh triggers a fresh ListFunctions call.
func (m *ListModel) Refresh() tea.Cmd {
	m.loading = true
	m.err = ""
	return tea.Batch(m.spinner.Tick, LoadCmd(m.client))
}

// SetSize sets the visible dimensions for the inner list.
func (m *ListModel) SetSize(w, h int) {
	m.width, m.height = w, h
	m.list.SetSize(w, h)
}

// Selected returns the currently highlighted function summary, or zero value.
func (m ListModel) Selected() awsx.FunctionSummary {
	if it, ok := m.list.SelectedItem().(fnItem); ok {
		return it.s
	}
	return awsx.FunctionSummary{}
}

// Loaded reports whether the first fetch has completed.
func (m ListModel) Loaded() bool { return m.loaded }

// IsFiltering reports whether the inner list is currently in filter-input
// mode. Used by the root model to suppress global keybindings (like 'q').
func (m ListModel) IsFiltering() bool {
	return m.list.SettingFilter() || m.list.FilterState() == list.Filtering
}

// Update implements tea.Model conventions but returns the concrete type so the
// root model can keep its zero-allocation message routing.
func (m ListModel) Update(msg tea.Msg) (ListModel, tea.Cmd) {
	switch msg := msg.(type) {
	case loadedMsg:
		m.loading = false
		m.loaded = true
		if msg.err != nil {
			m.err = msg.err.Error()
			return m, nil
		}
		items := make([]list.Item, 0, len(msg.fns))
		var unknown []string
		for _, fn := range msg.fns {
			items = append(items, fnItem{s: fn})
			if fn.State == "" {
				unknown = append(unknown, fn.Name)
			}
		}
		cmd := m.list.SetItems(items)
		return m, tea.Batch(cmd, statesCmd(m.client, unknown))

	case statesMsg:
		// Badges are best-effort: apply whatever came back and leave the rest
		// blank. A partial failure (throttling, a deleted function) is not worth
		// replacing the whole list with an error screen.
		return m, m.applyStates(msg.states)

	case deleteDoneMsg:
		// A gated delete completed (#35). Refresh the list on success so the
		// removed function disappears; surface the error otherwise.
		if msg.err != nil {
			m.err = msg.err.Error()
			return m, nil
		}
		return m, m.Refresh()

	case spinner.TickMsg:
		if !m.loading {
			return m, nil
		}
		var cmd tea.Cmd
		m.spinner, cmd = m.spinner.Update(msg)
		return m, cmd

	case tea.KeyMsg:
		// 'r' refreshes regardless of filter focus state.
		if msg.String() == "r" && !m.list.SettingFilter() {
			return m, m.Refresh()
		}
		// 'D' deletes the highlighted function, gated behind the confirm modal
		// (#35). Suppressed while the filter input owns keys.
		if msg.String() == "D" && !m.list.SettingFilter() {
			sel := m.Selected()
			if sel.Name == "" {
				return m, nil
			}
			body := "Permanently delete " + sel.Name + "? This removes all versions and aliases."
			return m, core.ConfirmRequest("Delete function", body,
				"lambda.delete", sel.Name, deleteFunctionCmd(m.client, sel.Name))
		}
	}
	var cmd tea.Cmd
	m.list, cmd = m.list.Update(msg)
	return m, cmd
}

// applyStates merges fetched states into the current items by function name.
func (m *ListModel) applyStates(states map[string]string) tea.Cmd {
	if len(states) == 0 {
		return nil
	}
	var cmds []tea.Cmd
	for idx, it := range m.list.Items() {
		fi, ok := it.(fnItem)
		if !ok {
			continue
		}
		if st, ok := states[fi.s.Name]; ok && st != fi.s.State {
			fi.s.State = st
			cmds = append(cmds, m.list.SetItem(idx, fi))
		}
	}
	return tea.Batch(cmds...)
}

// View renders the list (or a status line while loading / on error).
func (m ListModel) View() string {
	if m.client == nil {
		return faint("waiting for AWS config…")
	}
	if m.loading && !m.loaded {
		return fmt.Sprintf("%s loading lambdas…", m.spinner.View())
	}
	if m.err != "" {
		return errLine(m.err, m.width) + "\n\n" + faint("press r to retry")
	}
	if m.loaded && len(m.list.Items()) == 0 {
		return faint("no Lambda functions found in this region.\npress r to refresh")
	}
	return m.list.View()
}

var (
	errStyle = lipgloss.NewStyle().Foreground(lipgloss.Color("203")).Bold(true)
	faintSty = lipgloss.NewStyle().Foreground(lipgloss.Color("241"))
)

func faint(s string) string { return faintSty.Render(s) }

// errLine renders "error: msg" word-wrapped to width so long SDK errors stay
// readable instead of being clipped by the body (#93). width <= 0 disables
// wrapping.
func errLine(msg string, width int) string {
	st := errStyle
	if width > 0 {
		st = st.Width(width)
	}
	return st.Render("error: " + msg)
}
