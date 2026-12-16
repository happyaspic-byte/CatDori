# 메신저 연결 · Messaging

## 한국어

Discord Gateway, Telegram 롱 폴링, Slack Socket Mode를 각각 선택할 수 있다. 허브가 외부로 HTTPS 또는 WSS 연결을 맺는다. 공개 웹훅 수신 서버는 필요 없다. 외부 계정이 없으면 봇 설정을 비워 둔다.

**권한 경계**는 채널 ID, 프로젝트 ID, 발신자 ID와 역할이다. 같은 채널을 두 프로젝트에 지정하지 않는다. 발신자 허용 목록에 없는 사람도 채널에 참여하면 메시지를 읽을 수 있다. 프로젝트 내용, 질문, 답변과 결과물을 볼 권한이 있는 사람만 초대하고 비공개 채널을 사용한다. 허용된 사용자가 요청하는 작업은 해당 프로젝트의 실제 OMP, 테스트와 Git 정책으로 실행될 수 있다. 비밀 값은 대화에 입력하지 않는다.

### 연결 순서

1. 프로젝트를 먼저 등록한다. 아래 `/srv/team/app`을 신뢰하는 절대 경로로 바꾼다. 기존 프로젝트는 `project list`에서 ID만 확인한다.
2. 허브를 중지하고 대화형 `setup`을 실행한다. 사용할 서비스에만 `y`로 답한다. 봇 토큰은 비표시 입력으로 받는다. 프로젝트 ID, 채널·대화 ID와 관리자 사용자 ID를 입력한다. 표시 이름이나 채널 이름 대신 서비스의 실제 ID를 사용한다.
3. `catdori start` 후 허용한 본 채널에서 `!status`를 보낸다. 허브의 인증된 `GET /api/v1/integrations`에서 각 연결의 `connected`, `last_error`, `last_delivery_error`를 점검한다. `catdori logs`에서 접속·전송 문제를 확인한다. `catdori status`의 서비스명은 설정 여부만 뜻한다.

```sh
catdori setup
catdori start
catdori project add team-app /srv/team/app
catdori project list --json
catdori stop
catdori setup
catdori start
```

| 서비스 | 서비스 관리자 설정 |
|---|---|
| Discord | Discord 개발자 포털에서 봇 앱을 만들고 **Message Content Intent**를 켠다. 봇을 서버에 초대하고 필요한 채널만 볼 수 있게 한다. 메시지 전송, 파일 첨부, 공개 스레드 생성과 스레드 전송 권한을 기능에 맞게 부여한다. Gateway로 버튼 이벤트를 받도록 Interactions Endpoint URL은 비워 둔다. `#catdori`를 Main, `#catdori-work`를 Work, `#catdori-ops`를 Ops, `#catdori-alerts`를 Alerts로 미리 만든다. 개발자 모드로 각 ID를 복사한다. Work는 텍스트 채널이나 포럼이 가능하다. 필수 태그가 있는 포럼은 `forum_tags`에 태그 ID를 최대 다섯 개 지정한다. |
| Telegram | BotFather로 봇을 만들고 대화를 먼저 시작한다. 개인 대화의 Main은 사용자 ID와 같다. 슈퍼그룹은 음수가 포함된 대화 ID를 쓴다. 다른 웹훅이나 폴링 프로세스를 동시에 사용하지 않는다. 그룹의 일반 대화가 필요하면 그룹 공개 범위와 봇의 Privacy Mode를 검토한다. 명령은 `/status@봇이름`처럼 보낼 수 있다. 작업별 포럼 주제는 `topics`를 켜고 Work 그룹 또는 Main에 주제 관리 권한을 부여한다. |
| Slack | Socket Mode와 Interactivity를 켠다. 앱용 토큰은 `connections:write`, 봇용 토큰은 `chat:write`와 필요한 경우 `files:write`를 사용한다. 앱 멘션에는 `app_mentions:read` 및 `app_mention`을 사용한다. 방 종류에 따라 `message.channels`, `message.groups`, `message.im`, `message.mpim` 이벤트 및 대응하는 `*:history` 범위를 선택한다. 앱을 설치하고 대상 방에 초대한다. 선택적으로 `/catdori` 명령을 등록한다. |

추가 사용자는 허브 중지 후 비공개 `$CATDORI_HOME/config.json`의 `messaging` 항목에서 관리한다. 기본 경로는 `~/.catdori/config.json`이다. Unix 파일은 0600, 데이터 디렉터리는 0700을 유지한다. 아래는 기존 `messaging.discord.routes`에 들어가는 **경로 한 개**의 형태다. 모든 ID는 예시다. 매 서비스에서 프로젝트별로 한 경로를 지정한다. `messaging.language`를 `ko`로 설정하면 봇 도움말과 승인 버튼 등이 한국어로 표시된다. 허브가 보낸 상태명, 작업 결과의 언어는 유지된다.

