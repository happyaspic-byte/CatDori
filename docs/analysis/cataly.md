# Cataly 소스 분석

[vntrevx/Cataly, 4ba005846c932248fd179c115f89df3ebe196628](https://github.com/vntrevx/Cataly/tree/4ba005846c932248fd179c115f89df3ebe196628) 기준이다. 아래 경로와 함수는 모두 이 커밋을 가리킨다. 소스와 테스트를 정적으로 추적했다. Cataly의 서비스나 외부 계정으로 실행한 결과는 아니다.

## 기동과 요청 경로

- `src/main.rs` → `src/lib.rs::run` → `src/cli/mod.rs::main`과 `run_cli`가 실행 경로를 나눈다. 한 Rust 실행 파일에서 `hub`가 서버를 기동하고 일반 명령은 `src/cli/client.rs`로 요청을 보낸다. 인수가 잘못된 경우, 허브 부재, 전송 결과 불명, 업데이트 원복 등의 종료 코드를 분리해 자동화에서 재시도 여부를 판단할 수 있다.
- `src/hub/mod.rs`의 Hub는 프로세스 잠금, 설정, SQLite 마이그레이션, 제어 소켓, 중단된 작업 복구, 감독 대상, 정체 감시를 순서대로 준비하고 서비스에 준비 신호를 준다. `Hub::status`는 OMP 조사 결과, 세션 복구 여부, 작업 수, 워커, 브리지 정보를 모은다. `Hub::stats`는 프로세스 메모리, 호스트 부하, 디스크, 제어 지연을 별도로 모은다. 메인 루프 정체 한계 60초와 개별 장기 작업의 진행 여부는 별개다.
- `src/proto.rs`, `src/hub/socket.rs`, `src/hub/dispatch.rs`의 로컬 제어 프로토콜은 줄마다 최대 1 MiB의 JSON을 읽는다. 버전 1에서 `v,id,method,params`와 선택적 실행 식별자를 받고 `ok`, `err`, 스트림의 `item`을 같은 요청 ID로 돌려준다. 허브는 `lane`, `lead.send`, `lead.receipt`, `events.follow`, `pr.follow` 등을 분배한다. OMP 자식의 RPC와 CLI 제어 IPC는 서로 다른 계약이다.
- `src/store/mod.rs`, `src/store/writer.rs::run`, `src/store/schema.rs`, `src/store/migrations/`는 WAL과 FULL 동기화, 읽기 전용 연결 2개, 전용 쓰기 스레드를 쓴다. 쓰기 대기열은 256개다. 한 번에 최대 64개를 즉시 쓰기 트랜잭션에 묶고 요청별 세이브포인트를 둔다. 응답은 커밋 이후에 전달된다. 예를 들어 `src/store/relay.rs::write_queue`의 Finish는 도착 큐 제거, 인계 결과 변경, 채널 위치 갱신을 묶는다. 재시작 직전의 메시지 중복과 분실을 동시에 줄이는 지점이다.

## OMP와 세션

| 경계 | 소스 근거 | 추적 결과 |
|---|---|---|
| 버전과 기능 | `src/omp/probe.rs`, `src/omp/rpc.rs::Frames` | 버전 출력에 이어 독립적인 오프라인 rpc-ui 프로세스로 준비 프레임, 프로토콜, 상태, 목표, 질문, 임대, 호스트 도구를 확인한다. 응답은 요청 ID로 결합한다. v2 분할 프레임은 협상한 한도에서 복원하며 물리 1 MiB, 논리 64 MiB를 넘기지 않는다. 이벤트 큐가 가득 차면 누락 수를 기록하므로 최신 상태를 재조회할 경로가 필요하다. |
| 생성과 재개 | `src/omp/launch.rs::build`, `src/host/hosted.rs`, `src/host/headless.rs` | Headless와 Tern을 공통 Runtime 및 Control로 다룬다. Headless는 `--mode rpc-ui`와 개별 설정, 모델, 사고 수준, 새 세션 디렉터리 또는 정확한 재개 파일을 인수로 전달한다. 세션마다 이벤트를 순서대로 반영하고 제어는 직렬화한다. 실행 중 상태 읽기는 스냅샷을 쓴다. |
| 브리지와 역할 | `src/host/bridge.rs`, `extension/cataly.ts` | 허브가 실행마다 발급한 식별자와 역할을 확인한다. 확장이 시작·전환 시 접속하고 허브에 받아들여진 뒤 역할별 도구를 등록하고 턴, 메시지, 도구 진행 및 종료 이벤트를 넘긴다. `src/omp/superkit.rs`는 세션의 Superkit 리비전을 고정한다. |
| 모델과 사고 수준 | `src/host/model.rs::selector_effort`, `resolve_startup`, `src/lanes/record.rs::model_error`, `src/lanes/model.rs`, `src/store/migrations/0022_model_changes.sql` | 작업 세션은 명시적인 공급자/모델을 검증하고 사고 수준 접미사를 분리한다. 브리지는 실제 모델 목록, 라우팅 대상과 적용된 사고 수준을 알려준다. 설정한 값과 실제 값이 다를 수 있어 변경 작업과 확인 절차를 기록한다. |
| 메인 대화 | `src/host/lead.rs`, `src/host/inbox.rs`, `src/host/lead/ownership.rs` | Lead의 수신함에 영속화한 뒤 요청 ID별 영수증을 조회한다. 종료 후에는 같은 세션 ID와 파일을 기준으로 재개하며 임대가 남아 있으면 기동을 보류한다. 종료 재시도에는 상한이 있고 세션 크기와 유휴 상태도 별도로 관리한다. |
| 독립 작업 | `src/lanes/record.rs::State`, `src/lanes/supervisor.rs`, `src/lanes/life.rs`, `src/store/lanes.rs` | 작업 키, 실행 ID, 세션, 모델, 스레드, 출처와 검사를 묶는다. Starting, Running, Held, Claimed, Rejected, Closing, Closed를 구별한다. 종료 의도에 마지막 단계와 종료 증거를 남겨 복구한다. 레코드 리비전으로 이전 실행이 최신 상태를 덮지 못하게 한다. |

`src/lanes/proof.rs`는 완료 주장을 먼저 저장한 뒤 검사를 실행한다. 제출 ID와 실행 ID에 검사 결과와 소유자 확인, Discord 카드 영수증을 묶는다. `src/lanes/evidence.rs`의 보고서는 따로 검증하며 표시할 때 제어문자·민감정보·로컬 경로를 정리한다. `src/hub/streams/questions.rs::open_ask`는 선택한 독립 세션 저널의 마지막 64 KiB에서 완결된 레코드, 활성 분기, 도구 호출 ID와 결과를 대조한다. 질문 대기 중 추가 바이트가 없더라도 재확인할 수 있다.

## 실행 분배, 감시와 장애 복구

1. `src/jobs/schedule.rs`는 만기 시각, 세대, 이름을 최소 힙으로 관리한다. 설정 변경 시 오래된 항목을 무시한다. 겹치는 실행은 레지스트리에서 막고 시간 변경을 감지하기 위해 최대 60초만 잔다. `src/jobs/run.rs`는 실행 슬롯을 얻은 뒤 만기를 재검사하고 실행 기록, 자식 시작·종료, 이벤트 추가, 상태 커밋을 순서대로 처리한다. 이벤트와 상태 커밋 사이의 장애에서 같은 이벤트가 다시 올 수 있다.
2. `src/lanes/queue.rs`, `src/lanes/remote.rs`는 오프라인 워커 대기 중에도 작업 키를 예약한다. 연결 시 재검증한 뒤 기동한다. 워커에서 Git 원격과 커밋을 확인하고 자체 복제본의 작업 트리를 쓴다. 허브의 미커밋 변경은 이 경로에 실리지 않는다. 워커의 동시 세션 한도는 허브와 따로 적용한다.
3. `src/worker/link.rs`, `mux.rs`, `serve.rs`는 워커당 SSH 연결에서 길이, 채널, 종류, 본문으로 프레임을 구분한다. 제어용 채널 0과 OMP·브리지 채널을 분리한다. 방향별 채널 신용량은 1 MiB다. 15초 주기 확인, 45초 무응답 종료, 미사용 5분 정리 규칙이 있다.
4. `src/worker/attempt.rs`는 실행 전 시도 ID를 예약하고 프로세스 식별 정보와 종료 증거를 기록한다. 원격 연결이 끊긴 뒤 응답이 사라져도 종료로 간주하지 않는다. 과거 실행의 소유권이 불확실하면 Unknown으로 남긴다. `src/lanes/supervisor.rs`는 재시작 전 종료 증거와 임대를 확인하고 정확한 세션 ID·파일을 대조한다.
5. `src/jobs/owner/pressure.rs`, `quota.rs`, `pr.rs`에서 디스크·메모리 저하 및 회복, 공급자별 사용량 경계, PR 헤드·검사·피드백 변화를 관찰한다. 일부 사용량 조회는 유휴 중 최근 값을 재사용한다. PR을 읽다 실패하면 직전 성공 상태를 보존한다. 압력 알림 자체가 신규 세션 접수를 차단하지는 않는다.

## 채팅 입력에서 답장까지

`src/relay/mod.rs`의 Relay와 `src/relay/intake.rs::Round`가 각 서비스별 수신·감독 경계를 만든다. 계정과 허용 사용자·방을 먼저 검사한 뒤 `src/store/relay.rs::arrive`가 서비스, 방, 메시지 ID와 처리 위치로 중복을 거른다. 서비스별 큐 바이트 한도는 256 MiB다. `src/relay/pipeline.rs`가 인계 영수증과 답변 대기를 관리하고 마스킹한 답장을 나눠 영속 발송함으로 보낸다. 전달 여부가 불명확할 때 무제한 재전송하지 않는다. `src/relay/stop.rs`는 중지 명령 발신 시각과 대상 턴을 검증해 과거 명령이 새 턴을 멈추지 않게 한다.

| 서비스 | 입력 | 답장과 사용자 조작 |
|---|---|---|
| Discord | `src/relay/discord/gateway.rs`의 API v10 HELLO, Identify 또는 Resume, heartbeat와 ACK, `intake.rs`의 계정 바인딩, 허용 채널과 스레드 범위, 재접속 후 REST 보충 읽기 | `threads.rs::create_now`는 원본의 가시 범위를 고려해 기존 메시지의 스레드·형제 스레드·포럼 게시물을 선택하고 반환된 부모 ID를 검증한다. `questions/approval.rs`는 승인 이유와 명령을 정리하고 한·영 카드로 그린다. |
| Telegram | `src/relay/telegram.rs::Poller`가 웹훅 충돌을 확인하고 25초 롱 폴링으로 최대 100개를 받는다. 저장한 위치의 유효 시간과 최근 인계 목록을 관리한다. 409와 429를 구분한다. | 소유자와 그룹·포럼 주제를 제한하고 답장과 반응을 기록한다. 한도 4,096자에 맞춰 나눈다. |
| Slack | `src/relay/slack.rs::admit_envelope`는 Socket Mode에서 앱용 토큰과 봇용 토큰의 역할을 구분한다. 저장 성공 또는 명시적 무시 이후 수신 확인을 보낸다. | 채널과 스레드 루트 시각을 묶고 중복은 메시지 ID로 판단한다. 업로드 티켓 URL의 도메인과 경로 확인, 전송, 완료 제출을 구분한다. |

## 검증 전략과 CatDori에 주는 시사점

- `tests/support/fake-omp`, `tests/support/{discord,telegram,slack}.rs`와 `tests/discord_relay.rs`, `tests/relays.rs`는 외부 계정이 없어도 대화 전송 실패를 재현한다. `tests/workers/recovery.rs`, `tests/worker_ack.rs`, `tests/lanes/recovery.rs`는 중단·재접속의 증거를 확인하는 사례다. 실제 OMP 계약 검사는 `tests/contract_session.rs`, `tests/contract_relays.rs`, `scripts/ci-omp.sh`와 `.github/workflows/ci.yml`에서 따로 다룬다. `tests/soak.rs`와 `.github/workflows/soak.yml`은 장기 실행 시 파일 디스크립터, 스레드, 태스크 및 익명 메모리 추이를 확인한다.
- 설계 선택에서 분리할 부분이 있다. 소유자 중심 채팅 제어와 프로젝트별 권한은 별도 문제다. CatDori는 서비스 사용자 ID와 허용 채널, 프로젝트, 역할을 함께 제한하고 텍스트로 가장한 승인이나 프로젝트 내부의 문자열이 제어 메시지로 처리되지 않게 해야 한다.
- 전달 한도를 넘기는 작업이나 연결 장애를 고려해 작업 생성 키와 답장 ID를 따로 보관한다. 공급자가 전달 여부를 알려주지 않는 구간에서는 정확히 한 번 발송을 장담할 수 없다. 검증 시 업무 중복 여부와 알림 중복 여부를 따로 본다.
- 알림 수준의 감시로는 메모리가 모자란 호스트에 추가 작업이 몰리는 상황을 막기 어렵다. 배치 전에 예상 자원을 반영하고, 과거 검증 결과의 적용 범위를 실행 ID에서 실제 Git 커밋으로 좁히는 것이 CatDori의 요구사항이다.

## 라이선스

이 커밋의 [LICENSE](https://github.com/vntrevx/Cataly/blob/4ba005846c932248fd179c115f89df3ebe196628/LICENSE)는 MIT, 저작권자는 2026 vntrevx and the Cataly contributors다. 복제하거나 중요한 부분을 재사용할 때 저작권 및 허가 고지문을 포함해야 한다. [NOTICE](https://github.com/vntrevx/Cataly/blob/4ba005846c932248fd179c115f89df3ebe196628/NOTICE)에 따르면 0.2.10까지의 릴리스는 AGPL-3.0-only 조건으로 유지된다. 제삼자 구성요소의 라이선스도 각각 확인해야 한다. CatDori의 메신저 코드는 공개 서비스 프로토콜을 기반으로 Go에서 별도 작성하며 Cataly의 Rust·TypeScript 코드, 프롬프트, 이미지, 배포 파일을 포함하지 않는다.
