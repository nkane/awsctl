package dynamo

import (
	"bufio"
	"context"
	"encoding/base64"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/charmbracelet/bubbles/key"
	"github.com/charmbracelet/bubbles/spinner"
	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	ddbtypes "github.com/aws/aws-sdk-go-v2/service/dynamodb/types"
	awsx "github.com/nkane/awsctl/internal/aws"
	"github.com/nkane/awsctl/internal/ui/core"
)

// Export (#6): write the full result set of a scan, query or PartiQL
// SELECT to CSV or NDJSON. The export re-runs the source from the first page
// and streams page by page, so memory stays at one page regardless of size.

// exportPageSize is the Limit requested per page while exporting.
const exportPageSize = 500

// exportTimeout bounds a whole export run.
const exportTimeout = 30 * time.Minute

// fetchFn returns one page of items for the opaque token (nil = first page)
// and the token for the next page (nil = done).
type fetchFn func(ctx context.Context, token any) ([]map[string]ddbtypes.AttributeValue, any, error)

// exportSource describes what to export.
type exportSource struct {
	name  string   // used in the default file name (table, or "partiql")
	cols  []string // on-screen column order; CSV leads with these
	fetch fetchFn
}

type exportFormat int

const (
	formatCSV exportFormat = iota
	formatNDJSON
)

func (f exportFormat) ext() string {
	if f == formatNDJSON {
		return "ndjson"
	}
	return "csv"
}

func (f exportFormat) label() string {
	if f == formatNDJSON {
		return "NDJSON"
	}
	return "CSV"
}

// exportDoneMsg reports the outcome of an export run.
type exportDoneMsg struct {
	path string
	rows int
	err  error
}

// runExport pages through src and writes every item to path.
func runExport(ctx context.Context, src exportSource, format exportFormat, path string) (int, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return 0, err
	}
	f, err := os.Create(path)
	if err != nil {
		return 0, err
	}
	var rows int
	switch format {
	case formatNDJSON:
		rows, err = exportNDJSON(ctx, src, f)
	default:
		rows, err = exportCSV(ctx, src, f, filepath.Dir(path))
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		_ = os.Remove(path) // don't leave a half-written export behind
		return rows, err
	}
	return rows, nil
}

// eachPage drives fetch until the token runs out, calling fn per item.
func eachPage(ctx context.Context, fetch fetchFn, fn func(map[string]ddbtypes.AttributeValue) error) error {
	var token any
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		items, next, err := fetch(ctx, token)
		if err != nil {
			return err
		}
		for _, it := range items {
			if err := fn(it); err != nil {
				return err
			}
		}
		if next == nil {
			return nil
		}
		token = next
	}
}

func exportNDJSON(ctx context.Context, src exportSource, w io.Writer) (int, error) {
	bw := bufio.NewWriter(w)
	enc := json.NewEncoder(bw)
	enc.SetEscapeHTML(false)
	rows := 0
	err := eachPage(ctx, src.fetch, func(it map[string]ddbtypes.AttributeValue) error {
		rows++
		return enc.Encode(exportItem(it))
	})
	if err != nil {
		return rows, err
	}
	return rows, bw.Flush()
}

// exportCSV needs every column before it can write the header, so the first
// pass spools items as NDJSON to a temp file (next to the destination) while
// collecting column names, and the second pass converts line by line.
func exportCSV(ctx context.Context, src exportSource, w io.Writer, tmpDir string) (int, error) {
	tmp, err := os.CreateTemp(tmpDir, ".awsctl-export-*.ndjson")
	if err != nil {
		return 0, err
	}
	defer func() {
		_ = tmp.Close()
		_ = os.Remove(tmp.Name())
	}()

	seen := map[string]bool{}
	for _, c := range src.cols {
		seen[c] = true
	}
	var extra []string
	bw := bufio.NewWriter(tmp)
	enc := json.NewEncoder(bw)
	rows := 0
	err = eachPage(ctx, src.fetch, func(it map[string]ddbtypes.AttributeValue) error {
		for k := range it {
			if !seen[k] {
				seen[k] = true
				extra = append(extra, k)
			}
		}
		rows++
		return enc.Encode(exportItem(it))
	})
	if err != nil {
		return rows, err
	}
	if err := bw.Flush(); err != nil {
		return rows, err
	}
	sort.Strings(extra)
	cols := append(append([]string{}, src.cols...), extra...)

	if _, err := tmp.Seek(0, io.SeekStart); err != nil {
		return rows, err
	}
	cw := csv.NewWriter(w)
	if err := cw.Write(cols); err != nil {
		return rows, err
	}
	dec := json.NewDecoder(bufio.NewReader(tmp))
	dec.UseNumber()
	record := make([]string, len(cols))
	for {
		var it map[string]any
		if err := dec.Decode(&it); errors.Is(err, io.EOF) {
			break
		} else if err != nil {
			return rows, err
		}
		for i, c := range cols {
			record[i] = csvCell(it[c])
		}
		if err := cw.Write(record); err != nil {
			return rows, err
		}
	}
	cw.Flush()
	return rows, cw.Error()
}

