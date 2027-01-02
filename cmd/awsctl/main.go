// Command awsctl is a TUI for managing AWS Lambda functions and querying
// DynamoDB tables. Run with --unsafe to enable mutating operations.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"runtime/debug"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/nkane/awsctl/internal/doctor"
	"github.com/nkane/awsctl/internal/state"
	"github.com/nkane/awsctl/internal/ui"
)

func main() {
	if len(os.Args) > 1 && os.Args[1] == "doctor" {
		os.Exit(runDoctor(os.Args[2:]))
	}

	var (
		profile  = flag.String("profile", os.Getenv("AWS_PROFILE"), "AWS profile name (defaults to AWS_PROFILE / default)")
		region   = flag.String("region", os.Getenv("AWS_REGION"), "AWS region (defaults to AWS_REGION / profile config)")
		unsafe   = flag.Bool("unsafe", false, "enable write/destructive operations (gated behind confirm modals)")
		logPath  = flag.String("log", defaultLogPath(), "path to log file (TUI cannot use stdout)")
		logLevel = flag.String("log-level", "info", "log level: debug, info, warn or error")
		stateArg = flag.String("state", state.DefaultPath(), "file remembering the last profile/region (empty disables)")
		version  = flag.Bool("version", false, "print version and exit")
	)
	flag.Parse()

	if *version {
		fmt.Println(versionString())
		return
	}

	level, err := parseLogLevel(*logLevel)
	if err != nil {
		fmt.Fprintln(os.Stderr, "awsctl:", err)
		os.Exit(2)
	}

	logger, closer, err := newLogger(*logPath, level)
	if err != nil {
		fmt.Fprintln(os.Stderr, "awsctl: setup logger:", err)
		os.Exit(1)
	}
	defer closer()

	saved, err := state.Load(*stateArg)
	if err != nil {
		// A corrupt state file must never stop the tool from starting.
		logger.Warn("ignoring saved state", "err", err)
	}
	startProfile, startRegion := state.Resolve(*profile, *region, saved)

	logger.Info("awsctl starting", "version", Version, "unsafe", *unsafe,
		"profile", startProfile, "region", startRegion,
		"from_state", startProfile != *profile || startRegion != *region)

	app := ui.NewApp(ui.Options{
		Profile:   startProfile,
		Region:    startRegion,
		Unsafe:    *unsafe,
		Logger:    logger,
		StatePath: *stateArg,
	})

	p := tea.NewProgram(app, tea.WithAltScreen(), tea.WithMouseCellMotion())
	// Recover panics so the stack trace lands in the log file instead of being
	// eaten by the alt screen.
	defer func() {
		if r := recover(); r != nil {
			logger.Error("panic", "value", fmt.Sprint(r), "stack", string(debug.Stack()))
			fmt.Fprintf(os.Stderr, "awsctl: panic: %v\n%s\n", r, debug.Stack())
			os.Exit(2)
		}
	}()
	if _, err := p.Run(); err != nil {
		logger.Error("tea program exited with error", "err", err)
		fmt.Fprintln(os.Stderr, "awsctl:", err)
		os.Exit(1)
	}
}

// runDoctor implements `awsctl doctor`: diagnose config, credentials,
// endpoint, Docker and terminal, resolving profile/region exactly as the TUI
// would. Returns the process exit code (1 if any check failed).
func runDoctor(args []string) int {
	fs := flag.NewFlagSet("doctor", flag.ContinueOnError)
	profile := fs.String("profile", os.Getenv("AWS_PROFILE"), "AWS profile name")
	region := fs.String("region", os.Getenv("AWS_REGION"), "AWS region")
	stateArg := fs.String("state", state.DefaultPath(), "state file to read the last profile/region from")
	timeout := fs.Duration("timeout", 10*time.Second, "timeout for each network check")
	fs.Usage = func() {
		_, _ = fmt.Fprintln(fs.Output(), "usage: awsctl doctor [--profile P] [--region R] [--timeout D]")
		fs.PrintDefaults()
	}
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	saved, err := state.Load(*stateArg)
	if err != nil {
		fmt.Fprintln(os.Stderr, "awsctl: ignoring saved state:", err)
	}
	p, r := state.Resolve(*profile, *region, saved)
	results := doctor.Run(context.Background(), doctor.DefaultEnv(os.Getenv), doctor.Options{
		Profile: p, Region: r, Timeout: *timeout,
	})
	// First line of the version block ("awsctl vX.Y.Z"), handy in bug reports.
	fmt.Printf("%s\n\n", strings.SplitN(versionString(), "\n", 2)[0])
	doctor.Print(os.Stdout, results)
	if doctor.Failed(results) {
		return 1
	}
	return 0
}

// newLogger writes structured logs to a file. The TUI takes over stdout/stderr,
// so a file sink is the only sane default.
func newLogger(path string, level slog.Level) (*slog.Logger, func(), error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, nil, err
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		return nil, nil, err
	}
	h := slog.NewJSONHandler(f, &slog.HandlerOptions{Level: level})
	return slog.New(h), func() { _ = f.Close() }, nil
}

// parseLogLevel maps a --log-level value to an slog.Level. Matching is
// case-insensitive; "warning" is accepted as an alias for "warn".
func parseLogLevel(s string) (slog.Level, error) {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "debug":
		return slog.LevelDebug, nil
	case "", "info":
		return slog.LevelInfo, nil
	case "warn", "warning":
		return slog.LevelWarn, nil
	case "error":
		return slog.LevelError, nil
	}
	return 0, fmt.Errorf("invalid --log-level %q (want debug, info, warn or error)", s)
}

func defaultLogPath() string {
	dir, err := os.UserCacheDir()
	if err != nil {
		dir = os.TempDir()
	}
	return filepath.Join(dir, "awsctl", "awsctl.log")
}
