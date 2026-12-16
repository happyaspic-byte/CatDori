# CatDori execution ledger

Check git status, log and remote refs before resuming. Status codes are TODO,
IN_PROGRESS, BLOCKED, REVIEW, VERIFIED, DONE. A local feature check is distinct
from a successful deployment or a merged release.

| Phase | Status | Evidence / next action |
|---|---|---|
| 0 references | IN_PROGRESS | Read-only clones pinned in docs/analysis |
| 1 architecture | IN_PROGRESS | Hub/worker contracts in internal; see DECISIONS.md |
| 2 core | IN_PROGRESS | Go, OMP SDK and SQLite dependency resolution |
| 3 sessions | IN_PROGRESS | Adapter and staged dispatch |
| 4 scheduler | IN_PROGRESS | Routing policy + durable queue |
| 5 workers | IN_PROGRESS | Worker transport and receipts |
| 6 messengers | IN_PROGRESS | Outbound bots and project-scoped ACLs |
| 7 workflows | IN_PROGRESS | OMP and Superkit compatibility checks |
| 8 GitHub | IN_PROGRESS | Worktree / commit evidence / PR policy |
| 9 web | IN_PROGRESS | React/TS client and API contract |
| 10 usage | TODO | Ledger and admission |
| 11 recovery | TODO | Inject failures |
| 12 integration | TODO | Run on immutable candidate |
| 13 operations | TODO | Installer, recovery, packages |
| 14 release | TODO | Independent review, CI, regression, release decision |
