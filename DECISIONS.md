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
7. The dashboard listens on a numeric loopback address. A second ephemeral
   loopback listener authenticates the service to the local CLI using a
   per-start certificate in private state. It does not inherit HTTP proxy
   settings or follow redirects. The CLI never probes a dashboard port
   with an administrator credential.
8. A project change cannot retarget previously queued work or reuse test
   evidence. Pin execution settings at task creation and bind the exact test
   command, source commit and reviewer session in the receipt. For remote
   projects use explicit relative directories below the worker root.
9. Preserve user changes over aggressive cleanup. A published result requires
   a clean Git tree, verified tests, independent approval, and applicable CI.
   A rollback produces a tested local revert. It cannot silently reset shared
   history or merge itself.
10. The reference deployment runs one user service on Linux. The portable
    binary also supports foreground use on macOS and Windows. A cross build
    is recorded separately from native execution. A fresh restore is frozen
    until explicitly activated to avoid replaying old external effects.
11. Serialize first-use WAL conversion across worker processes. SQLite can
    reject competing journal mode upgrades without waiting for busy_timeout.
    The worker checks the schema again after obtaining an OS lock. Ordinary
    ledger reads and writes need no additional application lock.
12. Limit concurrent catalog discovery to the hub's Go CPU budget, capped at
    four. Keep OMP's daemon available between discovery and the first turn
    for 120 idle seconds by default. The original 30 seconds could expire
    while a slow worker was still starting the turn. Version detection and
    RPC startup together can take 105 seconds. Explicit worker settings
    take precedence. A failed session write remains a failure even after a
    provider reply.
13. Give RPC startup room for both cold initialization and negotiation. OMP
    19.7.0 can send `ready` before extension initialization completes. Allow
    45 seconds plus the pinned SDK's default timeout for the connection.
    Keep the SDK call limit, parent deadline and cancellation. A timeout can
    follow a startup hook, so do not blindly repeat the command.
14. Give a native session storage failure precedence over retryable provider
    errors, including notices received while draining RPC output after EOF.
    An abnormal exit can prevent the final notice. In either case preserve
    measured usage and block ordinary resume even if a pause raced the
    failure. The provider or a tool may already have acted.
15. Make provider isolation explicit in tests. OMP can select models without
    a configured profile using host metadata or a local server. Keep those
    sources available to real workers and exclude them from test fixtures.
16. Drain measured usage before reconciling OMP session statistics. The SDK
    can deliver an already saved reply after a callback returns an error.
    Never call that callback again. Retain the original per-agent message
    identities during shutdown. The hub restores model detail only when
    journaled and pending charges sum to the worker's terminal totals.
    This covers a lost journal acknowledgement and keeps replay idempotent.
17. Count the original RPC usage for a discarded assistant reply. OMP
    journals that same call again under `discarded-turn`. Keep distinct
    charges with equal values, including actual compaction calls. An
    unsuccessful native retry can accompany a completed prompt. Without
    a subsequent recovery, surface the failure before any worker commit.
    Preserve explicit provider errors and their retry policy.
18. Keep OMP's `--no-tools` restrictions for questions and review. These
    sessions cannot load an extension. Check the append cursor with the
    official RPC before input, then read new auxiliary charges at compaction
    end. A durable entry ID can reduce the initial response size. When the
    serial command queue stops mid-summary, read only a bounded tail of
    the same worker session after process exit. Require the recorded cursor
    and retain uncertainty. Never alter the native journal.

19. Use the native entry ID to reconcile model charges from OMP's
    extension, `get_entries` and recovery after exit. Two equally priced
    summaries may be separate calls. The observer can miss a completed
    summary when the process stops before `session_compact`. Remember its
    initial append position and preserve the last confirmed position if a
    lookup is interrupted. Stop operator callbacks on cancellation.

20. Settle background summary charges after OMP exits, before comparing
    the statistics window. OMP can save usage on a different branch and
    never apply the summary. Check the worker's own session after any
    submitted prompt. Only a confirmed empty journal can start at the
    header. Otherwise require the confirmed ID within the bounded tail.
    Retain individual charges even when the full cost remains unknown.

21. Settle native task charges using each child's own session UUID and
    entry ID. OMP may save a summary before the start notice or replace
    a resumed file. Capture positions before sending the prompt. Read
    new auxiliary records only for RPC-reported children with a verified
    parent chain. Bound both directory reads and journal scans. Mark
    uncertain totals and keep measured amounts on cancellation.

22. Send the worker only the new reservation. OMP applies an absolute
    limit starting at the native root journal's spend. Reconstruct that
    starting amount on the original worker and check it before prompting.
    Child-only charges reduce the hub balance but must never become
    credit on resume. Honor explicit cost refusals through shutdown
    before allowing a commit. A lost lease can hide further charges,
    so keep measurements and flag an incomplete total.

23. Keep native model selection and isolate changes to cost-limited turns.
    Pin OMP's own effective effort in the root and subagent sessions.
    Apply a temporary settings file to avoid optional paid judgments that
    bypass the running gate. Share the extension within one OMP process
    to check task-label charges at delegation and subsequent requests.
    Keep automatic compaction asynchronous. Check the remaining allowance
    before manual compaction and honor cost refusals through shutdown.

24. Use OMP's session-scoped setting to debit new task-label charges from
    the running limit. Keep the operator's roles and offline policy. On
    limited turns with tools, disable native model fallback and interrupt
    running tasks in sessions with a pending title when funds run out.
    Preserve concurrent work admitted within the allowance, including
    two summary parts queued for a single provider slot. Verify the
    optional display summary independently from those two requests.
25. Wait for the npm runtime's daemon client during setup of a persistent
    session that loads the observer. The daemon may have exited since
    discovery, even with multiple CPUs. Retry a connection timeout once
    within the startup deadline. Keep read-only mode free of extensions.
26. Keep a child cancellable until its outstanding title has settled.
    Check the balance while labels overlap and let OMP process queued
    I/O before a provider handoff. Use the initial lifecycle event to
    recognize supplied names. If a label remains unresolved for ten
    seconds at a settlement boundary, retain measured charges, mark the
    total incomplete and require an explicit retry. A concurrent provider
    error cannot authorize failover in that state.
27. Handle task-label charges in the same event-loop turn as OMP's
    usage notification. A polling interval let a second request retry
    after the first one's cost was already on disk. Check the exported
    session manager, chain the listener after profile setup and restore
    it on close if CatDori still owns the slot. Recheck this capability
    when changing OMP versions.
28. Ask OMP to save a new session before the first prompt when extensions
    are active. Check the selected file, native session ID and append
    permissions without modifying the transcript. For new read-only
    reviews, check file creation in the private session directory.
    Check later storage failures independently throughout shutdown.