```json
{
  "project_id": "11111111-2222-4333-8444-555555555555",
  "main": "100000000000000001",
  "work": "100000000000000002",
  "ops": "100000000000000003",
  "alerts": "100000000000000004",
  "users": {
    "200000000000000001": "admin",
    "200000000000000002": "operator",
    "200000000000000003": "viewer"
  }
}
```

### 채팅으로 조작하기

| 최소 역할 | 입력 | 동작 |
|---|---|---|
| viewer | `!help`, `!status`, `!status TASK_ID` | 사용법, 프로젝트의 최근 작업 또는 단일 작업 조회 |
| operator | 본 채널에서 일반 문장 | 사용자별 메인 세션으로 전달한다. 기존 세션이 준비 중이면 잠시 뒤 다시 입력한다. |
| operator | `!task 요청 내용` | 별도 작업을 생성한다. Discord Work, Telegram 주제 또는 Slack 스레드 설정을 사용한다. |
| operator | `!pause TASK_ID`, `!resume TASK_ID`, `!cancel TASK_ID`, `!retry TASK_ID` | 작업 일시 중단, 재개, 취소, 재시도 |
| operator | `!model TASK_ID provider/model high` | 세션 모델 변경. 사고 수준은 선택 사항이다. `TASK_ID` 위치에 `here`를 쓰면 현재 대화가 대상이다. |
| operator | `!artifact TASK_ID` | 저장된 작업 결과를 텍스트 파일로 받는다. 사용자가 지정한 로컬 경로를 읽는 기능은 없다. |
| admin | 승인·거절, 질문 선택 버튼, `!answer QUESTION_ID 답변` | 대기 중인 해당 프로젝트의 항목을 처리한다. 자유 입력은 질문에만 쓴다. 승인 여부는 버튼이나 허브에서 결정한다. |

봇이 개설한 작업 스레드에서는 상태·중단·취소·재시도·결과 명령의 작업 ID를 생략할 수 있다. 응답은 원래 대화로 돌아간다. 연결된 스레드가 생기면 그곳으로 후속 진행과 결과를 보낸다. 다른 서비스에 같은 프로젝트를 연결해도 특정 대화에서 시작한 작업의 결과는 해당 대화 경로에만 보낸다. 그 밖의 프로젝트 이벤트는 Ops, 요청·경보는 Alerts에 보낸다. 미설정 채널은 Main으로 대체한다.

### 전송과 장애 대응

프로젝트 경로나 실행 정책을 변경하면 다음 메인 채널 메시지부터 새 대화를 시작한다.
기존 이력은 보존한다. 알림을 만들 때 허용된 서비스와 경로를 함께 저장하며, 재시작 후
같은 설정으로 확인되는 목적지에만 발송한다. 이후 추가한 봇은 과거 알림을 받지 않는다.

- 각 서비스에서 사용자당 1분에 최대 30개를 접수한다. 메시지 ID를 보관해 중복을 거르고, 처리 직전 역할을 재검증한다. 버튼은 해당 방·주제에 묶여 한 번만 접수되며 24시간 후 만료된다. 오래된 중단·재개·취소·재시도·모델 변경은 5분이 지나면 적용하지 않는다.
- 승인 요청을 한 메시지에 온전히 표시할 수 없거나 민감정보가 가려지면 **거절** 버튼만 표시한다. 전체 질문이나 선택지를 표시할 수 없을 때는 답변 버튼을 생략한다. CatDori 대시보드 주소에서 `#`으로 시작하는 부분을 알림이 안내한 `#/approvals/요청ID`로 바꿔 해당 항목을 연다. 내용을 확인할 수 없으면 거절한다. 채팅의 일반 문장이나 `!answer`는 도구 실행을 승인하지 않는다.
- 긴 일반 응답은 텍스트 파일로 전송한다. 파일은 최대 4 MiB이고 들어오는 원격 첨부파일은 자동 다운로드하지 않는다.
- 연결 장애는 지연 시간을 늘려 재접속한다. 전송 전 연결 실패와 명시적인 속도 제한은 최대 여섯 번까지 시도한다. 서비스가 지정한 대기 시간은 이전 발송이 실패하거나 허브가 재시작돼도 해당 봇의 다음 발송에 적용한다. 응답 유실이나 강제 종료로 처리 여부가 불분명하면 자동 재전송을 보류한다. 발송함과 수신함의 처리 이력은 7일 보관한다. 허브의 작업·감사 기록은 별도로 남는다. 재시도 전에 작업 ID와 기록을 확인한다.
- Discord는 실행 중 세션을 재개한다. 세션이 만료되거나 프로세스가 종료된 구간의 모든 메시지 수신을 보장할 수 없다. Telegram은 저장한 업데이트 위치를 사용한다. Slack은 저장 후 수신 확인한다. 봇 토큰이나 경로를 변경하면 이전 경로에 묶인 알림을 새 대상에 자동 전송하지 않는다. 유효하지 않은 토큰, Discord 인텐트, Telegram 웹훅 충돌은 설정을 수정한 뒤 허브를 재시작한다.
- `go test -race ./internal/messaging`은 로컬 TLS 서버와 WebSocket 시뮬레이터를 사용한다. 실제 계정의 권한, 서버 정책, 메시지 전달은 배포 환경에서 `!status`와 제한된 작업으로 별도 확인한다.

