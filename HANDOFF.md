# Handoff

The original remote was empty. The first main commit was `c255107`.
Development started on `development/catdori`. Review the ledger in
[PROGRESS.md](PROGRESS.md) and reconcile it with the working copy and GitHub.

```sh
git status -sb
git log -8 --oneline --decorate
git ls-remote --heads --tags origin
gh pr list --state all
gh run list --limit 10
```

Milestones include source analysis at `62df5be`, first runtime, worker, routing
and Git support at `2053b80`, coordination and storage at `37cf801` and
embedded CLI/dashboard integration at `8f02e4d`. Later commits refine
recovery, operator controls, release packaging and tests.

Use a private temporary home and the pinned dependency manifests to test.
Run `make check`, the browser and compiled integration tests and package
verification before publication. The local provider is a simulator and cannot
certify a user's provider pricing, credentials or quotas. Treat an unknown
worker outcome as unresolved until the original worker reconciles it.

Verify the exact reviewed PR SHA and all required checks again before merging.
After a merge fast-forward the clean local default branch, retest its exact
commit and package only from a clean checkout. Never publish a tag to reserve
a name, bypass a failed check, or delete an unmerged branch. Use a separate
release record for final merge and artifact hashes, which cannot be embedded
in their own source commit.

## Review checkpoint

The [API contract](docs/api/README.md), [development setup](docs/development/README.md),
[compiled process tests](docs/testing/e2e.md) and
[release runbook](docs/releases/README.md) describe the current gates.
Run the standalone OMP process tests with Superkit, then the locked npm
integration script against the actual package. Record the candidate and
merged runs separately. Include `TestCompiledConversationRecovery` and
`TestCompiledParallelAdvisors`. Look at failed attempts with
`catdori task attempts ID` before retrying. For a missing OMP history restore
the original worker session before continuing.

A version-file change on main triggers the cross-platform release verification
after CI. Check every native job, artifact SHA and the latest remote base.
On a fresh machine the package runner must install Chromium and OpenSSH
independently of the first verification job. The release workflow does not
create a tag or publish packages.

## Integration record

The first candidate `45b3e64` passed CI but did not pass independent review.
See [the review fixes and measurements](docs/testing/results.ko.md) and the
[TOON source record](CatDori-v1.0.0-summary.ko.toon). The process regression
tests are part of `make check` on Linux. Use separate temporary homes for
installation checks and preserve ongoing operator services.

