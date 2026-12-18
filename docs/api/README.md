# CatDori HTTP API v1

The hub listens on loopback, normally `http://127.0.0.1:7737`. Use the same
origin as the dashboard. Remote access requires a trusted SSH tunnel or TLS
reverse proxy that preserves the Host header and WebSocket upgrades. The CLI
uses a separate pinned local connection. For integrations use the HTTP routes
below. Keep the hub's private control files out of client applications.

## Connect

`GET /healthz` is an unauthenticated database liveness probe. The body reports
`status` and `version`. The value `restore_review` means the hub is quarantined
after a restore. Inspect it and follow [recovery](../operations/backup.md)
before resuming writes. Database failure returns HTTP 503.

All following paths are relative to **/api/v1/**. Send
`Authorization: Bearer <user token>` on programmatic requests. Every non-GET
also requires `X-CatDori: 1`, including login and logout. Send UTF-8 JSON
objects up to 256 KiB. Unknown input fields and trailing values are rejected.
Never put credentials in URLs or log full requests.

For a browser, `POST login` takes `{"token":"…"}` and issues a 12-hour,
same-site, HTTP-only session cookie scoped to the API. `POST logout` revokes
that session. Restarting the hub clears browser sessions. Cross-origin browser
requests are rejected. Use an individual account for each person or client.

This read-only example uses a private file, sends no token on the command line
and keeps the URL on loopback. Set `CATDORI_TOKEN_FILE` to an account token
file for normal use.

```python
import json, os, pathlib, urllib.request

path = pathlib.Path(os.environ.get("CATDORI_TOKEN_FILE", "~/.catdori/admin.token")).expanduser()
req = urllib.request.Request("http://127.0.0.1:7737/api/v1/status")
req.add_header("Authorization", "Bearer " + path.read_text().strip())
with urllib.request.urlopen(req, timeout=5) as response:
    print(json.load(response)["tasks"])
```

| Access | Scope |
| --- | --- |
| Viewer | Authenticated reads across this hub, including project paths, task text, prompts after masking, usage and messages |
| Operator | Viewer plus tasks, sessions, schedules, pull refresh and project lesson resolution |
| Admin | All operations including project policy, issues, workers, approval decisions, revert and settings. Shutdown additionally requires an admin bearer token |

Use separate hubs for separate trust domains. Messenger identity and project
bindings are configured independently. Account creation and revocation use
the offline CLI. Sensitive service credentials are outside the settings API.

## Read resources

Successful reads return HTTP 200 and the requested JSON object or list.
IDs are opaque. Timestamps are UTC RFC 3339 unless a field documents a provider
value. Values such as a missing final time or an unavailable model can be
empty. Use the string ID to join resources.

| GET path | Result |
| --- | --- |
| `health`, `status` | Hub identity and account, or task counts by state, workers, project and session counts, integrations and restore status |
| `snapshot` | Dashboard resources in one consistent database view, caller identity and, for administrators, account names and roles |
| `projects`, `projects/{id}` | Project configuration including local root, remote overrides, Git and test policy |
| `projects/{id}/issues`, `projects/{id}/lessons` | GitHub issues or local incident history with recurrence and resolution |
| `workers`, `workers/{id}`, `workers/{id}/samples` | Capacity, last probe, scoped projects and recent telemetry. Memory and disk are MiB |
| `tasks`, `tasks/{id}` | Latest active tasks first, or one task with assigned worker, progress, result, commit, status reason and `archived_at` when archived. Add `?archived=all` to include archived tasks or `?archived=only` for archived tasks alone; an unknown value returns 400 |
| `tasks/{id}/attempts` | Active and terminal attempts in start order, with heartbeat, stage, delivery misses, observed SHA and optional test receipt |
| `tasks/{id}/evidence` | Accepted build, independent review, publication, merge, regression and revert evidence |
| `agents`, `sessions`, `sessions/{id}` | Planned and assigned roles, workflow proof, model and thinking, active context and usage totals |
| `sessions/{id}/messages` | Chronological operator, assistant, tool and system messages |
| `models`, `workflows` | Per-worker OMP capabilities, workflow availability and required tools |
| `approvals`, `pulls`, `pulls/{id}` | Dialogs and GitHub state with head, base, mergeability and named CI results |
| `schedules`, `settings`, `integrations` | UTC timers, role and admission policies, connector status |
| `watches`, `watches/{id}`, `watches/{id}/items` | Repository watch registrations and up to 200 recent recorded items with their deduplication key, task, decision and outcome |
| `usage`, `logs` | Metered deltas by attempt and the latest 500 audit and diagnostic events |

The snapshot's `active_attempts` counts current hub reservations across all
workers. Compare it to `settings.max_agents`. A worker's `active` also takes
its latest probe into account and may differ from the hub count.

The snapshot always includes archived tasks with `archived_at` set so the
dashboard can toggle its archive view and open archived task details. The
`tasks` list hides archived tasks by default, and the `status` task counts
exclude them. Archiving is recorded as `task.archive` and restoring as
`task.unarchive` in `logs`; `archived_at` is omitted while a task is active.

A worker's `succeeded` state reports its execution result. The hub still
checks activation, tests and review before accepting a task. Inspect
`status`, `reason` and `evidence` together. The attempt ID links usage rows.
`attempt_number` starts at one for each agent and resets for a fresh
review part or the final cross-file review. A missing charge is identified
by `cost_known: false`, incomplete token reporting by `tokens_missing: true`.
Do not bill from unconfirmed values.

In task evidence, `author` and `reviewer` identify distinct sessions when a
writer and reviewer were assigned. Only a nonempty `review_sha` attests to a
Git revision. `merge_receipt_sha` is the commit in a successful merge reply.
The hub checks it against `merged_sha` from the pull request. A true
`needs_ci_refresh` indicates that regression completed and a subsequent PR
and CI observation is required before cleanup.

A split Git review adds optional `review_progress` to the task. It contains
`parts`, `approved`, `bytes`, `digest` and `complete`. The byte count describes
the original patch. The digest binds the ordered plan to the original
revisions. Attempt reports and review sessions may include `review_part` with the same plan
metadata and a one-based `number`. The final review has number `parts + 1`.
Even when `approved == parts`, wait for `complete` and check `review_sha`
against the task commit. A successful worker turn can still carry a
`verification:` error. The retry action resumes unfinished steps under the
original project policy. It never grants an approval.

## Write resources

Use `POST tasks` with a unique `Idempotency-Key` of up to 256 bytes. On a
transport failure repeat the **same bytes and key under the same account**.
Reuse with a different body yields 409. Other writes have no general
idempotency guarantee. Read the resulting state before retrying.

```json
{
  "project_id": "replace-with-registered-id",
  "title": "Inspect the build",
  "prompt": "Which commands run the tests? Cite the project files.",
  "kind": "question",
  "priority": 60,
  "max_retries": 1,
  "dependencies": []
}
```

| Method and path | Body or effect |
| --- | --- |
| `POST projects`, `PATCH projects/{id}` | `name`, `path`, optional worker ID to relative path map `paths`, `worktree`, argv array `test`, `repo`, `base`, `auto_pr`, `auto_merge`, `required_checks`, ordered `allowed_models` array of exact provider/model IDs. Policy changes require idle projects and disabled schedules |
| `POST projects/{id}/issues` | `title`, `body`. Creates a real issue on the configured repository |
| `POST projects/{id}/lessons` | `id` of unresolved lesson, `note` of up to 4096 bytes |
| `POST workers` | `name`, SSH `host`, dedicated absolute `root`, optional `slots` (1–32), `weight` (1–100), `projects` ID array |
| `PATCH workers/{id}`, `POST workers/{id}/probe` | Update slots, weight, projects or `status` (`draining` or `unknown`), or request a fresh asynchronous probe |
| `DELETE workers/{id}` | Remove an idle remote worker registration. Retains the remote files |
| `POST tasks`, `PATCH tasks/{id}` | Task input shown above plus optional `workflow`, `agent_count`, `model`, `thinking`, `estimate_usd`. Priority 0–100, retries 0–5, prompt 1–64000 bytes. Same-project dependencies must be acyclic |
| `POST tasks/{id}/{action}` | Empty object for `pause`, `resume`, `cancel`, `retry`, `archive`, `unarchive` or admin `rollback`. Wait for earlier receipts. `archive` accepts only completed, failed or canceled tasks; archived tasks reject other actions until `unarchive`. A rollback creates and tests a local revert |
| `PATCH sessions/{id}` | `model` and/or `thinking`. The worker confirms actual state asynchronously |
| `POST sessions/{id}/message` | `text` steers a running author or continues a completed single read-only conversation. Independent reviewers cannot be steered |
| `POST sessions/{id}/state`, `POST sessions/{id}/compact` | Request live OMP state or context compaction while running |
| `POST approvals/{id}/approve`, `POST approvals/{id}/reject` | `answer` when needed. For choices submit the exact option text. A settled or expired dialog cannot be answered again |
| `POST pulls/{id}/refresh` | Schedule another GitHub state check. Merge remains subject to policy |
| `POST schedules`, `PATCH schedules/{id}`, `DELETE schedules/{id}` | `project_id`, `name`, `prompt`, five-field UTC `cron`, optional `enabled` (false by default). Missed ticks coalesce into one run |
| `POST watches`, `PATCH watches/{id}`, `DELETE watches/{id}` | Admin only. `project_id`, optional `repo` (defaults to and must match the project repository), `mode` (`observe` default or `act`), optional `enabled` (true by default on create), `interval` seconds (30–86400, default 300) and `labels` filter. PATCH accepts any subset |
| `PATCH settings` | USD `daily_budget` and `monthly_budget` (zero disables), `max_agents` (1–32), `timeout_sec` (30–604800), `approval_mode` (`write` or `always-ask`), `superkit`, `roles` |
| `POST shutdown` | Graceful hub shutdown with an admin bearer token. Prefer `catdori stop` for managed services |

Example project PATCH body for two models returned by `GET models`

```json
{"allowed_models":["provider-a/model-1","gateway/provider-b/model-2"]}
```

Omitting the field on PATCH preserves the current policy. Send `[]` to
remove the restriction. Unrestricted projects omit this field on reads.
Within a restricted project, an omitted or empty task `model` uses
[project model selection](../operations/routing.md). Task and session
overrides must use an exact member of the list. An unavailable member
stays configured even while its worker is offline. Explicit session model
updates pin the selected ID. Omit `model` to change only the requested
thinking level. Omit `thinking` to preserve the requested level when
switching models. Compaction requests conflict with project model lists.
Check the session or attempt for the effective ID. The task retains its requested selector.

Project administrators can set `persistent` and `auto_approve` independently
on project creation and update. Both booleans default to false and are
omitted on reads when disabled. Send false to clear a flag. The first
defaults empty task thinking to `persistent`. Tasks, roles and sessions
can select `thinking: "persistent"` without changing permissions. The
second overrides the hub's approval default for writable turns, including
operator, scheduled and messenger work. See the [operator guide](../operations/dashboard.md)
for the trust boundary, OMP support and effective session level.

PATCH only fields you intend to change. A supplied `roles` object replaces
the map and a supplied `paths` replaces remote overrides. Each role accepts
`model`, `thinking` and up to eight `failover` selectors. Omit masked prompt
values when editing other fields. See [routing](../operations/routing.md) and
[Git policy](../operations/git.md) for effects and constraints.

Archive and unarchive are task mutations: operators and administrators can
call them, while viewers receive 403. Archived tasks keep their `tasks/{id}`,
`attempts`, `evidence`, usage and pull records readable. They do not change
the execution state and are never hard deleted.

Repository watches are managed by administrators; viewers and operators can
only read them and their items. The hub polls each enabled watch on its
interval (default 300 seconds) through the normal duty loop. A watch records
each pull request revision once, keyed by `repo#number@head_sha`, and each
issue revision by `repo#number@updated_at`; the key is durable across
restarts. New items become ordinary tasks through the same routing, budget
and verification pipeline: `review` and `analysis` are read-only, `edit` uses
the project's worktree, test, review and publication policy. `observe` mode
makes no GitHub write requests at all. `act` mode may post one summary
comment after a watch task completes and may request fix tasks for failing or
unmergeable same-repository pull requests or issues labeled `fix` or `bug`.
Automatic merging still requires the project's `auto_merge` merge permission
and the existing gate check; with `auto_merge` false the work stops at the
pull request.

## Observe and recover

Connect a WebSocket to `/api/v1/events` with the same authentication. On
connection and when data changes the server sends `{"event":"invalidate"}`.
Coalesce changes and fetch a fresh snapshot after invalidation or reconnect.
Use bounded reconnect backoff. Respond to protocol pings. Notifications do
not contain the record, a durable sequence or a transcript. Only HTTP reads
are authoritative. For per-attempt heartbeat monitoring, poll the task detail
route at a modest interval while active.

Writes return HTTP 200 and the changed resource or `{"ok":true}`. Accepted
work can still be queued, blocked, waiting for approval or reconciling an
offline worker. Read the [state transitions](../architecture/state.md).

Failures carry `{"error":"…"}`. Handle 400 for invalid input, 401 for login,
403 for permission, origin or missing header, 404 for unknown routes and IDs,
405 for unsupported verbs, 409 for lifecycle conflicts, 413/414 for size,
429 for rate limits, 500 for internal failures and 502 for GitHub errors.
Login allows 20 attempts per remote address per minute and authenticated
requests allow 1200 per account per minute. Honor `Retry-After`.

The [wire types](../../internal/hub/types.go), [attempts](../../internal/hub/attempts.go),
[queries](../../internal/hub/queries.go), [mutations](../../internal/hub/mutations.go)
and [HTTP tests](../../internal/hub/http_test.go) are kept with this contract.
