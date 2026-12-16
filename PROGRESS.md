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
| 11 · recovery | IN_PROGRESS | Process kill in approval, replay and restore quarantine tested. Extending pause, policy drift and parallel dialog tests |
| 12 · integration | IN_PROGRESS | Race and compiled Linux tests run during development. One-hour soak in progress. Repeat release gates at final commit |
| 13 · operations | IN_PROGRESS | Six cross-builds rehearsed, Linux smoke, installer and rollback exercised. Finish docs and systemd verification |
| 14 · release | TODO | Independent review of final commit, CI and merge checks, main regression, target packages and release report |

The development runs above apply to individual working snapshots. They do not
certify a release or a specific final SHA. Live paid model calls, real bot
accounts and external deployment infrastructure are outside the local fixtures.
