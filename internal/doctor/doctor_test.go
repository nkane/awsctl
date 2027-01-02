package doctor

import (
	"bytes"
	"context"
	"errors"
	"net"
	"strings"
	"testing"
	"time"

	awssdk "github.com/aws/aws-sdk-go-v2/aws"
	"github.com/muesli/termenv"

	awsx "github.com/nkane/awsctl/internal/aws"
)

type staticCreds struct {
	creds awssdk.Credentials
	err   error
}

func (s staticCreds) Retrieve(context.Context) (awssdk.Credentials, error) { return s.creds, s.err }

type nopConn struct{ net.Conn }

func (nopConn) Close() error { return nil }

// healthy returns an Env where every check passes.
func healthy() Env {
	env := map[string]string{}
	return Env{
		Getenv: func(k string) string { return env[k] },
		LoadConfig: func(_ context.Context, profile, region string) (*awsx.Config, error) {
			if region == "" {
				region = "us-east-1"
			}
			return &awsx.Config{
				Profile: "default",
				Region:  region,
				AWS: awssdk.Config{Region: region, Credentials: staticCreds{creds: awssdk.Credentials{
					AccessKeyID: "AKIA", SecretAccessKey: "s", Source: "EnvConfigCredentials",
				}}},
			}, nil
		},
		Identity: func(context.Context, awssdk.Config) (string, string, error) {
			return "123456789012", "arn:aws:iam::123456789012:user/dev", nil
		},
		Dial:         func(context.Context, string, string) (net.Conn, error) { return nopConn{}, nil },
		LookPath:     func(string) (string, error) { return "/usr/bin/docker", nil },
		DockerInfo:   func(context.Context) error { return nil },
		ColorProfile: func() termenv.Profile { return termenv.TrueColor },
	}
}

func byName(rs []Result) map[string]Result {
	m := map[string]Result{}
	for _, r := range rs {
		m[r.Name] = r
	}
	return m
}

func TestAllHealthy(t *testing.T) {
	rs := Run(context.Background(), healthy(), Options{})
	if Failed(rs) {
		t.Fatalf("unexpected failure: %+v", rs)
	}
	got := byName(rs)
	for _, name := range []string{"config", "region", "credentials", "identity", "docker", "terminal"} {
		if got[name].Status != OK {
			t.Errorf("%s = %v (%s), want ok", name, got[name].Status, got[name].Detail)
		}
	}
	if _, ok := got["endpoint"]; ok {
		t.Error("endpoint check should be skipped without AWSCTL_ENDPOINT_URL")
	}
	var buf bytes.Buffer
	Print(&buf, rs)
	if !strings.Contains(buf.String(), "all checks passed") || !strings.Contains(buf.String(), "✓ identity") {
		t.Errorf("report:\n%s", buf.String())
	}
}

func TestConfigFailureSkipsDependentChecks(t *testing.T) {
	env := healthy()
	env.LoadConfig = func(context.Context, string, string) (*awsx.Config, error) {
		return nil, errors.New("failed to get shared config profile, nope")
	}
	rs := Run(context.Background(), env, Options{Profile: "nope"})
	got := byName(rs)
	if got["config"].Status != Fail || !Failed(rs) {
		t.Fatalf("config should fail: %+v", got["config"])
	}
	for _, name := range []string{"region", "credentials", "identity"} {
		if _, ok := got[name]; ok {
			t.Errorf("%s should be skipped when config fails", name)
		}
	}
	var buf bytes.Buffer
	Print(&buf, rs)
	if !strings.Contains(buf.String(), "1 check(s) failed") {
		t.Errorf("summary:\n%s", buf.String())
	}
}

func TestMissingRegionAndBadCreds(t *testing.T) {
	env := healthy()
	env.LoadConfig = func(context.Context, string, string) (*awsx.Config, error) {
		return &awsx.Config{Profile: "default", AWS: awssdk.Config{
			Credentials: staticCreds{err: errors.New("no EC2 IMDS role found")},
		}}, nil
	}
	got := byName(Run(context.Background(), env, Options{}))
	if got["region"].Status != Fail {
		t.Errorf("region: %+v", got["region"])
	}
	if got["credentials"].Status != Fail {
		t.Errorf("credentials: %+v", got["credentials"])
	}
	if _, ok := got["identity"]; ok {
		t.Error("identity should be skipped without credentials")
	}
}

func TestExpiringCredentials(t *testing.T) {
	env := healthy()
	load := env.LoadConfig
	env.LoadConfig = func(ctx context.Context, p, r string) (*awsx.Config, error) {
		cfg, _ := load(ctx, p, r)
		cfg.AWS.Credentials = staticCreds{creds: awssdk.Credentials{
			AccessKeyID: "ASIA", Source: "SSOProvider", CanExpire: true, Expires: time.Now().Add(2 * time.Hour),
		}}
		return cfg, nil
	}
	got := byName(Run(context.Background(), env, Options{}))
	if d := got["credentials"].Detail; !strings.Contains(d, "SSOProvider") || !strings.Contains(d, "expires in") {
		t.Errorf("credentials detail: %q", d)
	}
}

func TestEndpointChecks(t *testing.T) {
	env := healthy()
	vars := map[string]string{"AWSCTL_ENDPOINT_URL": "http://localhost:4566"}
	env.Getenv = func(k string) string { return vars[k] }
	var dialed string
	env.Dial = func(_ context.Context, _, addr string) (net.Conn, error) {
		dialed = addr
		return nil, errors.New("connection refused")
	}
	got := byName(Run(context.Background(), env, Options{}))
	if dialed != "localhost:4566" || got["endpoint"].Status != Fail {
		t.Errorf("dialed %q, endpoint %+v", dialed, got["endpoint"])
	}
	if _, ok := got["identity"]; ok {
		t.Error("identity should be skipped when the endpoint is unreachable")
	}

	vars["AWSCTL_ENDPOINT_URL"] = "localhost:4566"
	got = byName(Run(context.Background(), env, Options{}))
	if got["endpoint"].Status != Fail || !strings.Contains(got["endpoint"].Detail, "scheme") {
		t.Errorf("schemeless endpoint: %+v", got["endpoint"])
	}
}

func TestHostPort(t *testing.T) {
	cases := map[string]string{
		"http://localhost:4566":  "localhost:4566",
		"https://example.com":    "example.com:443",
		"http://10.0.0.1":        "10.0.0.1:80",
		"http://[::1]:4566/path": "[::1]:4566",
	}
	for in, want := range cases {
		if got, err := hostPort(in); err != nil || got != want {
			t.Errorf("hostPort(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	if _, err := hostPort("ftp://x"); err == nil {
		t.Error("ftp scheme should fail")
	}
}

func TestDockerAndTerminalAreNonFatal(t *testing.T) {
	env := healthy()
	env.LookPath = func(string) (string, error) { return "", errors.New("not found") }
	env.ColorProfile = func() termenv.Profile { return termenv.Ascii }
	rs := Run(context.Background(), env, Options{})
	got := byName(rs)
	if got["docker"].Status != Info || got["terminal"].Status != Warn {
		t.Errorf("docker %+v terminal %+v", got["docker"], got["terminal"])
	}
	if Failed(rs) {
		t.Error("docker/terminal problems must not fail the run")
	}

	env = healthy()
	env.DockerInfo = func(context.Context) error { return errors.New("exit 1") }
	if got := byName(Run(context.Background(), env, Options{})); got["docker"].Status != Warn {
		t.Errorf("docker daemon down: %+v", got["docker"])
	}
}
