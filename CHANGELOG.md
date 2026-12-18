# Changelog

## Unreleased

- Added a GitHub repository watch layer (`internal/githubwatch`) that polls
  registered repositories on the hub's duty loop (default 300 seconds) and
  records each pull request head or issue update once under a durable
  deduplication key. Open pull requests and issues become ordinary read-only
  `review` or `analysis` tasks; `act` mode may request fix tasks and post one
  summary comment per completed task. GitHub text is fenced as untrusted data
  in prompts. `observe` mode makes no GitHub write requests and never
  schedules writable work. Manage watches with `catdori watch add`, `list`,
  `show`, `update`, `items` and `remove` commands and the admin-only `watches`
  API routes.
- Made merge permission explicit as the **Merge permission (Auto-merge)**
  switch in project settings (with the `auto_pr` and required-check
  prerequisites and admin-only access), and added `catdori project update ID`
  with `--auto-merge=true|false` and the other project flags. Watch tasks
  never bypass the existing merge gate: with `auto_merge=false` they stop at
  the pull request awaiting manual merge. See the [Git guide](docs/operations/git.md).
- Archive completed, failed or canceled tasks from the Kanban Finished column
  (individually or by selecting all) or a task's detail page. Archived tasks
  are hidden from the default task list and Kanban; the Archive filter shows
  archived tasks only or all tasks. Archiving never deletes evidence, usage or
  review history. `catdori task list --archived all|only` and
  `GET tasks?archived=all|only` show archived tasks through the CLI and API.
  See the [dashboard guide](docs/operations/dashboard.md).

## 1.2.0

- Split large text changes into resumable, read-only review sessions with
  a final cross-file verdict for the original commit. Each session goes
  through the scheduler and budget checks. See [review recovery](docs/releases/v1.2.0.md).
- Added `catdori task inspect ID` to locate committed local work and check
  test and review evidence. Use `--path` for a checkout with matching HEAD.
- Show missing project and task fields, accept GitHub clone URLs in the
  project editor and explain why tasks wait for workers. The dashboard
  distinguishes partial reviews, verification failures and final approval.

## 1.1.1

- Fixed a worker failure when OMP 19.7.0 announces a retry with a fractional
  delay. CatDori now rounds the displayed wait up to a whole millisecond.
  OMP still schedules the retry and reports its outcome.

## 1.1.0

- Added project model lists for automatic assignment, retry selection and
  manual overrides across the dashboard, CLI and worker sessions.
- Added Persistent thinking as a project default or a task, role and session
  choice. Added separate admin opt-in for project tool auto-approval.
  Existing projects keep their original approval policy.

## 1.0.0

- Added a portable Go hub, SQLite WAL storage, local CLI, authenticated REST
  and WebSocket API and an embedded bilingual React dashboard.
- Integrated OMP RPC sessions, native workflows, optional Superkit, role-based
  routing, context controls, cost tracking, limits and failover.
- Added priority and dependency scheduling, durable local and SSH attempts,
  host resource admission, approval handling, recovery and operator alerts.
- Added project-scoped Discord, Telegram and Slack controls, task replies,
  conversation history and result delivery.
- Added Git worktrees, commit-bound tests and independent review, GitHub
  issues, PR and CI checks, opt-in gated merge, regression and revert support.
- Added private installation, diagnostics, systemd user service, backup and
  restore review, verified upgrades, rollback and portable release checks.

### Reliability checks

- Accounted for task names when OMP appends their usage records. A paid
  name can exhaust the balance just before a second name's HTTP retry.
  Preserved the session listener installed by a profile extension.
- Waited for OMP's daemon on npm workers with extensions. Asked OMP to
  save new sessions before reporting readiness. Checked existing history
  and tested storage for new read-only reviews with extensions disabled.
- Kept child jobs cancellable while task names settled. Checked retries
  during parallel delegation, delayed compaction until the balance was
  clear and blocked replay and commits on an unconfirmed charge.
  Recognized explicit names supplied through OMP's `eval` agent.

- Counted paid task labels toward OMP's compaction limit. Disabled model
  fallback on turns with tools and a cost limit. Cancelled pending label
  retries at exhaustion and verified when OMP skips the display summary.

- Skipped separate thinking and stop classifiers on turns with a cost
  limit, checked native task-label charges and prevented automatic commits
  after a manual compaction was refused for lack of funds.

- Included background charges from nested and resumed OMP tasks. Retained
  measured usage when a child was interrupted and tested the remaining
  daily budget after a hub restart.

- Allowed for a slow OMP cold start followed by protocol negotiation. Kept
  caller deadlines and cancellation, and identified startup timeouts that
  occur before CatDori sends the task prompt.
- Kept a new OMP daemon available for two idle minutes between model
  discovery and a slow first launch. A failed session write or abnormal
  shutdown stops automatic retries, model failover and ordinary resume
  even when paired with a transient provider error.
- Isolated OMP test profiles from EC2 and local provider discovery.
- A rejected worker request cannot run again if a delayed copy arrives.
  An unconfirmed control produces a warning. Terminal usage receipts recover
  metering gaps without charging the same interval twice. Pending replies
  at cancellation count toward model usage and the next budget decision.
  Late text, approvals and workflow notices cannot change the closed turn.
- Count each billed empty reply once across native retries. If OMP
  exhausts recovery, the worker retains any edits for inspection and stops
  before committing or starting the project's tests.
- Track summary costs by native entry ID during questions, reviews and
  edits. If cancellation interrupts a summary or its usage lookup, retain
  confirmed charges and mark the total incomplete. Read-only sessions
  keep their original tool restrictions. Include background summaries in
  the next budget decision even when OMP leaves them out of the conversation.
- Preserve daily and monthly limits when resuming a delegated turn. A late
  cost refusal stops the worker before commit. A session storage failure
  retains measured charges and flags the remaining cost as unknown.
- Review and delivery are scoped to the task and destination. The hub checks
  the reported merge commit and refreshes CI after regression.
- New schedules require explicit activation. Weekly upgrades skip stopped
  services. An installed binary cannot be replaced or removed while another
  hub home is using it.
