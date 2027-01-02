package dynamo

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/charmbracelet/bubbles/key"
	"github.com/charmbracelet/bubbles/spinner"
	"github.com/charmbracelet/bubbles/textarea"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"

	ddbtypes "github.com/aws/aws-sdk-go-v2/service/dynamodb/types"
	awsx "github.com/nkane/awsctl/internal/aws"
	"github.com/nkane/awsctl/internal/ui/core"
)

// PartiQL read editor (#5): a multi-line SELECT editor with a paginated
// result table. Writes stay on the scan screen's W editor, behind --unsafe
// and the confirm modal.

const partiqlPageSize = 50

// errNotSelect is shown when the statement is not a single SELECT.
const errNotSelect = "only a single SELECT runs here; use W on a scan screen for INSERT/UPDATE/DELETE (needs --unsafe)"

// partiqlPageMsg carries one page of results for the statement that was run.
type partiqlPageMsg struct {
	seq  int // run sequence, to drop results from a superseded run
	page *awsx.PartiQLPage
	err  error
}

func partiqlPageCmd(client *awsx.DynamoClient, seq int, stmt, next string) tea.Cmd {
	return func() tea.Msg {
		if client == nil {
			return partiqlPageMsg{seq: seq, err: fmt.Errorf("aws config not loaded yet")}
		}
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		page, err := client.PartiQLSelect(ctx, stmt, next, partiqlPageSize)
		return partiqlPageMsg{seq: seq, page: page, err: err}
	}
}

// PartiQLModel is the PartiQL SELECT editor + result table.
type PartiQLModel struct {
	client  *awsx.DynamoClient
	profile string // last query is remembered per profile
	table   string // table the screen was opened for ("" from an empty list)

	ta      textarea.Model
	editing bool // true: editor has focus; false: results have focus
	spinner spinner.Model
	loading bool
	err     string

	seq     int    // incremented on every fresh run
	stmt    string // statement that produced the current results
	next    string // NextToken for the following page
	items   []map[string]ddbtypes.AttributeValue
	cols    []string
	cursor  int
	offset  int // first visible result row
	pages   int
	width   int
	height  int
	visRows int
}

// NewPartiQL builds the editor. The statement is seeded from the profile's
// last query, or a SELECT over table when there is none.
func NewPartiQL(client *awsx.DynamoClient, profile, table string) PartiQLModel {
	ta := textarea.New()
	ta.Placeholder = `SELECT * FROM "table" WHERE pk = 'value'`
	ta.ShowLineNumbers = false
	ta.CharLimit = 0
	ta.SetHeight(4)
	seed := loadLastPartiQL(profile)
	if seed == "" && table != "" {
		seed = fmt.Sprintf("SELECT * FROM %q", table)
	}
	ta.SetValue(seed)
	ta.Focus()
	sp := spinner.New()
	sp.Spinner = spinner.Dot
	return PartiQLModel{client: client, profile: profile, table: table, ta: ta, editing: true, spinner: sp}
}

// Init starts the cursor blink.
func (m PartiQLModel) Init() tea.Cmd { return textarea.Blink }

// Editing reports whether the editor owns keyboard input.
func (m PartiQLModel) Editing() bool { return m.editing }

// SetSize lays out editor (4 lines) + results.
func (m *PartiQLModel) SetSize(w, h int) {
	m.width, m.height = w, h
	m.ta.SetWidth(w - 2)
	// title, editor (4 + border-less), blank, header row, footer, error slack
	m.visRows = h - 4 - 6
	if m.visRows < 3 {
		m.visRows = 3
	}
	m.clampOffset()
}

// Columns returns the result columns in on-screen order.
func (m PartiQLModel) Columns() []string { return m.cols }

// Items returns every result row fetched so far.
func (m PartiQLModel) Items() []map[string]ddbtypes.AttributeValue { return m.items }

// Table is the table the screen was opened for.
func (m PartiQLModel) Table() string { return m.table }

// Selected returns the highlighted result row, or nil.
func (m PartiQLModel) Selected() map[string]ddbtypes.AttributeValue {
	if m.editing || m.cursor < 0 || m.cursor >= len(m.items) {
		return nil
	}
	return m.items[m.cursor]
}

// run validates and starts a fresh query.
func (m *PartiQLModel) run() tea.Cmd {
	stmt := strings.TrimSpace(m.ta.Value())
	if stmt == "" {
		m.err = "enter a SELECT statement"
		return nil
	}
	if !awsx.IsReadOnlyPartiQL(stmt) {
		m.err = errNotSelect
		return nil
	}
	m.err = ""
	m.seq++
	m.stmt = stmt
	m.next = ""
	m.items = nil
	m.cols = nil
	m.cursor, m.offset, m.pages = 0, 0, 0
	m.loading = true
	saveLastPartiQL(m.profile, stmt)
	return tea.Batch(m.spinner.Tick, partiqlPageCmd(m.client, m.seq, stmt, ""))
}

