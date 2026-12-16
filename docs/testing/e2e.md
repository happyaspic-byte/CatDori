# Worker and compiled-hub verification

These tests exercise real process boundaries. The model is a loopback,
OpenAI-compatible streaming server defined in
[`internal/omp/omptest`](../../internal/omp/omptest). It supplies deterministic
tool calls, text and usage. No paid model, messenger account, GitHub repository
or external deployment is required. The tests do **not** establish the accuracy
of a real model's review, the availability of a particular provider or production
WAN behavior.

## Prerequisites and commands

Use a non-root Ubuntu account with Git, Go from `go.mod`, Node, npm, OpenSSH
client/server, `ssh-keygen`, a writable temporary directory and loopback networking.
The Linux SSH tests create ephemeral loopback-only servers with fresh user and
host keys, a forced command, no forwarding, no password login and no interactive
shell. The temporary server uses its own owner-only directory and key file
under the system temporary directory. It does not reconfigure any existing SSH
server, user keys or trust store.

For tests against a locally installed OMP, ensure `omp --version` is
`omp/19.7.0`. The npm distribution also needs Bun 1.4.5 on PATH. Then run from the repository root.

```sh
make build
go vet -mod=readonly ./internal/worker/... ./tests/e2e/...
go test -mod=readonly -race -count=1 ./internal/worker/...
CATDORI_BINARY="$PWD/bin/catdori" CATDORI_OMP_TEST=1 CATDORI_SSH_TEST=1 \
  go test -mod=readonly -count=1 -p 1 -v -timeout=25m ./internal/omp/... ./internal/worker/... ./tests/e2e/...
```

The release integration script installs the pinned OMP toolchain into a
temporary directory, verifies the Superkit archive and exercises its proof
checks too. It requires access to the package registry and release archive,
or the documented local archive input.

```sh
CATDORI_BINARY="$PWD/bin/catdori" ./scripts/verify-integrations.sh
```

A plain `go test` skips opt-in external executables. Always inspect the
`--- PASS` and `--- SKIP` lines. `CATDORI_BINARY` must be the absolute path of
the binary under test. The tests do not replace it with an in-process hub or
a mock CLI. Run real OMP packages sequentially on small machines. The scheduler
deliberately defers admission under CPU, memory or disk pressure, so running
multiple compilers and OMPs at once can lengthen an end-to-end test.
The 25-minute timeout covers all tests in each Go package, including
repeated launches with fresh OMP profiles. Each operation keeps its own
deadline. The mock provider sends a one-second `Retry-After` on HTTP 503
so the retry window is reproducible across clients.

### Check provider isolation and persistence

The fixtures disable EC2 metadata inference in local and SSH test processes
and disable automatic local providers in temporary OMP profiles. Explicit
fixture models still load. The production adapter preserves discovery settings.
`TestRealOMPNoProfile` also exposes a disposable local discovery endpoint and
requires zero requests to it. A fresh home or empty environment alone cannot
exclude EC2 hardware identification. Run these focused checks with the
toolchain described above.

```sh
CATDORI_OMP_TEST=1 CATDORI_SSH_TEST=1 go test -mod=readonly -count=1 -p 1 -v \
  -run '^(TestRealOMPProbe|TestRealOMPNoProfile|TestRealSSHOMP)$' ./internal/omp ./internal/worker
go test -mod=readonly -race -count=100 \
  -run '^(TestRPCDaemonGrace|TestSessionPersistence.*|TestRuntimeReviewAvailableFallback)$' ./internal/omp ./internal/hub
```

The shutdown test sends a simulated RPC storage failure only after EOF. The
hub test combines an HTTP 503 with a failed write. Require one usage record
and a failed task with no replay on the fallback model. Also check a nonzero
exit without a notice and a failure that races a pause. Require explicit
retry after an uncertain shutdown. A provider failure alone still supports a
configured fallback.

### Check late usage

```sh
CATDORI_OMP_TEST=1 go test -mod=readonly -race -count=1 -v \
  -run '^TestRealOMPLateUsage$' ./internal/omp
go test -mod=readonly -race -count=1 -v \
  -run '^Test(UsageWindow|CollectUsage.*|PendingUsageBound|UsageReceiptAlreadyJournaled|LateMeterProcess|CandidateIncompleteUsageAfterCancellation|InterruptedMeterProcess)$' \
  ./internal/omp ./internal/hub
```