## English operator checklist

1. Register a trusted project with the shell sequence above. While the hub is stopped, run interactive `catdori setup`. Supply only the selected bot's token, Slack's separate app token if applicable, project ID, destination IDs and an administrator's provider user ID. The bridge uses outbound HTTPS and WSS connections. Keep `config.json` private (0600 in a 0700 home on Unix). Never paste credentials into chat.
2. Restrict channel membership to all and only those who may **read** project output. The route's user list controls commands. The JSON above shows a single route inside `messaging.discord.routes`. Other providers use the same fields. Use one route per project per provider and never share rooms across projects. Use `messaging.language` of `en` or `ko` for bot help and buttons.
3. **Discord** needs Message Content Intent, view/send permissions, file attachments and thread creation/posting as appropriate. Leave the interaction endpoint unset. Precreate private rooms `#catdori`, `#catdori-work`, `#catdori-ops` and `#catdori-alerts`. The work room may be a forum. A forum requiring tags needs up to five tag IDs in `forum_tags`. **Telegram** needs a dedicated bot without a webhook or competing poller. Start the DM first. For a group, review Privacy Mode. Enable `topics` and allow topic management for task forums. **Slack** needs Socket Mode, interactivity, app scope `connections:write`, bot scope `chat:write`, optional `files:write`, and the matching message events and history scopes for the selected rooms. Invite the bot. Add `app_mention` with `app_mentions:read` or the optional `/catdori` command as needed.
4. Start the hub. Check authenticated `GET /api/v1/integrations` and `catdori logs`. A service listed by `catdori status` is configured, which alone does not establish a live connection. Verify with `!status`. Viewers can request help and status. Operators can chat in Main, submit independent work via `!task brief`, control tasks via `!pause ID`, `!resume ID`, `!cancel ID`, `!retry ID`, change a model via `!model ID provider/model [thinking]` (or `here` for the current conversation), and download the saved result via `!artifact ID`. Only admins can press decision buttons or submit `!answer QUESTION_ID text`. Text answers cannot approve tools. Task controls and artifact requests in bot-created threads can omit the task ID.
5. A change of project path or execution policy starts a new main conversation on the next message and preserves earlier history. The hub records eligible routes when a notice is created. Newly added bots cannot receive older notices. A chat-originated task routes updates to its own discussion. Unbound project events use Ops, alerts and decisions use Alerts, with Main as fallback. Long ordinary replies become files. If a request is redacted or would be clipped or split, only **Reject** is available for approvals. Incomplete questions omit answer buttons. In the CatDori dashboard URL, replace the fragment starting with `#` with the displayed `#/approvals/ID` to inspect that specific request. Reject a request if you cannot verify the details. Uploads are bounded at 4 MiB. The bot never fetches incoming attachment URLs.
6. The bridge admits up to 30 requests per sender per provider per minute. Buttons are one-use, room-bound and expire after 24 hours. Task controls expire after five minutes. Queue receipts last seven days, independently of hub history. Definite rate-limit or pre-send failures get at most six attempts. The bot waits for the provider’s specified delay even if that item exhausts its retries or the hub restarts. Check task status before resubmitting after an interrupted or unconfirmed write. Discord resumes a live gateway session when possible, without guaranteeing backfill after expiry or process exit. Telegram persists offsets and Slack acknowledges after admission. Changing credentials or destinations prevents old deliveries from moving to a new route. Correct invalid tokens, Discord intents and Telegram webhook conflicts before restarting.
7. `go test -race ./internal/messaging` uses local TLS and WebSocket simulators. Confirm permissions and live delivery separately with the actual deployment's accounts.

## Provider contracts

[Discord Gateway](https://docs.discord.com/developers/events/gateway) · [Discord threads](https://docs.discord.com/developers/resources/channel#start-thread-in-forum-or-media-channel) · [Interaction acknowledgements](https://docs.discord.com/developers/interactions/receiving-and-responding) · [Telegram Bot API](https://core.telegram.org/bots/api) · [Slack Socket Mode](https://docs.slack.dev/apis/events-api/using-socket-mode/) · [Slack upload tickets](https://docs.slack.dev/reference/methods/files.getUploadURLExternal/) · [Slack upload completion](https://docs.slack.dev/reference/methods/files.completeUploadExternal/)
