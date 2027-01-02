package core

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestDownloadsDir(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	if got := DownloadsDir(); got != "." {
		t.Fatalf("no Downloads: got %q", got)
	}
	if err := os.Mkdir(filepath.Join(home, "Downloads"), 0o755); err != nil {
		t.Fatal(err)
	}
	if got := DownloadsDir(); got != filepath.Join(home, "Downloads") {
		t.Fatalf("got %q", got)
	}
}

func TestSafeFileNameAndTimestamp(t *testing.T) {
	if got := SafeFileName("arn:aws:lambda:us-east-1:1:function:my fn/v1"); got != "arn_aws_lambda_us-east-1_1_function_my_fn_v1" {
		t.Fatalf("SafeFileName = %q", got)
	}
	if got := FileTimestamp(time.Date(2027, 1, 2, 3, 4, 5, 0, time.UTC)); got != "20270102-030405" {
		t.Fatalf("FileTimestamp = %q", got)
	}
}