// exportItem converts an item to plain JSON-able values without losing
// information: numbers stay exact (json.Number), binary becomes base64.
func exportItem(it map[string]ddbtypes.AttributeValue) map[string]any {
	out := make(map[string]any, len(it))
	for k, v := range it {
		out[k] = exportValue(v)
	}
	return out
}

func exportValue(v ddbtypes.AttributeValue) any {
	switch x := v.(type) {
	case *ddbtypes.AttributeValueMemberS:
		return x.Value
	case *ddbtypes.AttributeValueMemberN:
		return json.Number(x.Value)
	case *ddbtypes.AttributeValueMemberBOOL:
		return x.Value
	case *ddbtypes.AttributeValueMemberNULL:
		return nil
	case *ddbtypes.AttributeValueMemberB:
		return base64.StdEncoding.EncodeToString(x.Value)
	case *ddbtypes.AttributeValueMemberSS:
		return x.Value
	case *ddbtypes.AttributeValueMemberNS:
		out := make([]json.Number, len(x.Value))
		for i, n := range x.Value {
			out[i] = json.Number(n)
		}
		return out
	case *ddbtypes.AttributeValueMemberBS:
		out := make([]string, len(x.Value))
		for i, b := range x.Value {
			out[i] = base64.StdEncoding.EncodeToString(b)
		}
		return out
	case *ddbtypes.AttributeValueMemberL:
		out := make([]any, len(x.Value))
		for i, e := range x.Value {
			out[i] = exportValue(e)
		}
		return out
	case *ddbtypes.AttributeValueMemberM:
		return exportItem(x.Value)
	}
	return nil
}

// csvCell renders a decoded JSON value as one CSV field: scalars as-is,
// missing/null as empty, lists and maps as compact JSON.
func csvCell(v any) string {
	switch x := v.(type) {
	case nil:
		return ""
	case string:
		return x
	case json.Number:
		return x.String()
	case bool:
		if x {
			return "true"
		}
		return "false"
	}
	b, err := json.Marshal(v)
	if err != nil {
		return fmt.Sprint(v)
	}
	return string(b)
}

// defaultExportPath is ~/Downloads/awsctl-<name>-<ts>.<ext>, or the current
// directory when there is no Downloads folder.
func defaultExportPath(name string, f exportFormat, now time.Time) string {
	dir := "."
	if home, err := os.UserHomeDir(); err == nil {
		if st, err := os.Stat(filepath.Join(home, "Downloads")); err == nil && st.IsDir() {
			dir = filepath.Join(home, "Downloads")
		}
	}
	safe := strings.NewReplacer("/", "_", ":", "_", " ", "_").Replace(name)
	return filepath.Join(dir, fmt.Sprintf("awsctl-%s-%s.%s", safe, now.Format("20060102-150405"), f.ext()))
}

// expandHome turns a leading ~/ into the home directory.
func expandHome(p string) string {
	if p == "~" || strings.HasPrefix(p, "~/") {
		if home, err := os.UserHomeDir(); err == nil {
			return filepath.Join(home, strings.TrimPrefix(p, "~"))
		}
	}
	return p
}

// ---- export screen ---------------------------------------------------------

type exportScreen struct {
	src     exportSource
	format  exportFormat
	path    textinput.Model
	edited  bool // user changed the path; stop following the format's extension
	spinner spinner.Model
	running bool
	status  string
	err     string
	width   int
}

func newExportScreen(src exportSource) *exportScreen {
	ti := textinput.New()
	ti.Prompt = ""
	ti.CharLimit = 0
	ti.SetValue(defaultExportPath(src.name, formatCSV, time.Now()))
	ti.Focus()
	sp := spinner.New()
	sp.Spinner = spinner.Dot
	return &exportScreen{src: src, path: ti, spinner: sp}
}

func (s *exportScreen) Init() tea.Cmd { return textinput.Blink }

func (s *exportScreen) Update(msg tea.Msg) (core.Screen, tea.Cmd) {
	switch msg := msg.(type) {
	case exportDoneMsg:
		s.running = false
		if msg.err != nil {
			s.err = fmt.Sprintf("export failed after %d rows: %v", msg.rows, msg.err)
			return s, nil
		}
		s.err = ""
		s.status = fmt.Sprintf("✓ wrote %d rows to %s", msg.rows, msg.path)
		return s, nil
	case spinner.TickMsg:
		if !s.running {
			return s, nil
		}
		var cmd tea.Cmd
		s.spinner, cmd = s.spinner.Update(msg)
		return s, cmd
	case tea.KeyMsg:
		if s.running {
			return s, nil
		}
		switch msg.String() {
		case "tab":
			s.format = 1 - s.format
			if !s.edited {
				s.path.SetValue(defaultExportPath(s.src.name, s.format, time.Now()))
				s.path.CursorEnd()
			}
			return s, nil
		case "enter":
			path := expandHome(strings.TrimSpace(s.path.Value()))
			if path == "" {
				s.err = "enter a file path"
				return s, nil
			}
			s.running, s.err, s.status = true, "", ""
			src, format := s.src, s.format
			return s, tea.Batch(s.spinner.Tick, func() tea.Msg {
				ctx, cancel := context.WithTimeout(context.Background(), exportTimeout)
				defer cancel()
				rows, err := runExport(ctx, src, format, path)
				return exportDoneMsg{path: path, rows: rows, err: err}
			})
		}
		before := s.path.Value()
		var cmd tea.Cmd
		s.path, cmd = s.path.Update(msg)
		if s.path.Value() != before {
			s.edited = true
		}
		return s, cmd
	}
	var cmd tea.Cmd
	s.path, cmd = s.path.Update(msg)
	return s, cmd
}

