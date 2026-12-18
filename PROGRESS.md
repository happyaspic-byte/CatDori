# CatDori execution ledger

Reconcile this file with the Git log, current branch, remote refs and CI before
resuming. TODO means unstarted, IN_PROGRESS means active work, BLOCKED includes
a specific dependency, REVIEW means implemented and awaiting review or fixes,
VERIFIED names the checks that passed, and DONE means integrated.

| Phase | Status | Evidence and next gate |
|---|---|---|
| 0 · references | VERIFIED | [Four pinned source reviews](docs/analysis/README.md), file evidence, licenses and implementation boundaries |
| 1 · architecture | VERIFIED | [Architecture](ARCHITECTURE.md) and [durable state transitions](docs/architecture/state.md) |
| 2 · core | VERIFIED | Hub WAL, CLI, loopback Web/API and pinned local control channel, auth and DB tests |
| 3 · sessions | VERIFIED | Native OMP sessions, independent agents and review lanes, metering, questions, context and model controls |
| 4 · scheduler | VERIFIED | Staged plans, budgets, dependency and priority order, timers, duty and hourly loops, injected clock tests |
| 5 · workers | VERIFIED | Host guards, local/SSH receipts, identity checks and reconnect, actual loopback OpenSSH tested |
| 6 · messengers | VERIFIED | Discord, Telegram and Slack adapters with local provider simulators, role and replay tests |
| 7 · workflows | VERIFIED | All ten activation paths exercised via OMP 19.7.0 and Superkit 0.7.6 with local model responses |
| 8 · GitHub | VERIFIED | Real Git worktrees and exact-commit review, simulated GitHub PR/CI, regression and revert cases |
| 9 · dashboard | VERIFIED | 15 menus, responsive mobile/desktop, translated themes, simulated and compiled-hub browser tests |
| 10 · usage | VERIFIED | Per-attempt token and cost deltas, unknown prices, reservations and calendar rollover |
| 11 · recovery | VERIFIED | Process kill during approval, replay, quarantine, pause, loss, policy drift, dialogs and real native history loss and restoration tested |
| 12 · integration | VERIFIED | [Verification matrix](docs/testing/README.md). [Development results](docs/testing/results.ko.md) include real OMP, browser and one-hour endurance runs. Repeat at the reviewed revision |
| 13 · operations | VERIFIED | Linux smoke, [operator guide](docs/operations/README.ko.md), six cross-builds, systemd unit verification and upgrade recovery. Multi-home replacement and uninstall protections checked at 536b65e |
| 14 · release | REVIEW | Independent reviews led to corrective commits. [PR #1](https://github.com/happyaspic-byte/CatDori/pull/1) and [PR #2](https://github.com/happyaspic-byte/CatDori/pull/2) merged. Recheck provider isolation, session persistence and cancellation accounting on the exact head. The [release record](https://github.com/happyaspic-byte/CatDori/releases/tag/v1.0.0) tracks the final approvals, merge and platform checks |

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

## Integration review

- [PR #1](https://github.com/happyaspic-byte/CatDori/pull/1) started at
  `45b3e64`. The first [CI verification](https://github.com/happyaspic-byte/CatDori/actions/runs/49754716074)
  passed. Independent review withheld approval of that revision.
- `ef9098c` to `ae5bdd8` fix changed PR targets, merged-check freshness,
  stopped service updates, conversation and delivery scope, isolated reviewer
  verdicts, schedule defaults, lost usage and worker admission races.
  `a0d0ce2` adds the three corresponding process regressions.
- `536b65e` protects a managed executable shared by several hubs. Separate
  homes, a failed swap and rollback, and a read-only portable installation
  were exercised on Linux. `0290623` clarifies one worker warning.
- Phase 14 tracks the immutable artifacts outside the source commit. Use
  the PR for its exact approval and merge record and the [release](https://github.com/happyaspic-byte/CatDori/releases/tag/v1.0.0)
  for native verification and the final Korean TOON report. A source
  checkout alone cannot confirm publication.

## Follow-up review

The second [PR check](https://github.com/happyaspic-byte/CatDori/actions/runs/49758589566)
and operator review passed at `0784d07`. Backend review held the merge for a
missing successful GitHub reply across a confirmation failure and a canceled
inference shown as a known zero. Both defects were reproduced and tested after
repair. The browser distinguishes conversational reviews from independent
verdicts. A new three-worker SSH test combines a hub crash, a disconnected
worker and a higher-priority dependent task. See the [repeat results](docs/testing/results.ko.md).

## Concurrent worker acceptance

The third [CI verification](https://github.com/happyaspic-byte/CatDori/actions/runs/49761498898)
passed at `1aa1360`, but stress tests exposed contention during initial WAL
conversion and slow npm OMP starts. The operator review also found an
ambiguous executable search path in the SSH fixture. `978c054` serializes
only initial conversion, `ee7a776` checks remote executable selection and
16 simultaneous logins, and `71f6afc` bounds discovery and keeps the OMP
daemon warm. A follow-up test at one CPU exposed a session lease timeout
under competing load. In `1bd2c87`, new turns take bounded priority over
background catalog work. See [the reproduction commands](docs/testing/results.ko.md).

- The PR checks and independent reviews at `a1d28c0` passed, but a clean
  lockfile installation exposed a second SSH fixture path-order problem.
  The npm OMP directory contained an uninitialized Bun shim. `7888308`
  preserves the caller's tool order, checks Bun and Node over SSH, and
  adds a regression for both shadowing directions. The two OMP distributions
  and the three-worker recovery scenario passed targeted retests. Repeat
  the complete gates on the new commit before integrating.
- A network-isolated Ubuntu 24.04.5 VM ran the managed installation, timer,
  upgrade, rollback and process restart under a real systemd user manager.
  The first reboot log was incomplete. Require a separate post-reboot trace
  before recording startup before login in the release verification report.

### Default branch verification and follow-up

- DONE · [PR #1](https://github.com/happyaspic-byte/CatDori/pull/1) merged
  the reviewed `4707165` at `03fd07c` with the same tree. GitHub's first
  macOS arm64 job was not assigned a runner. The retry ran at the same SHA.
  [All seven checks](https://github.com/happyaspic-byte/CatDori/actions/runs/49783665099)
  passed. The ten downloaded package files matched the local build.
- VERIFIED · Separate Ubuntu amd64 and arm64 guests recorded two boot IDs,
  service startup before login with lingering enabled, timer registration
  and project retention. Another isolated guest ran real 9router-go 1.9.19
  with OMP and a simulated model. Production accounts were not connected.
- REVIEW · A separate amd64 hub and arm64 worker exposed an intermittent
  cold-start timeout. The first trial on main failed, a fresh run passed,
  and a timed run reproduced the failure after a 43.081s wait for ready.
  `7ea9ce6` allows the subsequent negotiation to finish. The SDK deadline
  and cancellation still apply. Repeat the release gates on the correction.

### Second integration and session durability

- DONE · [PR #2](https://github.com/happyaspic-byte/CatDori/pull/2) merged
  `242f08a` at `2b21e6b` with the same tree. The reviewed tip passed 224
  top-level Go tests including an hour-long run, real OMP and SSH, and a
  90-second virtual link interruption while the hub restarted.
- BLOCKED · [Release verification on that merge](https://github.com/happyaspic-byte/CatDori/actions/runs/49806377204)
  failed on a hosted AWS runner. A separate gateway run lost the native
  transcript after the daemon changed. That merge was never tagged.
- VERIFIED · Reproduced the 256-model inventory on a loopback-only Ubuntu
  guest with synthetic EC2 identification. The test isolation in `766164e`
  restored two fixture models and the empty-profile diagnostic. Worker
  profiles outside tests keep their own discovery settings.
- VERIFIED · With `bc4943f` the same OMP daemon survived a 40-second gap
  and the first task on a slow Ubuntu guest. The journal contained the
  user request and reply. One upstream call accounted for 15 fixture tokens.
- REVIEW · `c3b2ec3` stops implicit replay if an OMP shutdown failed without
  a storage notice or if an uncertain write raced a pause. The focused
  receipt and retry checks passed. Require independent review, a fresh
  full run on the exact head and a separate run on the next merge.

## Cancellation accounting

- BLOCKED · [PR #3](https://github.com/happyaspic-byte/CatDori/pull/3) at
  `e008e59` passed its [CI checks](https://github.com/happyaspic-byte/CatDori/actions/runs/49814738049).
  Independent review found that a reply already saved by OMP could be missing
  from the final usage after cancellation. The earlier head was withheld.
- VERIFIED · `c722cd6` preserves 30 fixture tokens for two calls even when
  only 15 reached the callback. The hub attributed two delayed model charges
  once each, rejected a duplicate receipt and held the next task on budget.
  See [reproduction and scope](docs/testing/results.ko.md#취소-직전의-사용량).
- REVIEW · Bind new reviews, build and full tests to the updated head.
  Repeat on the integrated default branch before publishing.

## Empty responses and budget recovery

- DONE · [CI](https://github.com/happyaspic-byte/CatDori/actions/runs/49818939964)
  passed at `f048de0`. Independent review then found duplicate metering and
  a successful exit after OMP exhausted retries. We withheld that revision.
- VERIFIED · `3a26207` passed the [focused checks](docs/testing/e2e.md#check-empty-responses)
  with real OMP and a loopback provider. Three calls produced three charges
  after a hub restart. A failed response after a file write left the file
  uncommitted. See the [observations](docs/testing/results.ko.md#빈-응답과-예산).
- REVIEW · Check the new PR revision independently. Repeat the release
  checks on its integrated commit. See the release verification report
  for the final commits and results.

## Read-only compaction and interrupted summaries

- DONE · Reviewers withheld `6701dc7` after reproducing missing summary
  costs in questions and reviews. The previous writable case passed.
  An older `f048de0` soak also timed out awaiting worker admission while
  several checks shared the host. See [the observations](docs/testing/results.ko.md#읽기-전용-대화의-압축).
- VERIFIED · At `0316c3d` both OMP distributions reported 45 fixture tokens
  after compaction and 75 with two empty replies. The compiled hub retained
  five charges after restart and held the next over-budget estimate.
  An interrupted summary preserved reported charges with the total marked
  incomplete. [Reproduction](docs/testing/e2e.md#check-read-only-compaction).
- REVIEW · Repeat on the final PR and main commits. Use the GitHub release
  record to identify the reviewed revision, approvals and packaged binaries.

## Cancellation during a summary or its usage lookup

- DONE · Both independent reviewers held `bc96406` after reproducing
  missing charges during a pending lookup and an interrupted edit.
  [Measurements](docs/testing/results.ko.md#압축-중-취소와-기록-조회).
- VERIFIED · At `94dc7ee` each OMP distribution retained 45 measured
  tokens when a lookup was canceled and 30 when the second summary was
  interrupted. Restarting the compiled hub preserved two charges and
  the incomplete total with one attempt. Six Go tests passed 100 times
  each under the race detector.
- REVIEW · Rebind approvals, CI, integration and release checks to the
  exact final revisions. The release report records these results.

### Background summary costs

- BLOCKED · Both reviewers held `d8813aa` because OMP saved speculative
  summaries without compaction notifications. A restarted hub admitted
  a job whose estimate exceeded the remaining daily budget.
- VERIFIED · At `61ca224`, OMP 19.7.0 standalone and npm both yielded
  45 tokens on completion, 30 measured tokens and an incomplete total
  on early cancellation. The compiled hub held the next job without a
  model call. The race detector covered nine boundary cases 100 times.
  The hub's scripted peer now supplies session history and a nullable
  leaf ID. All 208 default Go tests passed with the race detector.
- REVIEW · Require new head-specific evidence for the 44 opt-in tests,
  CI, two independent reviews and the deployment checks. Repeat on main.

### Native OMP task charges

- BLOCKED · Both reviewers held `0f96ad2`. Two summaries in a child
  session went uncounted. After restart two separate over-budget
  requests ran with estimates of $0.00087 and $0.00088.
- VERIFIED · At `4a4d633` both OMP distributions recorded 150 tokens on
  two levels of delegation and 75 measured tokens with an incomplete
  total on cancellation. The compiled hub retained seven charges and
  held the next job on restart. All 209 default Go tests passed under
  the race detector, including 23 journal cases also run 100 times.
- REVIEW · Repeat the 46 opt-in checks and the independent, CI and
  deployment checks for the precise candidate and integrated revisions.

### Resumed spending and settlement

- BLOCKED · Both reviewers held `b267095`. Retry or resume could reuse
  the cost of a child, a late cost refusal could allow a commit and an
  interrupted history write could leave a partial total marked complete.
- VERIFIED · At `d7c48c5` both OMP distributions admitted one call at the
  exact price. The compiled hub allowed one additional call after restart.
  A refused follow-up left the edit uncommitted. All 213 default Go tests
  passed with race detection. The 33 new unit cases ran 100 times each.
- REVIEW · Run all 49 opt-in checks, independent review, CI and deployment
  checks against the new candidate. Revalidate the integrated revision.

### Additional OMP calls under a cost limit

- BLOCKED · Both reviewers held `0b2a324`. Native auxiliary calls could
  bypass the cost gate. A separate worker test found that a refused
  manual compact could still lead to a commit.
- VERIFIED · At `1831760` the standalone and npm distributions sent one
  request for a limited question and two with unlimited auto thinking.
  A billed task label blocked the fifth request. Refused compaction left
  the approved edit uncommitted. Successful compaction allowed the commit
  and project test. The race detector covered all 217 default Go tests
  and 36 targeted cases repeated 100 times each.
- REVIEW · Run 52 opt-in tests, CI, independent reviews and deployment
  checks on the candidate. Revalidate the integrated revision.

### Task labels, retries and split compaction

- BLOCKED · Both reviewers held `d0139c1` after CI passed. A short
  display summary could start after two paid summaries exhausted the
  remaining balance. A blank label or HTTP 503 could trigger a new call.
- VERIFIED · At `6d5fba7` both OMP distributions passed 19 focused
  scenarios each. The 217 default Go tests ran under the race detector
  and 36 checks passed 100 times each. With a paid label, the split
  compact cases made 6, 8, 8 and 9 calls. Only the last one sent the
  display request. A further 31 checks included two hub restarts and
  provider slot timing. The worker kept a refused edit uncommitted.
- VERIFIED · On a single core, a fresh npm run reported five session
  storage failures in six selected cases. All six passed separately
  with the standalone executable and on npm after a catalog probe.
- REVIEW · Run all 54 opt-in tests, check cold starts and reported
  persistence errors on constrained workers, and bind CI, deployment
  checks and both reviews to the current candidate. Repeat the full
  verification on the integrated revision before publishing.

### Late charges, overlapping labels and single-core npm sessions

- BLOCKED · Both independent reviewers held local `70f98f4`. Waiting
  for an early title missed a charge that arrived during split summaries.
  A pending retry also survived the end of its child or ran inline.
- DONE · `81a051b` waits for OMP's daemon on saved npm sessions with
  extensions when Bun sees one CPU. `4a8bce1` checks pending title
  costs, preserves cancellation and stops automatic replay when the
  balance is uncertain.
- VERIFIED · Before committing, 219 default Go tests passed with race
  detection, along with vet and 45 conditions repeated 100 times each.
  Both OMP installations passed 36 focused cases each. Further suites
  covered 31 request ordering and billing cases and 29 delayed responses,
  retries, concurrent labels and restarts. See the [measurements](docs/testing/results.ko.md#늦은-작업-이름과-동시-위임).
- REVIEW · Require both reviews on the final SHA, all 56 opt-in tests,
  the constrained worker and VM checks and remote CI. Repeat on the
  merged tree. Publish only after native platform and archive checks.

### Journal notification and storage before the first prompt

- BLOCKED · Both reviewers held `c1300cc` after [CI passed](https://github.com/happyaspic-byte/CatDori/actions/runs/49898208206).
  Two labels overlapped and one retried after the first had exhausted
  the allowance. The old npm package run also hit its 15-minute deadline.
- DONE · `b8e72ff` checks each announced charge before the retry timer.
  `a856674` verifies the selected journal and append access or the
  creation of new read-only history. `74898f0` sets a one-second HTTP 503
  hint in the provider fixture and allows 25 minutes per Go package.
- VERIFIED · Vet, 220 default race tests and 55 cases repeated 100 times.
  Both distributions passed 18 targeted tests each. In each of three
  denied-write cases the worker stopped before making a new request.
  [Timing measurements](docs/testing/results.ko.md#사용량-기록과-재시도의-순서)
  separate retries of uncertain order from charges seen before expiry.
- REVIEW · Bind both independent reviews, CI, 57 opt-in tests, endurance,
  VM and timing checks to the same head. Repeat on the merged revision.
  Use the [published release](https://github.com/happyaspic-byte/CatDori/releases/tag/v1.0.0)
  for the final integration record, signed-off review texts, report hashes
  and verified downloads.

## Project execution settings after 1.0.0

- DONE · [PR #4](https://github.com/happyaspic-byte/CatDori/pull/4) merged at
  `5353994`. Project model lists, Persistent thinking and a separate opt-in
  for automatic tool approval. The [operator guide](docs/operations/dashboard.md)
  describes scope. Existing records omit disabled flags for hash compatibility.
- VERIFIED · The local OMP 19.7.0 Codex catalog accepted Persistent for
  `gpt-6.3-astra` without inference. A loopback provider exercised a command
  and a human question on a model without native support. The compiled hub
  retained the project settings across restart. No paid model was contacted.
- VERIFIED · Regression tests cover a failed automatic pick after a
  manual pin, the worker retained by follow-ups, requested and effective
  thinking levels, and unlisted fallback, promotion and compaction targets.
  Restricted projects disable context compaction. Independent provider
  services and gateway routing require their own settings.
- VERIFIED · [Main CI](https://github.com/happyaspic-byte/CatDori/actions/runs/50042049508)
  passed at `5353994`. Local checks included 25 browser cases and an isolated
  upgrade from 1.0.0, restart and binary rollback.
- DONE · [1.1.0](https://github.com/happyaspic-byte/CatDori/releases/tag/v1.1.0)
  shipped at `0ce78a8` after [PR #5](https://github.com/happyaspic-byte/CatDori/pull/5).
  Both update paths from 1.0.0 passed on Linux amd64.
- VERIFIED · With OMP 19.7.0 a local provider returning six HTTP 500 responses
  reproduced an unsupported `auto_retry_start` frame. The pinned SDK expected
  integer milliseconds. The adapter accepted the fractional delay after the
  fix and the next request succeeded in the same turn. The original provider
  error in an operator's deployment cannot be inferred from the frame type.
- DONE · [1.1.1](https://github.com/happyaspic-byte/CatDori/releases/tag/v1.1.1)
  shipped at `4a52c17` after [PR #6](https://github.com/happyaspic-byte/CatDori/pull/6).

## Review recovery and operator guidance

- VERIFIED · A real local OMP 19.7.0 process with a scripted provider and
  the 1.1.1 Linux amd64 release reproduced the 96 KiB stop after the writer
  commit. An in-place upgrade and explicit retry completed the first part.
  After rejecting the second part once, restarting the hub and retrying
  resumed that part and required final approval on the original commit.
  The base branch stayed unchanged. The provider observed seven requests
  in total, including three writer requests.
- VERIFIED · Hub tests cover per-turn budget checks, independent sessions,
  mismatched verdicts, stale checkout metadata, pause and cancellation
  races, and simulated SSH version changes. Inspection tests cover
  missing and changed checkouts, read-only behavior and test evidence.
- VERIFIED · Local build, vet, race, installation and dashboard checks
  passed. Browser cases include Korean and English form guidance, clone URL
  handling, review-only retry, worker wait reasons, mobile layouts and
  final approval. A follow-up test caught conflicting approval states during
  a dashboard refresh and passed after checking both sources.
- VERIFIED · Independent review of `fd9c9e0` identified a stale model
  action after a review moved to its next session and a visibility gap
  at the global agent limit. Targeted regression tests now exercise
  read-only historical sessions, searchable part numbers and global
  capacity even when a worker has spare slots.
- OPEN · [1.2.0](docs/releases/v1.2.0.md) requires review of the proposed
  commit, CI, post-merge integration tests and native package checks.
  Release assets carry the final results. No endurance or load run is
  planned for this update.