The real OMP test holds a tool completion callback until the native session
contains the second response from a local provider fixture. Cancellation must
return 30 tokens even though only 15 reached the callback. The Linux process
test uses a scripted peer. Its statistics include both messages before the
second model's usage arrives at EOF. Expect two 2-token rows, a total of
$0.50 after replay, and no additional work admitted under a $0.50 daily limit.

### Check empty responses

```sh
go test -mod=readonly -race -count=1 -v \
  -run '^Test(FailedNativeRetryOutcome|ExhaustedRetryKeepsCharges)$' ./internal/omp ./internal/hub
CATDORI_OMP_TEST=1 CATDORI_BINARY="$PWD/bin/catdori" \
  go test -mod=readonly -race -p 1 -count=1 -v \
  -run '^Test(RealOMPEmptyRetries|RealWorkerExhaustedRetry|CompiledEmptyRetryBudget)$' \
  ./internal/omp ./internal/worker ./tests/e2e
```

Use the binary built above. The local provider returns two empty replies
and a successful one. Expect 45 tokens across three calls and 15 new tokens
on the next turn. After a hub restart, a $0.00092 estimate fits within a
$0.001 daily budget with $0.00006 spent. The edit task loads the observer
that sees OMP's separate journal entries. Four empty replies in a row
must fail. After a tool writes a file, that failure must leave the change
available for inspection, the Git head unchanged and the test command unrun.

### Check read-only compaction

```sh
go test -mod=readonly -race -v -count=1 \
  -run '^Test(CompactionCursor|CompactionInterruptedBatch|CompactionIncomplete|CompactionLookupCancellation|CompactionChargeIdentity|InterruptedCompactionJournal)$' ./internal/omp
CATDORI_OMP_TEST=1 CATDORI_BINARY="$PWD/bin/catdori" \
  go test -mod=readonly -race -v -count=1 -p 1 \
  -run '^Test(RealOMP(ReadOnly|Compaction|ReadOnlyCompaction|InterruptedCompaction)|Compiled(ReadOnlyCompactionBudget|SummaryCancellation))$' \
  ./internal/omp ./tests/e2e
```

Use a fresh build. A question can use only `read`, `grep` and `glob`.
Check that a profile extension never runs. Compare normal compaction with
a retry followed by compaction. Each model charge must count once, and a
later turn must report only its own costs. The budget test holds the
follow-up reply until `session compact` is queued, then restarts the hub
and checks that an unaffordable job makes no model call.

Cancel a pending `get_entries` call after the SDK sends the last confirmed
ID. Ensure the cursor survives for recovery. Exercise both questions and
edits with the compiled CLI. Hold the second summary through the shutdown
deadline. With OMP 19.7.0 the resulting forced exit means `failed` with a
history warning. After restart expect one attempt, two measured calls
(30 tokens and $0.00004), and one record for the unconfirmed remainder.

### Check background summaries

```sh
go test -race -count=100 -run '^TestBackgroundSummarySettlement$' ./internal/omp
CATDORI_OMP_TEST=1 CATDORI_BINARY="$PWD/bin/catdori" \
  go test -race -count=1 -p 1 -v \
  -run '^Test(RealOMPBackgroundSummary|CompiledBackgroundBudget)$' \
  ./internal/omp ./tests/e2e
```

Leave asynchronous compaction at its default. Resume a long read-only
conversation and wait until two separate summary calls are on disk.
With no compaction notices, a completed reply should bring the total
to 45 tokens. A cancellation before the reply leaves 30 measured tokens
and an unknown final cost. The next ordinary turn after success should
bill only 15 tokens. Check the compiled hub after a restart as well.
A $0.00095 estimate must be held when $0.00094 remains.

### Check native task summaries

```sh
go test -race -count=100 -run '^TestChildJournalSettlement$' ./internal/omp
CATDORI_OMP_TEST=1 CATDORI_BINARY="$PWD/bin/catdori" \
  go test -race -count=1 -p 1 -v \
  -run '^Test(RealOMPChildSummaries|CompiledChildBudget)$' \
  ./internal/omp ./tests/e2e
```

