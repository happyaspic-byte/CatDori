# OMP runtime · OMP 실행기

## English

### Install on each worker

Run OMP under the same account as the worker. The local worker uses the hub
account. A remote worker needs its own installation and provider access. Use a
dedicated unprivileged account or VM for each trust domain. Keep its private
OMP profile and CatDori worker state outside all project roots.

An existing OMP installation can be used directly. Linux amd64 tests cover
the standalone OMP 19.7.0 binary and `@oh-my-pi/pi-coding-agent@19.7.0`
with Bun 1.4.5. The standalone release bundles its runtime. The npm CLI
runs `/usr/bin/env bun`, so Bun must be on the worker's non-interactive PATH
even when the path to OMP is absolute. To install a private copy with npm, run
these commands under the worker account.

```sh
prefix="$HOME/.local/share/catdori-omp"
npm install --prefix "$prefix" --save-exact bun@1.4.5 @oh-my-pi/pi-coding-agent@19.7.0
export PATH="$prefix/node_modules/.bin:$PATH"
bun --version
omp --version
omp models
```

Ensure the corresponding PATH is set for systemd or the [SSH worker](workers.md).
In a container, run with an init process that reaps child processes, e.g.
`docker run --init`. OMP manages a shared per-user daemon. When no clients
or units remain, upstream defaults to three seconds before exit. When starting
OMP RPC, CatDori defaults `OMP_DAEMON_IDLE_GRACE_MS` to `120000`. This keeps a
new daemon available across discovery, dispatch and a slow first turn startup.
The daemon can therefore occupy memory for two idle minutes. Language servers
can hold it longer. CatDori passes through any nonempty worker setting. Use
positive milliseconds for a custom interval. OMP 19.7.0 interprets `0` as its
own three-second default. An already running daemon keeps its own lifecycle.
Task deadlines stay the same. Avoid killing the daemon during a turn or health
probe.

On a CPU-constrained worker prefer the standalone executable. Loading several
copies of the npm CLI can delay version detection and the session lease.
Version detection allows up to 30 seconds, within the caller's deadline.
The hub limits concurrent catalog probes to the Go CPU budget, capped at four.
When as many turns are starting, the hub gives them priority over new catalog
launches for up to 30 seconds. A turn stops counting as soon as OMP is ready
or the worker stops responding. A continuous stream of new tasks cannot extend
the same delay. Resource checks for workers with current catalogs continue.

