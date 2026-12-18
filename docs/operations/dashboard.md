# CatDori 대시보드 · Dashboard

## 한국어

### 로그인과 첫 작업

1. 허브에서 `catdori start`, `catdori health`, `catdori dashboard`를 실행합니다. 마지막 명령에 표시된 주소를 신뢰할 수 있는 브라우저에서 엽니다. 원격 접속 시 SSH 터널을 쓰거나 TLS 역방향 프록시에서 원래 Host와 WebSocket 업그레이드를 보존하세요. 허브를 인터넷에 직접 노출하지 마세요.
2. 관리자라면 `catdori dashboard`가 안내하는 전용 토큰 파일을 확인합니다. 기본 경로는 `~/.catdori/admin.token`입니다. 다른 사용자는 관리자가 `catdori user add`로 발급한 개인용 토큰을 사용합니다. URL이나 메시지에 토큰을 넣지 마세요.
3. **워커**에서 온라인 상태와 OMP 버전을 확인합니다. **모델**의 목록은 워커가 보고한 OMP 모델에 따라 달라집니다. 연결에 문제가 있으면 워커 상세에서 **상태 확인**을 누르고 오류를 확인합니다. [SSH 워커 등록법](workers.md)을 참고하세요.
4. **프로젝트 추가**에서 기존 디렉터리를 지정합니다. 절대 경로는 로컬 전용입니다. 원격 워커에서도 실행하려면 **원격 워커 경로**에서 해당 워커의 상대 경로를 명시하세요. 상대 경로로 등록하면 SSH 전용입니다. **Git worktree로 작업 격리**는 커밋이 있는 Git 프로젝트에서 사용합니다. 쓰기 작업은 독립 브랜치에서 자동 커밋됩니다. 격리를 끄면 프로젝트 파일을 직접 변경할 수 있습니다. 테스트는 실행 파일과 인수를 각각 입력하세요. `go test ./...`는 `go`, `test`, `./...` 세 항목입니다. 권한과 CI를 확인할 때까지 자동 병합을 꺼 두세요.
5. **작업 생성**에서 직접 검토한 지시를 입력하고 **대기열에 추가**를 누릅니다. 우선순위는 0~100이며 큰 수가 우선입니다. 선행 작업은 같은 프로젝트에서 선택합니다. 모델, 추론 수준, 워크플로를 비워 두면 자동 정책을 사용합니다. 워크트리 쓰기 작업에는 별도 검토 단계가 추가될 수 있습니다.
6. **작업**이나 **칸반**에서 작업을 엽니다. 상태에 따라 일시 정지, 재개, 취소, 재시도가 제공됩니다. 대기열, 보류, 일시 정지 상태에서 우선순위를 바꿀 수 있습니다. 실행을 시작한 뒤에는 기존 지시와 의존성을 유지합니다. 원격 작업의 중단 결과가 아직 확인되지 않았다면 재개가 보류될 수 있습니다. 완료·실패·취소된 작업은 삭제하지 않고 **보관**할 수 있습니다. 보관된 작업은 기본 **작업** 목록과 **칸반**에서 숨겨지며, 도구 모음의 **보관함** 필터에서 **보관된 작업만** 또는 **모든 작업**을 선택해 다시 볼 수 있습니다. 칸반 **종료** 칸에서는 작업을 선택하거나 **전체 선택**한 뒤 **보관**으로 여러 개를 한 번에 정리할 수 있고, 작업 상세에서는 **보관**과 **보관 해제**를 할 수 있습니다. 보관은 실행 상태를 바꾸지 않으므로 대기 중·실행 중인 작업은 보관할 수 없고, 보관된 작업은 보관을 해제하기 전까지 재시도, 재개, 취소, 되돌리기, 세션 추가 지시를 받지 않습니다. 보관된 작업도 상세 화면에서 실행 이력, 검증 근거, 사용량과 리뷰 기록을 그대로 확인할 수 있습니다. 삭제 기능은 없습니다.

### 입력과 대기 사유 확인

