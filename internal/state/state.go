// Package state persists small bits of UI state between runs, such as the
// last profile and region the user worked in.
package state

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
)

// State is the on-disk shape of state.json.
type State struct {
	Profile string `json:"profile,omitempty"`
	Region  string `json:"region,omitempty"`
}

// DefaultPath returns $XDG_CONFIG_HOME/awsctl/state.json, falling back to
// ~/.config/awsctl/state.json. It returns "" if no home directory is known.
func DefaultPath() string {
	if dir := os.Getenv("XDG_CONFIG_HOME"); dir != "" {
		return filepath.Join(dir, "awsctl", "state.json")
	}
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return ""
	}
	return filepath.Join(home, ".config", "awsctl", "state.json")
}

// Load reads state from path. A missing file is not an error: it returns the
// zero State so first runs behave exactly as before.
func Load(path string) (State, error) {
	var s State
	if path == "" {
		return s, nil
	}
	b, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return s, nil
	}
	if err != nil {
		return s, fmt.Errorf("state: read %s: %w", path, err)
	}
	if err := json.Unmarshal(b, &s); err != nil {
		return State{}, fmt.Errorf("state: parse %s: %w", path, err)
	}
	return s, nil
}

// Save writes state to path atomically (temp file + rename), creating the
// parent directory if needed.
func Save(path string, s State) error {
	if path == "" {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return fmt.Errorf("state: mkdir: %w", err)
	}
	b, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return fmt.Errorf("state: encode: %w", err)
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".state-*.json")
	if err != nil {
		return fmt.Errorf("state: temp file: %w", err)
	}
	defer func() { _ = os.Remove(tmp.Name()) }()
	if _, err := tmp.Write(append(b, '\n')); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("state: write: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("state: close: %w", err)
	}
	if err := os.Rename(tmp.Name(), path); err != nil {
		return fmt.Errorf("state: rename: %w", err)
	}
	return nil
}

// Resolve picks the profile and region to start with: an explicit value
// (flag or environment) wins, otherwise the saved state, otherwise "" so the
// AWS SDK applies its own defaults.
func Resolve(explicitProfile, explicitRegion string, saved State) (profile, region string) {
	// "default" is what the SDK picks anyway. Naming it explicitly makes the
	// SDK require a [default] section in the shared config, which breaks
	// environment-only credentials, so treat it as unset.
	if saved.Profile == "default" {
		saved.Profile = ""
	}
	profile, region = explicitProfile, explicitRegion
	if profile == "" {
		profile = saved.Profile
		// A saved region belongs to the saved profile; don't pair it with a
		// profile the user picked explicitly.
		if region == "" {
			region = saved.Region
		}
	} else if region == "" && profile == saved.Profile {
		region = saved.Region
	}
	return profile, region
}
