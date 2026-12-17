# 작업 배치와 실행 근거 · Task routing and evidence

## 운영 절차

프로젝트 ID와 실행할 모델을 먼저 확인한다. 아래 예시의 환경 변수에는 실제 프로젝트 ID와 OMP가 보고한 모델을 넣는다. Superkit 예시는 신뢰하는 확장 경로를 설정하고 설정 화면에서 Superkit을 활성화한 후 사용한다.

```sh
catdori project list
catdori model list
catdori workflows
catdori task create --project "$PROJECT" --kind question "어떤 파일에서 세션을 저장하나요?"
catdori task create --project "$PROJECT" --kind edit --agents 1 --model "$MODEL" --thinking low "README.md 오타 수정"
catdori task create --project "$PROJECT" --kind analysis --workflow super-research "세션 복구 흐름과 출처 조사"
catdori task status "$TASK"
catdori session inspect "$SESSION"
```

- 종류를 지정하지 않으면 영어와 한국어의 단어, 파일명, 범위, 의존성 수를 휴리스틱으로 분석한다. 복합 요청에는 `--kind`를 지정한다. 분류 결과 자체가 관리 권한을 부여하지 않는다.
- `--agents`는 Hub가 만드는 단계별 세션 총수의 상한이다. 기본 상한은 4이고 단순 요청은 보통 1개다. 같은 단계의 사전 조사는 병렬 실행 가능하다. 모든 선행 단계가 성공한 뒤 한 세션만 파일을 수정할 수 있다. Git worktree의 발행 전 독립 검토는 이 상한과 별개로 필요하다. OMP 자체 하위 에이전트의 동시 실행 수는 별도로 제한한다.
- 프로젝트 허용 모델 목록이 없으면 모델과 Thinking은 각각 태스크의 명시 값, 역할별 설정, 기본값 순서로 결정한다. 지정 모델이 없으면 OMP의 현재 설정을 사용한다. 9router-go 등 기존 OMP 모델과 역할을 그대로 지정할 수 있다. 설정한 역할의 `failover` 목록에서 기본 모델, 빈 값과 중복을 제외하고 순서를 보존한다. 작업 시작 후 `catdori model set "$SESSION" "$MODEL" --thinking medium`으로 세션별 변경이 가능하다.
- [프로젝트별 모델 선택](dashboard.md)을 켜거나 새 프로젝트 등록 시 `--allow-model 제공자/모델`을 모델마다 한 번씩 지정할 수 있다. 워커도 새 버전으로 업데이트한다. 자동 선택은 해당 워커가 보고한 허용 모델 중 역할에 지정된 모델을 우선한다. 없으면 프로젝트에 저장한 순서대로 돌아가며 배정한다. 같은 세션의 후속 작업은 선택된 모델을 유지한다. 호출 한도나 일시적인 제공자 장애로 전환할 때는 허용된 역할별 대체 모델과 나머지 허용 모델을 차례로 검토한다. 직접 지정한 모델은 고정한다.
- 목록을 적용한 턴에서는 임시 OMP 설정으로 모델 범위를 좁히고 내부 모델 전환을 끈다. OMP 하위 작업에 상위 모델을 전달하고 보조 역할은 시작 모델로 설정한다. 자동 작업 분할, 자동 사전 조사, 판정 기반 규칙, 자동 메모리 회상을 끈다. 제한은 CatDori와 OMP가 선택하는 모델 ID에 적용된다. 외부 게이트웨이의 내부 라우팅과 확장의 독립적인 API 호출은 해당 서비스에서 별도로 관리한다.
- 모델 목록을 지정하면 다른 모델을 임의로 선택할 수 있는 컨텍스트 확장과 수동·자동 압축을 끈다. 별도 OMP 어드바이저와 하위 에이전트의 자동 모델 전환을 끈다. CatDori의 독립 리뷰는 그대로 실행한다. 텍스트 전용 모델은 이미지 설명을 다른 모델에 맡기지 않는다. OMP의 `models.offline` 설정은 보조 요청의 공급자 범위를 제한한다. 선택한 모델의 네트워크 호출은 계속된다. 외부 검색·이미지 생성 서비스는 별도 설정을 확인한다.
- 명시한 추론 수준을 우선한 다음 프로젝트의 Persistent 모드, 역할 설정, 기본 배정 순으로 결정한다. 모델만 바꿀 때는 요청한 추론 수준을 유지한다. 세션에는 OMP의 실제 추론 수준을 표시한다. 실행 중에 Persistent로 전환하면 OMP에 즉시 요청하고 목표와 검증 지시는 다음 실행부터 전달한다.
- 기본 추론 수준은 질문·간단한 수정·예산 압박 시 `low`, 일반 작업과 사전 조사는 `medium`, 무거운 작업과 검토는 `high`다. `ultrathink`와 `super-plan`에는 `auto`를 요청한다. 모델 및 OMP가 실제 적용 수준을 결정하므로 세션 상태로 확인한다.
- [비용 한도가 적용된 턴](omp.md)에서는 OMP의 구체적인 추론 수준을 고정해 별도의 유료 분류를 건너뛴다. 이 경우 `ultrathink` 활성화 증거만으로 최고 추론 수준이 적용됐다고 판단할 수 없다.
- 도구를 사용하는 비용 제한 턴에서는 빈 작업 이름에 대한 추가 청구를 막기 위해 OMP 내부의 모델 전환을 끈다. 허브에서 지정한 역할별 `failover` 정책은 재시도 가능한 실패에 계속 적용한다.
- `cost_unconfirmed`는 이름 생성 비용이 확정되지 않은 상태다. 일시적인 공급자 오류가 함께 있어도 자동 재시도와 모델 전환을 중단한다. [비용 확인과 재시도](omp.md)를 참고한다.
- `--estimate`는 한 번의 시도에 드는 예상 USD다. 양수 추정값과 남은 예산이 모두 있으면 단계 수를 줄일 수 있다. 두 번의 예상 비용도 남지 않으면 자동 워크플로를 생략한다. 0은 추정치가 없음을 뜻한다. Hub가 실제 승인 시 잔여 예산과 이미 예약한 비용을 확인한다.