Keep the parent under its compaction threshold and let a native OMP
task read a long file. Count both background summaries in the leaf
session, including when a second delegation separates it from the
parent. Cancel after both summaries are saved with a reply still pending.
Keep the completed charges, flag the total as unknown and suppress late
callbacks. The compiled hub should retain all seven charges on restart
and hold the next task when its estimate exceeds the remaining budget.

### Check the remaining budget on resume

```sh
go test -race -count=100 -run '^Test(TurnBudget|CostRefusalSettlement|UncertainHistoryUsage)$' ./internal/omp
CATDORI_OMP_TEST=1 CATDORI_BINARY="$PWD/bin/catdori" \
  go test -race -count=1 -p 1 -v \
  -run '^Test(RealOMPCostLimit|RealOMPResumedCostLimit|RealWorkerLateCostRefusal|CompiledChildRetryBudget)$' \
  ./internal/omp ./internal/worker ./tests/e2e
```

With the local fixture each request costs $0.00002. Resume a question
and an edit at that exact allowance. No second call may start. A slightly
higher allowance admits a second call. After a delegated task consumes
$0.00020 of a $0.000219 monthly budget, restart the hub and retry.
Only one further call can finish. Confirm that a refusal after an
approved edit keeps the change uncommitted. An accepted final answer
should permit the commit and its test. Simulate a lost session lease
to check that the measured amount remains and the total is uncertain.

### Check auxiliary calls under a cost limit

```sh
go test -race -count=100 -run '^Test(BudgetedConfig|DelegatedCostRefusal|UnconfirmedLabelCost|CompactRefusal|QueuedCompactionBudget)$' ./internal/omp
CATDORI_OMP_TEST=1 go test -race -count=1 -p 1 -timeout=10m -v \
  -run '^Test(RealOMP(BudgetedThinking|BudgetedChildThinking|LiveModel|LabelRetryBudget|LabelLifetime|ParallelLabelBudget)|RealWorker(BudgetedCompact|LabelCompactionBudget))$' \
  ./internal/omp ./internal/worker
```

With $0.000019 available, a question must send just the answer request.
Repeat with an automatic profile default and with smart stop detection.
Check the unchanged profile file. In the unlimited control, the automatic
classifier answers `low` before the foreground request. Switch the model
while an OMP question is pending. The limited session must still show a
concrete effort. Enable a paid `tiny` model and verify delegation stops
before an unaffordable label or follow-up. Queue a compact at the edit
approval. Check the worktree, HEAD and test receipt on refusal and success.
Return a blank title with a second paid role configured. Return HTTP 503
and spend the remaining allowance while the title is backing off. Check
that the title is attempted only once, also in offline mode. After a
successful paid title, test a queued split compact at $0.000119, $0.000159,
$0.000160 and $0.000161. Expect 6, 8, 8 and 9 calls. Only the last case
should send a display request containing both previous summaries.

Keep the title outstanding after the child replies. No split summary
may start until the label settles. Repeat with an unanswered title.
Check for `cost_unconfirmed`, an incomplete total, no automatic retry
or commit and a preserved workspace. Exercise both inline and background
children during a 503 backoff. Hold two children and their parent open,
let one label use the remaining allowance and check that the other never
retries. Repeat with funds and expect a successful retry. With `eval`,
compare a named child to an automatically labelled child. Count actual
title requests, child replies and journal entries.

`TestRealOMPParallelLabelBudget` loads a second extension that observes
the native limit immediately after the journal callback, before a retry
timer can fire. The limits in millionths of a dollar should be 19 after
one charge and 379 then 359 in the funded run. The extension also checks
that it gets its listener back at shutdown. For timing experiments,
return HTTP 503 with `Retry-After: 1` on one name and finish the other
around 980–990 ms. Record when the paid entry first becomes visible.
A server response alone cannot establish when OMP knew the balance.

In `TestRealOMPResume`, check the saved OMP header before the first model
call. Run `TestRealOMPUnwritableHistory` as an unprivileged POSIX user.
Deny creation in separate session directories for a normal turn and a
read-only review. Then deny append access to an existing conversation
and try to resume. Expect `session_persistence`, no ready event, no new
provider requests and no retry. The mode-bit test skips on Windows and
when the test account bypasses file permissions.