// Update handles results, spinner ticks and keys.
func (m PartiQLModel) Update(msg tea.Msg) (PartiQLModel, tea.Cmd) {
	switch msg := msg.(type) {
	case partiqlPageMsg:
		if msg.seq != m.seq {
			return m, nil
		}
		m.loading = false
		if msg.err != nil {
			m.err = msg.err.Error()
			return m, nil
		}
		m.pages++
		m.next = msg.page.NextToken
		m.items = append(m.items, msg.page.Items...)
		m.cols = resultColumns(m.items)
		if m.pages == 1 && len(m.items) > 0 {
			// First results: hand focus to the table so j/k/enter work at once.
			m.editing = false
			m.ta.Blur()
		}
		return m, nil

	case spinner.TickMsg:
		if !m.loading {
			return m, nil
		}
		var cmd tea.Cmd
		m.spinner, cmd = m.spinner.Update(msg)
		return m, cmd

	case tea.KeyMsg:
		switch msg.String() {
		case "ctrl+r":
			return m, m.run()
		case "tab":
			m.editing = !m.editing
			if m.editing {
				return m, m.ta.Focus()
			}
			m.ta.Blur()
			return m, nil
		}
		if m.editing {
			var cmd tea.Cmd
			m.ta, cmd = m.ta.Update(msg)
			return m, cmd
		}
		switch msg.String() {
		case "j", "down":
			if m.cursor < len(m.items)-1 {
				m.cursor++
			}
		case "k", "up":
			if m.cursor > 0 {
				m.cursor--
			}
		case "g":
			m.cursor = 0
		case "G":
			if len(m.items) > 0 {
				m.cursor = len(m.items) - 1
			}
		case "e":
			if m.stmt != "" {
				return m, core.Push(newExportScreen(exportSource{
					name:  exportName(m.table),
					cols:  m.cols,
					fetch: partiqlFetch(m.client, m.stmt),
				}))
			}
		case "n":
			if !m.loading && m.next != "" {
				m.loading = true
				return m, tea.Batch(m.spinner.Tick, partiqlPageCmd(m.client, m.seq, m.stmt, m.next))
			}
		}
		m.clampOffset()
		return m, nil
	}
	if m.editing {
		var cmd tea.Cmd
		m.ta, cmd = m.ta.Update(msg)
		return m, cmd
	}
	return m, nil
}

// exportName labels a PartiQL export file by table when known.
func exportName(table string) string {
	if table == "" {
		return "partiql"
	}
	return table + "-partiql"
}

// clampOffset keeps the cursor inside the visible window.
func (m *PartiQLModel) clampOffset() {
	if m.visRows <= 0 {
		return
	}
	if m.cursor < m.offset {
		m.offset = m.cursor
	}
	if m.cursor >= m.offset+m.visRows {
		m.offset = m.cursor - m.visRows + 1
	}
}

// View renders title, editor, results and a status footer.
func (m PartiQLModel) View() string {
	title := lipgloss.NewStyle().Bold(true).Render("PartiQL") + "  " +
		faint("read-only · ctrl+r run · tab switch focus")
	var b strings.Builder
	b.WriteString(title + "\n")
	b.WriteString(m.ta.View() + "\n")
	if m.err != "" {
		b.WriteString(errLine(m.err, m.width) + "\n")
	}

	switch {
	case m.loading && len(m.items) == 0:
		_, _ = fmt.Fprintf(&b, "%s running…", m.spinner.View())
		return b.String()
	case m.stmt == "":
		b.WriteString(faint("write a SELECT and press ctrl+r"))
		return b.String()
	case len(m.items) == 0:
		b.WriteString(faint("no rows"))
		return b.String()
	}

	b.WriteString(m.tableView() + "\n")

	more := "no more pages"
	if m.next != "" {
		more = "more available — press n"
	}
	loadHint := ""
	if m.loading {
		loadHint = " · " + m.spinner.View() + " loading"
	}
	b.WriteString(faint(fmt.Sprintf("page %d · rows %d · row %d · %s%s",
		m.pages, len(m.items), m.cursor+1, more, loadHint)))
	return b.String()
}

