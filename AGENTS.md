# Working on CatDori

CatDori is a Go control plane for OMP with SQLite, SSH workers and an embedded React dashboard.
Work from the project root. Check the current branch, working tree, PROGRESS.md and HANDOFF.md
when resuming. Preserve existing changes. Keep secrets, session files, local databases, build
artifacts and third-party checkouts outside source control.

- Keep OMP behind its adapter and use its native provider and session APIs.
- Separate operator configuration from model, repository and messenger input. Never treat free
  text as authorization. Test external integrations against local fixtures by default.
- Record reference SHAs, licenses and file evidence. Reimplement behavior independently.
- New dispatches require durable ownership. Do not redistribute an ambiguous running attempt.
- Bind review, tests and checks to the exact commit. Invalidate stale evidence. Do not force push,
  bypass checks, merge unverified changes or tag a version with open release blockers.
- Before release, run the documented checks and record the exact scope, failures and untested
  platforms. Keep the English and Korean operations guidance in sync.