## 종류와 역할 · Task kinds and roles

| `--kind` | 일반적인 담당 역할 · Typical principal | 적용 범위 · Scope |
| --- | --- | --- |
| `question` | `lead` | 읽기 전용 · read-only |
| `edit` | `worker`, `backend`, `frontend`, `documentation` | 단일 파일 · single file |
| `development` | 위와 동일 · as above | 일반 개발 · ordinary development |
| `refactor` | 위와 동일 · as above | 구조 변경 · structural changes |
| `analysis` | `researcher`, `lead` | 기본 읽기 전용 · read-only by default |
| `migration` | `worker`, `backend`, `frontend`, `documentation` | 언어·데이터 전환 · language or data migration |
| `performance` | 위와 동일 · as above | 성능 측정과 개선 · profiling and optimization |
| `test` | `tester` | 테스트 실행 · test execution |
| `review` | `reviewer` | 읽기 전용 · read-only |
| `autonomous` | `lead` | 장기 작업 · extended work |

광범위한 작업에는 `architect`, `planner`, `researcher`가 읽기 전용으로 선행할 수 있다. OMP가 `task` 도구로 직접 위임하는 전략에는 이 선행 단계를 중복으로 추가하지 않는다. 독립 리뷰는 작성자와 다른 세션에서 수행한다.

Broad tasks can use read-only `architect`, `planner` and `researcher` sessions first. A workflow that delegates via the OMP `task` tool skips these extra sessions. Independent review uses a separate session from the author.

## 워크플로와 증거 · Workflows and evidence

| `--workflow` | 필수 도구 · Required tools | 동일 시도에서 확인할 활성화 · Required activation in this attempt |
| --- | --- | --- |
| `ultrathink` | — | `ultrathink` |
| `orchestrate` | `task` | `orchestrate` |
| `workflowz` | `task`, `eval` | `workflowz` |
| `jevify` | `eval` | `jevify` |
| `super` | Superkit | `super` |
| `superstack` | Superkit | `superstack` |
| `super-plan` | Superkit | `super-plan`, `super`, `ultrathink` |
| `super-run` | Superkit, `task` | `super-run`, `super`, `orchestrate` |
| `super-research` | Superkit, `task`, `eval` | `super-research`, `super`, `workflowz` |
| `super-graph` | Superkit, `task`, `eval` | `super-graph`, `workflowz` |

명시 값이 없거나 `auto`이면 요청 첫 토큰의 소문자 명령을 인식한다. 앞에 `/`를 붙일 수 있다. 무거운 쓰기 작업에 명령이 없으면 사용 가능한 `superstack`을 우선하고, 두 단계 이상이 허용되며 `task`가 있으면 `orchestrate`를 검토한다. 둘 다 없으면 일반 OMP로 진행한다. `none`은 CatDori의 명령 추가만 막는다. 원문과 OMP 자체 매직 키워드, 사용자가 전역 설치한 확장은 별도로 작동할 수 있다.

