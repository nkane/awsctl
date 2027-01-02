package core

import (
	"os"
	"path/filepath"
	"strings"
	"time"
)

// DownloadsDir returns ~/Downloads when it exists, otherwise the current
// directory. Used as the default location for files the user asks to save.
func DownloadsDir() string {
	if home, err := os.UserHomeDir(); err == nil {
		dir := filepath.Join(home, "Downloads")
		if st, err := os.Stat(dir); err == nil && st.IsDir() {
			return dir
		}
	}
	return "."
}

// SafeFileName replaces characters that are awkward in file names (path
// separators, ':' from ARNs, spaces) with '_'.
func SafeFileName(s string) string {
	return strings.NewReplacer("/", "_", "\\", "_", ":", "_", " ", "_").Replace(s)
}

// FileTimestamp formats t for use in generated file names.
func FileTimestamp(t time.Time) string { return t.Format("20060102-150405") }
