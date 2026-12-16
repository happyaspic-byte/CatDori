# OMP 실행기 소스 분석

분석 기준은 [can1357/oh-my-pi@b9a42ecc92b3e6c02490e3eba175cb0b4670337e](https://github.com/can1357/oh-my-pi/tree/b9a42ecc92b3e6c02490e3eba175cb0b4670337e)이다. 아래의 짧은 경로는 별도 표시가 없으면 이 리비전의 `packages/coding-agent/src/` 기준이다. npm `@oh-my-pi/pi-coding-agent@19.7.0` 및 Bun 1.4.5의 Linux amd64 실행 결과를 이 소스와 대조했다. npm 패키지와 소스의 버전 문자열 일치는 재현 빌드의 바이트 일치까지 보장하지는 않는다.

## 구성과 실행 흐름

| 근거 | 확인한 동작 | CatDori 설계 결정 |
|---|---|---|
| `cli.ts`, `main.ts`의 `runRootCommand`, `sdk.ts`의 `createAgentSessionScoped` | CLI가 경로와 설정을 적용하고 확장 플래그를 재해석한다. SDK는 모델·인증 저장소, 세션, 도구와 확장을 결합한다. CLI는 RPC 계열일 때 `runRpcMode`에 진입한다. | 실행 파일을 자식 프로세스로 띄워 사용자의 프로필을 유지한다. REST에서 임의의 OMP 인자를 받지 않는다. |
| `session/agent-session.ts`, 저장소 루트의 `packages/agent/src/agent-loop.ts` | 사용자 입력과 확장 명령, 스킬, 프롬프트 템플릿, 첨부파일을 처리한다. 실행 루프는 모델 스트림, 도구 호출·결과, 조향 입력, 후속 작업을 순서대로 처리한다. 한 프롬프트가 여러 턴과 백그라운드 작업을 만들 수 있다. | 단일 HTTP 응답이나 마지막 텍스트를 완료로 간주하지 않는다. OMP가 공급자 호출을 담당한다. |
| `config/models-config.ts`, `config/model-registry.ts`, `config/model-resolver.ts`, `session/role-models.ts` | 기본 카탈로그, 커스텀 공급자, 확장 등록, 자격을 반영한 탐색 결과를 조합한다. 역할과 우선순위가 있는 후보 목록을 지원한다. `get_available_models`는 초기 백그라운드 탐색이 끝나기를 기다린다. | 목록을 런타임에서 조회하고 `provider/id`와 설정된 역할을 사용한다. API 키, 헤더, 원본 모델 객체는 UI에 전달하지 않는다. OpenAI 호환 게이트웨이와 로컬 모델도 OMP에서 구성한다. |
| `session/model-controls.ts`, `session/turn-recovery.ts`, `session/retry-fallback-chains.ts` | 모델별 추론 수준, 자동 분류·상한, 공급자 오류 재시도, 한도 초과 및 대체 후보를 제어한다. | 요청한 수준과 실제 실행 수준을 구분한다. OMP 내부 재시도 종료 후에 허브의 제한된 정책을 적용해야 한다. 명시적 모델 변경 없이 다른 공급자로 대화가 넘어가지 않도록 보관 세션 복구 실패를 감춘 채 새 세션을 시작하지 않는다. |
| `sdk.ts`의 `discoverSkills`와 `discoverMCPServers`, `mcp/manager.ts`, `extensibility/extensions/runner.ts` | 설정을 통해 스킬과 MCP 서버를 찾고 확장 훅을 순서대로 실행한다. 뒤쪽 `before_agent_start`와 `context` 훅은 앞쪽 확장이 변경한 시스템 섹션과 메시지를 관찰할 수 있다. | 일반 실행에서 기존 확장을 보존하고, 선택적 Superkit 다음에 실행 근거와 예산을 확인하는 확장을 둔다. 심사 전용 실행에서는 외부 도구와 확장을 제외한다. MCP 대화형 최초 인증은 별도 준비가 필요하다. |

## RPC와 세션

- `modes/rpc/rpc-mode.ts`, `rpc-input.ts`, `rpc-output.ts`, `rpc-frame.ts`, `wire/rpc-wire.schema.json`과 루트의 `sdk/go/omp-rpc/{client,frame,wire}.go`를 함께 확인했다. 표준 입력과 출력을 사용하는 독자적인 JSONL 프로토콜이다. 시작 시 `ready`에 지원 버전과 크기 한도가 있다. 공식 Go SDK가 v2를 협상하며, 1 MiB 물리 프레임보다 큰 출력은 순서와 길이를 검증한 뒤 최대 64 MiB까지 다시 조립한다. 클라이언트 입력에는 이 분할 규칙이 없다. Go SDK의 이벤트 대기열은 소비자가 느리면 상한 없이 늘어나므로 불필요한 토큰 단위 업데이트는 필터링하고 모든 프레임을 계속 읽어야 한다.
- `modes/rpc/rpc-prompt-results.ts`, `rpc-session-settle.ts`, `rpc-session-events.ts`, `rpc-mode.ts`의 `prompt` 분기를 따라가면, `response.success`는 입력 수락을 뜻한다. 실제 완료는 요청 ID가 같은 `prompt_result.status`로 판정한다. `sessionSettled=false`이면 후속 작업이 끝나 `session_settled`가 올 때까지 기다린다. `agent_end`만으로 판단하면 재시도와 비동기 결과를 잃는다. 로컬에서 끝난 일부 명령은 `agentInvoked=false` 응답만 보낸다.
- `session/session-manager.ts`의 `SessionEntryIndex`, `flush`, `close`, `session-persistence.ts`, `session/lease-client.ts`, `session/lease-worker.ts`를 보면 대화의 분기, 아티팩트, 저장과 세션 소유권은 OMP가 관리한다. `--session-id`와 `--session-dir`로 특정 세션을 다시 열 수 있다. 임의로 최신 파일을 고르거나 JSONL을 직접 편집하면 분기나 저장소 상태를 깨뜨릴 수 있다. OMP의 로컬 리스와 별도로 허브는 분산 작업의 단일 소유권을 보장해야 한다.
- `session/session-stats.ts`의 `getSessionStats`는 활성 메시지, `task` 도구의 자식 사용량과 현재 범위에 속하는 `model_usage`를 합친다. 압축이나 분기 이후 값이 줄 수 있으므로 전체 누적치를 매 턴 더하면 이중 집계된다. `session/session-spend.ts`도 트리 비용과 도구 결과 비용의 중복을 고려한다. `message_end`의 모델별 수치를 중심으로 활성 범위의 전후 통계를 비교하고, 확인할 수 없는 비용은 무료로 표시하지 않는다.
- `session/session-maintenance.ts`의 수동 `compact`는 진행 중인 턴을 중단하고 성공 여부에 따라 재개한다. CatDori는 요청을 모아 `session_settled` 시점에 실행한다. `session/model-usage-journal.ts`가 압축 요약 등 별도 호출을 `model_usage`로 기록한다. 관찰 확장이 `session_start` 시점의 기록 위치를 기억하고 `agent_end` 및 `session_compact`에서 추가된 모델별 수치만 보낸다. 실험에서 이전 턴의 압축으로 활성 범위가 줄었다. 이번 턴의 호출 세 건이 각 15토큰일 때 단순 전후 차이는 30토큰이었고 별도 기록과 대조해 45토큰을 확인했다.
- `packages/ai/src/thinking-probe.ts`와 루트 `docs/models.md`에 따르면 추론 지원이 확인되지 않은 게이트웨이 모델의 첫 요청은 고정된 질문으로 별도 호환성 검사를 실행할 수 있다. 테스트 모델에 명시적 추론 단계를 지정하기 전에 여섯 건을 관찰했다. 세션 회계에는 포함되지 않았으므로 실제 청구와 차이가 있을 수 있다.
- `tools/approval.ts`의 `approvalChoiceLabels`에는 디렉터리나 세션 전체에 대한 영구적 선택지가 앞에 올 수 있다. 승인 시 첫 항목을 선택하는 구현은 과도한 권한을 부여한다. 호출 한 번에 해당하는 `Approve Once` 또는 `Approve`만 허용한다. `tools/ask.ts`와 `modes/rpc/rpc-mode.ts`를 보면 `rpc-ui`가 기본 RPC와 같은 프로토콜에 도구 UI를 더한다. 실제 `ask`는 HTML 형태의 `form` 요청을 보낸다. 신뢰할 수 없는 HTML 실행을 금지하고 지원 범위 밖의 입력과 비밀 입력을 취소해야 한다.

## 분배·통신·운영 한계

- `task/discovery.ts`, `task/executor.ts`, `task/spawn-run.ts`, `task/workpool.ts`, `task/parallel.ts`에서 에이전트 정의 탐색, 자식 설정과 MCP 권한, 후속 턴, 작업 풀 큐, 동시 실행 세마포어가 분리되어 있다. `task/settings.ts`의 `task.maxConcurrency`에서 0은 무제한을 뜻한다. `task/provider-concurrency.ts`는 공급자 스트림 구간에만 슬롯을 잡아 부모와 자식의 상호 대기를 피한다. 서버 전체 CPU·메모리·비용 제한은 별도로 필요하다.
- `task/isolation-runner.ts`는 격리 작업 공간과 변경점 적용, 실패 시 패치 보관 로직을 갖춘다. `modes/rpc/rpc-subagents.ts`의 구독으로 자식의 진행 상황을 전달받는다. OMP 내부 자식과 허브가 별도로 스케줄한 작업은 서로 다른 실행 단위이다.
- `irc/bus.ts`, `irc/mesh-protocol.ts`, `daemon/modules/agents.ts`는 한 호스트에서 에이전트 메시지와 수신 확인을 전달한다. 메일함은 에이전트당 100개가 상한이고, PID 주소와 로컬 데몬을 사용한다. 이 경로는 외부 메신저 사용자 인증이나 SSH 연결 복구용 영속 큐를 제공하지 않는다.
- `daemon/{client,server,protocol}.ts`와 루트 `docs/environment-variables.md`의 `OMP_DAEMON_IDLE_GRACE_MS`를 대조했다. 사용자별 공유 데몬은 사용자가 없고 유지 중인 작업 단위가 모두 끝나면 기본 3초 뒤 종료한다. `daemon/modules/blob.ts`처럼 별도 유휴 기한이 있으면 더 오래 지속된다. 시스템 서비스나 컨테이너의 PID 1이 종료된 자식을 수거해야 한다. Linux 통합 테스트는 격리 프로필의 분리된 자식을 테스트 프로세스가 수거하며 운영 어댑터는 공유 데몬을 종료하지 않는다.
- `extensibility/extensions/types.ts`의 `isProjectTrusted` 설명에서 OMP가 프로젝트별 설정과 확장을 기본적으로 신뢰함을 확인할 수 있다. `main.ts`의 `--no-tools`와 명시적인 읽기 도구 목록은 심사 시 도구 노출을 줄인다. 파일 시스템 자체의 접근 제한이나 임의 저장소 실행에 필요한 OS 격리는 운영자가 별도로 적용한다.
- 버전 변경 위험이 큰 지점은 `modes/rpc/wire/`의 닫힌 열거형, `prompt_result`와 정착 조건, 도구 UI 양식, 확장 훅의 순서이다. Go 어댑터 외부에는 CatDori 전용 구조체만 노출하고 업데이트마다 실제 CLI로 다시 확인한다.

## 워크플로 판정 근거

`session/magic-keywords.ts`의 매칭은 소문자 산문 단어를 대상으로 한다. 코드, 경로, XML 문자열에 같은 단어가 있어도 활성화되지 않을 수 있다. `modes/magic-keywords.ts`의 요구 도구와 `session/agent-session.ts`의 `#createMagicKeywordNotices`가 적용 여부를 결정한다. 현재 턴의 사용자 입력에 대응하는 `message_end`에 포함된 `role=custom`의 종류가 관측 근거다.

| 요청 | 필요한 활성 도구 | OMP가 생성하는 종류 |
|---|---|---|
| `ultrathink` | 없음 | `ultrathink-notice` |
| `orchestrate` | `task` | `orchestrate-notice` |
| `workflowz` | `task`, `eval` | `workflow-notice` |
| `jevify` | `eval` | `jevify-notice` |

`ultrathink`가 자동 추론을 최고 지원 수준으로 올리는 분기는 `session/model-controls.ts`의 `applyAutoThinkingLevel`에 있다. 이미 고정된 추론 수준이나 추론 미지원 모델까지 최고 수준으로 바꾸는 보장은 없다. 해당 공지나 Superkit의 지시 블록이 관찰되어도 실제 도구 호출 여부와 최종 작업 증거는 따로 확인한다.

`extensibility/extensions/runner.ts`의 `emitContext`, `emitBeforeProviderRequest`는 등록된 확장 순서대로 실행된다. CLI로 직접 등록한 Superkit은 관찰 확장보다 먼저 정책을 넣는다. 프로필의 `config.yml`에 `extensions`로 등록하면 순서가 달라질 수 있다. 후자의 경우 `ctx.getSystemPrompt()`에서 SUPER의 실제 정책을 확인한다. Superstack은 정책이 기존 메시지에 없고, 활성 분기의 최신 `omp-superstack:state`가 참이며, 이번 요청에 패키지 경로가 포함된 정책이 추가됐을 때만 인정한다. 관찰 확장 바깥으로 정책이나 공급자 요청 원문을 내보내지 않는다. 기존 프로필에서 명령 등록만 성공하고 패키지 스킬을 누락하는 구성을 구별하기 위해 `ctx.skills`도 검사한다.

## 검증 범위와 라이선스

상류 테스트 근거는 `packages/coding-agent/test/rpc-{session-lease,session-settle,prompt-result,input-hooks,extension-ui,subagents,frame}.test.ts`, `test/session-manager-close-race.test.ts`, `sdk/go/omp-rpc/{robustness,smoke}_test.go`이다. 구동 방식, 경계 조건과 스크립트 공급자의 동작을 참고했다. 상류 전체 테스트를 실행했다는 의미는 아니다.

이 분석에서 실제 설치본을 독립된 프로필과 로컬 모의 채팅 공급자에 연결했다. RPC 준비 프레임, 동일 UUID로 재실행한 세션의 기존 메시지와 누적 토큰, 네 종류의 공지, Superkit 0.7.6의 정책·지시 블록, 쓰기 거부와 단일 양식 응답을 확인했다. `--no-tools --tools read,grep,glob`로 실행한 세션에는 도구가 세 개였으며 `find`는 이 버전에서 거부됐다. `internal/omp/integration_test.go`에서 인증 헤더를 요구하는 로컬 `/v1/models` 자동 탐색, `@smol` 역할, 실행 중 모델과 추론 강도 변경, 이미지, 추가 지시, 하위 에이전트, 압축, `cost_cap`, 프로필 스킬 목록과 stdio MCP 호출을 실측한다. 실제 유료 모델의 응답 품질·청구서 및 별도 9router-go 서버는 이 실험 대상 밖이다.

저장소 루트와 `packages/coding-agent/LICENSE`는 MIT이다. 저작권자는 Mario Zechner, Can Bölük, Stencil Labs, Inc.이다. Go SDK를 모듈 의존성으로 사용하므로 바이너리 배포에 저작권 고지와 MIT 허가문을 동봉해야 한다. OMP CLI와 Bun은 외부 설치 도구로 사용한다. OMP 원본에 패치를 적용하거나 프롬프트·확장 구현을 복사하지 않는다.

## 호스트 기반 탐색과 세션 저장

- 저장소 루트의 `packages/ai/src/registry/aws.ts`는 AWS 환경 변수 외에
  Linux의 장비 식별 정보도 활용한다. `config/model-registry.ts`와 `sdk.ts`의
  사용 가능 모델 선별과 기본 선택을 거치면 빈 홈에서도 OMP가 시작할 수 있다.
  SSH 시험은 별도 로그인 환경에 같은 격리 설정을 전달한다.
- `session/lease-client.ts`의 `LeaseBridge.request`는 초기 응답을 최대 10초
  기다린다. 기존 데몬이 없는 동안 연 세션은 데몬이 나타나면 쓰기 권한을
  요청한다. 이때 등록에 실패하면 잠금 없이 기록하지 않는다. 관리 중인 세션은
  이후 저장을 거부할 수 있다.
- `modes/rpc/rpc-mode.ts`의 `registerRpcPersistenceSurface`와
  `disposeAndExit`는 종료 시점에도 저장 오류를 통지한다. CatDori는 입력을
  닫은 뒤에도 SDK가 전달하는 프레임과 종료 결과를 확인한다. 저장 실패는
  제공자의 일시 오류와 겹쳐도 자동 재호출하지 않는다.

## 빈 응답을 복구할 때의 사용량과 완료 상태

- `session/turn-recovery.ts`의 `#handleEmptyAssistantStop`과
  `#dropAssistantTurnDurably`는 비어 있는 응답을 대화에서 제거하고 복구를
  시도한다. `session/session-manager.ts`의 `discardEntryDurably`는 해당
  호출의 사용량을 `purpose=discarded-turn`인 `model_usage` 항목에 보존한다.
  앞서 받은 `message_end`와 이 항목의 ID와 시각은 다를 수 있다.
- `modes/rpc/rpc-prompt-results.ts`의 `runOutcome`은 마지막 응답의
  종료 사유가 `stop`이면 완료를 보고할 수 있다. 실제 OMP 19.7.0에서
  `auto_retry_end`의 `success=false` 이후 `prompt_result`가
  `completed`인 순서를 확인했다.
- CatDori는 원래 응답의 사용량을 보존하고, 기록을 옮긴 항목만 제외한다.
  같은 금액의 다른 호출과 압축 비용은 각각 집계한다. 재시도가 실패한 뒤
  복구 성공이나 새 최종 답변을 받지 못한 채 완료 신호만 오면 워커가
  커밋 전에 멈춘다. [회귀 시험](../testing/e2e.md#check-empty-responses)과
  [측정 결과](../testing/results.ko.md#빈-응답과-예산)를 함께 확인한다.

## 읽기 전용 압축 비용

- `main.ts`에서 `--no-tools`는 지정한 도구만 허용하고 확장 탐색을 끈다.
  `cli/args.ts`는 이 옵션과 `--trusted-extension`의 조합도 거절한다.
  읽기 전용 질문과 검토에 기존 관찰 확장을 추가할 수 없는 이유다.
- `modes/rpc/rpc-compat.ts`의 `selectRpcEntries`와 저장소 루트의
  `sdk/go/omp-rpc/wire.go`에서 `get_entries`의 순서와 `since`를 확인했다.
  편집 중인 분기의 끝인 `leafId`와 마지막으로 추가된 항목의 ID가 다를
  수 있다. 입력 전에 마지막 항목을 확인하고 수동 또는 자동 압축 종료
  신호를 받으면 그 뒤에 기록된 보조 호출의 사용량을 읽는다.
- `session/session-stats.ts`의 `forEachActiveModelUsage`는 최신 압축과
  초기화 경계의 영향을 받는다. 변경 전 읽기 전용 경로에서는 이전 대화가
  제외되면서 이번 요약의 비용 일부가 통계 차이에서 사라졌다.
- `modes/rpc/rpc-mode.ts`의 입력 처리기는 수동 압축과 기록 조회를
  직렬로 실행한다. 두 번째 요약 도중 프로세스가 종료되면 첫 요약 비용은
  저장돼 있어도 RPC로 회수하지 못할 수 있다. 조회 자체가 취소된 경우도
  마찬가지다. CatDori는 OMP가 종료된 뒤 같은 워커의 같은 세션에서
  마지막으로 확인한 기준 항목 뒤의 비용을 복구한다. 세션
  저장소 형식은 `session/session-manager.ts`와 `session/session-entries.ts`를
  대조했다. [실측 및 한계](../testing/results.ko.md#읽기-전용-대화의-압축)를
  참조한다.
- `session/session-maintenance.ts`의 `compaction:<method>` 사용량 기록은
  압축이 끝나기 전에 남을 수 있다. 편집 시 CatDori의 관찰 확장은
  `session_start`에서 마지막 항목의 ID를 확인한다. `session_compact`와
  `agent_end`에서 읽은 보조 호출의 ID를 RPC 및 종료 후 기록과 대조한다.
  금액과 모델이 같은 별도 호출은 서로 다른 ID로 구분된다.
  [중단 시점별 결과](../testing/results.ko.md#압축-중-취소와-기록-조회)를 참조한다.

## 적용되지 않은 요약

기본 설정에서 OMP는 다음 압축에 쓸 요약을 미리 만들 수 있다.
`session/session-maintenance.ts`의 비동기 요약 경로와
`session/model-usage-journal.ts`의 비용 기록을 추적했다.
`session/session-manager.ts`의 `appendModelUsage`는 호출이 시작된 위치에
사용량을 남긴다. 그 사이 입력이 추가되면 최신 대화 분기에서 이 기록을
볼 수 없을 때가 있다. 사용량이 저장돼도 대화에 요약을 적용하지 않으면
압축 시작·종료 알림이 모두 생략될 수 있다.

이 경우 `session/session-stats.ts`의 활성 분기 통계와 압축 알림만으로는
모든 요약 비용을 확인하기 어렵다. CatDori는 OMP가 종료되면 입력 전에
확인한 위치 또는 마지막으로 대조한 RPC 항목 이후의 기록을 조사한다.
현재 워커의 세션 디렉터리, 일반 파일 여부, 파일명, 헤더의 세션 ID를
확인한다. 이 과정은 도구 권한이나 OMP 기록을 바꾸지 않는다.
[재시작 후 예산 판정](../testing/results.ko.md#백그라운드-요약과-예산)을
참조한다.

### OMP 하위 작업의 요약 비용

OMP 19.7.0의 `task/executor.ts`는 하위 작업의 세션 파일 위치를 알린다.
`session/session-manager.ts`에서 상위 세션의 파일명에서 `.jsonl`을 뺀
경로가 작업 자료 디렉터리가 된다. 그 안의 하위 세션에는 세션 ID와
`parentSession`, `forkTrigger`가 있다. 두 단계 위임에서도 각 파일은
바로 위 세션을 가리킨다.

`modes/rpc/rpc-subagents.ts`는 시작과 종료를 알리고 응답 이벤트를
중계한다. `session/session-stats.ts`의 하위 작업 사용량에는 답변이
포함된다. 하위 작업이 백그라운드에서 만든 요약은 하위 파일에만
`model_usage`로 남을 수 있다. 상위 세션의 기록과 통계 양쪽에서 이
비용이 빠지는 것을 실제 OMP로 재현했다.

시작 알림 전에 이미 기록이 추가될 수 있고, 작업을 재개하면 OMP가 같은
세션 ID와 항목 ID를 유지하면서 파일을 교체할 수 있다. 따라서 CatDori는
입력 전에 마지막 항목 ID를 기록한다. 종료 후 RPC로 확인한 파일의
상위 경로와 세션 관계를 검증하고 그 위치 이후의 보조 호출만 집계한다.
같은 요청에서 두 번 재개해도 같은 ID 쌍은 한 번만 집계한다.
[하위 작업 검증](../testing/results.ko.md#하위-작업의-요약과-예산)을 참조한다.

### 재개할 때의 비용 상한

`session/agent-session.ts`의 `#createCostGate`는
`sessionManager.getUsageStatistics().cost`를 시작 금액으로 사용한다.
`session/session-manager.ts`의 `entryUsage`와 `SessionEntryIndex`는
최상위 파일의 전체 기록에서 답변, `model_usage`, `task` 도구 결과의
`details.usage`를 합산한다. 빈 응답을 옮긴 `discarded-turn`도 이
계산에는 포함된다. 이미 정산한 호출을 허브에 추가 청구하지는 않는다.

`session/session-stats.ts`의 RPC 통계는 활성 대화 범위를 사용한다.
반면 허브의 정산 기록에는 별도 하위 파일에서 확인한 비용도 포함된다.
따라서 두 값 모두 재개한 OMP의 시작 금액과 다를 수 있다.
`session/cost-gate.ts`는 이 시작 금액에서 출발해 각 응답이 끝날 때마다
비용을 더하고 다음 호출 직전에 상한을 확인한다. 실행 중인 하위 작업은
`task/executor.ts`에서 같은 한도를 공유한다.

CatDori는 허브가 이번 시도에 배정한 금액을 워커로 보낸다. 워커는
실행 전에 최상위 파일에서 확인한 시작 금액에 배정액을 더해
`--max-cost`를 정한다. 소수 계산 오차로 같은 금액을 한 번 더 쓰지
않도록 최대 0.000000000001달러의 여유를 둔다. 시작 금액이 양수이면
편집 세션은 `session_start`에서 확장 API로 확인한다. 읽기 전용
세션은 도구 제한을 유지하고 선택된 파일의 시작 금액을 다시 확인한다.

`modes/rpc/rpc-prompt-results.ts`에서는 하위 작업을 기다리는 중에도
`prompt_result`가 먼저 완료될 수 있다. 이때 `sessionSettled`는
`false`다. 후속 호출이 비용 한도에 걸리면 `session/agent-session.ts`는
`source=cost-gate`, `level=error`인 알림을 보낸다. CatDori는 상위와
하위 알림을 모두 확인하고 종료 중 받은 거절도 반영한다. 최종 답변까지
완료된 호출의 비용이 잔액을 넘는 경우와는 구별한다.

### 보조 모델 호출과 예산

OMP 19.7.0에서 호출을 기록하는 동작과 다음 호출을 승인하는 동작은
서로 다른 경로를 거친다. `session/model-controls.ts`의
`applyAutoThinkingLevel`은 `auto-thinking/classifier.ts`를 거쳐
`judgment/index.ts`의 분류 기능을 사용한다. 이 경로는 사용량을
저장하지만 `costGate`를 전달하지 않는다. `session/turn-recovery.ts`와
`session/unexpected-stop-classifier.ts`의 `smart` 종료 감지도 동일하다.
`config/auxiliary-model-policy.ts`의 `noJudge`와 `offline`은 같은 공급자의
모델을 사용할 수 있어 별도 비용을 확실하게 막지 못한다.

CatDori가 한도를 배정하면 `modes/rpc/rpc-mode.ts`의 `get_state`에서
실제 적용 수준과 설정값을 읽고, `auto`인 경우 `set_thinking_level`로
현재 수준을 고정한 뒤 다시 확인한다. `task/agents.ts`의 기본 `task`는
상위 세션과 독립적으로 `auto`를 선택할 수 있다. 하위 세션은
`extensibility/extensions/types.ts`의 `session_start`와
`getThinkingLevel`, `setThinkingLevel`을 사용한다. 고정한 수준은 해당
세션에 기록되며 프로필의 기본값을 덮어쓰지 않는다.

판정 모델을 쓰는 다른 경로도 소스에서 확인했다. 자동 사전 계획과 병렬
분할은 `auto-prewalk/classifier.ts`와 `auto-parallel/planner.ts`,
질문형 규칙은 `session/agent-session.ts`의 `ruleJudge`, 기억 관련성은
`mnemopi/state.ts`의 `#filterAutomaticRecall`에 있다. 한도가 있는 턴의
임시 설정은 [운영 지침](../operations/omp.md)을 참조한다. 관련성 필터만
제거하면 이전 기억이 필터 없이 들어가므로 자동 조회 자체를 생략한다.

`task/executor.ts`에서 `task/label.ts`를 통해 만드는 하위 작업 이름은
`--no-title`이 적용되는 세션 제목과 별개다. `utils/title-generator.ts`가
`tiny`, `commit`, `smol` 역할을 검사하고, 비동기 요청의 비용은 위임한
세션에 `task-label`로 남을 수 있다. 한도가 있으면 `task/settings.ts`의
`workerThreads`를 0으로 두어 하위 작업들이 같은 실행 환경에서 사용량을
대조한다. `before_subagent_spawn`은 소진 뒤 새 위임을 차단한다.
이름 생성 기록이 있으면 `context`에서도 합산한 금액을 확인한다.
상위 도구 결과에 복사된 비용과 하위 세션의 과거 이력은 중복 계산하지
않는다. 이미 시작한 호출의 최종 금액은 응답이 끝나야 알 수 있다.

`tiny/online-candidates.ts`는 `retry.modelFallback`이 꺼지면 첫 번째로
선택 가능한 역할을 쓴다. `models.offline`에서는 이름 생성 역할이 없어도
현재 공급자의 모델을 쓸 수 있다. `packages/ai/src/oneshot-retry.ts`의
동일 모델 재시도는 별도 경로다. `task/executor.ts`는 이름 생성과 하위
작업에 같은 중단 신호를 전달한다. 확장은 `assistant_message`에서 저장
직전의 응답 비용을 포함하고 `turn_end`에서 기록된 비용을 확인한다.
잔액이 없고 이름을 기다리는 세션은 `getAsyncJobSnapshot`과
`cancelAsyncJob`으로 실행 중인 `task`를 취소한다. `task/index.ts`의
동기 실행은 해당 목록에 없어 세션의 `abort`도 호출한다. 도구 설정과
이벤트 형식은 `extensibility/extensions/types.ts`에서 확인했다.

`task/structured-subagent.ts`의 `before_subagent_spawn`은 호출 종류와
식별자를 제공한다. `eval/agent-bridge.ts`가 전달한 이름은
`task/executor.ts`의 시작 이벤트에서 `description`으로 확인한다.
종료 이벤트에는 자동 생성한 이름도 포함될 수 있다. 시작과 진행 이벤트를
`task/session-observer-registry.ts`의 두 채널에서 대조해 직접 지정한
이름과 숫자만 있는 지시, 간단한 인사처럼 이름이 생략되는 경우를 구분한다.
이 판정에 사용한 문구를 저장하거나 허브로 전송하지 않는다. 독립 실행판이
`tiny/text.ts`의 판정 함수를 확장에 노출하지 않아 모든 생략 조건을 알 수는
없다. 역할과 모델은 `config/model-roles.ts`와 `config/model-resolver.ts`로 확인한다.

이름이 두 개 이상이면 하나의 결제가 다른 이름의 대기 중 재시도에 영향을
줄 수 있다. `packages/utils/src/fetch-retry.ts`는 대기 뒤 중단 신호를
확인하고 HTTP 요청을 다시 전송한다. OMP가 대기 종료 직전에 다른 이름의
비용을 기록하면 25밀리초 간격의 조회로는 이 재전송을 놓칠 수 있다.

`extensibility/extensions/types.ts`의 읽기 인터페이스에는 기록 알림이
없다. 19.7.0의 `extensibility/extensions/runner.ts`는 실제 매니저를
전달한다. 독립 실행판과 npm판에서 내보낸 `SessionManager`의 인스턴스와
공개 필드 `onEntryAppended`를 확인했다. `session/session-manager.ts`는
사용량 색인을 갱신한 뒤 이 콜백을 호출한다. 원자적 일괄 기록은 알림을
늦출 수 있다. `collab/host.ts`도 이 필드를 사용한다.

CatDori는 세션을 시작하는 확장들이 초기화를 마친 뒤 위임 시점에 기존
콜백을 연결한다. 기존 콜백이 예외를 던져도 이름 비용이 미결이면
`model_usage` 알림에서 `getUsageStatistics()`를 확인하고, 잔액이
소진되면 같은 이벤트 처리 중에 대기 작업을 취소한다. 세션이 끝날 때
자신이 마지막 등록자인 경우에만 이전 콜백을 복원한다. OMP의 메서드와
세션 기록은 변경하지 않는다. 이 연동은 OMP를 올릴 때 재검증해야 한다.

공급자의 응답 처리와 하위 작업 시작이 겹치면 `context`와
`before_provider_request`에서
입출력 처리 기회를 준 뒤 다시 확인한다. 바쁜 이벤트 루프는 확인을 늦출
수 있다. 하위 작업의 답변이 끝날 때 취소 경로를 유지하고, `session_stop`과
`session.compacting`에서 정산을 기다린다. 10초 안에 확인하지 못하면
합계를 미확인으로 남기고 후속 압축과 커밋을 막는다.

`session/cost-gate.ts`의 `check`는 요청을 허용할 때마다 루트 설정을
다시 읽는다. 확장은 `config/settings.ts`의 `findScopedSettings`로
세션의 한도를 확인한 뒤 새 이름 생성 비용만큼 `session/settings.ts`의
`cfgSessionMaxCost.override`로 메모리 한도를 낮춘다. 프로필 파일은
그대로 둔다. `packages/agent/src/compaction/compaction.ts`는 분할 요약
두 개를 동시에 시작하고 그 결과를 받은 뒤 `generateShortSummary`를
호출한다. `sdk.ts`의 비용 검사가 `packages/ai/src/stream.ts`의
`acquireProviderSlot`보다 먼저 실행되므로 동시 전송을 제한해도 허용된
요약이 대기열에 남을 수 있다. 뒤따르는 표시용 요약은 별도로 검사한다.

npm판의 모델 목록 조회는 공유 데몬이 연결을 받기 전에 끝날 수 있다.
저장 세션의 확장은 `@oh-my-pi/pi-utils`의 `isCompiledBinary`를 확인한다.
npm판에서는 코어 수와 무관하게 `daemon/client.ts`의 `daemonClient()`로
연결을 기다린다. `DaemonTimeoutError` 또는 데몬 시작 시간 초과의 경우
기존 시작 제한 시간 안에서 한 번 더 연결한다. 독립 실행판에는 이 모듈을
가져오지 않는다.

두 배포판 모두 확장을 쓰는 새 세션은 OMP의 `SessionManager.ensureOnDisk()`로
첫 응답 전에 세션 파일을 만든다. ACP의 `modes/acp/acp-agent.ts`에서도
사용하는 API다. Go 워커는 세션 디렉터리 안의 일반 파일을 열어 식별자와
추가 쓰기 권한을 확인한다. 여러 작업 경로를 담은 `additionalDirectories`는
헤더가 길어질 수 있다. `session/session-header-id.ts`의 읽기 범위에 맞춰
선택적인 제목 레코드를 포함한 파일 앞부분을 최대 1 MiB까지 확인한다.
대화 내용을 쓰거나 수정하지 않는다. 확장을
끄는 새 읽기 전용 세션은 응답 후에야 파일이 생길 수 있어 별도의 빈 파일로
생성과 삭제를 확인한다. 이후 쓰기 권한 상실이나 저장 공간 부족은 실행과
종료 단계의 저장 오류 처리 대상이다.

`session/session-maintenance.ts`의 `#emitManualCompactionEnd`와 RPC의
`compact` 실패 응답에는 `session/cost-gate.ts`의 거절 문구만 들어가고
오류 코드가 없을 수 있다. 워커는 대기 중인 수동 압축을 보내기 전에 잔액을
확인한다. 이미 보낸 압축은 해당 명령의 오류와 압축 종료 이벤트만 대상으로
비용 거절을 판별한다. OMP를 올릴 때는 [소액 한도 시험](../testing/e2e.md#check-auxiliary-calls-under-a-cost-limit)에서
호출 횟수와 커밋 여부를 모두 확인한다.
