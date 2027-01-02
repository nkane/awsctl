// Package doctor diagnoses the environment awsctl runs in: AWS config,
// credentials, identity, endpoint reachability, Docker (for LocalStack) and
// terminal colour support. It prints one line per check and reports whether
// anything failed.
package doctor

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/url"
	"os"
	"os/exec"
	"strings"
	"time"

	awssdk "github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/sts"
	"github.com/muesli/termenv"

	awsx "github.com/nkane/awsctl/internal/aws"
)

// Status is the outcome of one check.
type Status int

// Check outcomes, in increasing severity.
const (
	OK Status = iota
	Info
	Warn
	Fail
)

func (s Status) String() string {
	switch s {
	case OK:
		return "ok"
	case Info:
		return "info"
	case Warn:
		return "warn"
	default:
		return "FAIL"
	}
}

// Result is one line of the report.
type Result struct {
	Name   string
	Status Status
	Detail string
}

// Env abstracts everything the checks touch outside the process so tests can
// run without AWS, Docker or a network.
type Env struct {
	Getenv       func(string) string
	LoadConfig   func(ctx context.Context, profile, region string) (*awsx.Config, error)
	Identity     func(ctx context.Context, cfg awssdk.Config) (account, arn string, err error)
	Dial         func(ctx context.Context, network, addr string) (net.Conn, error)
	LookPath     func(string) (string, error)
	DockerInfo   func(ctx context.Context) error
	ColorProfile func() termenv.Profile
}

// DefaultEnv returns an Env wired to the real system.
func DefaultEnv(getenv func(string) string) Env {
	return Env{
		Getenv:     getenv,
		LoadConfig: awsx.Load,
		Identity: func(ctx context.Context, cfg awssdk.Config) (string, string, error) {
			out, err := sts.NewFromConfig(cfg).GetCallerIdentity(ctx, &sts.GetCallerIdentityInput{})
			if err != nil {
				return "", "", err
			}
			return awssdk.ToString(out.Account), awssdk.ToString(out.Arn), nil
		},
		Dial:     (&net.Dialer{}).DialContext,
		LookPath: exec.LookPath,
		DockerInfo: func(ctx context.Context) error {
			return exec.CommandContext(ctx, "docker", "info").Run()
		},
		// WithUnsafe skips the isatty check: the question is what the terminal
		// supports, even when doctor's own output is piped (e.g. into a bug report).
		ColorProfile: func() termenv.Profile {
			return termenv.NewOutput(os.Stdout, termenv.WithUnsafe()).EnvColorProfile()
		},
	}
}

// Options selects the profile/region to diagnose.
type Options struct {
	Profile string
	Region  string
	// Timeout bounds each network check.
	Timeout time.Duration
}