질문과 리뷰에 허용되는 워크플로는 `ultrathink`뿐이다. 읽기 전용 세션은 OMP의 `read`, `grep`, `glob`만 허용한다. 분석에도 확장 또는 실행 도구를 명시하면 쓰기 가능한 세션이 필요할 수 있다. 특히 `super-research`, `super-graph`는 저장소에 근거 파일을 생성할 수 있다. 쓰기를 허용하지 않는 분석에는 `--kind analysis --workflow none`을 사용한다.

명시한 기능이 비활성 상태이거나 필수 도구가 빠졌으면 요청을 거절하거나 적합한 워커를 기다린다. 실행 시 어댑터가 도구와 확장 로드를 다시 확인한다. 위 표의 활성화 이벤트가 누락되면 실패 처리한다. 모델의 설명은 활성화 근거가 될 수 없다. 기능이 활성화돼도 실제 도구 사용, 변경 사항, 테스트 결과는 따로 검증한다. [Superkit 분석](../analysis/superkit.md)에 이벤트 출처를 기록했다.

## 용량과 감시

- 의존성이 3개 이상이거나 입력이 1,200자를 초과하거나 저장소 전체를 다루면 범위가 넓다고 판단한다. 리팩터링·마이그레이션·성능·자율 작업, 명시적인 조사 및 그래프 작업은 무거운 작업으로 취급한다. 넓은 범위의 분석과 개발도 이 분류에 들어갈 수 있다.
- 워커마다 CPU 사용률 95% 이상에서는 신규 작업을 보류하고 85% 이상에서는 새 무거운 작업을 중단한다. 메모리 총량의 10%와 128 MiB 중 큰 값, 디스크 256 MiB, 아직 측정에 반영되지 않은 예약량을 남긴다. 무거운 작업 수는 세션 상한, CPU 2개당 한 슬롯(최소 1), 잔여 자원으로 제한한다. 이미 실행 중인 작업은 이 계산으로 중단하지 않는다.
- 우선순위는 0–100에서 시작하고 5분마다 1점이 가산된다. 적합한 워커 중 가중치와 여유 CPU·메모리, 동시 실행 수를 고려해 선택한다. 유효한 관측값이나 용량이 없으면 대기한다.
- 마지막 실제 진전 이후 10분과 25분에 진행 보고를 요청하고 50분에 경고한다. 도구 실행, 검증, 승인 대기 시간은 재촉 대상에서 제외한다. 하트비트와 진전이 모두 2분 이상 없으면 실행 주체를 확인한다. 자동 중복 실행은 하지 않는다.
- 자동 재시도는 태스크별 0–5회다. 연결 문제 5초, 일시적인 제공자 장애 10초, 호출 한도 30초에서 시작하여 지수적으로 늘린다. 해석할 수 없는 `Retry-After` 또는 24시간을 넘는 대기 지시는 자동 재시도를 보류한다. 모델 대체는 제공자 장애나 호출 한도에만 적용한다. 실행 여부가 불확실할 때는 최종 기록을 확인해야 한다.

| 세션 유형 · Per concurrent session | RAM MiB | Disk MiB |
| --- | ---: | ---: |
| 읽기 전용 · read-only | 384 | 128 |
| 단일 파일 · edit | 512 | 256 |
| 일반 · default | 768 | 512 |
| 테스트 · tests | 1024 | 768 |
| 무거운 작업의 모든 단계 · every stage of heavy work | 1536 | 1024 |

## Operator guide

Use the commands above with real IDs from the project, model and task listings. Install a trusted Superkit extension and enable it in settings before using Superkit workflows.