func (s *exportScreen) View() string {
	title := lipgloss.NewStyle().Bold(true).Render("Export · "+s.src.name) + "  " +
		faint("(tab format · enter export · esc back)")
	fmtLine := faint("format ") + lipgloss.NewStyle().Bold(true).Render(s.format.label()) +
		faint("   (re-runs the query from the first page and writes every row)")
	body := title + "\n\n" + fmtLine + "\n\n" + faint("path") + "\n" + s.path.View() + "\n\n"
	switch {
	case s.running:
		body += s.spinner.View() + " exporting…"
	case s.err != "":
		body += errLine(s.err, s.width)
	case s.status != "":
		body += lipgloss.NewStyle().Foreground(lipgloss.Color("42")).Render(s.status)
	}
	return body
}

func (s *exportScreen) Title() string { return "export" }
func (s *exportScreen) KeyHints() []key.Binding {
	return []key.Binding{core.Hint("tab", "format"), core.Hint("enter", "export"), core.Hint("esc", "back")}
}
func (s *exportScreen) SetSize(w, h int) {
	s.width = w
	s.path.Width = w - 2
}

// CapturesInput: the path field owns every key (esc still pops).
func (s *exportScreen) CapturesInput() bool { return true }

// ---- sources ---------------------------------------------------------------

// itemColumns is the scan/query column order: key attributes first, then
// every other attribute seen in the loaded rows, sorted (the order scan rows
// list their attributes in).
func itemColumns(items []map[string]ddbtypes.AttributeValue, keys []string) []string {
	seen := map[string]bool{}
	var cols, rest []string
	for _, k := range keys {
		if k != "" && !seen[k] {
			seen[k] = true
			cols = append(cols, k)
		}
	}
	for _, it := range items {
		for k := range it {
			if !seen[k] {
				seen[k] = true
				rest = append(rest, k)
			}
		}
	}
	sort.Strings(rest)
	return append(cols, rest...)
}

func scanFetch(client *awsx.DynamoClient, table string) fetchFn {
	return func(ctx context.Context, token any) ([]map[string]ddbtypes.AttributeValue, any, error) {
		if client == nil {
			return nil, nil, errors.New("aws config not loaded yet")
		}
		in := awsx.ScanInput{Table: table, Limit: exportPageSize}
		if lek, ok := token.(map[string]ddbtypes.AttributeValue); ok {
			in.ExclusiveStartKey = lek
		}
		res, err := client.Scan(ctx, in)
		if err != nil {
			return nil, nil, err
		}
		if len(res.LastEvaluatedKey) == 0 {
			return res.Items, nil, nil
		}
		return res.Items, res.LastEvaluatedKey, nil
	}
}

func queryFetch(client *awsx.DynamoClient, in awsx.QueryInput, names map[string]string) fetchFn {
	in.Limit = exportPageSize
	return func(ctx context.Context, token any) ([]map[string]ddbtypes.AttributeValue, any, error) {
		if client == nil {
			return nil, nil, errors.New("aws config not loaded yet")
		}
		q := in
		q.ExclusiveStartKey = nil
		if lek, ok := token.(map[string]ddbtypes.AttributeValue); ok {
			q.ExclusiveStartKey = lek
		}
		res, err := client.QueryWithNames(ctx, q, names)
		if err != nil {
			return nil, nil, err
		}
		if len(res.LastEvaluatedKey) == 0 {
			return res.Items, nil, nil
		}
		return res.Items, res.LastEvaluatedKey, nil
	}
}

func partiqlFetch(client *awsx.DynamoClient, stmt string) fetchFn {
	return func(ctx context.Context, token any) ([]map[string]ddbtypes.AttributeValue, any, error) {
		if client == nil {
			return nil, nil, errors.New("aws config not loaded yet")
		}
		next, _ := token.(string)
		page, err := client.PartiQLSelect(ctx, stmt, next, exportPageSize)
		if err != nil {
			return nil, nil, err
		}
		if page.NextToken == "" {
			return page.Items, nil, nil
		}
		return page.Items, page.NextToken, nil
	}
}