// Run executes every check in order and returns the results.
func Run(ctx context.Context, env Env, opts Options) []Result {
	if opts.Timeout <= 0 {
		opts.Timeout = 10 * time.Second
	}
	var out []Result
	add := func(name string, st Status, format string, args ...any) {
		out = append(out, Result{Name: name, Status: st, Detail: fmt.Sprintf(format, args...)})
	}

	endpoint := env.Getenv("AWSCTL_ENDPOINT_URL")

	// 1. Shared config / profile.
	cctx, cancel := context.WithTimeout(ctx, opts.Timeout)
	cfg, err := env.LoadConfig(cctx, opts.Profile, opts.Region)
	cancel()
	if err != nil {
		add("config", Fail, "%v", err)
	} else {
		add("config", OK, "profile %q", cfg.Profile)
	}

	// 2. Region.
	if cfg != nil {
		if cfg.Region == "" {
			add("region", Fail, "no region: pass --region, set AWS_REGION, or add region to the profile")
		} else {
			add("region", OK, "%s", cfg.Region)
		}
	}

	// 3. Credentials.
	credsOK := false
	if cfg != nil {
		if cfg.AWS.Credentials == nil {
			add("credentials", Fail, "no credential provider resolved")
		} else {
			cctx, cancel := context.WithTimeout(ctx, opts.Timeout)
			creds, err := cfg.AWS.Credentials.Retrieve(cctx)
			cancel()
			switch {
			case err != nil:
				add("credentials", Fail, "%v", err)
			case creds.CanExpire && !creds.Expires.IsZero():
				credsOK = true
				add("credentials", OK, "%s, expires in %s", creds.Source, time.Until(creds.Expires).Round(time.Minute))
			default:
				credsOK = true
				add("credentials", OK, "%s", creds.Source)
			}
		}
	}

	endpointDown := false

	// 4. Endpoint reachability (only meaningful for a custom endpoint; the
	// identity check below covers real AWS).
	if endpoint != "" {
		addr, err := hostPort(endpoint)
		if err != nil {
			endpointDown = true
			add("endpoint", Fail, "AWSCTL_ENDPOINT_URL=%q: %v", endpoint, err)
		} else {
			cctx, cancel := context.WithTimeout(ctx, opts.Timeout)
			conn, err := env.Dial(cctx, "tcp", addr)
			cancel()
			if err != nil {
				endpointDown = true
				add("endpoint", Fail, "%s unreachable: %v", endpoint, err)
			} else {
				_ = conn.Close()
				add("endpoint", OK, "%s reachable (AWSCTL_ENDPOINT_URL)", endpoint)
			}
		}
	}

	// 5. Identity: proves credentials are accepted by the endpoint.
	if cfg != nil && credsOK && cfg.Region != "" && !endpointDown {
		cctx, cancel := context.WithTimeout(ctx, opts.Timeout)
		account, arn, err := env.Identity(cctx, cfg.AWS)
		cancel()
		if err != nil {
			add("identity", Fail, "sts:GetCallerIdentity: %v", err)
		} else {
			add("identity", OK, "%s (account %s)", arn, account)
		}
	}

	// 6. Docker, only needed for LocalStack development.
	if _, err := env.LookPath("docker"); err != nil {
		add("docker", Info, "not installed (only needed to run LocalStack)")
	} else {
		cctx, cancel := context.WithTimeout(ctx, opts.Timeout)
		err := env.DockerInfo(cctx)
		cancel()
		if err != nil {
			add("docker", Warn, "installed but the daemon is not responding (needed for LocalStack)")
		} else {
			add("docker", OK, "daemon running")
		}
	}

	// 7. Terminal colours.
	switch p := env.ColorProfile(); p {
	case termenv.TrueColor:
		add("terminal", OK, "truecolor")
	case termenv.ANSI256:
		add("terminal", OK, "256 colours (set COLORTERM=truecolor for full colour)")
	case termenv.ANSI:
		add("terminal", Warn, "16 colours only; badges and charts will look flat")
	default:
		add("terminal", Warn, "no colour support detected (TERM=%q)", env.Getenv("TERM"))
	}

	return out
}

// hostPort extracts host:port from an endpoint URL, defaulting the port from
// the scheme.
func hostPort(raw string) (string, error) {
	u, err := url.Parse(raw)
	if err != nil {
		return "", err
	}
	if u.Host == "" {
		return "", errors.New("missing scheme or host (want e.g. http://localhost:4566)")
	}
	if u.Port() != "" {
		return u.Host, nil
	}
	switch strings.ToLower(u.Scheme) {
	case "https":
		return net.JoinHostPort(u.Hostname(), "443"), nil
	case "http":
		return net.JoinHostPort(u.Hostname(), "80"), nil
	}
	return "", fmt.Errorf("unsupported scheme %q", u.Scheme)
}

// Failed reports whether any result is a failure.
func Failed(results []Result) bool {
	for _, r := range results {
		if r.Status == Fail {
			return true
		}
	}
	return false
}

// Print writes the report, one aligned line per check, plus a summary.
func Print(w io.Writer, results []Result) {
	width := 0
	for _, r := range results {
		if len(r.Name) > width {
			width = len(r.Name)
		}
	}
	fails, warns := 0, 0
	for _, r := range results {
		mark := map[Status]string{OK: "✓", Info: "·", Warn: "!", Fail: "✗"}[r.Status]
		_, _ = fmt.Fprintf(w, "%s %-*s  %s\n", mark, width, r.Name, r.Detail)
		switch r.Status {
		case Fail:
			fails++
		case Warn:
			warns++
		}
	}
	switch {
	case fails > 0:
		_, _ = fmt.Fprintf(w, "\n%d check(s) failed, %d warning(s)\n", fails, warns)
	case warns > 0:
		_, _ = fmt.Fprintf(w, "\nall required checks passed, %d warning(s)\n", warns)
	default:
		_, _ = fmt.Fprintln(w, "\nall checks passed")
	}
}
