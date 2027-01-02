package main

import (
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestParseLogLevel(t *testing.T) {
	cases := map[string]slog.Level{
		"debug":   slog.LevelDebug,
		"DEBUG":   slog.LevelDebug,
		"info":    slog.LevelInfo,
		"":        slog.LevelInfo,
		"warn":    slog.LevelWarn,
		"warning": slog.LevelWarn,
		" error ": slog.LevelError,
	}
	for in, want := range cases {
		got, err := parseLogLevel(in)
		if err != nil {
			t.Errorf("parseLogLevel(%q) error: %v", in, err)
			continue
		}
		if got != want {
			t.Errorf("parseLogLevel(%q) = %v, want %v", in, got, want)
		}
	}
	if _, err := parseLogLevel("verbose"); err == nil {
		t.Error("parseLogLevel(\"verbose\") should fail")
	}
}

func TestNewLoggerHonoursLevel(t *testing.T) {
	path := filepath.Join(t.TempDir(), "nested", "awsctl.log")
	logger, closer, err := newLogger(path, slog.LevelWarn)
	if err != nil {
		t.Fatal(err)
	}
	logger.Info("dropped-info")
	logger.Debug("dropped-debug")
	logger.Warn("kept-warn")
	closer()

	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	out := string(b)
	if strings.Contains(out, "dropped-") {
		t.Errorf("below-level records written: %s", out)
	}
	if !strings.Contains(out, "kept-warn") {
		t.Errorf("warn record missing: %s", out)
	}
}