프로젝트와 작업 창에서 저장할 수 없을 때 **입력 확인**에 표시된 항목을 누르면
해당 입력란으로 이동합니다. GitHub 저장소에는 `owner/repo` 또는 인증 정보가
없는 GitHub HTTPS·SSH 복제 주소를 입력하세요. 주소는 `owner/repo`로 변환됩니다.
PR 자동 생성을 켜면 짧은 기본 브랜치 이름과 테스트 명령이 필요합니다.
**병합 권한 (Auto-merge)** 스위치는 작업 파이프라인과 GitHub 저장소 감시가 병합할 수
있는 유일한 허가입니다. PR 자동 생성과 필수 CI 검사 이름이 필요하며, 꺼 두면 검증된
변경도 PR에서 멈춥니다. 관리자만 변경할 수 있고 조회자는 읽기만 가능합니다. 저장소
감시는 `catdori watch` 명령이나 API로 등록하며 [Git 운영 절차](git.md#저장소-감시-github-슈퍼-에이전트)를
참고하세요. 두 기능 모두 선택 사항입니다.

**작업** 상세에서 보류 사유와 관련 화면 링크를 확인할 수 있습니다.
워커 슬롯이 모두 사용 중이면 빈 슬롯이 생길 때 자동으로 실행됩니다.
**워커 → 상세 보기 → 설정 → 최대 동시 세션**은 워커 한 대의 한도입니다.
**워커** 상단의 **허브 전체 실행**은 전체 워커가 공유하는 사용량과 한도입니다.
버튼을 누르면 **설정 → 최대 에이전트 수**로 이동합니다.
이미 작성이 끝났고 독립 리뷰만 실패했다면 **리뷰 재시도**가 표시됩니다.
작업 커밋과 조회 명령을 Git 패널에서 복사할 수 있습니다.
**부분 리뷰**와 **종합 리뷰**는 실행 이력과 세션 목록에서 따로 확인합니다.
완료된 이전 부분의 대화는 보존됩니다. 모델 변경은 현재 세션에서 할 수 있습니다.
[이전 버전의 리뷰 복구](../releases/v1.2.0.md) 절차를 참고하세요.

### 프로젝트별 모델 선택

**프로젝트 → 프로젝트 열기 → 수정**에서 **선택한 모델만 사용**을 켭니다. 공급자, 이름 또는 ID로 검색해 모델을 하나 이상 체크한 뒤 **변경 저장**을 누릅니다. 새 프로젝트도 같은 방법으로 설정합니다. 기존 프로젝트의 실행 정책은 미완료 작업이 없고 해당 프로젝트의 일정이 꺼져 있을 때 변경할 수 있습니다. 정책을 변경했다면 새 작업을 만드세요.

작업의 **모델 → 자동 선택**은 이 프로젝트에서 허용한 모델만 사용합니다. 실제 배정은 **에이전트**나 **실행 이력**에서 확인합니다. 워커에서 감지되지 않는 모델도 목록에 남습니다. 사용할 수 있는 모델이 없으면 작업을 보류하고 워커가 준비될 때 자동으로 다시 배정합니다. 제한을 해제하려면 **선택한 모델만 사용**을 끄고 저장하세요. [자동 배정 순서](routing.md)

### Persistent 모드와 도구 실행 자동 승인

관리자는 **프로젝트 → 프로젝트 열기 → 수정**에서 다음 두 옵션을 각각 저장할 수 있습니다. 기본값은 둘 다 꺼짐입니다. 미완료 작업을 먼저 마치고 해당 프로젝트의 일정을 끄세요. 허브와 워커를 함께 업데이트하세요.

- **Persistent 모드**는 새 작업의 기본 추론 수준을 `persistent`로 지정합니다. 에이전트에게 맡은 범위에서 다른 방법도 시도하고 검증 결과나 구체적인 장애 요인을 보고하도록 지시합니다. **작업 생성 → 추론 수준**에서 다른 값을 고르면 해당 작업에만 우선합니다. 지원하는 OMP 모델은 자체 Persistent 기능을 사용합니다. 같은 모델 이름이라도 공급자나 게이트웨이에 따라 지원 여부가 다릅니다. 지원하지 않으면 OMP가 정한 수준으로 지시를 수행하며 세션에 안내가 남습니다. 무한 재실행이나 완료 보장은 없습니다.
- **도구 실행 자동 승인**은 이 프로젝트의 수정 가능한 작업에 한해 허브 기본 승인 정책보다 우선합니다. 워커에서 OMP의 `--approval-mode yolo`를 사용하므로 일반 파일 작업과 셸 명령이 별도 확인 없이 실행됩니다. 운영자와 메신저, 일정에서 시작한 작업도 포함됩니다. 워커 계정이 접근할 수 있는 파일과 서비스에 영향을 줄 수 있으므로 신뢰하는 프로젝트와 사용자에게만 허용하세요. 도구별 명시적 거부나 확인 규칙, 실제 사용자 질문, 읽기 전용 세션, 테스트와 독립 리뷰, CI와 병합 정책은 유지됩니다.

두 옵션을 켜고 **변경 저장**을 누르면 재시작 후에도 적용됩니다. 시간과 비용 한도, 취소 및 재시도 제한도 유지됩니다. 변경 후에는 새 작업을 만드세요. 로그의 `project.auto_approve`와 `tools.auto_approve`에서 정책 변경과 적용 세션을 확인할 수 있습니다.

### 실행 이력과 지시 수정

**작업** 상세에서 **실행 이력**을 엽니다. 대기 중이거나 실행 중인 시도가 위에 표시되고 이전 시도는 최근 순으로 정렬됩니다. 항목을 펼치면 워커, 역할, 모델, 단계, 최근 하트비트와 진행 시각, 오류, 커밋 SHA를 볼 수 있습니다. 하트비트는 워커가 신호를 보낸 시각이고 최근 진행은 작업 진척이 보고된 시각입니다. 재시도에는 같은 에이전트의 직전 시도에서 보고한 오류가 표시됩니다. 미보고 값은 빈칸이나 대시로 표시됩니다. **결과 미확인** 상태라면 재시도 전에 워커에서 기존 변경이 적용됐는지 확인하세요.

테스트 기록이 있으면 통과 여부, 종료 코드, 소요 시간과 명령·출력의 SHA256 해시를 확인하세요. 워커가 성공을 보고해도 최종 작업은 검토 또는 검증 중일 수 있습니다. 상단 진행 상황과 커밋 검증 근거를 함께 확인합니다. 상세 화면이 열려 있고 탭이 보일 때만 활성 이력을 약 5초 간격으로 조회합니다. 필요하면 이력의 새로고침 버튼으로 다시 조회하세요.

`[redacted]` 표시가 있는 기존 작업 지시와 프로젝트 테스트 명령은 다른 필드를 변경해도 유지됩니다. 교체할 때는 해당 체크박스를 선택한 뒤 민감한 정보 없이 전체 내용을 새로 입력하세요. 실행을 시작한 작업은 지시를 교체할 수 없습니다. 가려진 테스트 명령이 있는 프로젝트에서 워크트리 격리를 해제하려면 명령 삭제를 직접 확인해야 합니다.

### 운영

- **개요**에서 프로젝트 필터, 작업 추이, 최근 이벤트와 워커 부하를 확인합니다. 검색은 상단 버튼 또는 Ctrl+K / ⌘K를 사용하세요. 모바일에서는 왼쪽 위 메뉴를 엽니다. 표시 언어와 테마만 브라우저 저장소에 남습니다. 인증에는 허브가 발급한 HttpOnly 세션 쿠키를 사용합니다. 공용 장치에서는 사용자 이름 옆의 로그아웃 버튼을 누르세요.
- 프로젝트 상세에서 **실패 및 해결 기록**을 열면 원인, 발생 횟수, 작업과 에이전트를 확인할 수 있습니다. 재시도 성공 시 자동으로 해결 기록이 남습니다. 관리자나 운영자는 미해결 건에 대해 검증한 해결 방법을 4,096바이트 이내로 기록할 수 있습니다. 비밀 정보는 제외하세요. 한 번 등록한 해결 기록은 수정할 수 없습니다.
- **모델**에서 워커별 기본 모델, 추론 수준, 역할, 컨텍스트 크기와 100만 토큰당 입출력 단가를 확인합니다. 보고된 단가가 없거나 0이면 미확인으로 표시됩니다. 같은 모델도 워커별 설정이나 비용이 다르면 별도로 표시됩니다.
- **세션**에서 역할별 대화, 모델, 토큰과 컨텍스트를 봅니다. 진행 중인 세션에 추가 지시를 보낼 수 있습니다. 단일 읽기 전용 세션은 완료 후에도 대화를 이어갈 수 있습니다. 단독 리뷰에는 추가 질문을 보낼 수 있습니다. 작성자 뒤에 배정된 검수 세션은 추가 지시를 받지 않습니다. **에이전트**의 실행 증거와 **워크플로**의 필수 도구를 함께 확인하세요. 사용 가능 표시는 실행 증거와 구별됩니다.
- **승인**에서는 요청한 작업, 세션, 도구와 출처를 확인하고 응답합니다. 외부 이슈, 저장소 파일, 봇 메시지와 실행 출력은 신뢰할 수 없는 입력입니다. **GitHub**에서 이슈를 작업으로 옮길 때 제목만 채워지므로 지시를 직접 작성해야 합니다. 커밋이 달라지면 이전 검증을 다시 사용하지 마세요. 되돌리기는 로컬에서만 준비합니다. 최종 검증 전까지 상위 작업은 실패 상태로 남습니다. [검증과 병합 정책](git.md)을 참고하세요.
- **일정**은 UTC 기준 5필드 cron입니다. 다음 실행 시각은 브라우저 현지 시각으로 표시됩니다. 새 일정은 기본적으로 비활성입니다. **로그**는 최근 이벤트 중 최대 500건을 표시합니다. 흐름 정지는 화면만 멈춥니다. 내보낸 JSON에도 민감한 작업 내용이 포함될 수 있습니다.
- **사용량 및 비용**은 UTC 일간·월간 구간 및 7일·전체 구간을 제공합니다. 비용 미확인 건은 별도로 세고 알려진 비용만 합산합니다. 보고된 총 토큰 수가 없으면 입력, 출력, 캐시 읽기와 쓰기를 합산합니다. 출력에 포함될 수 있는 추론 토큰은 별도로 더하지 않습니다. 토큰 미확인 경고가 있으면 추정값 또는 누락된 사용량이 있을 수 있습니다. **실행 시도**로 집계하면 단계별 첫 시도와 재시도 비용을 구분할 수 있습니다. **재시도만** 필터는 시도 번호가 없는 이전 기록을 제외합니다. 예산은 전체 허브에 적용되며 0은 제한 없음입니다. 워커 차트는 워커 전체의 측정값입니다.
- 관리자에게는 **설정**에 허브 사용자 이름과 권한이 표시됩니다. 복원 후에는 각 계정이 여전히 필요한지 확인하세요. 계정을 관리할 때는 허브를 중지한 상태에서 `catdori user add NAME --role viewer` 또는 `catdori user revoke NAME`을 실행하세요. 기본 관리자 계정은 삭제할 수 없습니다.
- **설정**에서 테마, 언어, 역할별 모델, 대체 순서, 예산과 승인 정책을 관리합니다. 조회자는 읽기만 가능하고 운영자는 작업(보관·보관 해제 포함), 세션 및 일정을 관리합니다. 프로젝트, 워커, 승인 결정, 이슈 게시, 병합 되돌리기 및 허브 설정은 관리자 권한이 필요합니다.

### 연결 복구

복원 검토 알림이 보이면 중복 실행 위험이 없는지 각 워커의 실행 기록과 대조합니다. 복원 절차는 [백업 및 복원](backup.md)을 참고하세요.

실시간 표시는 WebSocket 연결을 뜻합니다. 연결이 끊기면 클라이언트는 자동 재연결을 시도하며 정기적으로 REST 스냅샷을 요청합니다. 오프라인 표시 중에는 마지막으로 확인한 상태가 남습니다. 응답 없이 쓰기 요청이 종료되면 다시 제출하기 전에 최신 상태를 확인하세요. 인증이 만료되면 다시 로그인합니다.

## English

### Sign in and run a first task

1. On the hub, run `catdori start`, `catdori health` and `catdori dashboard`. Open the reported address in a trusted browser. Use an SSH tunnel or a TLS reverse proxy that preserves the original Host and WebSocket upgrades for remote access. Keep the hub off the public Internet.
2. Admins can locate the private token file with `catdori dashboard`. The default is `~/.catdori/admin.token`. Other users need a personal token issued by an administrator with `catdori user add`. Keep tokens out of URLs and messages.
3. Open **Workers** and check the online state and OMP version. **Models** lists the models reported by OMP on those workers. Open the worker and select **Probe** to refresh diagnostics. See [SSH enrollment](workers.md).
4. **Add project** registers an existing directory. An absolute path targets the local hub. To run the same project remotely, explicitly map a relative directory under **Remote worker paths** for each worker. A relative project path is SSH-only. Enable Git worktree isolation for a repository with committed history. Writer tasks commit changes on separate branches. Disabling isolation permits direct changes to the project directory. Enter a trusted test executable and each argument separately. For `go test ./...` enter `go`, `test` and `./...`. Keep auto-merge disabled until you verify permissions and CI requirements.
5. Select **New task**, enter trusted instructions and **Enqueue task**. Higher numbers have priority on the 0–100 scale. Dependencies must belong to the same project. Leave model, thinking and workflow unset to use automatic routing. A worktree write can add an independent review step.
6. Open the task in **Tasks** or **Kanban**. Pause, resume, cancel and retry depend on the current state. Queued, blocked and paused tasks support priority changes. Started tasks keep their instructions and dependencies. A pending worker receipt can delay resumption. Completed, failed and canceled tasks can be **archived** instead of deleted. Archived tasks are hidden from the default **Tasks** list and **Kanban**. Use the **Archive** filter in the toolbar to show **Archived only** or **All tasks**. In the Kanban **Finished** column, select tasks or **Select all** and use **Archive** to clear several at once; a task's detail page offers **Archive** and **Unarchive**. Archiving never changes the execution state, so queued or running tasks cannot be archived, and archived tasks reject retry, resume, cancel, revert and session follow-ups until unarchived. Archived tasks keep their execution history, commit evidence, usage and review records available from the detail page. There is no hard delete.

### Missing fields and blocked tasks

Click a requirement under **Check fields** in a project or task dialog
to focus the field. The repository input accepts `owner/repo` or a GitHub
HTTPS or SSH clone URL without credentials. It stores `owner/repo`.
Automatic PR creation requires a short base branch name and test command.
**Merge permission (Auto-merge)** is the only merge authorization for tasks
and the GitHub repository watch. It requires automatic PR creation and
required CI check names; when off, even verified changes stop at the pull
request. Only administrators can change it and viewers have read-only access.
Register repository watches with the `catdori watch` commands or the API;
see the [Git guide](git.md#repository-watch). Both features are optional.

Open a blocked task for a reason and a link to the relevant page. Tasks
waiting for a worker slot start when one becomes available. **Workers →
View details → Settings → Concurrent sessions** limits one worker. **Hub concurrency**
at the top of **Workers** shows the total in use and the shared limit.
It links to **Settings → Maximum agents**. **Retry review**
appears if only the independent review failed after a completed author step.
Copy the commit or inspection command from the Git panel. Execution history
distinguishes part approvals and the final review. The session list is
searchable by review part. Earlier part transcripts remain readable.
Change the model through the current session. See
[review recovery after an upgrade](../releases/v1.2.0.md).

### Project model selection

Under **Projects → Open project → Edit**, turn on **Use only selected models**. Search by provider, name or ID, check one or more models, then **Save changes**. The same control is available in **Add project**. To change an existing policy, finish outstanding work and disable that project's schedules. Create a fresh task after changing policy.

Leave the task model on automatic selection to use only the project list. Inspect **Agents** or **Execution history** for the actual model. Missing models stay selected across catalog refreshes. If no model is available, the task waits and is reconsidered automatically when a worker is ready. To remove the restriction, turn off **Use only selected models** and save. [Selection order](routing.md)

### Persistent mode and tool auto-approval

Admins can set two independent options under **Projects → open a project → Edit**. Both default to off. Finish open tasks and disable schedules in the project before changing its policy. Upgrade the hub and workers together.

- **Persistent mode** defaults new tasks to `persistent` thinking. Agents are instructed to pursue the assigned goal, try alternatives in scope and report verified results or a concrete blocker. **New task → Thinking level** overrides this default for one task. Native Persistent support depends on the OMP model and transport. A gateway with the same model name may lack it. In that case the instructions still apply at the level OMP resolves, with a notice in the session. There is no unbounded restart loop or completion guarantee.
- **Auto-approve tools** overrides the hub approval default for writable work on this project. OMP runs with `--approval-mode yolo` for the turn, allowing ordinary file operations and shell commands without a prompt. This includes work from operators, messengers and schedules. Use only with trusted users and repositories as commands can access resources available to the worker account. Explicit per-tool denials and prompts, questions for the user, read-only sessions, tests, independent review, CI and merge policy still apply.

Choose both and **Save changes** to use them together. Settings survive restarts. Time, cost, cancellation and retry limits apply. Start new tasks after policy changes. Check `project.auto_approve` and `tools.auto_approve` in Logs for policy changes and affected sessions.

```sh
catdori project add demo /srv/projects/demo --persistent --auto-approve
```

### Execution history and masked edits

Open a task and find **Execution history**. Queued and running attempts appear first, followed by the latest results. Expand an attempt for its worker, role, model, stage, recent heartbeat, progress time, error and commit SHA. A heartbeat records a signal from the worker. Last progress records the latest reported change in execution. A retry shows any reported error from the immediately preceding attempt by the same agent. Missing fields appear blank or as dashes. If an attempt is **Lost**, check the worker for changes before you retry.

When available, expand the test receipt for pass or fail, exit code, duration and SHA256 hashes of the command and output. A successful worker report can still be followed by review or verification. Check the task’s **Progress** and **Commit evidence** before relying on a result. Active history refreshes about every five seconds while the detail tab is visible. Use the refresh button in the panel to check again.

Editing other fields preserves existing instructions and project test commands containing `[redacted]`. To replace a masked value, select the corresponding checkbox and enter the complete new content without secrets. Instructions are fixed once execution starts. Disabling worktree isolation requires explicit confirmation to remove a masked test command.

### Operations

- **Overview** shows the project filter, activity, recent events and worker load. Use search or Ctrl+K / ⌘K to jump to another record. On mobile open the top-left menu. Only language and theme preferences use local storage. Authentication uses an HttpOnly session cookie. Sign out next to your user name on shared devices.
- Open **Project lessons** in a project to inspect causes, occurrences and related tasks and agents. A successful retry records a resolution automatically. Admins and operators can record a verified fix for unresolved incidents. The limit is 4,096 UTF-8 bytes. Exclude secrets. Recorded resolutions cannot be edited.
- **Models** shows defaults, thinking levels, roles, context window and input and output prices per million tokens. Zero or absent prices appear as unknown. Workers with different settings or costs appear separately for the same model.
- **Sessions** shows messages, model details, tokens and context. You can steer a running session or continue a completed single read-only session. A standalone review can take follow-up questions. The independent reviewer assigned after a writer cannot be steered. Inspect execution evidence in **Agents** and required tools in **Workflows**. Availability alone does not prove execution.
- Use **Approvals** to check the task, session, tool and source before answering. Treat external issues, repository content, bot messages and tool output as untrusted data. **GitHub** copies only the issue title into a task draft. Supply trusted instructions yourself. Revalidate whenever the commit changes. A revert is prepared locally only. The parent task stays failed until final verification. See [Git verification and merge policy](git.md).
- **Schedules** uses five-field UTC cron expressions. The next run appears in browser local time. New schedules start disabled by default. **Logs** covers up to 500 recent events. Pausing the stream only freezes the display. Exported JSON may include sensitive task content.
- **Usage & Costs** offers UTC daily, monthly, seven-day and all-time windows. Unknown-price entries are counted separately. If no positive total is reported, the dashboard sums input, output, cache reads and cache writes. Reasoning may be included in output and is never added twice. Incomplete token records can include estimates or missing usage. Group by **Attempt** to separate the first attempt from later retries per step. **Retries only** excludes older entries without an attempt number. Budgets are hub-wide and zero means unlimited. Worker metrics show machine-wide usage.
- Admins can review user names and access levels in **Settings**. Verify each account after a restore. While the hub is stopped, run `catdori user add NAME --role viewer` to grant access or `catdori user revoke NAME` to remove it. The bootstrap admin cannot be revoked.
- Use **Settings** for theme, language, role models, failover order, budgets and approval policy. Viewers have read-only access. Operators can manage tasks (including archive and unarchive), sessions and schedules. Admin access is required to manage projects and workers, answer approvals, post issues, prepare reverts or change hub settings.

### Reconnection

A pending-restore banner means the hub is read only. Reconcile tasks against worker receipts using the [restore procedure](backup.md) before reactivating the hub.

Live indicates a connected WebSocket. The client falls back to periodic REST snapshots while retrying a disconnected stream. Offline means you are viewing the last known state. Check the latest state before resubmitting a write that failed without a response. Sign in again after session expiry.