// tableView renders the visible window of rows as aligned columns.
func (m PartiQLModel) tableView() string {
	const maxCol = 32
	widths := make([]int, len(m.cols))
	for i, c := range m.cols {
		widths[i] = min(ansi.StringWidth(c), maxCol)
	}
	end := min(m.offset+m.visRows, len(m.items))
	cells := make([][]string, 0, end-m.offset)
	for _, it := range m.items[m.offset:end] {
		row := make([]string, len(m.cols))
		for i, c := range m.cols {
			v, ok := it[c]
			if !ok {
				row[i] = ""
				continue
			}
			row[i] = ansi.Truncate(oneLineAV(v), maxCol, "…")
			widths[i] = max(widths[i], ansi.StringWidth(row[i]))
		}
		cells = append(cells, row)
	}
	pad := func(s string, w int) string { return s + strings.Repeat(" ", max(w-ansi.StringWidth(s), 0)) }

	hdrSty := lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("245"))
	cursorSty := lipgloss.NewStyle().Foreground(lipgloss.Color("39")).Bold(true)

	var b strings.Builder
	hdr := make([]string, len(m.cols))
	for i, c := range m.cols {
		hdr[i] = pad(ansi.Truncate(c, maxCol, "…"), widths[i])
	}
	b.WriteString("  " + hdrSty.Render(strings.Join(hdr, "  ")))
	for r, row := range cells {
		for i := range row {
			row[i] = pad(row[i], widths[i])
		}
		line := strings.Join(row, "  ")
		marker := "  "
		if m.offset+r == m.cursor && !m.editing {
			marker = cursorSty.Render("▸ ")
			line = cursorSty.Render(line)
		}
		b.WriteString("\n" + marker + line)
	}
	return b.String()
}

// resultColumns orders columns by how many rows have them (most first), then
// by name, so keys present on every item lead and sparse attributes trail.
func resultColumns(items []map[string]ddbtypes.AttributeValue) []string {
	count := map[string]int{}
	for _, it := range items {
		for k := range it {
			count[k]++
		}
	}
	cols := make([]string, 0, len(count))
	for k := range count {
		cols = append(cols, k)
	}
	sort.Slice(cols, func(i, j int) bool {
		if count[cols[i]] != count[cols[j]] {
			return count[cols[i]] > count[cols[j]]
		}
		return cols[i] < cols[j]
	})
	return cols
}

// ---- last-query persistence ----------------------------------------------

func partiqlCachePath(profile string) string {
	dir, err := os.UserCacheDir()
	if err != nil {
		home, _ := os.UserHomeDir()
		dir = filepath.Join(home, ".cache")
	}
	if profile == "" {
		profile = "default"
	}
	safe := strings.NewReplacer("/", "_", ":", "_", "\\", "_").Replace(profile)
	return filepath.Join(dir, "awsctl", "partiql", safe+".sql")
}

func loadLastPartiQL(profile string) string {
	b, err := os.ReadFile(partiqlCachePath(profile))
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}

func saveLastPartiQL(profile, stmt string) {
	p := partiqlCachePath(profile)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return
	}
	_ = os.WriteFile(p, []byte(stmt+"\n"), 0o644)
}

// ---- screen adapter --------------------------------------------------------

type partiqlScreen struct{ m PartiQLModel }

// NewPartiQLScreen builds the PartiQL read editor screen.
func NewPartiQLScreen(cfg *awsx.Config, table string) core.Screen {
	if cfg == nil {
		return nil
	}
	return &partiqlScreen{m: NewPartiQL(awsx.NewDynamoClient(cfg), cfg.Profile, table)}
}

func (s *partiqlScreen) Init() tea.Cmd { return s.m.Init() }
func (s *partiqlScreen) Update(msg tea.Msg) (core.Screen, tea.Cmd) {
	nm, cmd := s.m.Update(msg)
	s.m = nm
	return s, cmd
}
func (s *partiqlScreen) View() string     { return s.m.View() }
func (s *partiqlScreen) SetSize(w, h int) { s.m.SetSize(w, h) }
func (s *partiqlScreen) Title() string    { return "partiql" }
func (s *partiqlScreen) KeyHints() []key.Binding {
	return []key.Binding{
		core.Hint("ctrl+r", "run"), core.Hint("tab", "switch focus"),
		core.Hint("enter", "open row"), core.Hint("n", "next page"), core.Hint("e", "export"),
	}
}

// CapturesInput: the editor owns every key while focused. esc still pops
// (the App checks esc before input capture).
func (s *partiqlScreen) CapturesInput() bool { return s.m.Editing() }

// Editing reports whether the editor has focus (drill keys are then text).
func (s *partiqlScreen) Editing() bool { return s.m.Editing() }

// OpenRow opens the highlighted row in the item viewer. The primary key is
// unknown here, so the item view can't refetch.
func (s *partiqlScreen) OpenRow() core.Screen {
	it := s.m.Selected()
	if it == nil {
		return nil
	}
	table := s.m.Table()
	if table == "" {
		table = "partiql"
	}
	return &itemScreen{m: NewItem(s.m.client, table, it, nil)}
}
