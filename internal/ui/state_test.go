package ui

import (
	"path/filepath"
	"testing"

	"github.com/nkane/awsctl/internal/state"
)

func TestSaveStateCmd(t *testing.T) {
	if cmd := saveStateCmd("", "p", "r", newTestLogger()); cmd != nil {
		t.Fatal("empty path should disable persistence")
	}
	path := filepath.Join(t.TempDir(), "awsctl", "state.json")
	cmd := saveStateCmd(path, "staging", "ca-central-1", newTestLogger())
	if cmd == nil {
		t.Fatal("expected a save command")
	}
	if msg := cmd(); msg != nil {
		t.Fatalf("save command should return nil msg, got %T", msg)
	}
	got, err := state.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if got != (state.State{Profile: "staging", Region: "ca-central-1"}) {
		t.Fatalf("saved state = %+v", got)
	}
}
