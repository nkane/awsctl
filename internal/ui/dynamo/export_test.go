package dynamo

import (
	"bufio"
	"context"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	ddbtypes "github.com/aws/aws-sdk-go-v2/service/dynamodb/types"
	tea "github.com/charmbracelet/bubbletea"
)

// fakeFetch serves total items in pages of size; item i has pk/n, a "tag" on
// even rows, and an "extra" attribute only on the very last row.
func fakeFetch(total, size int, failAt int) (fetchFn, *int) {
	calls := 0
	return func(_ context.Context, token any) ([]map[string]ddbtypes.AttributeValue, any, error) {
		calls++
		start, _ := token.(int)
		if failAt >= 0 && start >= failAt {
			return nil, nil, errors.New("ProvisionedThroughputExceededException")
		}
		var items []map[string]ddbtypes.AttributeValue
		for i := start; i < total && i < start+size; i++ {
			it := map[string]ddbtypes.AttributeValue{
				"pk": &ddbtypes.AttributeValueMemberS{Value: fmt.Sprintf("user#%05d", i)},
				"n":  &ddbtypes.AttributeValueMemberN{Value: fmt.Sprintf("%d.50", i)},
			}
			if i%2 == 0 {
				it["tag"] = &ddbtypes.AttributeValueMemberS{Value: "a,b \"quoted\"\nline2"}
			}
			if i == total-1 {
				it["extra"] = &ddbtypes.AttributeValueMemberM{Value: map[string]ddbtypes.AttributeValue{
					"bin":  &ddbtypes.AttributeValueMemberB{Value: []byte{0xde, 0xad}},
					"list": &ddbtypes.AttributeValueMemberL{Value: []ddbtypes.AttributeValue{&ddbtypes.AttributeValueMemberNULL{Value: true}}},
				}}
			}
			items = append(items, it)
		}
		if start+size >= total {
			return items, nil, nil
		}
		return items, start + size, nil
	}, &calls
}

func TestExportCSV10k(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "out.csv")
	fetch, calls := fakeFetch(10_000, 500, -1)
	rows, err := runExport(context.Background(), exportSource{name: "t", cols: []string{"pk", "tag"}, fetch: fetch}, formatCSV, path)
	if err != nil {
		t.Fatal(err)
	}
	if rows != 10_000 || *calls != 20 {
		t.Fatalf("rows=%d calls=%d", rows, *calls)
	}
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	recs, err := csv.NewReader(f).ReadAll()
	if err != nil {
		t.Fatal(err)
	}
	if len(recs) != 10_001 {
		t.Fatalf("records = %d", len(recs))
	}
	// On-screen columns lead, extras follow sorted.
	if got := strings.Join(recs[0], ","); got != "pk,tag,extra,n" {
		t.Fatalf("header = %s", got)
	}
	if r := recs[1]; r[0] != "user#00000" || r[1] != "a,b \"quoted\"\nline2" || r[2] != "" || r[3] != "0.50" {
		t.Fatalf("row 1 = %q", r)
	}
	if r := recs[2]; r[1] != "" {
		t.Fatalf("missing attribute should be empty: %q", r)
	}
	if last := recs[10_000]; last[2] != `{"bin":"3q0=","list":[null]}` {
		t.Fatalf("nested value = %q", last[2])
	}
	leftovers, _ := filepath.Glob(filepath.Join(dir, ".awsctl-export-*"))
	if len(leftovers) != 0 {
		t.Fatalf("temp spool left behind: %v", leftovers)
	}
}

func TestExportNDJSON(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sub", "out.ndjson")
	fetch, _ := fakeFetch(1_001, 250, -1)
	rows, err := runExport(context.Background(), exportSource{name: "t", fetch: fetch}, formatNDJSON, path)
	if err != nil || rows != 1_001 {
		t.Fatalf("rows=%d err=%v", rows, err)
	}
	f, _ := os.Open(path)
	defer func() { _ = f.Close() }()
	sc := bufio.NewScanner(f)
	n := 0
	var last map[string]any
	for sc.Scan() {
		n++
		dec := json.NewDecoder(strings.NewReader(sc.Text()))
		dec.UseNumber()
		last = nil
		if err := dec.Decode(&last); err != nil {
			t.Fatalf("line %d: %v", n, err)
		}
	}
	if n != 1_001 {
		t.Fatalf("lines = %d", n)
	}
	if last["n"].(json.Number).String() != "1000.50" {
		t.Fatalf("number not exact: %v", last["n"])
	}
}

func TestExportFailureRemovesFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "out.csv")
	fetch, _ := fakeFetch(1_000, 100, 300)
	rows, err := runExport(context.Background(), exportSource{name: "t", fetch: fetch}, formatCSV, path)
	if err == nil || rows != 300 {
		t.Fatalf("rows=%d err=%v", rows, err)
	}
	if _, statErr := os.Stat(path); !os.IsNotExist(statErr) {
		t.Fatal("partial export should be removed")
	}
}

func TestItemColumns(t *testing.T) {
	items := []map[string]ddbtypes.AttributeValue{
		{"b": nil, "sk": nil, "pk": nil},
		{"a": nil, "pk": nil},
	}
	if got := strings.Join(itemColumns(items, []string{"pk", "sk"}), ","); got != "pk,sk,a,b" {
		t.Fatalf("columns = %s", got)
	}
}

func TestExportScreenFlow(t *testing.T) {
	t.Setenv("HOME", t.TempDir()) // no ~/Downloads: default lands in "."
	fetch, _ := fakeFetch(3, 10, -1)
	scr := newExportScreen(exportSource{name: "demo/users", fetch: fetch})
	if v := scr.path.Value(); !strings.HasPrefix(v, "awsctl-demo_users-") || !strings.HasSuffix(v, ".csv") {
		t.Fatalf("default path = %q", v)
	}
	scr.Update(tea.KeyMsg{Type: tea.KeyTab})
	if !strings.HasSuffix(scr.path.Value(), ".ndjson") || scr.format != formatNDJSON {
		t.Fatalf("tab should switch to NDJSON: %q", scr.path.Value())
	}
	if scr.path.Position() != len(scr.path.Value()) {
		t.Fatalf("cursor at %d, want end %d", scr.path.Position(), len(scr.path.Value()))
	}

	out := filepath.Join(t.TempDir(), "x.ndjson")
	scr.path.SetValue(out)
	_, cmd := scr.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if !scr.running || cmd == nil {
		t.Fatal("enter should start the export")
	}
	// Run the batched command and feed its exportDoneMsg back.
	var done tea.Msg
	for _, c := range cmd().(tea.BatchMsg) {
		if m, ok := c().(exportDoneMsg); ok {
			done = m
		}
	}
	scr.Update(done)
	if scr.running || !strings.Contains(scr.View(), "wrote 3 rows") {
		t.Fatalf("view after export:\n%s", scr.View())
	}
	if _, err := os.Stat(out); err != nil {
		t.Fatal(err)
	}
}
