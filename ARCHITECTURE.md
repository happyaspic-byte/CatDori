# CatDori architecture

CatDori runs as a single Go hub with an embedded React application. It delegates
every inference to an unmodified OMP executable. The same CatDori binary starts
detached local attempts and accepts one framed request over SSH on remote hosts.
The CLI and browser share a versioned HTTP API.

```mermaid
flowchart LR
  browser[React + TypeScript] <-->|REST + WS| hub
  cli[catdori CLI] -->|authenticated REST| hub[Go hub]
  bots[Discord / Telegram / Slack] <-->|outbound HTTPS / WS| bridge[Bot adapters]
  bridge <--> hub
  bridge <--> db[(SQLite WAL)]
  hub <--> db
  hub <-->|Issues, PR, checks| github[GitHub]
  hub --> policy[Routing + resource guard]
  hub <-->|local call or SSH stdio| worker[Worker ledger]
  worker --> job[Detached execution]
  job -->|official RPC v2 + extension| omp[OMP]
  omp -->|profile / MCP / skills| providers[Operator's providers]
  job --> git[Worktree / verification]
  git -->|approved branch| github
```

## Boundaries

| Code | Responsibility |
|---|---|
| `cmd/catdori`, `internal/cli`, `internal/instance` | Process lifecycle, protected home directory, CLI and user service |
| `internal/hub` | Single database owner, scheduler, lifecycle, conversations, policy, REST, browser authentication, WS invalidation |
| `internal/routing` | Task intent, stage graph, priority and admission, timeouts, retry classes and workflow predicates |
| `internal/worker` | Host sampling, pinned identity, local and OpenSSH transport, execution, event log, inbox and durable receipts |
| `internal/omp` | OMP compatibility, RPC UI adapter, extension observer, usage and activation evidence |
| `internal/gitops` | Isolated Git work, trusted verification command, SHA validation, GitHub API and merge policy |
| `internal/messaging` | Channel/user ACLs, transport replay, durable inbound/outbound queues, buttons, artifacts |
| `internal/maintenance` | Snapshot and restore, integrity gates, release metadata, binary swap and rollback |
| `web` | Same-origin dashboard embedded into the release binary |

## Data and concurrency

A process lock protects a private home directory. The hub opens one SQLite
connection, with WAL, synchronous FULL, foreign keys, a busy timeout and immediate
transactions. A versioned schema migration runs before accepting traffic.
`records(kind,id,parent,data)` stores typed documents with compound primary key
and parent lookup. Indexes enforce one active attempt per agent and distinct
worker identities. The messaging spool has its own tables on this connection.
Never block a transaction on SSH, HTTP, a Git process or OMP.

Each task belongs to one project. Its planned steps share a stage number for
parallel read-only work. Only a principal role can edit. A dedicated session
tracks each model-backed step. A worker task ID isolates the Git checkout, a
session ID selects the transcript, and a separate attempt ID identifies one
dispatch. The handoff contains bounded prior results with their origin.
The independent Git reviewer receives the task request and the exact
base-to-head diff without the writer transcript. For large text changes the
worker redacts and partitions the patch locally. Its digest covers both
revisions, the complete original patch, the ordered review inputs and the
file index. The hub persists the counts, digest and bounded observations.
A successful part receipt advances the cursor in the same transaction that
finishes the session and queues a fresh one. The scheduler applies normal
worker, model and budget policy to every turn. Only the final cross-file
verdict can populate review evidence for the commit. Git publication,
regression and cleanup are program steps and incur no agent calls.

Each claim is committed before launch. The worker rejects any change to an
accepted request under its attempt ID and keeps a monotonic sequence of events.
The hub commits usage deltas, pending dialogs, checkpoints and the last cursor
together. It acknowledges a terminal receipt only after persistence. A lost
start response can be retried with the original immutable request. An uncertain
owner is reconciled on that same host. Confirmed terminal failures can be
classified for a bounded retry. Lost executors with unknown effects require
inspection before operator retry. This design avoids promising exactly-once
side effects for arbitrary tools or remote providers.

## Policy and trust

An operator able to submit work can cause real code execution. Only enroll
trusted operators, repositories, OMP extensions and project commands. Isolate
teams with independent Unix accounts or machines, checkout roots and hubs.
Worktrees separate changes and a read-only agent has a restricted tool list.
Neither mechanism is an OS security boundary. An agent running as the hub user
can potentially read that user's files. Prefer a separate SSH worker account
for repositories whose tools may read local configuration. Never run as root.

The hub listens on numeric loopback IPs. For remote access use an authenticated
TLS reverse proxy preserving Host, Origin, cookies and WebSocket upgrades, or
a private SSH tunnel. Random bearer secrets are exchanged for process-local
browser sessions. Access tokens, OMP sessions, traces, prompts and backups
are sensitive. Masking reduces accidental exposure and cannot guarantee removal
of every secret. Never paste credentials into requests. The hub reads no
model API keys from dashboard fields. OMP owns the provider profile.

## Detailed references

- [State machine and recovery](docs/architecture/state.md)
- [HTTP and WebSocket API](docs/api/README.md)
- [Worker operation](docs/operations/workers.md)
- [Git evidence and merge policy](docs/operations/git.md)
- [Design decisions](DECISIONS.md)
- [Reference comparison](docs/analysis/README.md)