- The planner infers intent from English and Korean text, filenames, scope and dependency count. For mixed requests, select `--kind` explicitly. Classification confers no administrative privileges.
- `--agents` caps Hub sessions across stages. The default cap is four, with one session typical for simple work. Read-only preparation can run in parallel. All earlier stages must succeed before the single writable session runs. Mandatory worktree review can add a session beyond this cap. OMP subagent concurrency is controlled separately.
- Without a project model list, the task's explicit model and thinking choices each take precedence over the role setting. Otherwise OMP selects its configured model, including custom providers such as 9router-go. The role's ordered `failover` list excludes empty entries, duplicates and the selected model. Use `catdori model set "$SESSION" "$MODEL" --thinking medium` to change one session.
- Enable [project model selection](dashboard.md) or repeat `--allow-model provider/model` on `catdori project add`. Upgrade the workers too. Automatic assignment prefers the role model if allowed and advertised by the chosen worker. Otherwise it rotates through available entries in saved order, independently per project. Follow-ups keep the selected model. On an eligible rate limit or provider failure, the hub tries allowed role alternatives first, then remaining project models. Manual choices stay pinned.
- A temporary OMP configuration scopes restricted turns, disables native model fallback, passes the parent model to delegated tasks and pins auxiliary roles to the starting model. It disables automatic splitting, prewalk, judged rules and automatic memory recall. This controls model IDs selected by CatDori and OMP. Configure gateway routing and independent extension API calls in those services separately.
- With a project list, CatDori disables context promotion and automatic and manual compaction because OMP can select another model for those operations. The overlay disables OMP's optional advisors and child prewalk model switches. CatDori's independent review still runs. Text-only models cannot delegate image descriptions. OMP's `models.offline` confines auxiliary requests to the selected provider. The selected model can still use the network. Configure independent tools such as search or image generation separately.
- An explicit thinking level takes priority, followed by the project Persistent default, role and planner settings. Switching only the model preserves the requested level. Sessions show OMP's effective level. A live switch requests Persistent immediately from OMP. CatDori adds its goal and verification instructions at the next dispatch.
- Default effort is `low` for questions, simple edits and constrained budgets, `medium` for normal work and preflight research, and `high` for heavy work or review. The planner requests `auto` for `ultrathink` and `super-plan`. Inspect the session for the effective effort supported by OMP and the model.
- A [turn with a cost limit](omp.md) pins OMP's concrete effort and skips the paid classifier. An `ultrathink` notice alone cannot establish that the model used its highest effort.
- Limited turns with tools disable OMP model fallback to prevent a paid fallback after an empty task label. The hub still applies the role's `failover` policy on eligible retries.
- A `cost_unconfirmed` result holds automatic retries and failover even if a provider reports a transient failure. [Check the outstanding label cost](omp.md) before retrying.
- `--estimate` is expected USD per attempt. Zero means unknown. Positive estimates and remaining budgets can reduce the session count. When less than twice the estimate remains, automatic workflow selection is skipped. The Hub checks actual remaining budget and active reservations at dispatch.
- An omitted workflow or `auto` recognizes a lowercase first token, optionally with a leading slash. Heavy writable work prefers available `superstack`, then `orchestrate` if at least two sessions are permitted and `task` is available, then plain OMP. `none` prevents CatDori from adding a keyword. OMP can still interpret the original text or run globally configured extensions.
- Questions and reviews allow only `ultrathink`. Read-only sessions restrict OMP to `read`, `grep` and `glob`. Explicit tools or extensions can require a writable analysis session. Both `super-research` and `super-graph` can create files in the project. For a read-only analysis, use `--kind analysis --workflow none`.
- Explicit unsupported workflows are rejected or held until an eligible worker is available. The adapter checks loaded tools and extensions again at execution. The activation signals in the table must be present in this attempt. Model prose cannot satisfy this check. Verify tool use, changes and test results separately.
- Broad scope means at least three dependencies, more than 1,200 characters or a repository-wide request. Heavy work includes refactors, migrations, performance tasks, autonomous work, research and graph workflows, and some broad development or analysis requests.
- A worker stops admitting heavy jobs at 85% CPU and all jobs at 95%. Keep the larger of 128 MiB and 10% of RAM free, plus 256 MiB of disk and reservations absent from the latest sample. Heavy work is limited by session capacity, one slot per two CPUs with a minimum of one, and available resources. A lower limit never interrupts an existing job.
- Priority starts at 0–100 and gains one point every five minutes. Weighted selection accounts for CPU, memory and active sessions. Invalid or missing telemetry and insufficient capacity keep work queued.
- The Hub requests progress after 10 and 25 minutes without useful work and escalates at 50. Tool execution, verification and approvals suppress nudges. Two minutes without a heartbeat or progress calls for checking ownership. Never duplicate an attempt with an uncertain outcome.
- Configure 0–5 transient retries per task. Initial delays of 5 seconds for connections, 10 for provider outages and 30 for rate limits increase exponentially. Invalid `Retry-After` values and waits over 24 hours suspend automatic retries. Only provider outages and rate limits can trigger model failover.
