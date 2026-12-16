# CatDori execution ledger

Reconcile this file with the Git log, current branch, remote refs and CI before
resuming. TODO means unstarted, IN_PROGRESS means active work, BLOCKED includes
a specific dependency, REVIEW means implemented and awaiting review or fixes,
VERIFIED names the checks that passed, and DONE means integrated.

| Phase | Status | Evidence and next gate |
|---|---|---|
| 0 · references | VERIFIED | [Four pinned source reviews](docs/analysis/README.md), file evidence, licenses and implementation boundaries |
| 1 · architecture | VERIFIED | [Architecture](ARCHITECTURE.md) and [durable state transitions](docs/architecture/state.md) |
| 2 · core | REVIEW | Hub WAL, CLI, loopback Web/API and pinned local control channel, auth and DB tests |
| 3 · sessions | REVIEW | Native OMP sessions, independent agents and review lanes, metering, questions, context and model controls |
| 4 · scheduler | REVIEW | Staged plans, budgets, dependency and priority order, timers, duty and hourly loops, injected clock tests |
| 5 · workers | REVIEW | Host guards, local/SSH receipts, identity checks and reconnect, actual loopback OpenSSH tested |
| 6 · messengers | REVIEW | Discord, Telegram and Slack adapters with local provider simulators, role and replay tests |
| 7 · workflows | REVIEW | All ten activation paths exercised via OMP 19.7.0 and Superkit 0.7.6 with local model responses |
| 8 · GitHub | REVIEW | Real Git worktrees and exact-commit review, simulated GitHub PR/CI, regression and revert cases |
| 9 · dashboard | REVIEW | 15 menus, responsive mobile/desktop, translated themes, simulated and compiled-hub browser tests |
| 10 · usage | REVIEW | Per-attempt token and cost deltas, unknown prices, reservations and calendar rollover |
| 11 · recovery | REVIEW | Process kill during approval, replay, quarantine, pause, loss, policy drift, dialogs and real native history loss and restoration tested |
| 12 · integration | IN_PROGRESS | [Verification matrix](docs/testing/README.md). Linux race and browser passes during development, soak and integrated revision checks in progress |
| 13 · operations | REVIEW | Linux smoke, [operator guide](docs/operations/README.ko.md), six cross-builds, systemd unit verification and upgrade recovery. Recheck new rollback and uninstall cases |
| 14 · release | IN_PROGRESS | Initial independent acceptance reviews led to corrective commits. Final SHA review, CI, default-branch regression, target runs and release record pending |

The development runs above apply to individual working snapshots. They do not
certify a release or a specific final SHA. Live paid model calls, real bot
accounts and external deployment infrastructure are outside the local fixtures.

## Acceptance findings

- `0e94110` reconciled interrupted chat turns, rollback state and pending
  manual merge checks. The standalone OMP, Superkit, worker and compiled
  process suites passed with race detection. The opt-in soak runs separately.
- `33109ee` and `82c9ebe` expose redacted attempt history to the API, CLI and
  dashboard. The browser run exercised 19 simulated scenarios and one real
  hub flow. The TypeScript build and 16 client unit tests passed.
- `baff0a5` and `b605a82` require saved OMP history before a continuation,
  keep a lost executor out of the normal resume path, preserve model roles
  across edits and handle exact decimal budget boundaries. An isolated CLI
  exercise verified missing history stopped inference and the restored
  conversation included the previous model reply.
- `9552b2c` rejects mismatched GitHub revision evidence during a read, before
  merging and while reconciling replies. Fixtures cover missing and pending
  CI after an external merge and recovery from ambiguous API writes.
