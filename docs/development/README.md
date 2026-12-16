# Build and develop CatDori

Start in a clean Git checkout and read [AGENTS.md](../../AGENTS.md). The
Linux release host uses Bash, Make, Git, the Go version in
[go.mod](../../go.mod), Node.js 24.22.3 and npm. Install a C compiler for
the Go race runtime. The distributed executables use Go's pure Go SQLite
driver and build with CGO disabled. No host-specific paths or global
JavaScript packages are required.

| Tool | Used for |
| --- | --- |
| Go 1.27.5 | Hub, CLI, SSH agent, DB, OMP RPC adapter and tests |
| Node.js 24 and npm | Dashboard, type checking, Playwright, asset and binary verification |
| OpenSSH, Git, curl, unzip | Real loopback process tests and pinned external tools |
| OMP 19.7.0, optionally Superkit 0.7.6 | Runtime tests. The integration script provisions npm OMP and Bun temporarily |

Use the official Go and Node releases for the build host, verify their
published checksums and put the selected tools first on PATH. Cache the Go
module and build directories and npm's cache in the environment. Keep
`HOME`, SSH keys, tokens, OMP profiles and hub data out of those caches.
For a cloud workspace without write access to the default cache directories,
a private writable cache root works on a fresh Ubuntu checkout.

```bash
umask 077
cache=$(mktemp -d)
export GOPATH="$cache/go" GOCACHE="$cache/build" npm_config_cache="$cache/npm"
export PLAYWRIGHT_BROWSERS_PATH="$cache/browsers"
go version
node --version
npm --version
go mod download
go mod verify
make build
bin/catdori version --json
```

`make build` runs npm's clean install from the web lock, TypeScript, Vite,
license collection and Go compilation. Standalone Go commands need the web
build first because [web/embed.go](../../web/embed.go) embeds generated files.
Use `make web` after front-end changes. Do not commit generated assets.

## Develop locally

Use a dedicated, disposable project checkout and a private hub home. The
development service can still invoke real tools and models if given credentials.
Use the [local test fixtures](../testing/e2e.md) for offline development.

```bash
export CATDORI_HOME="$(mktemp -d)/hub"
bin/catdori init --listen 127.0.0.1:17837
bin/catdori start
bin/catdori status
bin/catdori dashboard
```

The dashboard is embedded. To use Vite hot reload with the same hub, run
`CATDORI_DEV_HUB=http://127.0.0.1:17837 npm --prefix web run dev` from a
separate terminal. Keep the development server on loopback. The proxy includes
WebSocket upgrades. After testing, run `bin/catdori stop` from the original
shell and retain the temporary directory until worker receipts are settled.

## Source map

| Location | Responsibility |
| --- | --- |
| [cmd/catdori](../../cmd/catdori), [internal/cli](../../internal/cli) | Command tree, setup, daemon lifecycle, local certificate pinning and service management |
| [internal/instance](../../internal/instance), [internal/maintenance](../../internal/maintenance) | Private files, accounts, locks, backup, restore, upgrade and recovery |
| [internal/hub](../../internal/hub) | Transactions, admission, duty cycles, outbox, API, Git gate and evidence history |
| [internal/routing](../../internal/routing) | Task kind, roles, plan, workflow proof, resource scoring and failure classification |
| [internal/worker](../../internal/worker) | Local and OpenSSH transport, execution leases, durable events and host capacity |
| [internal/omp](../../internal/omp) | Native RPC, profile discovery, extension signals, tools, usage and controls |
| [internal/gitops](../../internal/gitops) | Worktrees, deterministic tests, GitHub checks, PRs, merge, regression and revert |
| [internal/messaging](../../internal/messaging) | Provider protocols, identity, durable delivery, buttons, threads and files |
| [web/src](../../web/src) | React pages, translations, typed wire objects and state invalidation |
| [tests/e2e](../../tests/e2e), [scripts](../../scripts) | Process tests, dependency manifests, build and recovery checks |

## Change discipline

- Run `gofmt` on touched Go files. Keep the service's published JSON fields
  compatible or introduce a new API version. Reject unknown or newer database
  versions until a transactional migration and recovery test exist.
- Add a deterministic test for every retry, crash, race or reordering fix.
  Use temporary directories and disposable local repositories. Preserve one
  immutable attempt ID across transport retries. Keep network I/O outside
  hub database transactions.
- Update the OMP SDK and external integration pins together after checking
  native feature behavior and upstream source. Preserve the optional
  Superkit path. A response claiming activation is insufficient.
- Keep translation pairs, accessible names, keyboard navigation and the
  narrow layout covered. Keep simulated data in tests. Refresh operations
  and implementation guidance with the corresponding change.
- Run [verification](../testing/README.md) before merging. Build release
  packages from a clean Git commit as described in the [release runbook](../releases/README.md).