Check `TestSessionStorage` for the 1 MiB header boundary. For a larger
integration case, add multiple temporary workspace paths to the test
session's `additionalDirectories`. Resume by ID with a cost limit. Verify
the model receives the previous answer, the session file stays the same
and only the new reply is charged to this turn.

Pin the Linux hub, worker and OMP to one CPU. In a new profile, run
`catdori doctor --json` and exercise the first authorized edit immediately
and after 135 idle seconds. With a loopback provider, verify zero model
requests during discovery and idle time. Restart the hub after each
attempt and compare the branch, provider count and charges. Check both
the standalone and npm builds.

## Executed paths and pass criteria

| Test | What must be observed |
|---|---|
| `TestCompiledSummaryCancellation` | Cancel a question and an edit during the second summary. After an unconfirmed OMP shutdown and a hub restart, retain one attempt, the history warning, both charges and the uncertainty record. |
| `TestCompiledHubCrashDuringApproval` | Initialize a temporary hub through the CLI, submit a staged task over authenticated HTTP, then kill the foreground process while the writer waits for approval. Restart, replay the same idempotency key, approve the original dialog and observe exactly one planner, writer and reviewer session. Check the unmodified original checkout, the exact committed file, test output and command hashes, independent reviewer evidence, CLI and API agreement and four provider requests totaling 60 fixture tokens. |
| `TestCompiledParallelAdvisors` | Observe two distinct OMP processes making overlapping model requests. Release the barrier and verify the lead receives both advisor outputs before synthesis. |
| `TestCompiledConversationRecovery` | Complete a real turn, restart with the worker transcript displaced, see the missing-history failure before another inference and retrieve both attempt receipts. Restore the transcript and explicitly retry with the prior native response present. |
| `TestCompiledPauseResumeCancel` | Pause during a delayed response, wait for the executor receipt, resume into the same logical session, and cancel a different active task without replay. Both interrupted calls must report uncertain cost when the model has sent no usage. |
| `TestCompiledConcurrentSSHRecovery` | Receive simultaneous calls through three isolated OpenSSH servers. Kill and restart the hub with one server offline. Require two independent results before reconnecting. Check the higher-priority dependent job stays blocked and all four tasks have exactly one attempt and usage record on the assigned worker. |
| `TestCompiledHubSSHReconnection` | Queue an SSH-only project while the remote worker is offline. Start the fixture, disconnect it during an actual OMP request, observe transport failure and continued ownership, reconnect, finish fresh OMP discovery and collect the result with a single attempt, request and usage entry. |
| `TestRealWorkerOMP` | Invoke actual OMP through a detached executor. Approve a write, verify and resume the worktree, and confirm the independent read-only reviewer receives the exact diff without the writer's transcript. |
| `TestSSHConcurrentFirstConnection` | Release 16 simultaneous probes to a new worker through isolated OpenSSH, then reconnect and require the same nonempty identity. |
| `TestLedgerInitializationWait` | Bound a blocked first open by the caller deadline, then verify an initialized ledger can be read while the initialization lock is held. |
| `TestSSHDropAndReconcile` | Reject an unexpected SSH host key. Lose a successful remote launch reply, stop the SSH server, confirm the verification process keeps running, then restart, resend the original request and observe a single execution and final receipt. |
| `TestRealSSHOMP` | Check that SSH resolves the same OMP executable as the caller and uses the same Bun and Node.js paths when available. The pinned npm suite must prefer the verified platform Bun over the uninitialized npm shim. Discover OMP capabilities without a model request. Approve a file write through the remote inbox and verify the actual file contents. |
| `TestWorkerCrashNeverReplays` | Kill a test-owned executor during a verification command. Observe an uncertain `lost` receipt and prove that the same ID cannot start it again. |
| `TestConcurrentDispatchAndExactCommit` | Submit twelve concurrent starts for the same ID. Verify the exact commit once. A subsequent request for a different SHA must fail before the test command starts. |
| `TestConcurrentToolStagesAndLease` | Overlap tools and dialogs. A short subtask cannot make a busy tool look stalled. An old heartbeat alone cannot mark a live executor lost. |
| `TestValidateControl` / `TestControlLifecycle` | Enforce syntax and the encoded 64 KiB boundary. Distinguish temporary backpressure from permanently rejected requests. Verify cancellation remains available at capacity. |
| `TestProjectPathRejectsAliasesBelowRoot` | Allow a symlink for the worker root, reject in-tree symlink aliases and reject a local canonical path replaced with a link. |
| `TestEventLedgerAndRetention` | Read all 261 events in contiguous pages, reject conflicting control replays and premature acknowledgments, then prune only acknowledged details while keeping the attempt tombstone. |

