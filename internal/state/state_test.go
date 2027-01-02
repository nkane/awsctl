package state

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLoadMissingIsZero(t *testing.T) {
	s, err := Load(filepath.Join(t.TempDir(), "nope.json"))
	if err != nil || s != (State{}) {
		t.Fatalf("Load(missing) = %+v, %v", s, err)
	}
	if s, err := Load(""); err != nil || s != (State{}) {
		t.Fatalf("Load(\"\") = %+v, %v", s, err)
	}
}

func TestSaveLoadRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "a", "b", "state.json")
	want := State{Profile: "prod", Region: "eu-west-1"}
	if err := Save(path, want); err != nil {
		t.Fatal(err)
	}
	got, err := Load(path)
	if err != nil || got != want {
		t.Fatalf("round trip = %+v, %v; want %+v", got, err, want)
	}
	entries, _ := os.ReadDir(filepath.Dir(path))
	if len(entries) != 1 {
		t.Fatalf("temp files left behind: %v", entries)
	}
}

func TestLoadCorrupt(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.json")
	if err := os.WriteFile(path, []byte("{not json"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(path); err == nil {
		t.Fatal("expected parse error")
	}
}

func TestDefaultPathHonoursXDG(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", "/tmp/xdg")
	if got := DefaultPath(); got != "/tmp/xdg/awsctl/state.json" {
		t.Fatalf("DefaultPath = %q", got)
	}
}

func TestResolve(t *testing.T) {
	saved := State{Profile: "dev", Region: "us-west-2"}
	cases := []struct {
		name         string
		prof, reg    string
		wantP, wantR string
	}{
		{"nothing explicit uses saved", "", "", "dev", "us-west-2"},
		{"explicit region keeps saved profile", "", "eu-central-1", "dev", "eu-central-1"},
		{"explicit other profile drops saved region", "prod", "", "prod", ""},
		{"explicit same profile keeps saved region", "dev", "", "dev", "us-west-2"},
		{"both explicit", "prod", "ap-south-1", "prod", "ap-south-1"},
	}
	for _, c := range cases {
		p, r := Resolve(c.prof, c.reg, saved)
		if p != c.wantP || r != c.wantR {
			t.Errorf("%s: got (%q,%q) want (%q,%q)", c.name, p, r, c.wantP, c.wantR)
		}
	}
	if p, r := Resolve("", "", State{Profile: "default", Region: "eu-north-1"}); p != "" || r != "eu-north-1" {
		t.Errorf("saved default profile: got (%q,%q), want (\"\",\"eu-north-1\")", p, r)
	}
	if p, r := Resolve("", "", State{}); p != "" || r != "" {
		t.Errorf("empty state: got (%q,%q)", p, r)
	}
}
