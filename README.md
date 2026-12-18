# CatDori

[한국어](README.ko.md) · [Ubuntu operations guide in Korean](docs/operations/README.ko.md) · [Releases](https://github.com/happyaspic-byte/CatDori/releases) · [Verification](docs/testing/README.md) · [Korean TOON report](CatDori-v1.0.0-summary.ko.toon)

CatDori runs coding tasks across local and SSH workers. A single Go binary
serves a React dashboard, a CLI, a REST and WebSocket API and a SQLite WAL
task registry. [Oh My Pi (OMP)](https://github.com/can1357/oh-my-pi) runs
the agents. CatDori uses OMP's provider profile, models, tools, roles and
session storage. [Superkit](https://github.com/dbc-hbin/omp-superkit) is optional.

A task can start with parallel research, hand the findings to one writer in
an isolated Git worktree, run a trusted test command, then ask an independent
reviewer to inspect the exact commit. Publishing a PR and automatic merging
are separate opt-ins. A disconnected worker retains its assignment until the
hub can reconcile its receipt. Finished tasks can be archived from the Kanban
board or a task page; archiving hides them from default lists while keeping
their evidence, usage and review history available. A repository watch
(`catdori watch`) polls registered GitHub repositories for open pull requests
and issues, records each revision once and triages it into read-only review
or analysis tasks (or fix tasks in `act` mode). `observe` mode makes no
GitHub writes; merging stays behind the project's **Merge permission
(Auto-merge)** switch and the existing verification gate.

## Install on Ubuntu

Use an unprivileged account, a local disk and a trusted working directory.
Choose a published version from [GitHub Releases](https://github.com/happyaspic-byte/CatDori/releases).
For a local release bundle, put `install.sh`, `SHA256SUMS` and the appropriate
`catdori-linux-amd64` or `catdori-linux-arm64` executable in one directory.
Review the script and verify its digest against a trusted copy before running it.

```bash
awk '$2 == "install.sh" {print $1 "  install.sh"}' SHA256SUMS | sha256sum --check --strict -
bash ./install.sh --from-dir "$PWD"
export PATH="$HOME/.local/bin:$PATH"
omp --version
```

The installer leaves an existing OMP in place. When missing, it downloads
the upstream standalone OMP 19.7.0 and verifies its pinned checksum list.
For a fully offline installation, supply `--no-omp` and provision OMP on the
selected workers separately. The installed application needs no Go or Node
toolchain. Git tasks need Git and the project's actual build tools.

Run `omp` in a trusted directory as the worker user. Use `/login` or select an
existing local model with `/model`. Check the active profile, then exit OMP.
Skip chat integrations on first setup until you have a project ID.

```sh
catdori setup
catdori start
catdori health
catdori doctor
catdori dashboard
```

Open the displayed loopback URL. Sign in using the contents of the indicated
private token file. The defaults are `http://127.0.0.1:7737/` and
`~/.catdori/admin.token`. Use an SSH tunnel or a TLS reverse proxy for remote
access. Keep the token, profile and plaintext backups outside project trees.
Health covers the hub. The doctor command also probes local OMP and workers
have separate availability states.

## Run a task

From a trusted Git checkout outside the CatDori data directory, run the
following commands. The example uses `jq` to extract the project ID. Actual
model calls can incur charges. Choose a provider and configure limits first.

```sh
project=$(catdori project add demo "$PWD" --worktree --json | jq -er .id)
catdori model list
catdori task create --project "$project" --kind question "Which command runs this project's tests?"
catdori task list
catdori session list
catdori usage --json
```

Register a **different** trusted checkout with `--test-arg make --test-arg check`
if its `make check` builds and tests a clean checkout. A write task then
produces a branch, a SHA-bound test receipt and a separate review session.
Inspect `catdori task evidence TASK_ID`. A local commit stays available on
its task branch. A local revert alone cannot repair an already merged branch.
Configure publication only after reading the [Git guide](docs/operations/git.md).

Run `catdori task inspect TASK_ID` to locate a local worktree and check
the saved commit, tests and independent review. Large text changes are
reviewed in parts, followed by a final cross-file review. If a previous
version stopped at 96 KiB, [resume the existing review](docs/releases/v1.2.0.md).

Use `catdori --help` or append `--help` to any command. Use `--json` for
automation and a unique, stable `--request-id` when retrying a submission.
The [HTTP API](docs/api/README.md) documents authorization and lifecycle rules.

## Operator reference

| Concern | Guide |
| --- | --- |
| Sessions, custom providers, 9router-go, MCP and skills | [OMP](docs/operations/omp.md) |
| GitHub verification, merge permission and repository watch | [Git and GitHub](docs/operations/git.md) |
| Task planning, thinking, failover and native workflows | [Routing](docs/operations/routing.md) |
| Worker scopes, host keys, admission and recovery | [SSH workers](docs/operations/workers.md) |
| Discord, Telegram and Slack | [Channels, buttons and artifacts](docs/operations/messaging.md) |
| Access, approvals, logs, usage, incident history and schedules | [Dashboard](docs/operations/dashboard.md) |
| Linux user service, startup and optional update timer | [systemd](docs/operations/systemd.md) |
| Offline recovery and upgrades | [Backup and restore](docs/operations/backup.md) · [Update and rollback](docs/operations/update.md) |

Only trusted operators should submit tasks. Tools, extensions and project tests
run with the worker account's privileges. Worktrees isolate changes. For
separate trust domains use dedicated accounts, machines and hub instances.
Provider prices and token counts can be missing. Use upstream spending limits
alongside the hub's UTC budget reservations.

## Build and verify

Use the Go version in `go.mod`, Node.js 24 and npm. Run `make build` to
generate the web assets and `bin/catdori`. Run `make check` for type checks,
tests, race detection, static analysis, packaged UI smoke and installer
recovery. The [developer guide](docs/development/README.md) covers browser,
OMP and SSH tests, release builds and supported platforms. Verify the published
artifacts against their checksums and release record.

[Architecture](ARCHITECTURE.md) · [Execution states](docs/architecture/state.md) ·
[Source comparisons](docs/analysis/README.md) · [Third-party notices](THIRD_PARTY_NOTICES.md) ·
[Changelog](CHANGELOG.md) · [Release process](docs/releases/README.md)