The tests also cover session reservations, simultaneous worker initialization,
cancellation before delayed launch, invalid roots and symlinks, unsupported
ledger versions and Linux cgroup parsing. All Git repositories and secrets
generated by these tests are disposable fixtures.

## Local measurements

```sh
go test -mod=readonly -run '^$' -bench 'BenchmarkWorkerLedgerEvent|BenchmarkLocalPoll' \
  -benchmem -benchtime=2s -count=3 ./internal/worker
```

`BenchmarkWorkerLedgerEvent` measures an event plus the attempt cursor and
progress update committed in one SQLite WAL transaction with synchronous FULL.
`BenchmarkLocalPoll` opens the local worker ledger and retrieves a completed
receipt without further events. Neither measurement includes an SSH round trip,
model latency, Git verification or web rendering. Record the host and competing
load when comparing results. A short benchmark cannot prove long-term stability.

On the shared Linux amd64 development host (Go 1.27.5, GOMAXPROCS=4,
concurrent builds), three two-second samples gave median event latency
0.740 ms (0.688–1.070 ms, 54 allocations per operation) and median local
receipt polling time 0.686 ms (0.538–0.739 ms, 242 allocations per operation).
These figures describe this host and workload only.

For a separate Linux stability run, set an explicit duration. This test
submits one independent question every two minutes, samples the API once
per second between turns and checks for idle provider calls, usage drift
and hub memory or descriptor growth. Set the Go timeout above the requested
duration to allow startup and cleanup.

```sh
CATDORI_BINARY="$PWD/bin/catdori" CATDORI_OMP_TEST=1 CATDORI_SOAK=1h \
  go test -mod=readonly -count=1 -run '^TestSoak$' -v -timeout=75m ./tests/e2e
```

## 한국어 실행 요약

저장소 루트에서 위 명령을 실행합니다. `CATDORI_BINARY`는 검사할 실행 파일의
절대 경로입니다. `CATDORI_OMP_TEST=1`은 실제 OMP를,
`CATDORI_SSH_TEST=1`은 비루트 Linux의 임시 OpenSSH 서버를 사용합니다.
기본 테스트만 실행하면 해당 검사는 건너뛰므로 개별 통과 목록을 확인하세요.
25분 제한은 새 프로필로 OMP를 여러 번 시작하는 시간을 포함해 각 Go 패키지
전체에 적용됩니다. 개별 작업의 제한 시간은 그대로 유지합니다. 모의 공급자는
HTTP 503에 `Retry-After: 1`을 보내 재시도 대기 시간을 고정합니다.

허브 강제 종료와 재기동, 대기 중이던 승인 처리, 같은 요청의 중복 방지, Git
워크트리와 커밋별 검증, 독립 세션 리뷰, 일시 정지와 재개·취소, SSH 장애 중
실행권 유지와 재연결을 실제 프로세스에서 검증합니다. 새 워커에 SSH 접속
16개를 동시에 요청하고 재접속 후에도 워커 식별자가 유지되는지 확인합니다.
OMP를 두 가지 방식으로 설치했다면 원격 시험 로그의 실행 파일 경로가 의도한
설치본인지 각 실행에서 확인하세요. 잠금 파일을 사용한 npm 시험에서는 Bun이
플랫폼별 패키지에서 선택돼야 합니다. 모델 응답과 사용량은
루프백 모의 제공자가 생성합니다. 유료 제공자, 실제 외부 서버와의 네트워크,
운영 조직의 접근 정책은 별도 검증 대상입니다.

빈 홈에서도 EC2 호스트 정보나 로컬 서버로 모델이 발견될 수 있습니다.
임시 프로필에서만 자동 탐색을 제한합니다. 위의 회귀 시험은 로컬과 SSH 목록이
각각 모의 모델 두 개로 한정되는지, 빈 프로필이 모의 탐색 서버에 접속하지 않고
시작을 거부하는지 확인합니다. 종료 시 저장 실패가 일시적인 공급자 오류와
겹치면 사용량을 보존하고 대체 모델 재호출을 막아야 합니다.

