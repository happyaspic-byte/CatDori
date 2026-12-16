# OMP Superkit 소스와 실제 활성화 경로

분석 기준은 [dbc-hbin/omp-superkit, fbc8293c0cd56be6329aac4f8d89b23e6a3dea76](https://github.com/dbc-hbin/omp-superkit/tree/fbc8293c0cd56be6329aac4f8d89b23e6a3dea76)이다. 함께 대조한 OMP 소스는 [can1357/oh-my-pi, b9a42ecc92b3e6c02490e3eba175cb0b4670337e](https://github.com/can1357/oh-my-pi/tree/b9a42ecc92b3e6c02490e3eba175cb0b4670337e)이다. 경로는 별도 표시가 없으면 Superkit 기준이다.

## 설치본 대조

- 실제 OMP 실행 버전은 `omp/19.7.0`이었다. 공식 [Superkit v0.7.6](https://github.com/dbc-hbin/omp-superkit/releases/tag/v0.7.6) 태그는 `abfb09609d276ae1305f1faae937a5fa55cc9851`이다. GitHub 릴리스 메타데이터와 `omp-superkit-0.7.6.zip`의 SHA-256 값 `11ac46682b0c7b1f3f949a35c5160072e976493b091aebabd6d80b2bac102d1a`을 대조했다. 태그와 분석 커밋이 다르지만 설치본의 `index.ts`, `src/`, `skills/superstack/`, `package.json`은 분석 커밋과 바이트 단위로 일치했다.
- `package.json`은 진입점 `index.ts` 외에 agents, prompts, skills를 함께 제공한다. OMP에 `-e /absolute/path/to/omp-superkit`으로 패키지 디렉터리를 전달해야 동봉된 에이전트도 발견할 수 있다. 소스에서 직접 설치할 경우 `.gitmodules`, `upstream/frontend-source-pins.mjs`, `upstream/materialize-frontend-refs.mjs`가 가리키는 자료를 별도로 준비한다. 생성기는 핀과 작업 트리 상태를 검증한다.
- 임시 홈과 임시 프로젝트에서 자동 확장 탐색을 끄고 위 패키지를 명시적으로 로드했다. `get_available_commands`의 `source=extension`에서 여섯 명령을 확인했다. 등록 정보만으로 특정 턴에서 활성화됐다고 판정하지 않는다.

## 요청이 처리되는 과정

1. `index.ts:75–104`에서 확장 이름, SUPER와 Superstack, 업데이트 검사, 편집 프리셋, MCP 탐색 도구를 등록한다. `src/workflows/super.ts:226–355`의 입력 훅은 입력 주체, 세션, 플래그를 검사한다. 메인 에이전트가 입력한 선두 명령과 인용된 예시·확장 내부 메시지를 구분한다. 전문 워크플로에는 사용자가 명시한 OMP 키워드가 없을 때 기본 키워드를 연결한다.
2. `src/workflows/super.ts:435–514`에서 `before_agent_start` 시점에 SUPER 정책 블록과 전문 워크플로 포인터를 구성한다. 이미 활성화된 정책은 세션에 남을 수 있다. `super-graph`만 선택한 경우 SUPER가 자동으로 켜지지 않는다. `src/workflows/superstack.ts:117–155,188–206,301–362`의 Superstack은 분기 단위 선택을 저장하고 요청별 라우팅 지침을 투영한다. `superstack off`는 제어 명령이다. `src/workflows/superstack-keyword.ts`는 제출한 입력과 전달된 메시지를 맞춰 임시 선택을 적용한다.
3. `index.ts:110–162,183–250`의 모델별 프리셋은 메인·하위 역할, 요청에 실제로 보이는 도구와 백엔드 모델 정보를 기초로 재구성된다. 프리셋을 알 수 없으면 호스트 동작을 보존한다. 익숙하지 않은 템플릿을 그대로 두는 경로도 있다. `src/request/presets.ts`, `request-tools.ts`, `payload.ts`, `code-mode.ts`는 모델 식별, API별 전송 형태, 활성 eval 언어를 구분한다. 모든 전송 방식에서 턴 중 재투영이 가능한 것은 아니다.
4. `src/workflows/prewalk.ts`는 구현이 범위에 없는 요청에서 OMP의 자동 구현 단계 전환을 제한하고, 자신이 덮어쓴 설정만 복원한다. Superkit은 선택된 모델의 지침을 조정한다. 실제 에이전트 실행, 모델 결제, Thinking 지원 범위와 도구 허용은 OMP에도 의존한다.
5. `src/workflows/superstack-children.ts`는 동일 스레드에 있는 자식에게는 세션 관리자 객체별 상태를, 다른 스레드에는 OMP 에이전트 레지스트리와 인스턴스 키에 대응되는 BroadcastChannel을 사용한다. 부모 응답에 3초 제한이 있다. `superstack-skills.ts`는 패키지 경로, 이름과 활성 상태에 따라 스킬 가시성을 제어한다. 이 통신은 OMP 내부용이다. 여기서 원격 SSH 워커나 별도 메신저 봇, 세션 병렬도와 호스트 자원 관리자까지 제공하지는 않는다.

## 실측한 RPC 활성화 신호

2026-12-16 UTC에 설치한 OMP에서 각각 **신규 세션**으로 아래 선두 입력과 짧은 응답 요청을 보냈다. `--mode rpc --no-ui --no-session --no-extensions -e <패키지> -e <테스트 공급자> --offline --no-title --no-lsp`를 사용했다. `tests/fixtures/super-provider.ts`가 로컬 전용 모델을 등록하고, 루프백 HTTP 서버가 스트리밍 응답을 한 번 반환했다. 세션별 종료 코드 0, 요청 한 건, assistant 메시지, RPC 메시지 유형과 전송 본문 표식을 검사했다. 실제 외부 모델은 사용하지 않았다. 다음 표의 각 행이 한 번씩 통과했다.

| RPC 입력 선두 | OMP 기본 도구 조건 | 관찰한 활성화 근거 |
| --- | --- | --- |
| `ultrathink` | 없음 | `ultrathink-notice` |
| `orchestrate` | task | `orchestrate-notice` |
| `workflowz` | task, eval | `workflow-notice` |
| `jevify` | eval | `jevify-notice` |
| `super` | Superkit | 요청의 `<omp-super-policy>` |
| `superstack` | Superkit | 요청의 `<omp-superstack-policy>` |
| `super-plan ultrathink` | Superkit | `omp-super:directive`의 `<omp-super-plan-pointer>`와 `ultrathink-notice` |
| `super-run orchestrate` | Superkit, task | `<omp-super-run-pointer>`와 `orchestrate-notice` |
| `super-research workflowz` | Superkit, task, eval | `<omp-super-research-pointer>`와 `workflow-notice` |
| `super-graph workflowz` | Superkit, task, eval | `<omp-super-graph-pointer>`와 `workflow-notice` |

대조군으로 `--tools read,grep,glob`만 허용하고 `super-graph workflowz`를 실행했다. 그래프 포인터는 남았지만 `workflow-notice`가 사라졌다. 이 때문에 CatDori는 전문 포인터와 연결된 기본 키워드의 증거를 모두 요구한다. 이번 실험에서 super-plan, super-run, super-research에는 일반 SUPER 정책 블록도 함께 나타났으므로 이 세 모드에서는 해당 정책까지 확인한다. 도구 조건은 기본 키워드 공지가 생기는 최소 조건이다. 스킬 절차를 실제 수행하려면 파일 읽기, 작업에 필요한 쓰기 권한과 개별 도구가 추가로 필요할 수 있다. 이 실험은 활성화 여부를 검증했다. 모델이 실제로 연구 보고서를 만들거나 하위 에이전트를 호출했다는 뜻은 아니다.

OMP 설치본 및 `packages/coding-agent/src/modes/magic-keywords.ts:88–136`에서 도구 조건을, `session/magic-keywords.ts`에서 소문자 단독 단어와 코드·마크업 제외 규칙을 확인했다. `session/model-controls.ts`의 `applyAutoThinkingLevel`은 자동 Thinking이 켜지고 해당 모델이 지원하는 경우 `ultrathink`를 최고 지원 수준으로 해석한다. 사용자가 지정한 고정 Thinking이나 추론 미지원 모델에서 최고 단계가 된다고 단정할 수 없다.

### RPC와 대화형 모드의 차이

- `super.ts:335–347,372–399`에서 대화형 입력만 네이티브 목표나 계획 모드로 자동 진입한다. RPC의 정책과 포인터 확인은 네이티브 목표 생성이나 계획 승인 증거와 별개다. 단순히 `/goal` 문자열을 보내는 방식은 적절하지 않다.
- `skills/super-plan/SKILL.md`는 계획 산출에 한정한다. `skills/super-run/SKILL.md`는 근거 있는 승인 계획, 기존 진행 상황과 검증 절차를 존중하도록 한다. `skills/super-graph/SKILL.md`는 `doc/super-graph/<run-id>/`의 그래프와 전이 기록을, `skills/super-research/SKILL.md`는 `doc/super-research/<session-id>/`의 출처·관찰·주장 및 보고서를 요구한다. 두 절차는 작업 폴더에 파일을 만들 수 있다. `skills/superstack/SKILL.md`는 작업 방법 선택을 담당한다. 선택 자체는 사용자 승인이나 무인 재개 권한을 부여하지 않는다.

## 지속성, 복구와 한계

`super.ts:301–316`의 분기 복원은 `omp-super:state`를 읽는다. `superstack.ts:38–64`는 분기 선택과 사용자 기본값을 분리한다. `index.ts:83–90`은 시작 기본값을 전역 사용자 설정에서만 가져온다. `super-control.ts`는 중지·재개 상태와 네이티브 목표 소유자를 세션 ID로 확인한다. `goal-continuation.ts`는 비동기 재개 요청을 세션, 목표와 시도 단위로 대조한다. `goal-evidence.ts`는 사용자, 도구 관찰, 에이전트 응답과 백그라운드 작업 전달을 구분한다.

`super-continuation.ts`는 활성 연구 체크포인트에 선행 조건을 충족한 작업이 있을 때만 후속 진행을 제안한다. `super.ts:516–527`의 디스크 기반 재개 경로는 변경 없는 체크포인트에서 멈추며 연속 8회 제한이 있다. 이는 모든 OMP 도구 호출·토큰·비용에 대한 상한이 아니다. 호스트가 별도로 시간, 예약 자원, 세션, 취소, 예산과 실행 소유권을 관리해야 한다. `src/update-check.ts`에서 최신 버전 확인은 메인 TUI의 조건부 동작이며 RPC에서 자동 업데이트를 제공하지 않는다.

## 검증과 재사용 경계

`.github/workflows/check.yml`은 참조 파일 준비, 빌드, 타입 검사와 Bun 테스트를 묶는다. `tests/unit/super.test.ts`, `goal-evidence.test.ts`, `request-tools.test.ts`, `model-routing.test.ts`, `codex-chain.test.ts`는 입력 경계, 증거, 도구, 모델과 연결된 요청을 나누어 검사한다. `tests/super-host-check.ts` 및 `tests/super-goal-host-check.ts`는 실제 OMP 호스트와 루프백 모델을 조합한다. 이 문서의 실험은 위 표에 명시한 11개 경우에 한정되며 상위 저장소의 전체 테스트를 대신하지 않는다.

루트 [LICENSE](https://github.com/dbc-hbin/omp-superkit/blob/fbc8293c0cd56be6329aac4f8d89b23e6a3dea76/LICENSE)는 MIT다. 실질적 부분의 복제·배포에는 저작권 및 허가 고지 보존이 필요하다. `skills/frontend/ATTRIBUTION.md`, `skills/frontend/LICENSE-Apache-2.0.txt`, `skills/superstack/LICENSE.md`, `skills/moonshot/LICENSE.md` 등 구성 요소별 의무도 별도다. CatDori는 외부 설치 경로와 OMP 확장 API를 통해 연동하고 Superkit 소스, 스킬, 모델별 프롬프트 또는 번들 자료를 배포하지 않는다. 확장 경로는 운영자가 신뢰하는 설치본을 지정한다.
