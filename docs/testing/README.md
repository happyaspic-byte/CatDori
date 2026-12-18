# Verification guide

Use a disposable non-root account. Start with the [build prerequisites](../development/README.md).
The tests provision local fixtures. Never point a release test at a personal
repository, a live chat room or a billable account.

## Local checks

```bash
make check
web/node_modules/.bin/playwright install --only-shell chromium
npm --prefix web run test:e2e
npm --prefix web run test:hub
```

`make check` installs the locked web dependencies, runs TypeScript, Vite,
Go compilation, dashboard unit tests, `go vet`, uncached Go race tests, the
embedded-asset smoke test and the isolated installation lifecycle. A plain
`go test ./...` omits the opt-in process suites. If Chromium is already
installed, use `export CHROMIUM_PATH=/absolute/path/to/chromium` instead of
installing a Playwright browser. Run browsers headlessly.

| Scope | Evidence | Boundary |
| --- | --- | --- |
| Scheduler and API | [Hub](../../internal/hub) transactions, concurrent idempotent requests, dependency cycles, policy changes, roles, rate limits, dialog expiry, HTTP and WebSocket invalidation | Real SQLite, local HTTP. Controlled worker clocks and receipts in hub unit tests |
| Native workflow selection | [Routing](../../internal/routing) task classes, dynamic slots, capacity, retries, estimates and required proof | Deterministic policy tests. Native activation has its own process tests |
| OMP sessions | [OMP adapter](../../internal/omp) with installed CLI, live model changes, resume, role lookup, discovery, tools, image input, compaction, cost cap, extension and MCP | Actual OMP and optional Superkit. Model replies, usage figures and gateway origin come from fixtures |
| Task delivery | [Worker](../../internal/worker) ledger leases, cancellation and replay. [End-to-end suite](e2e.md) with foreground hub kills, independent Git reviewer, parallel advisors and lost SSH replies | Local processes and a real ephemeral loopback sshd. No production WAN or physical host outage |
| Messengers | [Provider tests](../../internal/messaging) for Discord Gateway resume, forums, Telegram long polling and topics, Slack Socket Mode, threads, uploads and role-bound buttons | Local HTTP and WebSocket servers. External bot permissions and account-specific rate limits require deployment checks |
| GitHub | [Git tests](../../internal/gitops) and [publication gate](../../internal/hub/gate_test.go) for changes after review, CI, merge, regression, cleanup and rollback | Real disposable Git repositories. GitHub API fixtures control failures. Repository release operations are separate evidence |
| Operations | [Maintenance](../../internal/maintenance), [CLI](../../internal/cli) and [installer exercise](../../scripts/install-smoke.sh) | Real binary swaps, checksums, backups, corruption rejection, recovery and removal. User-service fixtures do not demonstrate a live systemd login or reboot |
| Browser | [Dashboard tests](../../web/tests) with Korean and English, light and dark, narrow screens, keyboard, accessibility, stale views and failures | `test:e2e` uses controlled API responses. `test:hub` uses the compiled Go program and a temporary real database |

## Process and endurance gates

```bash
CATDORI_BINARY="$PWD/bin/catdori" ./scripts/verify-integrations.sh
```

The script installs OMP and Bun into a fresh directory from
[the integration lock](../../scripts/omp-tests/package-lock.json), verifies
the Superkit ZIP and runs the real-process suites serially. Use
`SUPERKIT_ARCHIVE=/absolute/path/to/omp-superkit-0.7.6.zip` for an offline copy.
With a separate upstream standalone OMP on PATH and the unpacked Superkit
directory, repeat the tests using the Go race runtime.

```bash
export CATDORI_BINARY="$PWD/bin/catdori"
export CATDORI_OMP_TEST=1 CATDORI_SSH_TEST=1
export CATDORI_OMP_TEST_SUPERKIT=/path/to/omp-superkit
go test -mod=readonly -race -count=1 -p 1 -timeout=20m -v \
  ./internal/omp/... ./internal/worker/... ./tests/e2e/...
CATDORI_SOAK=1h go test -mod=readonly -count=1 -run '^TestSoak$' \
  -timeout=75m -v ./tests/e2e
```

The soak checks the real hub API and ledger at short intervals for an hour.
It fails on idle inference, drift in task, session or usage counts, or a hub
process exceeding 300 MiB RSS or 128 descriptors. The hub's RSS excludes
separate model, worker and browser processes. Test timeouts must include
startup and teardown. Record all skips separately.

## Reproducing review recovery

`TestCompiledLargeReview` uses a disposable Git repository and a local model
fixture with the compiled hub and real OMP. It rejects the second part once,
checks the inspection command and restarts the hub. The test requires the
same writer commit and test evidence after retry and a separate cross-file
review before completion. To exercise an upgrade, supply a verified local
1.1.1 binary for the first failed review.

```bash
CATDORI_PREVIOUS_BINARY=/absolute/path/to/catdori-1.1.1 \
CATDORI_BINARY="$PWD/bin/catdori" CATDORI_OMP_TEST=1 \
go test -mod=readonly -count=1 -run '^TestCompiledLargeReview$' -v ./tests/e2e
```

## Measurements

```bash
go test -mod=readonly -run '^$' -bench . -benchmem -benchtime=2s -count=3 \
  ./internal/hub ./internal/worker
```

Use three runs on the same revision and report the median of the three
per-operation times, with the machine, CPU quota and any concurrent load.
The [query fixture](../../internal/hub/performance_test.go) seeds 500 tasks,
agents and sessions and 1000 usage entries. It includes database reads and
JSON encoding. It bypasses the HTTP dashboard cache, network and browser.
Admission persists a distinct request each time. Worker measurements cover a
durable event append or local ledger open and poll. They do not predict SSH
or model latency. Keep service sampling percentiles separate from Go benchmark
means.

## Release evidence

See [the Korean development record](results.ko.md) for measured values and
the distinction between the initial review, the fixed scenarios and the final
distribution. The [Linux process regressions](../../internal/hub/receipt_process_linux_test.go)
use a local RPC peer and the actual detached worker to reproduce delayed
starts, interrupted usage writes and an undelivered follow-up.

Record the commit, platform, tool versions, commands, pass and skip counts,
native target runs, digest verification and limitations together. Publish
the exact release record next to the [packages](../releases/README.md). A
successful cross-build alone does not establish that the executable runs
on that target.