[취소 직전 사용량 검사](#check-late-usage)에서는 실제 OMP가 답변을 저장한 뒤
기록 콜백을 중단합니다. 콜백이 받은 15토큰과 종료 중의 15토큰을 합산합니다.
모의 워커 검사에서는 세션 통계에 이미 포함된 두 번째 모델의 응답을 늦게
전달합니다. 두 모델의 기록이 각각 한 건이어야 하며 결과를 다시 전송해도
사용량과 예산 계산이 유지돼야 합니다.

[빈 응답 검사](#check-empty-responses)에서는 OMP 기록을 관찰하는 편집 작업을
사용합니다. 모의 공급자가 빈 응답 두 개와 정상 응답 하나를 보낼 때 허브를
재시작해도 45토큰과 0.00006달러를 유지해야 합니다. 일일 한도 0.001달러에서
예상 비용 0.00092달러인 작업을 한 번 실행합니다. 파일을 쓴 뒤 빈 응답이
네 번 이어지면 작업은 실패하고, 워커의 커밋과 후속 테스트는 실행되지
않아야 합니다. 파일은 직접 확인할 수 있도록 작업 경로에 남습니다.

[읽기 전용 압축 검사](#check-read-only-compaction)는 읽기 도구와 확장 제한을
확인하고, 일반 대화와 빈 응답 재시도 후의 압축 비용을 대조합니다. 두 번째
요약 중에 중단하면 첫 요약과 답변의 사용량이 보존되고 총액은 미확인으로
남아야 합니다. 실제 CLI에서 압축을 요청하고 허브를 재시작한 뒤 남은 예산을
초과하는 후속 요청이 모델을 호출하기 전에 보류되는지도 확인합니다.

`CompactionLookupCancellation` 시험에서는 SDK가 마지막 기준 ID를 전송한
뒤 응답을 받기 전에 취소해도 그 ID를 유지해야 합니다. `CompiledSummaryCancellation`
시험에서는 질문과 편집 양쪽에서 CLI로 압축을 요청한 후 두 번째 요약이
끝나기 전에 취소합니다. OMP 19.7.0의 종료 제한 시간을 넘겨 강제 종료되면
작업은 이력 경고와 함께 `failed`로 끝납니다. 허브를 다시 시작한 뒤에도
시도 1회, 사용량이 확인된 호출 2건과 나머지 비용 미확인 기록 1건이 남습니다.

[백그라운드 요약 검사](#check-background-summaries)에서는 압축 알림 없이
요약 2건이 저장될 때까지 기다립니다. 정상 완료 시 답변까지 45토큰,
답변 전 취소 시 확인된 30토큰과 총액 미확인 표시가 남아야 합니다.
허브 재시작 후 잔액 0.00094달러에서 예상 비용 0.00095달러인 후속 작업이
추가 호출 없이 보류되는지 확인합니다.

[하위 작업 검사](#check-native-task-summaries)에서는 하위 작업만 압축
임계값을 넘도록 설정합니다. 두 단계로 위임해도 최하위 세션의 요약 두
건이 합계에 들어가야 합니다. 두 요약을 저장한 뒤 답변을 기다리는 중에
취소하면 확인한 비용은 남기고 총액은 미확인으로 표시합니다. 허브 재시작
후에도 호출 7건과 잔액을 보존하고 예산을 초과하는 작업은 보류합니다.

[재개 시 잔액 검사](#check-the-remaining-budget-on-resume)에서는 질문과
편집에 각각 1회 비용만 배정하고 두 번째 호출이 차단되는지 확인합니다.
월간 0.000219달러에서 하위 작업을 포함해 0.00020달러를 쓴 뒤 허브를
재시작하고 재시도하면 추가 호출은 1건이어야 합니다. 승인된 변경은
후속 호출 거절 시 커밋되지 않아야 하며 정상 답변까지 받으면 커밋과
검증이 진행돼야 합니다. 세션 저장 실패 시 확인한 금액과 총액 미확인
표시가 함께 남는지도 확인합니다.

[보조 호출 검사](#check-auxiliary-calls-under-a-cost-limit)에서는 기본값이
`auto`이거나 종료 감지가 `smart`여도 한도가 있으면 별도 유료 분류를
생략해야 합니다. 한도가 없을 때는 분류와 답변이 모두 실행됩니다. 실행 중
모델을 바꾸고 적용 수준과 프로필을 확인합니다. 유료 이름 생성 모델을
등록한 뒤 위임과 후속 호출의 차단 시점도 확인합니다. 파일 승인 시점에
압축을 요청하고 거절과 성공에 따른 커밋과 프로젝트 시험 결과를 비교합니다.
이름이 비었을 때의 다른 모델 전환과 HTTP 503 이후 같은 모델의 재시도를
각각 검사합니다. 오프라인 모드에서도 예산을 소진한 뒤 재시도가 없어야 합니다.
유료 이름 생성에 이어 분할 압축을 요청한 경우 0.000119, 0.000159,
0.000160, 0.000161달러 한도에서 호출 수는 6, 8, 8, 9회입니다. 마지막
경우에만 앞선 요약 두 개를 포함한 표시용 요청이 전송됩니다.

하위 작업이 답변한 뒤에도 이름 응답을 늦추고, 이름 비용이 반영되기 전에
요약이 시작되는지 검사합니다. 이름이 끝내 오지 않으면 `cost_unconfirmed`와
미확인 합계가 남아야 합니다. 자동 재시도와 커밋 없이 파일을 유지합니다.
동기와 비동기 작업에서 503 재시도를 확인합니다. 두 하위 작업과 상위 응답을
동시에 지연시켜 하나의 이름이 잔액을 소진하면 다른 이름의 재시도가
멈추는지 확인합니다. 잔액이 있으면 재시도가 성공해야 합니다. `eval`에서
이름을 지정한 경우와 자동 생성한 경우의 요청 수와 기록을 대조합니다.

`TestRealOMPParallelLabelBudget`은 별도 확장으로 비용 기록 직후, 재시도
타이머가 실행되기 전에 OMP 한도를 읽습니다. 첫 조건은 19, 잔액이 충분한
조건은 379와 359마이크로달러여야 합니다. 종료 시 확장이 원래 콜백을
돌려받는지도 확인합니다. 시간 경계를 검사하려면 이름 하나에 HTTP 503과
`Retry-After: 1`을 보내고 다른 이름은 980~990밀리초 후 응답합니다. 응답
시간 외에 실제 유료 기록을 처음 확인한 시각도 대조합니다.

`TestRealOMPResume`에서 첫 모델 호출 전에 세션 헤더를 확인합니다.
일반 사용자로 `TestRealOMPUnwritableHistory`를 실행합니다. 일반 작업과
읽기 전용 검토에서 새 기록을 만들 수 없게 하고, 기존 대화는 추가 쓰기
권한을 없앤 뒤 재개합니다. 세 경우 모두 `session_persistence`로 중단하고
준비 완료, 새 모델 호출, 재시도가 없어야 합니다. Windows와 POSIX 파일
권한을 무시할 수 있는 계정에서는 권한 시험을 건너뜁니다.

`TestSessionStorage`로 헤더의 1 MiB 경계를 검사합니다. 추가 통합 시험에서는
시험용 세션의 `additionalDirectories`에 여러 임시 작업 폴더를 넣습니다.
비용 한도를 정하고 같은 ID로 재개한 뒤 이전 답변이 모델에 전달됐는지,
기록 파일이 같고 새 답변만 이번 사용량에 포함됐는지 확인합니다.

Linux 허브와 워커, OMP에 CPU 하나를 지정합니다. 새 프로필에서
`catdori doctor --json`을 실행하고 곧바로 첫 편집을 승인하는 경우와
135초 유휴 후 승인하는 경우를 비교합니다. 모델 조회와 유휴 중 모의 공급자
호출이 없어야 합니다. 시도마다 허브를 재시작해 브랜치와 호출 수, 청구 내역을
확인합니다. 독립 실행판과 npm판을 모두 검사합니다.

별도 Linux 지속성 검사는 `CATDORI_SOAK=1h`로 실행합니다. 2분 간격으로
독립 질문을 보내고 대기 중 불필요한 모델 호출, 사용량, 허브 메모리와
열린 파일 수를 확인합니다. 위 성능 수치는 공유 개발 환경의 SQLite 기록 및
로컬 조회 시간입니다. SSH 왕복과 모델 응답 시간은 포함하지 않습니다.
