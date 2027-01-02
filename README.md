# awsctl

[![CI](https://github.com/nkane/awsctl/actions/workflows/ci.yml/badge.svg)](https://github.com/nkane/awsctl/actions/workflows/ci.yml)
[![Go Reference](https://pkg.go.dev/badge/github.com/nkane/awsctl.svg)](https://pkg.go.dev/github.com/nkane/awsctl)
[![License: MIT](https://img.shields.io/badge/license-MIT-blue.svg)](LICENSE)

A keyboard-driven terminal UI for AWS **Lambda**, **DynamoDB** and **ECS**, in the
spirit of [k9s](https://k9scli.io). Browse, drill in, tail logs, invoke and chart
metrics without leaving the terminal. It is **read-only by default**: every
mutation needs `--unsafe`, a confirm prompt, and is written to an audit log.

![awsctl demo: Lambda list, detail tabs, invoke, log tail, DynamoDB describe and scan](docs/demo.gif)

*Recorded against [LocalStack](https://localstack.cloud) with the seed data from
`scripts/seed-localstack.sh`.*

## Features

**Lambda**
- Function list with filter, and a detail view with 13 tabs: configuration, code,
  environment (values masked until you press `e`), triggers, resource policy,
  concurrency, aliases, versions, layers, VPC, function URL, tags and metrics.
- Invoke with a JSON payload editor; shows status, duration, the pretty-printed
  response and the decoded log tail. `ctrl+t` switches between RequestResponse,
  Event (queued, no response) and DryRun (checks permissions and input without
  running the function). `s` on the response pane saves the payload and log tail to
  `~/Downloads/awsctl-invoke-<function>-<time>.json` / `.log` for diffing.
- Live CloudWatch Logs tail with follow, filter and clear.
- Writes (`--unsafe`): edit environment variables, memory and timeout, publish a
  version and point an alias at it, delete a function.

**DynamoDB**
- Table list and describe: keys, billing, indexes, streams, encryption.
- Paginated scan, and query with a key-condition builder.
- Read-only PartiQL editor: run `SELECT` statements, page through results in a
  table, open any row. The last query is remembered per profile.
- Export a scan, query or PartiQL result set to CSV or NDJSON (`e`). The export
  re-runs from the first page and streams to disk, so large tables don't fill memory.
- Item view as JSON, with copy to clipboard and refetch.
- Writes (`--unsafe`): put (create or replace) and delete items, batch write,
  PartiQL statements, create and drop tables.

**ECS**
- Cluster → service → task → container drill-down with a breadcrumb trail.
- Service describe with deployments and events, and a live **rollout watch** that
  polls until a deployment finishes.
- Task definitions: list, describe, JSON view, revision history and a
  side-by-side **revision diff**.
- Container log tail and **ECS Exec** into a running container.
- Writes (`--unsafe`): scale a service, force a new deployment, update the task
  definition revision, stop a task.

**Everywhere**
- CloudWatch metric charts on Lambda, DynamoDB and ECS detail screens, with a
  1h / 3h / 12h / 24h / 7d range selector.
- Profile and region picker (`p`) that reloads every mode with new credentials.
- Per-mode navigation stacks: switch between Lambda, DynamoDB and ECS and come
  back to where you were.

## Install

**Homebrew** (macOS, Linux):

```sh
brew install --cask nkane/tap/awsctl
```

**Go** (1.24+):

```sh
go install github.com/nkane/awsctl/cmd/awsctl@latest
```

**Binary:** download an archive for macOS, Linux (amd64/arm64) or Windows (amd64)
from [Releases](https://github.com/nkane/awsctl/releases) and put `awsctl` on your
`PATH`.

Optional short alias: `./scripts/install-alias.sh` links `ac` next to the
installed `awsctl`.

## Usage

```sh
awsctl                                   # default profile and region, read-only
awsctl --profile dev --region us-east-1  # pick credentials up front
awsctl --unsafe                          # enable write actions (each one still asks)
awsctl --version                         # version, commit, build date
```

| Flag | Default | Meaning |
|------|---------|---------|
| `--profile` | `AWS_PROFILE` or `default` | Shared-config profile to use |
| `--region` | `AWS_REGION` or the profile's region | Region to query |
| `--unsafe` | off | Allow write and destructive actions |
| `--log` | `<user cache dir>/awsctl/awsctl.log` | Log file (the TUI owns stdout) |
| `--log-level` | `info` | `debug`, `info`, `warn` or `error`. `debug` adds screen navigation, resize and confirm-request records |
| `--state` | `~/.config/awsctl/state.json` | Remembers the last profile and region (honours `XDG_CONFIG_HOME`); empty string disables |
| `--version` | | Print build info and exit |

Profile and region are picked in this order: `--profile` / `--region`, then
`AWS_PROFILE` / `AWS_REGION`, then the last pair you used (saved to the state file
whenever a config loads, including from the in-app profile picker), then the SDK
defaults. A saved region is dropped when you explicitly choose a different profile.

Credentials come from the standard AWS SDK chain: environment variables,
`~/.aws/config` and `~/.aws/credentials` (including SSO profiles), or an
instance/container role.

| Environment variable | Meaning |
|----------------------|---------|
| `AWSCTL_ENDPOINT_URL` | Send every AWS call to this endpoint, e.g. `http://localhost:4566` for LocalStack |

### Safety model

- Without `--unsafe`, write keys are shown but refuse with
  `read-only mode — restart with --unsafe to mutate`. The status bar shows
  **READ**.
- With `--unsafe`, the status bar shows **UNSAFE** and every write opens a
  confirm prompt that names the action and the target. The default choice is
  *Cancel*.
- Every confirmed, cancelled, succeeded or failed write is logged as an `audit`
  record (action, target, result) in the log file.

### Diagnosing setup problems

`awsctl doctor` checks everything the TUI needs and exits non-zero if a required
check fails. It accepts `--profile`, `--region` and `--timeout`, and resolves the
profile and region exactly like the TUI does.

```
$ awsctl doctor
awsctl v0.1.0

✓ config       profile "default"
✓ region       us-east-1
✓ credentials  EnvConfigCredentials
✓ endpoint     http://localhost:4566 reachable (AWSCTL_ENDPOINT_URL)
✓ identity     arn:aws:iam::000000000000:root (account 000000000000)
✓ docker       daemon running
✓ terminal     truecolor

all checks passed
```

Config, region, credentials, endpoint (only when `AWSCTL_ENDPOINT_URL` is set) and
identity (`sts:GetCallerIdentity`) are required. Docker (only needed for LocalStack)
and terminal colour support are advisory.

## Keys

Press `?` on any screen for the full list; the footer always shows the keys for
the current screen.

**Global**

| Key | Action |
|-----|--------|
| `1` `2` `3` | Lambda / DynamoDB / ECS mode |
| `p` | Profile and region picker |
| `j` `k` / arrows | Move down / up |
| `g` `G` | Top / bottom |
| `/` | Filter the current list |
| `enter` | Open the selected item |
| `esc` | Back (closes overlays first) |
| `?` | Help overlay |
| `!` | Full text of the last error (the status bar truncates long ones) |
| `q` / `ctrl+c` | Quit |

**Lambda**

| Screen | Keys |
|--------|------|
| Function list | `enter` detail · `i` invoke · `l` logs · `D` delete |
| Detail | `tab` / `h` `l` switch tab · `m` metrics · `e` unmask env values · `r` refresh · `i` invoke · `l` logs · `E` edit env · `M` edit memory/timeout · `P` publish version + alias |
| Invoke | `ctrl+r` run · `ctrl+t` invocation type · `tab` switch between payload and response · `s` save response (response pane) |
| Logs | `f` toggle follow · `t` window (5m / 15m / 1h / 6h / 24h) · `/` filter · `c` clear · `g` `G` top / bottom |

**DynamoDB**

| Screen | Keys |
|--------|------|
| Table list | `enter` describe · `S` PartiQL · `C` create table · `X` drop table |
| Describe | `s` scan · `Q` query · `S` PartiQL · `X` drop table |
| Scan | `enter` open item · `n` next page · `r` reset · `P` put · `D` delete · `B` batch write · `W` PartiQL · `e` export |
| Query | `o` open item · `e` export · `D` delete |
| PartiQL | `ctrl+r` run · `tab` editor / results · `j` `k` move · `enter` open row · `n` next page · `e` export |
| Export | `tab` CSV / NDJSON · `enter` write file (default `~/Downloads/awsctl-<table>-<time>.<ext>`) |
| Item | `y` copy JSON · `r` refetch · `P` put · `D` delete |
| Editors | `ctrl+s` submit · `esc` cancel |

**ECS**

| Screen | Keys |
|--------|------|
| Cluster list | `enter` services · `d` describe · `t` task definitions |
| Services | `enter` tasks · `d` describe |
| Service describe | `e` events · `S` scale · `F` force deploy · `U` update revision · `r` refresh |
| Tasks | `enter` containers · `K` stop task |
| Containers | `enter` logs · `x` ECS Exec |
| Cluster describe / service events | `r` refresh |
| Task definitions | `enter` describe |
| Task definition describe | `v` revisions · `J` JSON · `r` refresh |
| Revisions | `enter` describe · `d` mark a base revision, then `d` on another to diff |

On metrics tabs, `h` / `l` (or the arrow keys) change the time range; `tab` moves
to the next tab.

## IAM permissions

Read-only use needs:

- **Lambda:** `ListFunctions`, `GetFunction`, `GetFunctionConfiguration` (list state
  badges), `GetPolicy`, `GetFunctionConcurrency`,
  `GetFunctionCodeSigningConfig`, `ListAliases`, `ListVersionsByFunction`,
  `ListEventSourceMappings`, `ListFunctionUrlConfigs`, `ListTags`, `InvokeFunction`
  (for invoke)
- **DynamoDB:** `ListTables`, `DescribeTable`, `Scan`, `Query`, `GetItem`,
  `PartiQLSelect` (PartiQL editor)
- **ECS:** `ListClusters`, `DescribeClusters`, `ListServices`, `DescribeServices`,
  `ListTasks`, `DescribeTasks`, `ListTaskDefinitions`, `DescribeTaskDefinition`
- **CloudWatch / Logs:** `cloudwatch:GetMetricData`, `logs:FilterLogEvents`
- **`awsctl doctor`:** `sts:GetCallerIdentity` (allowed for every principal by default)

Writes additionally need `lambda:UpdateFunctionConfiguration`,
`lambda:PublishVersion`, `lambda:CreateAlias`, `lambda:UpdateAlias`,
`lambda:DeleteFunction`, `dynamodb:PutItem`, `dynamodb:DeleteItem`, `dynamodb:BatchWriteItem`, `dynamodb:PartiQL*`,
`dynamodb:CreateTable`, `dynamodb:DeleteTable`, `ecs:UpdateService` and
`ecs:StopTask`. ECS Exec also needs `ecs:ExecuteCommand`, the
[AWS CLI and session-manager-plugin](https://docs.aws.amazon.com/AmazonECS/latest/developerguide/ecs-exec.html)
on your `PATH`, and exec enabled on the service.

## Development

Requires Go 1.24+. Docker is only needed for the integration tests.

```sh
go build ./cmd/awsctl      # build
go test ./...              # unit tests, no AWS or Docker needed
golangci-lint run ./...    # lint (config in .golangci.yml)
```

### Running against LocalStack

```sh
docker compose -f docker-compose.localstack.yml up -d
export AWSCTL_ENDPOINT_URL=http://localhost:4566 \
       AWS_ACCESS_KEY_ID=test AWS_SECRET_ACCESS_KEY=test AWS_REGION=us-east-1
./scripts/seed-localstack.sh              # 3 demo functions, 2 tables, sample items
go run ./cmd/awsctl                       # the TUI, pointed at LocalStack
go test -tags=integration ./...           # integration tests
docker compose -f docker-compose.localstack.yml down -v
```

The free LocalStack image doesn't implement ECS, so the ECS screens are covered by
unit tests with a fake client; the ECS tab shows a clean error against LocalStack.

### Project layout

```
cmd/awsctl/            entry point: flags, logger, --version
internal/aws/          one thin wrapper per service (lambda, dynamo, logs, ecs, cloudwatch)
internal/ui/           root model: mode switching, help, confirm prompt, audit log
internal/ui/core/      Screen interface and per-mode navigation stack
internal/ui/lambda/    Lambda screens
internal/ui/dynamo/    DynamoDB screens
internal/ui/ecs/       ECS screens
internal/ui/components/ shared widgets: charts, time range, tabs, status bar, confirm
internal/ui/profile/   profile and region picker
scripts/               LocalStack seed data, `ac` alias installer
```

Built with [Bubble Tea](https://github.com/charmbracelet/bubbletea),
[Bubbles](https://github.com/charmbracelet/bubbles),
[Lip Gloss](https://github.com/charmbracelet/lipgloss),
[ntcharts](https://github.com/NimbleMarkets/ntcharts) and the
[AWS SDK for Go v2](https://github.com/aws/aws-sdk-go-v2).

### CI and releases

CI ([`ci.yml`](.github/workflows/ci.yml)) runs build, vet and tests on Ubuntu and
macOS, golangci-lint, the integration suite against LocalStack, and a goreleaser
snapshot build. Pushing a `vX.Y.Z` tag runs [`release.yml`](.github/workflows/release.yml),
which publishes archives and checksums to GitHub Releases and updates the
Homebrew cask in [nkane/homebrew-tap](https://github.com/nkane/homebrew-tap).

The roadmap and milestone status live in [PLAN.md](PLAN.md); open work is tracked
in [issues](https://github.com/nkane/awsctl/issues).

## License

MIT, see [LICENSE](LICENSE).
