# Execution and recovery

The scheduler runs a short duty cycle once per second, also waking on state
changes. Hourly housekeeping records activity, rotates old telemetry and
sends an operations summary for projects with open jobs. Due repository
watches poll GitHub and completed act-mode watch tasks schedule one summary
comment on the duty cycle. No model is called
for heartbeats, idle checks, scheduling, metrics, budget checks or Git polling.

| State | Entry | Exit |
|---|---|---|
| queued | Created, scheduled, resumed, retry or next Git stage | Reserve, block, pause or cancel |
| blocked | Dependency incomplete, budget exhausted, unavailable resource or missing capability | Reassess automatically on duty cycles, reprioritize or cancel |
| running | Immutable attempt owned by a worker | Events and terminal receipt, pause, cancel or dialog |
| waiting | Pending question or authorization | Admin answer, OMP dismissal, cancellation or end of attempt |
| paused | Operator interrupted an attempt or suspended a queue entry | Resume after old receipt is reconciled |
| review | Pushed task awaiting GitHub evidence or merge | Merge triggers regression, closure or stale SHA fails |
| completed | Accepted final result, required Git gates and any post-merge checks | A single read-only chat may receive another turn |
| failed | Nonretryable error, exhausted retries, missing evidence or uncertain effects | Investigate, then explicitly retry when safe |
| canceled | Cancellation requested | Wait for any outstanding receipt before retry |

## Identities and retention

A project declares the allowed local path and relative remote overrides.
A worker identity is created in its private ledger. On first use, the worker
serializes WAL conversion and schema initialization with an OS file lock.
Waiters honor caller cancellation and a five-second bound on lock acquisition,
then reread the schema version. Opening an initialized ledger skips this lock.
Reusing a hostname with a different ledger cannot retrieve an earlier receipt.
In-flight SSH calls use the stored target. New dispatch is distinct from
retransmission, even after a hub crash. A unique attempt digest, a worker
session constraint and an execution lease prevent replay. Worker deletion
is denied while it owns outstanding work.
An explicit admission rejection is recorded before the worker replies. When
a previous start may still be in flight, a rejected replay makes the hub
request cancellation of the original ID and poll for its definitive receipt.
A prior success still wins. Neither a timeout nor a missing reply permits a
new dispatch. Do not reset the worker ledger as a way of clearing an incident.

Each ORM-free hub transaction handles a bounded group of reads and writes.
The records table contains project, worker, task, session, agent, active,
command, dialog, message, usage, evidence, pull, schedule, log, watch,
watch_item and recovery
documents. Typed decoding is internal to the binary. Use API version 1 for
integration instead of writing SQL. The latest 500 logs are shown in snapshots.
Keep backups, monitor disk occupancy and archive retired projects. Sessions,
tasks and usage retained for audit can grow over time.

## Budget and routing

The hub tracks per-turn input/output and cache reads/writes, the actual model,
worker, session, task, project, attempt, provider and timestamp. USD values are
reported estimates from OMP. A missing price or insufficient token evidence is
marked unknown. Provider invoices, OMP capability probes, external tools and
third-party charges can differ from these figures. The cost limits are admission
and OMP session controls, never hard guarantees on an upstream account.

The hub reconciles received deltas against the final receipt of each attempt.
Only positive missing differences are added. If an executor disappears during
inference, a separate unknown record flags incomplete accounting. An
attempt canceled or interrupted after OMP readiness and before any metering
also remains unpriced. This marker does not imply a saved OMP conversation.

Daily and monthly windows reset at UTC boundaries. Zero disables a bound.
Positive estimates reserve that amount per turn. With a limit enabled but no
estimate, a turn conservatively reserves the remaining balance. Accepted
deltas replace reservations and settlement releases unused capacity.

The hub passes only the current reservation in `turn_budget`. A worker
translates it into OMP's absolute `--max-cost` by adding the starting
spend in the native root journal. The hub also counts calls from child
sessions that can be missing from that journal. Adding the hub total
would make that difference available again on retry or resume. The
worker still understands `max_cost` on previously issued jobs as an
absolute limit. Upgrade the hub and workers together.