If you use the npm build, leave enough CPU for its daemon to start.
On the local worker, run `catdori doctor --json` from a trusted directory
after setup, before submitting work. Check that `models` is positive and
that there is no `omp_error`. This exercises RPC and model discovery.
The npm build can accept a prompt before its daemon starts listening.
For a saved session with extensions, CatDori waits for the npm daemon
and retries a connection timeout once. Both builds save new sessions
through OMP before reporting readiness. The worker checks the selected
file, its session ID and append access. Read-only reviews keep extensions
disabled. For a new review without a file, the worker tests creation and
removal of an empty file in the private session directory. Keep this
directory writable even for reviews. The title slot and session header
must fit in the first 1 MiB. A later write can still fail.
See the [single-core trials](../testing/results.ko.md#단일-코어에서-유휴-후-재시작).

If OMP reports a session storage error or exits abnormally during shutdown,
CatDori records the failure, keeps measured charges and marks the total
as incomplete. The hub stops automatic
retries and model failover for that attempt, even if the provider also
reported a transient error. If this overlaps a pause or cancellation,
the task can end as `failed` with a history warning. Ordinary resume is
blocked. An older transcript can exist without the last turn. A model call
or tool action may already have taken effect. Inspect `catdori task attempts ID`,
the original worker's OMP history, disk space, daemon health, workspace changes
and provider usage. Use `catdori task retry ID` only if a repeat is safe.

Check the active OMP profile in a trusted directory. Run `omp` and select a
provider with `/login` or an available local model with `/model`. Complete any
first-use MCP authorization there. On the hub,
`catdori setup --omp "$(command -v omp)"` saves the executable. Use `catdori start`,
`catdori doctor` and `catdori model list` to check the service, RPC negotiation
and worker catalogs. The version check accepts 19.x starting at 19.7.0. Other
versions in this range still require compatibility tests. Each connection must
negotiate RPC v2. Startup fails if OMP cannot select a model.

### Cold start and negotiation

The version check has a 30-second limit. Once the subprocess starts, CatDori
allows up to 75 seconds for the RPC connection. This covers 45 seconds for
a cold start plus the SDK's 30-second negotiation allowance. OMP can announce
`ready` while extensions are still starting. Negotiation gets at most 30 seconds
and ends sooner if the connection, task or worker inspection deadline expires.
An SSH worker's entire model inspection has a 90-second limit.

A startup timeout marked `before task input` means CatDori has not sent the
task prompt to that process. A profile's startup hooks may already have run.
Check worker load, the OMP profile and extension initialization. Review
`catdori task attempts ID`, the original worker and project state. Timeouts
do not trigger automatic resubmission. Use `catdori task retry ID` only after
you have established that another attempt is safe.

### Profile and gateway

OMP reads the active profile's providers, credentials, role assignments,
MCP servers, skills and extensions. The default profile normally lives in
`~/.omp/agent`. `PI_CODING_AGENT_DIR` overrides this directory for the default
profile. Named profiles use OMP's profile resolution. A system service must see
the same profile settings as the interactive installation. CatDori strips
`CATDORI_*`, chat bot variables, `GIT_*` and GitHub token variables from child
environments. Other provider variables and files remain accessible to OMP.
Use a private provider profile. Never put keys in a checkout, prompt or action
log. Only run trusted projects and extensions. OMP loads project configuration
and the worker's tools run with that account's permissions.

Check `omp models` as the service user even when the profile is new. On EC2,
OMP can discover Bedrock models from the host environment. It can also discover
a local model server. A listing alone does not prove that inference will be
authorized or free. CatDori preserves the worker's provider discovery policy.

If a provider already works in OMP, select its exact `provider/id`. For an
OpenAI-compatible gateway such as 9router-go, merge the following example into
the worker's `models.yml` under its existing `providers` entry. Replace the
example URL and provider alias. Put the key in the worker environment under
`GATEWAY_API_KEY` and ensure it is nonempty. OMP may send the variable name as
a literal when unset.

```yaml
providers:
  my-gateway:
    baseUrl: https://gateway.example.org/v1
    api: openai-completions
    apiKey: GATEWAY_API_KEY
    authHeader: true
    discovery:
      type: openai-models-list
```

The gateway must support model enumeration and streaming chat completions for
this example. If enumeration is unavailable, replace `discovery` with
`models: [{id: "your-exact-model-id"}]`. Add effort capabilities and actual
prices only where known. See the pinned [OMP model configuration](https://github.com/can1357/oh-my-pi/blob/b9a42ecc92b3e6c02490e3eba175cb0b4670337e/docs/models.md).
Roles such as `@smol` are configured in `config.yml` under `modelRoles`. OMP
resolves them at launch and may clamp thinking to the selected model. Check
the effective model and thinking in session state. A live switch requires the
exact `provider/id` and takes effect on a subsequent provider request.

### Operations

Replace the uppercase placeholders with actual identifiers. Choose an effort
offered by the selected model. Each control below is an independent operation
for a running session.

```sh
catdori session list
catdori session state SESSION
catdori session inspect SESSION
catdori model set SESSION PROVIDER/MODEL --thinking medium
catdori session send SESSION "Summarize progress and continue."
catdori session compact SESSION
catdori approval list
catdori usage
```

- The worker reopens the same OMP session directory and UUID on subsequent
  turns. Keep that directory, OMP artifacts and the project available on the
  original worker. Avoid manual JSONL edits and concurrent writers. Completion
  requires a matching prompt result and a settled session, including pending
  native subagents. Cancellation can leave changed files.
- When prior conversation history is required, the worker uses OMP's
  `--resume` with the original UUID and session directory. It checks the
  loaded session ID, file and message count before submitting the prompt.
  A missing or empty history stops that attempt. Verify the original worker's
  storage and restore its matching session and artifacts before retrying.
  A [hub backup](backup.md) excludes these files. If recovery is impossible,
  inspect prior work and start a separate task with an explicit handoff.
- Compact requests coalesce until the session settles. Manual compaction can
  interrupt a running turn in OMP, so CatDori applies it at this boundary.
  Check the event history for the commit or an error such as insufficient
  history. With [a project model list](routing.md), CatDori disables automatic
  and manual compaction to avoid unlisted summary models. Other projects
  use the profile's automatic compaction policy.
- Always inspect approval details. `catdori approval approve ID` authorizes a
  single call. `catdori approval reject ID` denies it. Answer a simple question
  with `catdori approval approve ID "answer"`. Secret inputs, multiple-answer
  forms and unsupported controls are canceled. Review sessions expose only
  `read`, `grep` and `glob` and skip extensions. They still have the worker's
  file read permissions.
- The RPC input must fit under 1 MiB after JSON and base64 encoding. The
  adapter accepts PNG, JPEG, GIF and WebP for compatible vision models.
  Task and steering text cannot start with a slash or an exclamation mark.
- Superkit is optional. In the active profile's `config.yml`, include the
  complete package in `extensions: ["/absolute/path/to/omp-superkit"]`.
  Alternatively set `catdori setup --superkit /absolute/path/to/omp-superkit`
  with a verified release directory. Avoid loading a second copy. A link
  to the entry script alone can omit the packaged Superstack skill. CatDori
  checks required tools, extension commands and per-turn notices or policy
  blocks. Activation alone cannot prove that a tool ran or a change succeeded.
  See [OMP](../analysis/omp.md) and [Superkit](../analysis/superkit.md) for evidence.
- Usage combines per-message counts, subagent events and OMP's auxiliary
  model-usage journal. The adapter also compares the active statistics window
  before and after each turn. Missing usage and zero prices leave cost
  uncertain. An interrupted request after OMP readiness with no reported
  usage adds an unknown cost record to the task and session. It does not
  create a charge or prove that OMP saved a transcript. OMP may send
  separate thinking capability probes for a new
  gateway model. These can incur charges beyond session statistics.
- Daily and monthly budgets cover both prior charges and active reservations.
  For each retry or resumed turn the worker adds the new allowance to
  OMP's own starting spend. Some child calls are recorded only in child
  sessions. They reduce the hub balance without increasing the allowance.
  When a limit is active, the worker reads the root session one record
  at a time, with a 64 MiB limit per record. If it cannot verify the
  history, check the worker's original session files before retrying.
  OMP checks the cost of completed calls before admitting the next
  request. An expensive response or several concurrent requests can
  exceed the remaining budget. Also set limits with the provider.
- When CatDori assigns a USD limit, it pins OMP's effective thinking level
  for the session and child tasks. This skips the separate paid classifier
  for `auto`, including after a live change. Check the actual level with
  `catdori session inspect ID`. Select a supported level explicitly when
  the effort matters. With no CatDori limit, native `auto` stays available.
- A limited turn uses a temporary OMP configuration. It selects
  `mechanical` stop detection, disables automatic prewalk, automatic
  prompt splitting, model-judged question rules and automatic Mnemopi
  recall. Pattern rules still run. Put mandatory checks in project
  tests and approval policy. Subagents still run concurrently but share
  the main OMP thread so they can check task-label charges. The worker
  does not edit the profile. See the [source analysis](../analysis/omp.md).
- For a cost-limited turn with tools, CatDori sets OMP's
  `retry.modelFallback` to `false`. An empty task label can otherwise
  trigger another paid role. The setting also affects foreground calls.
  The hub's own retry and failover rules still apply. The worker keeps
  the configured roles and the `models.offline` provider restriction.
- OMP can send a separate request to label a delegated task even with
  `--no-title`. CatDori checks completed charges before delegation and
  subsequent calls. It deducts label charges from OMP's in-memory limit.
  A title can retry a transient error on the same model. When funds run
  out with a title pending, CatDori cancels that session's running
  `task` jobs and interrupts its prompt. This can stop blocking tasks
  as well. Inspect any pending edits.
- With a cost limit, the observer requires OMP's exported session manager
  and its usage notifications. On 19.7.0 it chains `onEntryAppended`
  after profile startup. An extension replacing the listener during
  a task must forward the previous callback. After changing OMP or
  extensions, [check label charges](../testing/e2e.md#check-auxiliary-calls-under-a-cost-limit)
  before relying on budget controls.
- A child can finish its answer while its label is still in flight.
  CatDori waits up to ten seconds for outstanding label charges at
  completion or compaction. A missing charge can mean the provider is
  still responding or OMP skipped a title the adapter expected. When
  the wait expires, `cost_unconfirmed` preserves measured charges and
  marks the total incomplete. There is no automatic retry, model switch,
  commit or project test. Check provider usage, the session and the
  worktree before manually retrying. OMP's `eval` agent accepts an
  explicit, nonblank `label` to skip generation.
- OMP can admit two parts of a summary together. Even a provider queue
  with one slot can deliver both. A later optional display summary is
  skipped when the balance runs out. If the requested compact succeeded,
  the worker may still commit the edit and run the project test. The hub
  checks funds before the next stage. Use provider quotas for strict
  limits, especially with concurrent and independently billed calls.
- If OMP or the worker refuses a follow-up call or manual compaction
  because of the budget, the worker
  reports `cost_cap`. It leaves approved edits in the worktree without
  committing them or running the project test command. Check the
  worktree, the task attempts and the available budget before retrying.
- Read-only questions and reviews keep their restricted tools during
  compaction. CatDori reads summary charges with OMP's `get_entries`.
  For a resumed session it can use an ID from the last 64 KiB of the
  worker's private file. OMP confirms the starting point before input.
  For edits, the observer reports the starting ID and individual charges.
  OMP can also prepare summaries in the background without applying them
  or announcing compaction. Those calls can incur costs even if the
  visible context stays the same. After OMP exits, the worker checks for
  charges since the confirmed position on both completion and cancellation.
  It checks the last 64 KiB first and can read up to the last 8 MiB.
  Each entry ID counts once across observer, RPC and file records.
  When a question is interrupted, completed summaries alone cannot
  establish the cost of its unanswered request.
  A lost cursor, a response beyond the 64 MiB RPC limit or an incomplete
  summary can leave the total uncertain. Check provider usage before
  allocating the remaining budget. The worker never edits that file.
- Native OMP tasks can save summary charges in their own session files.
  The worker records the last entry ID before the prompt, then checks
  only tasks reported over RPC. It verifies each link to the parent
  session and counts a charge once per session and entry ID, even on
  repeated wakeups. The initial scan covers up to 4,096 directory entries
  and 256 journals, with a 64 KiB tail per existing file. The final check
  reads up to 8 MiB per child and 32 MiB across all children. If the
  worker cannot verify a boundary or a child does not finish, the total
  may be incomplete. Check the provider's records before resuming work.
- On cancellation, the worker still collects usage reported during OMP
  shutdown. Late answers, tool events and workflow notices are ignored.
  The hub compares its journal with the final total before adding missing
  charges. A receipt carries up to 256 pending items with model identifiers
  of up to 512 bytes each. When those items cannot explain the difference,
  the hub attributes only the remaining total to the session's final model.
  In that case model-level attribution may be approximate. A process killed
  before it reports usage may leave additional charges with the provider.
- Empty responses can consume budget. OMP may retry within a single
  worker attempt. CatDori counts each reported call once, even if OMP
  moves it to a `discarded-turn` journal entry. On `retry_exhausted`, the
  worker stops before committing or running project tests. An earlier
  tool action can still have changed files. Check the session, review
  `git status` and the changes in the worker's working tree, and compare
  provider usage before deciding whether to run `catdori task retry ID`.
- If an earlier worker stopped at `unsupported OMP RPC frame "auto_retry_start"`,
  check the session and its worktree for previous tool effects before retrying
  the failed task. OMP 19.7.0 may report fractional milliseconds during
  backoff. CatDori rounds the delay up for display. Check the provider log
  for the original error that prompted the retry.
- Hub retries count worker attempts. OMP can also retry a turn and its
  provider transport can retry individual requests. In local tests of OMP
  19.7.0's OpenAI-compatible chat transport, a persistent HTTP 429 or 503
  resulted in six HTTP requests even with `retry.enabled` set to `false`.
  Check the provider's request logs when investigating rate limits.

## 한국어

### 워커별 설치

각 워커의 실행 계정으로 OMP를 준비한다. 로컬 워커는 허브 계정을 쓴다.
원격 워커에는 별도의 OMP와 공급자 접근 권한이 필요하다. 신뢰 범위별로
비특권 계정이나 VM을 나누고 OMP 프로필과 CatDori 워커 상태는 모든 프로젝트
루트 밖에 보관한다.

기존 설치본을 사용할 수 있다. Linux amd64에서 독립 실행형 OMP 19.7.0 및
`@oh-my-pi/pi-coding-agent@19.7.0`과 Bun 1.4.5 조합을 검증했다.
독립 실행형에는 런타임이 포함된다. npm CLI가
`/usr/bin/env bun`으로 실행되므로 OMP 경로를 절대 경로로 지정해도 워커의
비대화식 PATH에 Bun이 있어야 한다. 설치본이 필요하면 위 첫 번째 셸 예시를
워커 계정에서 실행한다. systemd와 [SSH 워커](workers.md)에도 같은 PATH를
지정한다.

컨테이너에서는 `docker run --init` 등으로 종료한 자식 프로세스를 수거할
수 있는 init 프로세스를 실행한다. OMP는 사용자별 공유 데몬을 관리한다.
클라이언트와 작업 단위가 모두 없어지면 OMP의 기본 종료 유예 시간은 3초다.
CatDori는 모델 조회와 배정 후 첫 작업이 느리게 시작돼도 같은 데몬을 쓸 수
있도록 RPC의 `OMP_DAEMON_IDLE_GRACE_MS` 기본값을 `120000`으로 정한다.
유휴 상태에서도 데몬이 2분간 메모리를 차지할 수 있고 언어 서버가 남아 있으면
더 오래 유지될 수 있다. 워커 환경에 비어 있지 않은 값을 지정하면 그대로
전달한다. 유예 시간을 직접 정할 때는 양수 밀리초를 지정한다. OMP 19.7.0은
`0`을 자체 기본값인 3초로 처리한다. 실행 중인 데몬의 설정과 작업 기한은 유지된다.
작업 중이나 상태 점검 때 공유 데몬을 강제 종료하지 않는다.

CPU 여유가 적은 워커에는 독립 실행형을 권장한다. npm CLI 여러 개가 동시에
시작하면 버전 확인과 세션 쓰기 권한 확보가 지연될 수 있다. 버전 확인은 호출자의
시간 제한 안에서 최대 30초간 진행한다. 동시에 모델 목록을 조회할 수 있는 워커 수는
허브의 Go 실행 코어 수에 따라 최대 4개로 제한한다. 한도만큼 작업이 시작 중이면
새 목록 조회를 최대 30초 미뤄 작업을 우선한다. OMP가 준비되거나 워커가 응답하지
않으면 해당 작업은 제한에서 빠진다. 새 작업이 계속 들어와도 같은 대기 시간을
연장하지 않는다. 목록이 최신인 워커의 자원 점검은 계속한다.

npm판은 데몬을 시작할 CPU 여유를 확보한다. 초기 설정을 마친 로컬 워커에서
첫 작업을 제출하기 전에 신뢰하는 경로에서 `catdori doctor --json`을 실행한다.
`models`가 양수이고 `omp_error`가 없는지 확인한다. 이 명령은 RPC 연결과
모델 조회를 확인한다. npm판은 데몬이 준비되기 전에 첫 입력을 받을 수 있다.
확장을 사용하는 저장 세션에서는 데몬을 기다리고, 연결 시간이 초과되면 한 번
더 시도한다. 두 배포판 모두 OMP가 새 세션을 저장한 뒤 준비 완료를 알린다.
워커는 선택한 파일과 세션 ID, 추가 쓰기 권한을 확인한다. 읽기 전용 검토는
확장을 끈다. 새 검토의 기록 파일이 없으면 전용 세션 폴더에 빈 파일을 만들고
삭제해 확인한다. 검토 전용 워커도 이 폴더의 쓰기 권한이 필요하다. 제목과
세션 헤더는 파일의 첫 1 MiB 안에 있어야 한다. 이후 저장
단계에서 오류가 발생할 수 있다. [단일 코어 시험 결과](../testing/results.ko.md#단일-코어에서-유휴-후-재시작)를 참고한다.

OMP가 세션 저장 오류를 보고하거나 종료 과정에서 비정상 종료하면 CatDori는
실패와 측정된 사용량을 기록하고 총액을 미확인으로 표시한다.
공급자의 일시 오류가 함께 발생해도 허브는
자동 재시도와 대체 모델 전환을 중단한다. 일시정지나 취소와 겹치면 작업이
이력 경고와 함께 `failed`로 끝날 수 있다. 이때 일반 재개도 막는다.
이전 이력이 남아 있어도 마지막 대화가 빠졌을 수 있다. 모델 호출이나 도구 실행은
이미 이뤄졌을 수 있으므로 `catdori task attempts ID`, 원래 워커의 OMP 기록과
디스크 여유 공간, 데몬 상태, 작업 경로의 변경 사항과 공급자 사용량을 대조한다.
반복해도 안전한 경우에만 `catdori task retry ID`로 재시도한다.

신뢰하는 디렉터리에서 `omp`를 실행하고 `/login`으로 공급자에 로그인하거나
`/model`로 로컬 모델을 선택한다. MCP의 최초 인증도 여기서 완료한다.
허브에서 `catdori setup --omp "$(command -v omp)"`로 실행 파일을 설정한다.
`catdori start`, `catdori doctor`, `catdori model list`로 서비스와 RPC 호환성,
워커별 모델 목록을 확인한다. 버전 검사는 19.7.0 이상의 19.x를 허용한다.
다른 버전은 별도 호환성 검증을 거친다. 각 연결은 RPC v2 협상에 성공해야
하며 OMP가 사용할 모델을 선택하지 못하면 시작에 실패한다.

### 첫 기동과 연결 제한 시간

버전 확인은 최대 30초다. OMP 프로세스를 시작한 뒤 RPC 연결에는 최대 75초를
허용한다. 첫 기동에 필요한 45초와 SDK의 협상 기한 30초를 합한 값이다. OMP는
확장 초기화가 끝나기 전에 `ready`를 보낼 수 있다. 프로토콜 협상은 최대 30초이며
연결 전체나 작업, 워커 점검의 기한이 먼저 오면 그때 종료한다. SSH 워커의 모델
점검은 버전 확인을 포함해 전체 90초 이내로 제한한다.

시작 오류에 `before task input`이 표시되면 CatDori가 해당 프로세스에 작업
프롬프트를 보내기 전에 시간이 만료된 것이다. 프로필의 시작 훅은 이미 실행됐을 수
있다. 워커 부하, OMP 프로필, 확장 초기화와 `catdori task attempts ID`를 확인한다.
시간 초과만으로 자동 재실행하지 않는다. 원래 워커와 프로젝트 상태를 대조해
다시 실행해도 안전할 때만 `catdori task retry ID`를 사용한다.

### 프로필과 게이트웨이

OMP가 활성 프로필의 공급자, 인증 정보, 모델 역할, MCP 서버, 스킬, 확장을 읽는다.
일반적으로 기본 프로필은 `~/.omp/agent`에 있다. 기본 프로필의 디렉터리는
`PI_CODING_AGENT_DIR`로 바꿀 수 있다. 별도 이름을 지정한 프로필은 OMP의 경로
결정 규칙을 따른다. 서비스 계정에도 대화식 실행 환경과 같은 프로필을 설정한다.
CatDori는 자식 프로세스의 환경에서 `CATDORI_*`, 메신저 봇 변수, `GIT_*`와
GitHub 토큰 변수를 제외한다. OMP는 그 밖의 공급자 환경변수와 계정이 읽을 수
있는 파일에 접근할 수 있다. 키는 전용 프로필이나 서비스 환경에만 두고
저장소, 프롬프트, 작업 로그에 남기지 않는다. OMP는 프로젝트 설정을 로드하며
워커 계정의 권한으로 도구를 실행하므로 신뢰하는 프로젝트와 확장만 사용한다.

새 프로필에서도 서비스 계정으로 `omp models`를 확인한다. OMP는 EC2에서
호스트 정보를 바탕으로 Bedrock 모델을 발견하거나 로컬 모델 서버를 찾을 수 있다.
목록에 보이는 모델도 실제 호출에는 별도 권한이 필요하거나 비용이 들 수 있다.
CatDori는 워커에 설정된 공급자 탐색 정책을 유지한다.

OMP에 이미 등록한 모델은 정확한 `provider/id`로 선택한다. 9router-go 등
OpenAI 호환 게이트웨이는 위 YAML 예시의 `my-gateway` 항목을 워커의
`models.yml`에 있는 `providers` 아래에 합친다. URL과 별칭을 실제 값으로
바꾸고 워커 환경에 `GATEWAY_API_KEY`를 설정한다. 값이 비어 있으면 OMP가
변수 이름 자체를 키로 전송할 수 있다.

이 예시는 게이트웨이에서 모델 목록과 채팅 응답 스트리밍을 지원해야 한다.
목록 조회가 없다면 `discovery` 대신 `models: [{id: "실제-모델-ID"}]`를 넣는다.
추론 강도와 가격은 확인한 값만 기입한다. 필드 정의는
[OMP 모델 설정](https://github.com/can1357/oh-my-pi/blob/b9a42ecc92b3e6c02490e3eba175cb0b4670337e/docs/models.md)을 따른다.
`@smol` 같은 역할은 `config.yml`의 `modelRoles`에 설정한다. OMP가 시작 시
역할을 해석하며 모델에 따라 추론 강도를 조정할 수 있다. 세션 상태에서 실제
모델과 적용 강도를 확인한다. 실행 중에는 정확한 `provider/id`로 변경해야 하며,
변경 결과는 후속 공급자 요청부터 적용된다.

### 운영

위 운영 명령의 대문자 자리에 실제 세션 ID와 모델 ID를 넣고 모델이 지원하는
추론 강도를 사용한다. 각 제어 명령은 실행 중인 세션에 개별적으로 적용한다.

- 워커는 다음 턴마다 같은 OMP 세션 디렉터리와 UUID를 연다. 원래 워커에 해당
  디렉터리와 아티팩트, 프로젝트를 유지한다. JSONL을 직접 고치거나 동시에
  여러 실행기로 열지 않는다. 요청 ID가 일치하는 결과를 받은 뒤 OMP의 비동기
  자식 작업까지 종료돼야 완료로 처리한다. 취소해도 작업 파일 변경은 남을 수 있다.
- 이전 대화가 필요한 경우 워커는 OMP의 `--resume`에 원래 UUID와 세션
  디렉터리를 지정한다. 프롬프트를 보내기 전에 OMP가 연 세션 ID, 파일과
  메시지 수를 확인한다. 기록이 없거나 비어 있으면 시도를 중단한다. 원래 워커의
  저장소를 점검하고 해당 세션과 아티팩트를 복원한 뒤 재시도한다.
  [허브 백업](backup.md)에는 이 파일들이 포함되지 않는다. 복구가 불가능하면
  기존 작업 내역을 확인하고 인수인계 내용을 명시해 별도 작업을 시작한다.
- OMP의 수동 압축은 실행 중인 턴을 중단할 수 있다. CatDori는 `session compact`
  요청을 모아 모든 작업이 끝나는 시점에 한 번 실행한다. 이벤트 기록에서
  압축 성공이나 대화량 부족 등의 오류를 확인한다. [프로젝트 모델 목록](routing.md)을
  지정하면 목록 밖의 요약 모델 호출을 방지하기 위해 자동·수동 압축을 끈다.
  그 외에는 자동 압축이 OMP 프로필을 따른다.
- 승인 내용을 확인한 후 `catdori approval approve ID`로 한 번만 허용하거나
  `catdori approval reject ID`로 거부한다. 간단한 질문은
  `catdori approval approve ID "답변"`으로 응답한다. 비밀 입력, 복수 답변
  양식과 미지원 입력은 취소한다. 심사 세션은 확장을 제외하고 `read`, `grep`,
  `glob`만 노출한다. 워커 계정의 실제 파일 읽기 권한은 그대로 유지된다.
- RPC 입력은 JSON과 base64 변환을 마친 상태에서 1 MiB 미만이어야 한다.
  호환되는 시각 모델에 PNG, JPEG, GIF, WebP를 보낼 수 있다. 작업 지시와
  실행 중 추가 지시의 첫 글자로 슬래시나 느낌표를 사용할 수 없다.
- Superkit은 선택 사항이다. 활성 프로필의 `config.yml`에
  `extensions: ["/absolute/path/to/omp-superkit"]`으로 패키지를 등록하거나
  검증한 릴리스 디렉터리를 `catdori setup --superkit /absolute/path/to/omp-superkit`으로
  연결한다. 두 방식을 중복 사용하지 않는다. 진입 스크립트만 연결하면 패키지의
  Superstack 스킬이 누락될 수 있다. CatDori가 필요한 도구와 확장 명령을 확인하고
  해당 턴의 공지나 정책 블록을 검사한다. 활성화와 실제 도구 실행·변경 성공은
  별도로 검증한다. [OMP](../analysis/omp.md)와 [Superkit](../analysis/superkit.md)
  분석에 근거가 있다.
- 메시지별 사용량, 하위 에이전트 이벤트와 OMP 보조 모델 호출 기록을 합산하고
  각 턴 전후의 활성 통계 범위를 비교한다. 사용량 누락이나 0으로 등록된 요금은
  비용이 불확실하다는 뜻이다. OMP가 준비된 뒤 사용량을 받기 전에 작업이
  중단되면 작업과 세션에 비용 미확인 기록을 남긴다. 이때 금액을 임의로 더하거나
  대화가 저장됐다고 가정하지 않는다. OMP가 신규 게이트웨이 모델의 추론 기능을 시험할
  때 세션 통계에 포함되지 않는 추가 요청 비용이 발생할 수 있다.
- 일간·월간 예산에서는 이미 쓴 금액과 실행 중인 작업의 예약액을 뺀다.
  재시도와 재개 시 워커는 OMP가 계산한 시작 비용에 이번 배정액만 더한다.
  하위 세션에만 남은 비용은 허브 잔액에서 차감되며 다음 시도의 한도를
  늘리지 않는다. 한도가 있으면 워커는 최상위 세션 파일을 한 줄씩 읽는다.
  항목당 최대 크기는 64 MiB다. 이력 대조가 실패하면 재시도 전에 워커의
  원래 세션 파일을 확인한다. OMP는 완료된 호출의 비용을 기준으로 다음
  요청을 허용한다. 한 번의 큰 요청이나 동시에 실행 중인 여러 요청으로
  잔액을 넘길 수 있으므로 공급자 측 한도도 설정한다.
- CatDori가 비용 한도를 배정하면 주 세션과 하위 작업 모두 OMP가 선택한
  구체적인 추론 수준을 고정한다. 실행 중 모델을 바꿀 때도 `auto`의 유료 분류를
  건너뛴다. `catdori session inspect ID`로 적용 수준을 확인하고 필요하면
  모델이 지원하는 수준을 지정한다. CatDori 한도가 없으면 OMP의 `auto`를 유지한다.
- 한도가 있는 턴에는 임시 설정을 사용한다. 종료 감지는 `mechanical`을 쓰고
  자동 사전 계획, 자동 병렬 분할, 모델이 판단하는 질문형 규칙과 Mnemopi
  자동 기억 조회를 끈다. 패턴 규칙은 유지한다. 필수 검사는 승인 정책과
  프로젝트 시험으로 강제한다. 하위 작업은 동시에 실행할 수 있으며 이름 생성
  비용을 함께 확인하도록 OMP의 주 스레드를 공유한다. 워커 프로필은 수정하지
  않는다. [소스 분석](../analysis/omp.md)에 동작 근거가 있다.
- 한도가 있고 도구를 사용하는 턴에는 OMP의 `retry.modelFallback`을
  `false`로 설정한다. 이름 생성 결과가 비었을 때 다른 역할로 유료 요청이
  이어지는 것을 막는다. 이 설정은 주 모델 호출에도 적용된다. 허브의 재시도와
  모델 전환 정책은 계속 적용하며, 프로필의 모델 역할과 `models.offline`의
  공급자 제한은 유지한다.
- OMP는 `--no-title`을 사용해도 위임한 작업의 이름을 별도 요청으로 생성할 수
  있다. 워커는 위임과 후속 호출 전에 비용을 확인하고 이름 생성 비용을 OMP의
  실행 중 한도에서 차감한다. 일시적 오류가 나면 같은 모델로 이름 생성을
  재시도할 수 있다. 이름 생성이 진행 중일 때 예산이 소진되면 해당 세션에서
  실행 중인 `task` 작업을 취소하고 해당 세션의 입력 처리를 중단한다. 동기
  하위 작업도 멈출 수 있으므로 남은 편집 내용을 확인한다.
- 한도를 적용한 도구 작업에서는 OMP가 내보낸 세션 매니저와 사용량 알림이
  필요하다. 19.7.0에서는 프로필 초기화 후 기존 `onEntryAppended`를
  연결한다. 작업 도중 이 콜백을 교체하는 확장은 이전 콜백도 호출해야 한다.
  OMP나 확장을 변경한 뒤에는 [이름 비용 시험](../testing/e2e.md#check-auxiliary-calls-under-a-cost-limit)을
  실행해 한도 적용 여부를 확인한다.
- 하위 작업이 답변을 마친 뒤에도 이름 생성이 진행 중일 수 있다. 작업 종료나
  압축 시점에 정산을 최대 10초 기다린다. 공급자 응답이 늦거나 OMP가 워커의
  예상과 달리 이름 생성을 생략하면 기록이 없을 수 있다. 대기 시간이 지나면
  `cost_unconfirmed`로 확인한 금액을 보존하고 총액을 미확인으로 표시한다.
  자동 재시도, 모델 전환, 커밋과 프로젝트 시험은 실행하지 않는다. 공급자
  사용량, 세션과 남은 파일을 대조하고 직접 재시도한다. OMP의 `eval`로
  위임할 때 공백이 아닌 `label`을 지정하면 이름 생성을 생략할 수 있다.
- OMP가 두 부분의 요약을 함께 승인하면 공급자의 동시 요청 수를 1개로
  제한해도 둘 다 전송될 수 있다. 잔액이 소진되면 이어지는 표시용 요약은
  생략한다. 요청한 압축이 성공하면 워커는 편집을 커밋하고 프로젝트 시험을
  실행할 수 있다. 허브는 다음 단계 전에 잔액을 확인한다. 동시 요청이나 별도
  과금 호출이 있을 때 지출을 엄격히 제한하려면 공급자 한도도 설정한다.
- 예산 때문에 후속 호출이나 수동 압축을 거부하면 워커는 `cost_cap`을
  보고한다. 승인한 파일 변경은 작업 경로에 남고 커밋과 프로젝트 시험은
  실행하지 않는다. 재시도 전에 변경 파일, 시도 내역과 남은 예산을 확인한다.
- 읽기 전용 질문과 검토는 압축 중에도 도구 제한을 유지한다. OMP의
  `get_entries`로 요약 비용을 조회한다. 재개 시에는 워커 전용 세션
  파일의 마지막 64 KiB에서 가져온 ID를 활용할 수 있다. 입력 전에 OMP와
  기준 위치를 대조한다. 편집 작업에서는 관찰 확장이 시작 ID와 각 호출의
  사용량을 전달한다. 확장과 RPC가 같은 기록을 전달해도 항목 ID로 대조해
  한 번만 집계한다. OMP는 압축 알림 없이 백그라운드에서 요약을 준비할 수
  있다. 대화에 적용하지 않은 요약도 비용이 발생할 수 있다. 작업 완료와
  취소 모두 OMP가 종료된 뒤 같은 세션 파일에서 기준 위치 이후의 비용을
  확인한다. 마지막 64 KiB부터 확인하고 필요하면 최대 8 MiB까지 읽는다.
  이미 집계한 ID는 제외한다. 질문을 취소했다면 완료된 요약 비용만으로
  응답을 받지 못한 요청의 비용을 확정할 수 없다. 기준 항목이
  사라지거나 RPC 응답이 64 MiB를 넘거나 요약이 끝나지 않으면 총액이
  미확인으로 남을 수 있다. 남은 예산을 배정하기 전에 공급자 사용량과
  대조한다. 워커는 OMP 기록 파일을 편집하지 않는다.
- OMP 하위 작업의 요약 비용은 별도 세션 파일에 남을 수 있다. 워커는
  입력 전에 마지막 항목 ID를 기록하고 종료 후 RPC로 확인한 작업만
  대조한다. 상위 세션과의 관계를 단계별로 검증한다. 같은 하위 작업을
  여러 번 재개해도 세션 ID와 항목 ID가 같은 비용은 한 번만 집계한다.
  처음에는 디렉터리 항목 4,096개, 기록 파일 256개까지 확인한다. 기존
  파일은 끝에서 64 KiB까지 읽는다. 종료 후에는 하위 파일마다 최대
  8 MiB, 전체 32 MiB까지 읽는다. 기준 위치가 불분명하거나 하위 작업이
  완료되지 않으면 총액이 미확인으로 남을 수 있다. 작업을 재개하기 전에
  공급자 사용량과 대조한다.
- 취소 후에도 OMP가 종료 중에 보낸 사용량은 기록한다. 늦게 도착한 답변,
  도구 이벤트, 워크플로 공지는 반영하지 않는다. 허브는 이미 기록한 사용량과
  최종 합계를 대조한다. 종료 영수증에는 모델 식별자가 512바이트 이하인
  미전달 항목을 최대 256개 담는다. 이 항목으로 차액을 설명할 수 없으면
  남은 차액만 세션의 마지막 모델에 반영하므로 모델별 금액은 근사치일 수
  있다. 사용량을 보고하기 전에 프로세스가 강제 종료되면 공급자에만
  추가 비용이 기록될 수 있다.
- 빈 응답에도 비용이 들 수 있다. 워커가 한 번 실행되는 동안 OMP가 여러 번
  요청할 수 있다. OMP가 응답 기록을 `discarded-turn`으로 옮겨도 보고된
  호출당 한 번만 집계한다. `retry_exhausted`가 발생하면 워커는 커밋과
  프로젝트 테스트 전에 멈춘다. 앞서 도구가 파일을 변경했을 수 있으므로
  세션과 워커 작업 경로의 `git status` 및 변경 내용을 점검하고 공급자
  사용량을 대조한 뒤 `catdori task retry ID` 실행 여부를 결정한다.
- 이전 워커에서 `unsupported OMP RPC frame "auto_retry_start"` 오류가 발생했다면
  실패한 작업을 재시도하기 전에 세션과 작업 트리에서 이미 수행한 변경을 확인한다.
  OMP 19.7.0은 재시도 대기 시간을 밀리초 단위 소수로 보낼 수 있다.
  CatDori는 표시할 때만 이 값을 올림한다. 재시도를 유발한 최초 오류는
  공급자 요청 기록에서 확인한다.
- 허브는 워커 실행 단위로 재시도 횟수를 센다. OMP는 턴을, 공급자 전송
  계층은 개별 요청을 추가로 재시도할 수 있다. OMP 19.7.0의 OpenAI 호환
  채팅 전송을 로컬에서 시험했을 때 `retry.enabled`를 `false`로 설정해도
  HTTP 429 또는 503이 계속되면 HTTP 요청이 6회 발생했다. 호출 한도 문제를
  조사할 때 공급자 요청 기록을 함께 확인한다.

## Verification · 검증

```sh
go test ./internal/omp/...
CATDORI_OMP_TEST=1 go test -race -count=1 -timeout=8m ./internal/omp
CATDORI_OMP_TEST=1 go test -race -count=1 -run '^TestRealWorkerRequiresSessionHistory$' ./internal/worker
CATDORI_OMP_TEST=1 CATDORI_OMP_TEST_SUPERKIT=/absolute/path/to/omp-superkit \
  go test -race -count=1 -timeout=8m -v ./internal/omp
```

The first command runs unit tests. The opt-in commands launch real OMP with
temporary profiles, a local stdio MCP tool and a loopback OpenAI-compatible
test provider. The last
also tests Superkit. They do not validate a production 9router-go deployment,
a paid provider, real billing or third-party MCP credentials.

첫 명령은 단위 테스트이다. 나머지는 임시 프로필, 로컬 stdio MCP 도구, OpenAI 호환 모의 공급자와
실제 OMP로 실행한다. 마지막 명령에는 Superkit 검증도 포함된다. 운영 중인
9router-go 서버, 유료 모델, 실제 청구 및 외부 MCP 인증은 이 검증에 포함되지 않는다.
