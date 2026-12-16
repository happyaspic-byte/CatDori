# Dori Superagent 소스 분석

분석 기준은 [sisyphuslabs/dori-superagent, 91de5e8c28518d67e5a1a3b3e0d6b6da1c738bbc](https://github.com/sisyphuslabs/dori-superagent/tree/91de5e8c28518d67e5a1a3b3e0d6b6da1c738bbc)이다. 아래 경로와 행 번호는 이 커밋을 기준으로 한다. 소스와 테스트 설계를 정적으로 검토했다. Dori 자체의 실행 성능이나 외부 서비스 연동을 측정한 결과는 아니다.

## 두 실행 경로

Dori를 이해하려면 루트의 Bun CLI와 별도 스킬의 운영 스크립트를 구분해야 한다. 둘 모두 작업 단위를 lane이라고 부르지만 명령, 저장소, 종료 규칙이 다르다. 이하 `skill/`은 `skills/dori-mode/scripts/src/`를 뜻한다.

| 관심사 | 루트 CLI | 운영 스킬 |
| --- | --- | --- |
| 진입점 | `package.json`의 `dori` → `src/cli.ts:51–167` → `src/harness.ts`의 런타임, 시계, 저장소, 실행기 | `skill/cli.ts`, `skill/cli-lanes.ts`, `skill/cli-journal.ts`, `skill/cli-ops.ts`, `skill/cli-messenger.ts` |
| 역할과 실행 | `src/cli-up.ts:24–62`에서 lead, duty, 60초 duty-loop, hourly-loop를 각각 생성하고 역할 참조 등록 | `skill/launch.ts:51–175`에서 작업 키, 브리프, 모델과 완료 조건을 검증하고 세션을 등록한 뒤 시작 |
| 진행 상태 | `src/lanes.ts`의 작업 레코드, 보고 시각, 대기 여부, 최종 응답, 사람에게 전달할 증거 링크 | `skill/registry.ts`, `skill/reports.ts`의 상태와 JSONL 기록, `skill/checkpoints.ts`의 인수인계 정보 |
| 종료 | `ready` 요청을 기록한 뒤 실행 상태를 다시 확인하고 lead가 `done`으로 닫음 | `skill/done-flow.ts`의 완료 주장 → 이의 제기 가능 시간 → 실제 증거 검사 → 정리 및 영수증 |

### 세션 생성과 통신

1. 루트의 `src/runtime/select.ts`는 새 터미널에 대해 환경 설정, 구성 파일, 현재 터미널 표식, PATH 순으로 hc 또는 herdr를 선택한다. `src/runtime/registry.ts`는 이미 열린 세션의 런타임을 참조에서 다시 찾는다. `src/runtime/types.ts`의 세션 참조에는 런타임, 식별자와 선택적 컨테이너·그룹이 있다.
2. `src/lanes.ts:14–67`은 열려 있는 키의 재사용을 거절한다. 브리프와 보고 방법을 파일에 쓰고 세션을 생성·시작한 다음 세션 참조를 lane에 저장하고 lead에게 알린다. 시작과 파일 저장 사이의 중단은 별도의 대조가 필요한 구간이다. 스킬 쪽은 `skill/launch.ts`와 `skill/startup-screen.ts`에서 실행 후 목표가 실제로 시작됐는지도 검사한다.
3. `src/runtime/herdr/exec.ts`는 CLI의 JSON result와 화면 읽기의 일반 텍스트를 구분한다. `src/runtime/hc/index.ts`는 `hc --json` 호출을 조합한다. `src/runtime/omo-host/index.ts:27–155`는 공유 엔진의 세션 CLI를 호출해 JSON을 받고, 유휴 세션에는 prompt, 실행 중 세션에는 steer를 사용한다. 호스트가 보관 중인 세션도 상태 조회로 재개될 수 있어 닫힌 세션을 읽지 않도록 목록과 비교한다. 이 세 경로는 CatDori의 OMP RPC와 프로토콜이 다르다.
4. `src/inbox.ts:23–154`는 우선 저장하고, 세션별 잠금 아래 상태와 대기열을 다시 읽는다. 빈 셸에 텍스트를 입력하지 않는다. 입력만 되고 제출되지 않은 경우에는 대상 프로세스의 동일성을 확인한다. 실제 도착 여부를 모르는 메시지는 보류하고, `src/inbox-held.ts`와 `src/cli.ts:111–136`에서 확인·재전송 선택을 받는다. CLI의 모호한 전달 결과는 종료 코드 3이다.
5. `src/store.ts:31–150`은 `DORI_HOME` 아래 JSON 파일을 임시 경로에서 바꿔치기하고, 구버전 pane 레코드를 읽을 때 세션 참조로 변환한다. `src/inbox-lock.ts`, `src/loop-lock.ts`, `src/store-journal.ts`의 잠금은 목적이 각각 다르다. `src/migrate.ts:73–128`, `src/migrate-capture.ts`, `src/migrate-swap.ts`, `src/migrate-inbox.ts`는 전환 중 감시와 전달을 멈추고 단계 기록, 체크포인트와 이전 수신함 전달 표시를 이용해 전환을 이어간다. 기존 세션 경로 재사용은 원본이 유휴 또는 종료 상태일 때로 제한한다.

## 작업 배분과 복구

- `src/backlog.ts:16–83,107–162`에서 우선순위 1이 가장 높고 9가 가장 낮다. 기본은 5다. GitHub에서 레이블을 기준으로 열린 이슈를 최대 1,000건 읽고 출처로 중복을 제거한다. `src/placement.ts`의 대상 구분은 원 프로젝트에 특화되어 있다. 사용자 결정이 필요한 항목은 답을 받은 뒤 실패 횟수를 초기화한다.
- `src/loop.ts:30–135,169–225`는 잠금과 마지막 실행 시각을 확인하고 lane·이슈·PR 상태를 동기화한다. 유실된 작업을 다시 열되 반복되면 질문으로 돌린다. 우선순위, 생성 시각, ID 순으로 정렬하고, 기본 활성 lane 3개와 한 회 신규 시도 2개를 넘지 않는다. lead 부재, 부하 초과, 가용 메모리 10% 미만이면 보류한다. 잠금 소유를 시도 직전에 재확인한다. 자동 병합은 이 루프에 속하지 않는다. `src/store-types.ts`의 backlog 항목에는 일반적인 의존성 그래프가 없다.
- `src/duty.ts:24–143`은 보류 중인 수신함을 비우고 열린 세션을 조사한다. 조사 직후 레코드를 다시 읽어 대상이 바뀐 경우를 제외한다. 사라진 세션과 차단된 세션을 구별하고, 명시적 대기는 재촉하지 않는다. 유휴 10분과 20분에 재촉하고 40분에 lead에게 에스컬레이트한다. 실행 중으로 보이는 상태는 활동 시각을 갱신하므로 실제 진행 정체까지 판정하려면 추가 관찰이 필요하다.
- `skill/freshness.ts:97–200`, `skill/supervision.ts:99–206`, `skill/supervision-observe.ts`가 그 추가 관찰을 담당한다. 중지 상태는 별도로 확인한다. 보고, 체크포인트, 작업 경로의 변경과 실행 타이머의 시작점이 연속 관찰에서 어떻게 달라졌는지 비교한다. 반복 경고를 줄이고 실패한 알림은 다시 시도한다. 긴 빌드가 파일·보고 변경 없이 계속될 수도 있으므로 경고만으로 중복 실행을 허용할 수 없다. `skill/boot.ts`는 재시작 시 레지스트리, 저널, 세션과 남아 있는 감시 항목을 대조한다.
- `skill/host-guard.ts:25–103`은 호스트 부하, 메모리, 디스크와 세션 수를 읽고 상태 전환을 알린다. `skill/heavy-slot.ts:25–46,81–183`과 `skill/heavy-lock.ts`는 무거운 명령의 추가 수용량을 계산할 때 시작 중인 작업을 미리 예약한다. PID 소유 확인과 직렬화된 잠금으로 경합을 줄이며 수용량이 낮아져도 이미 실행 중인 작업은 종료하지 않는다. 최소 슬롯이 양수인 정책은 메모리 여력이 불명확해도 작업을 허용할 수 있다.

## 메신저, 모델, 비용

- `skill/messenger/telegram-inbound.ts`에는 소유자·채팅·토픽 제한, 업데이트 오프셋, 장기 폴링, 편집·미디어 처리가 있다. `skill/messenger/slack-inbound.ts`와 `thread-ledger.ts`는 읽지 않은 메시지와 스레드 시각을 대조하며 토큰 유형이 허용하는 범위를 구분한다. `skill/messenger/discord.ts`는 REST v10 전송·편집·스레드와 게이트웨이 연결 유지를 포함한다. 게이트웨이의 연결 유지가 곧 모든 채널의 양방향 제어를 뜻하지는 않는다.
- `src/harness.ts`의 기본 실행기는 `omo`다. `skill/config.ts:67–79`에는 기본 모델과 무거운 작업용 고정 설정이 있다. `skill/launch.ts`와 `src/gate.ts`에서 시작·리뷰 모델을 선택할 수 있다. 이 경로에서 작업 난이도에 따라 OMP Thinking을 직접 조절하는 계층은 확인하지 못했다.
- `skill/supervision.ts:54–96,121–164,207ff`는 사용량 조회 명령의 출력에서 유효한 수만 수락한다. 정보가 없을 때는 미확인으로 남기며 예산 감시가 불가능함을 별도로 알린다. 마지막 사용량 기록은 중복을 방지한다. `src/telemetry.ts`의 실행 통계와 모델 청구 데이터는 성격이 다르다.

## 완료와 변경 검증

`src/lanes.ts:94–155`에서 최종 응답에 빈 증거 링크나 미전달 지시가 있으면 거절한다. 링크의 존재만으로는 증거의 내용까지 확정할 수 없다. `skill/done-flow.ts:33–65,89–169,185–219`는 미반영 변경을 확인하고 `skill/signals-parse.ts`와 `skill/signals.ts`에서 해석한 PR·이슈·배포·파일·명령·HTTP 조건을 실제로 다시 읽는다. 정리 단계의 실패는 결과에 기록한다. `skill/lessons.ts`는 교훈을 경로별로 분리하고 결과를 추적한다.

리뷰 경로인 `src/gate.ts:30–123,138–212`는 PR과 현재 head SHA 조합으로 잠근 뒤 이전 결과를 지운다. `src/review-sandbox.ts`는 임시 체크아웃과 읽기 전용 도구 목록으로 자체 점검을 분리한다. `src/verdict.ts`가 모호한 판정을 거절한다. 리뷰 결과와 head가 일치하고, 생략만 있는 검사 목록이 아니며, 현재 커밋의 최신 PR 워크플로까지 허용 상태여야 한다. 병합 시에도 같은 SHA를 지정한다. 이것만으로 조직 정책의 독립 승인자 요건이 충족된다고 가정할 수 없다. 별도 `skill/verify-pr.ts`는 커밋 목록을 페이지별로 조회하고 개수와 끝 SHA를 검증한다.

## 검증 전략과 CatDori에 반영할 점

`package.json`과 `.github/workflows/ci.yml`은 정적 검사, 루트·스킬별 Bun 테스트, macOS 테스트와 실제 터미널 기반 E2E를 분리한다. `test/ambiguous-delivery.test.ts`, `test/duty-stuck.test.ts`, `test/loop-lock.test.ts`, `test/gate-workflow.test.ts`, `test/e2e-migrate.test.ts`는 전달·시간·경합·복구 조건을 분리한다. 스킬 하위 `scripts/test/`에는 `heavy-liveness.test.ts`, `supervision-budget.test.ts`, `done-flow.test.ts`, `omo-host-close-race.test.ts`가 있다.

CatDori의 설계 기준은 다음과 같다.

- 프로세스 생존 신호와 실제 진척을 따로 평가한다. 통신 두절은 소유권 재확인이 필요한 상태다. 승인 대기에는 모델 호출을 만들지 않는다.
- SQLite에서 작업 식별자, 실행 시도와 세션 참조를 묶고 상태 전이와 예약을 원자적으로 다룬다. 우선순위 외에 선행 작업, 대기 시간, 작업별 메모리·디스크 여유를 반영한다.
- 원격 제어에는 명시적 OMP 이벤트와 세션 상태를 사용한다. 프로젝트나 메신저에서 온 본문으로 호스트 실행 규칙을 새로 만들지 않는다.
- 구현 결과, 독립 검수, 테스트 증거와 CI를 구분하고 현재 커밋에 연결한다. 원격 병합은 정책으로 켠 경우에만 허용한다.

## 라이선스 경계

루트 [LICENSE](https://github.com/sisyphuslabs/dori-superagent/blob/91de5e8c28518d67e5a1a3b3e0d6b6da1c738bbc/LICENSE)는 Sustainable Use License 1.0이다. 자체 내부 업무·비상업적·개인 용도와 비상업적 무상 배포 제한이 있고, 제3자 구성 요소는 별도 조건이 있다. CatDori는 동작 원리만 참고하며 Dori의 구현, 프롬프트, 스킬, 이미지와 테스트 자료를 복사하거나 배포하지 않는다. Go 정책과 테스트는 독립적으로 작성한다.