The worker checks a positive starting balance against the opened session
before submitting the prompt. An edit uses the extension API. A read-only
turn rechecks the selected file without enabling extensions. OMP charges
requests when they finish. Concurrent calls can exceed the allowance
before the next check. Use provider-side quotas too.

Before reporting readiness, the worker checks the selected file's
location, native session header and append access. The embedded observer
asks OMP to materialize new history. The npm build first connects to
its session daemon, including on multi-core workers. A read-only review
keeps extensions off. If OMP defers file creation for a new review,
the worker creates and removes a separate empty file in its private
session directory. The repository stays untouched. These checks cannot
predict later storage errors or loss of the write lease.

On limited turns OMP 19.7.0 can journal a classification without adding
its price to the running gate. The adapter resolves `auto` to OMP's
current effort before sending the prompt, also on live model changes.
The extension does the same for native subagents. A temporary overlay
limits other background judgments. See [the operator settings](../operations/omp.md).

OMP can still generate a paid label for a delegated task. The extension
checks the native usage statistics across the live sessions, keeping the
final contributions from closed sessions. It excludes inherited child
history and usage copied into the parent's task result. It deducts new
label charges once from the native in-memory threshold. The gate then
sees the same balance for each compaction request. Two summaries may be
admitted together before they queue for a single provider slot. A short
display summary that needs their outputs gets a separate check.

An empty label cannot switch to a fallback model on a limited turn with
tools. A transient error can retry on the same model. At exhaustion, a
session with a pending label cancels its running task jobs using OMP's
async job API. Blocking tasks share the prompt's abort signal. The root
reports a refusal scoped to this turn. A child stays cancellable while
its final reply is waiting for a label. At turn end and before compaction,
an unresolved charge has a ten-second deadline. Expiry reports
`cost_unconfirmed`, blocks automatic retry and retains all known charges
with an incomplete total. The adapter drains late reports, preserves
storage errors and rechecks the balance before manual compaction.

While a title is outstanding, the observer checks indexed spend when OMP
announces a new usage entry. It can cancel another title before its HTTP
retry timer runs, even with all foreground requests in flight. OMP 19.7
exposes a single append listener on its exported `SessionManager` class.
The adapter checks the runtime class and slot, chains the current
listener after profile setup and releases its own listener at shutdown.
It handles charges even if the existing callback throws.

Each request also checks again after pending I/O gets a turn. Network
response time, journal visibility and cancellation are distinct events.
An atomic journal batch can defer notification. An extension taking
exclusive control of the listener during a task can interrupt observation.
Already admitted requests and a busy OMP event loop can delay enforcement.
Provider limits remain essential for a hard ceiling.

An asynchronous prompt can report completion while its children are
running. A `cost-gate` error on either stream prevents a subsequent
commit even if the earlier `prompt_result` said `completed`. If OMP
fails to save the session or exits abnormally, preserve the amounts
already measured and mark the total incomplete. Each marker has zero
monetary value and survives receipt replay.

User, cron and messenger sources are recorded separately. Cron expressions use
five UTC fields. Schedules default to disabled. A late restart coalesces missed ticks for a schedule. Each
enqueued task and next timestamp are committed atomically. Schedules never
inherit approval from the text of earlier jobs.

## Evidence boundaries

- Workflow activation comes from current-turn extension or RPC signals.
- Done claims are candidate outputs. A failed worker, unobserved workflow or
  missing required Git evidence cannot be promoted by model prose.
- The configured project command is a single argv vector. Operators should use
  a trusted script that builds and tests the relevant target and fails on
  empty test selections. The hub persists exit code, duration, SHA, command
  digest and output digest. It cannot infer test coverage from exit code alone.
- A publication gate uses the same exact commit for build/test, independent
  review, remote branch and checks. Recheck on GitHub before merge. Changed
  revisions invalidate evidence. Never apply approvals from a previous head.
- Independent model review is an additional signal. Maintain required human
  reviewers and protected branches for sensitive releases.
- Backup restores suspend dispatch, bot queues, merges and schedules until a
  trusted operator reviews the state and reactivates offline.
