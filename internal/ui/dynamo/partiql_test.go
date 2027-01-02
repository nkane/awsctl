package dynamo

import (
	"strings"
	"testing"

	ddbtypes "github.com/aws/aws-sdk-go-v2/service/dynamodb/types"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"

	awsx "github.com/nkane/awsctl/internal/aws"
)

func sv(v string) ddbtypes.AttributeValue { return &ddbtypes.AttributeValueMemberS{Value: v} }

func pkey(k string) tea.KeyMsg {
	switch k {
	case "tab":
		return tea.KeyMsg{Type: tea.KeyTab}
	case "ctrl+r":
		return tea.KeyMsg{Type: tea.KeyCtrlR}
	}
	return tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(k)}
}

func newTestPartiQL(t *testing.T, table string) PartiQLModel {
	t.Helper()
	t.Setenv("XDG_CACHE_HOME", t.TempDir()) // isolate last-query persistence (Linux)
	t.Setenv("HOME", t.TempDir())           // and macOS (~/Library/Caches)
	m := NewPartiQL(nil, "test", table)
	m.SetSize(100, 30)
	return m
}

func TestPartiQLSeedsSelectForTable(t *testing.T) {
	m := newTestPartiQL(t, "demo-users")
	if got := m.ta.Value(); got != `SELECT * FROM "demo-users"` {
		t.Fatalf("seed = %q", got)
	}
}

func TestPartiQLRejectsWrites(t *testing.T) {
	m := newTestPartiQL(t, "")
	m.ta.SetValue(`DELETE FROM "demo-users" WHERE userId = 'u1'`)
	m, cmd := m.Update(pkey("ctrl+r"))
	if cmd != nil {
		t.Fatal("a write statement must not be sent")
	}
	if m.err != errNotSelect {
		t.Fatalf("err = %q", m.err)
	}
	if v := ansi.Strip(m.View()); !strings.Contains(strings.Join(strings.Fields(v), " "), "only a single SELECT runs here") {
		t.Fatalf("view should explain the rejection:\n%s", v)
	}
}

func TestPartiQLResultsPagingAndFocus(t *testing.T) {
	m := newTestPartiQL(t, "demo-users")
	m, cmd := m.Update(pkey("ctrl+r"))
	if cmd == nil || !m.loading || m.seq != 1 {
		t.Fatalf("run should start loading: cmd=%v loading=%v seq=%d", cmd != nil, m.loading, m.seq)
	}
	if got := loadLastPartiQL("test"); got != `SELECT * FROM "demo-users"` {
		t.Fatalf("last query not persisted: %q", got)
	}

	// A stale page from an older run is ignored.
	m, _ = m.Update(partiqlPageMsg{seq: 0, page: &awsx.PartiQLPage{Items: []map[string]ddbtypes.AttributeValue{{"x": sv("stale")}}}})
	if len(m.items) != 0 {
		t.Fatal("stale page applied")
	}

	m, _ = m.Update(partiqlPageMsg{seq: 1, page: &awsx.PartiQLPage{
		Items: []map[string]ddbtypes.AttributeValue{
			{"userId": sv("u1"), "name": sv("Ada")},
			{"userId": sv("u2"), "name": sv("Linus"), "team": sv("kernel")},
		},
		NextToken: "tok",
	}})
	if m.editing {
		t.Fatal("first results should move focus to the table")
	}
	if got := strings.Join(m.Columns(), ","); got != "name,userId,team" {
		t.Fatalf("columns = %s (common first, then sparse)", got)
	}
	v := ansi.Strip(m.View())
	for _, want := range []string{"name", "userId", "team", "Ada", "kernel", "page 1 · rows 2", "more available"} {
		if !strings.Contains(v, want) {
			t.Errorf("view missing %q:\n%s", want, v)
		}
	}

	m, _ = m.Update(pkey("j"))
	if sel := m.Selected(); sel == nil || sel["userId"].(*ddbtypes.AttributeValueMemberS).Value != "u2" {
		t.Fatalf("selected = %v", sel)
	}

	m, cmd = m.Update(pkey("n"))
	if cmd == nil || !m.loading {
		t.Fatal("n should fetch the next page")
	}
	m, _ = m.Update(partiqlPageMsg{seq: 1, page: &awsx.PartiQLPage{
		Items: []map[string]ddbtypes.AttributeValue{{"userId": sv("u3")}},
	}})
	if len(m.items) != 3 || m.next != "" || m.pages != 2 {
		t.Fatalf("after page 2: items=%d next=%q pages=%d", len(m.items), m.next, m.pages)
	}
	if v := ansi.Strip(m.View()); !strings.Contains(v, "no more pages") {
		t.Errorf("footer should say no more pages:\n%s", v)
	}
	if _, cmd = m.Update(pkey("n")); cmd != nil {
		t.Error("n without a NextToken should do nothing")
	}

	// tab returns to the editor; Selected is nil while editing.
	m, _ = m.Update(pkey("tab"))
	if !m.editing || m.Selected() != nil {
		t.Fatal("tab should focus the editor")
	}
}

func TestPartiQLScreenOpenRow(t *testing.T) {
	m := newTestPartiQL(t, "demo-users")
	m.editing = false
	m.items = []map[string]ddbtypes.AttributeValue{{"userId": sv("u1")}}
	scr := &partiqlScreen{m: m}
	if scr.CapturesInput() {
		t.Fatal("results focus should not capture input")
	}
	if scr.OpenRow() == nil {
		t.Fatal("OpenRow should open the item viewer")
	}
	scr.m.editing = true
	if !scr.CapturesInput() || scr.OpenRow() != nil {
		t.Fatal("editing: capture input and no row to open")
	}
}