On resumption inspect [PR #1](https://github.com/happyaspic-byte/CatDori/pull/1),
`git rev-parse origin/main`, the tag's peeled SHA and `gh release view v1.0.0`.
The release assets contain the final report and build provenance. Never repeat
a completed merge, publication or branch removal from a stale local record.

The follow-up review at `0784d07` also required corrections. Confirm
`TestMergeReceiptSurvivesConfirmation`, `TestUnpricedInterruptionRequiresReadiness`,
`TestCompiledPauseResumeCancel` and `TestCompiledConcurrentSSHRecovery` on
the revision being evaluated. The last two need actual OMP. Use Linux with
OpenSSH for the three-worker case. Avoid inferring the current PR state from
this historical checkpoint.

For the third review at `1aa1360`, reproduce concurrent ledger initialization
and cold npm OMP starts with the [commands and results](docs/testing/results.ko.md).
The subsequent fixes are `978c054`, `ee7a776`, `71f6afc` and `1bd2c87`. Check
`TestRealSSHOMP` for the actual remote executable path in each installation
mode. Require four attempts, four model requests and four usage rows after
recovery in `TestCompiledConcurrentSSHRecovery`.

At `a1d28c0` the locked npm process suite caught a Bun placeholder in the
SSH test path. `7888308` fixes the fixture. Check all three runtime paths
from `TestRealSSHOMP`. Run `scripts/verify-integrations.sh` from a clean
checkout as well as the standalone distribution. Keep npm lifecycle scripts
disabled. The npm check must resolve Bun inside the pinned platform package.
See [the failure and retest record](docs/testing/results.ko.md).

## First integration and slow worker follow-up

[PR #1](https://github.com/happyaspic-byte/CatDori/pull/1) integrated
`4707165` at `03fd07c`. Its native checks passed after GitHub assigned a
macOS arm64 runner on the second attempt. A separate pair of Ubuntu guests
exposed an RPC startup timeout. See [the measurements](docs/testing/results.ko.md)
and [the operator procedure](docs/operations/omp.md#cold-start-and-negotiation).
The correction starts at `7ea9ce6`. Check that the release includes it.

Run `go test -mod=readonly -race -count=100 -run '^TestRPCStartup' ./internal/omp`
and repeat the real OMP and SSH suites. Check that a late ready frame can
complete negotiation while cancellation and earlier deadlines still take
effect. The version file already exists on main. After merging a correction
without a version change, run the Release verification workflow manually
for `1.0.0` on the integrated main SHA. Compare the downloaded artifact with
the local build and recheck each native job before publishing.

## Second integration and provider isolation

[PR #2](https://github.com/happyaspic-byte/CatDori/pull/2) merged at
`2b21e6b`. Its manual release run exposed host-dependent model discovery.
A different offline gateway test found a failed session write after a slow
first start. Retain the [incident record](docs/testing/results.ko.md) when
reporting the subsequent release checks. Do not publish that earlier build.

Use [the focused checks](docs/testing/e2e.md#check-provider-isolation-and-persistence)
with both OMP distributions. Verify automatic discovery is isolated only
in test profiles. On a slow worker, wait 40 seconds after discovery and
check the daemon identity, the saved native conversation, the provider
request count and measured usage. Recheck the failure path with a storage
notice or abnormal exit after a transient provider error, including a
concurrent pause. Ordinary resume must be blocked for uncertain history.

## Cancellation and usage

The first review of PR #3 at `e008e59` found a lost final measurement.
Use [the cancellation check](docs/testing/e2e.md#check-late-usage) from
`c722cd6` onward. A turn may be canceled after OMP saved a reply. Preserve
reported costs without projecting late content. Reconcile session statistics
after reading the remaining frames. Verify that two models each contribute a
single charge and the same terminal receipt cannot consume more budget.
Use the final release record for approvals and tests after this checkpoint.

## Empty replies

The next review of PR #3 at `f048de0` found that the native journal can
represent a previously billed reply as `discarded-turn`. From `3a26207`,
run [the empty response checks](docs/testing/e2e.md#check-empty-responses)
against the binary from the revision under review. Use an edit for the
budget test. Read-only questions do not load the observer. Check that
`retry_exhausted` leaves a prior write uncommitted. Inspect the session,
working tree and charges before manually repeating any tool action.

## Read-only compaction

From `0316c3d`, [check summary costs](docs/testing/e2e.md#check-read-only-compaction)
with the restricted tool set. A normal edit and the read-only case take
different observation paths. Confirm both the next budget hold and the
ability to run a smaller task after a successful retry. Keep separate
one-hour runs for the exact proposed and integrated revisions. A queue
waiting for host capacity can outlast the fixture's three-minute timeout.
Preserve host admission limits and avoid saturating this shared host during
the sustained run. Refer to the release report for later verification.

The `bc96406` review held two additional interruption cases. From
`94dc7ee`, [exercise both kinds of session](docs/testing/e2e.md#check-read-only-compaction).
Verify a forced exit produces a history warning, one attempt and an
incomplete total even after restarting the hub. Preserve the difference
between two equally priced charges and two deliveries of one entry.

Both reviewers held `d8813aa` after observing two background calls on
an inactive OMP branch. Use [the background test](docs/testing/e2e.md#check-background-summaries)
from `61ca224`. Expect 45 tokens for a finished question, 30 measured
tokens on interruption before the reply, and a hold after hub restart.
Keep asynchronous compaction at its default. Recheck the single-core
SSH stress case with the original timeouts. The [earlier results](docs/testing/results.ko.md#이전-단일-코어-부하-시험)
cover timeouts while waiting for all three requests and a cleanup failure.

Both reviewers held `0f96ad2` for charges missing from native task
sessions. From `4a4d633`, run [the child checks](docs/testing/e2e.md#check-native-task-summaries).
Check actual subagent notifications and wait for the resumed task.
Sending an asynchronous message alone does not prove that the child ran.
Expect 150 tokens for nested tasks, 75 measured on interruption, and a
hold after restart with $0.00086 remaining. Keep the exact release and
review records with the corresponding GitHub release.

Both reviewers held `b267095` for the [remaining budget and final
settlement](docs/testing/results.ko.md#같은-세션의-잔액과-늦은-거절).
From `d7c48c5` run [the budget checks](docs/testing/e2e.md#check-the-remaining-budget-on-resume).
Compare the native root balance with the sum including child calls. A
cost refusal after an approved edit must prevent a commit. A storage
failure must retain measured amounts and flag the incomplete total.
If a session lease times out under load, check the OMP daemon and
reconcile usage before explicitly retrying the turn.

Both reviewers held `0b2a324` for [automatic model calls](docs/testing/results.ko.md#유료-보조-호출과-수동-압축).
From `1831760` run [the auxiliary checks](docs/testing/e2e.md#check-auxiliary-calls-under-a-cost-limit)
with real OMP and both installations. Check the requested and effective
thinking levels, the native task journals and a billed label. Verify Git
HEAD, working changes and test execution after a queued compact succeeds
or reaches the limit. Check the npm package under single-core load for
session lease errors. Keep earlier failures in the verification history.

Both reviewers held `d0139c1`. Reproduce the [paid label and summary
sequence](docs/testing/results.ko.md#하위-작업-이름과-분할-압축) against
`6d5fba7` and later revisions. Confirm both earlier summaries appear
in the optional display request only with funds left. Check the OMP
provider slot wait if HTTP delivery was serialized. Verify a blank
title and a transient error under a cost limit with and without offline
mode. Inspect the committed branch and persisted charges through a hub
restart. A single-core npm cold start can lose a session lease. Preserve
the failure and compare against the standalone build before retrying.

Both reviewers held local `70f98f4`. Check [late title settlement](docs/testing/results.ko.md#늦은-작업-이름과-동시-위임)
and [daemon startup](docs/testing/results.ko.md#단일-코어에서-유휴-후-재시작)
on top of `81a051b` and `4a8bce1`. Keep the original failure evidence.
On each revision verify a funded retry, an interrupted title, an explicit
eval label and an unknown total. Check the journal, worktree and charges
after restart. Repeat the one-CPU idle test on both distributions.
The source summary records development evidence. The published reports
must include the final CI runs, review digests and exact integrated SHA.

Both reviewers held `c1300cc` over [a paid title followed by a new
retry](docs/testing/results.ko.md#사용량-기록과-재시도의-순서). Check the append
callback from `b8e72ff`, the first prompt and saved history from
`a856674` and the integration harness at `74898f0`. Verify the profile
listener at shutdown. Compare the time at which a paid entry was
observed with the earliest permitted retry time. A response timestamp
alone cannot prove when OMP saw the charge. Keep unresolved timing
separate in the verification report.

Run as an unprivileged Linux account. Test both OMP builds with denied
directory creation and denied append access, as well as a working
session and a read-only review. Keep the 25-minute per-package timer
separate from individual RPC and task deadlines. These source notes
describe the candidate at review time. To check completion, match the
GitHub Release to the annotated tag, its merge tree, approval digests
and downloadable verification files.
