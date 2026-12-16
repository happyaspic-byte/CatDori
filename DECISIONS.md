# Decisions

1. Use the upstream OMP Go RPC SDK pinned to the source under analysis. OMP owns
   credentials for inference, model discovery, reasoning, provider transport,
   skills and session files. No parallel provider stack.
2. Run one hub per database. Persist dispatch records and inbox cursors before
   network I/O. A worker owns an immutable execution attempt. Transport errors
   never imply the absence of effects. Reconcile by identity and attempt ID.
3. Place the web app in the Go binary. Build with pure Go SQLite for cross builds.
   Primary deployment is a loopback HTTP listener and a non-root service.
4. Treat repositories, extensions and test commands as trusted executable code
   only on dedicated worker accounts. Messenger text and model output convey
   no new capabilities. Keep hub credentials on the hub.
5. Reimplement scheduling independently. Dori's Sustainable Use License restricts
   reuse; no Dori source, prompts, tests or assets are incorporated.
6. Use an initial housekeeping commit for this originally empty GitHub remote.
   All product changes go through a separate development branch and review.
