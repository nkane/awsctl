package lambda

import (
	"errors"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"

	awsx "github.com/nkane/awsctl/internal/aws"
)

func TestStateBadge(t *testing.T) {
	if got := stateBadge(""); got != "" {
		t.Errorf("empty state should render nothing, got %q", got)
	}
	for _, st := range []string{"Active", "Pending", "Failed", "Inactive", "SomethingNew"} {
		if got := ansi.Strip(stateBadge(st)); got != st {
			t.Errorf("stateBadge(%q) stripped = %q", st, got)
		}
	}
}

func TestListAppliesFetchedStates(t *testing.T) {
	m := NewList()
	m.SetSize(100, 20)
	m, _ = m.Update(loadedMsg{fns: []awsx.FunctionSummary{
		{Name: "alpha", Runtime: "python3.12"},
		{Name: "beta", Runtime: "nodejs20.x", State: "Pending"},
		{Name: "gamma", Runtime: "go1.x"},
	}})

	// Partial result with an error: successes still apply, no error screen.
	m, _ = m.Update(statesMsg{
		states: map[string]string{"alpha": "Active", "beta": "Failed"},
		err:    errors.New("lambda: get state \"gamma\": throttled"),
	})
	if m.err != "" {
		t.Fatalf("state fetch error should not surface as list error: %q", m.err)
	}

	want := map[string]string{"alpha": "Active", "beta": "Failed", "gamma": ""}
	for _, it := range m.list.Items() {
		fi := it.(fnItem)
		if fi.s.State != want[fi.s.Name] {
			t.Errorf("%s state = %q, want %q", fi.s.Name, fi.s.State, want[fi.s.Name])
		}
		desc := ansi.Strip(fi.Description())
		if w := want[fi.s.Name]; w != "" && !strings.HasPrefix(desc, w+" ") {
			t.Errorf("%s description %q should start with badge %q", fi.s.Name, desc, w)
		}
	}
	if view := ansi.Strip(m.list.View()); !strings.Contains(view, "Active") {
		t.Errorf("rendered list missing Active badge:\n%s", view)
	}
}
