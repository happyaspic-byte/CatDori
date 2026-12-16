# Local and SSH workers · 로컬 및 SSH 워커

## English

### Deployment model

Run one hub. The built-in local worker uses the hub account's OMP installation.
Each SSH worker needs its own trusted, non-root account, a matching CatDori binary,
OpenSSH server, Git, OMP and the project's dependencies. Configure OMP providers,
models, MCP servers and Git credentials on that worker. The hub sends job data via
SSH stdin. It does not copy the hub's GitHub token, bots, OMP profile, repository or
dependencies. No inbound CatDori listener or permanent worker daemon is needed.

Use a separate account or VM per trust domain. Grant the account access only to
the intended repositories. A worker can run the project's trusted test command
and OMP tools as that user. A forced SSH command narrows the entry point but
does not sandbox those programs. Treat the hub administrator and its worker key
as having code execution rights on that account. Keep untrusted projects away
from privileged files, other workspaces, production credentials and host sockets.
The project root and worker state must be separate. Use local storage supporting
SQLite WAL and file locks. For containers, use an init process that reaps children.

### Enroll a Linux worker

1. Install the same release on the hub and worker. Provision the project checkout
   on the worker, for example `/srv/projects/app`, and configure a local Git user
   if the job should commit. Verify OMP and Bun from a **non-interactive** login.
2. Pin the SSH server's host key using a fingerprint supplied by an independent
   trusted source. Select the login, key and port through the hub account's
   OpenSSH config. Use an alias without spaces. Example values below are local
   deployment choices.

   ```sshconfig
   Host build-east
       HostName worker.example.org
       User catdori
       Port 22
       IdentityFile ~/.ssh/catdori-east
       IdentitiesOnly yes
       BatchMode yes
       StrictHostKeyChecking yes
   ```

3. Prefer a dedicated key. On the worker, restrict its authorized key to a
   non-interactive command. Replace the example key suffix with the hub's
   **public** key. Keep the matching private key on the hub.

   ```text
   restrict,command="/usr/local/bin/catdori worker-agent --root /srv/projects" ssh-ed25519 <public-key>
   ```

   For a custom runtime, use a trusted wrapper as the forced command. The wrapper
   must not write any banner to stdout. Use the same state directory for every
   connection. These example paths must exist on the worker.

   ```sh
   #!/bin/sh
   set -eu
   export PATH="$HOME/.bun/bin:$HOME/.local/bin:/usr/local/bin:/usr/bin:/bin"
   export CATDORI_WORKER_STATE="$HOME/.catdori/worker"
   export CATDORI_WORKER_OMP="$HOME/.local/bin/omp"
   # Optional, only for a tested local Superkit extension
   # export CATDORI_SUPERKIT_PATH="$HOME/.local/share/omp-superkit"
   exec /usr/local/bin/catdori worker-agent --root /srv/projects
   ```

4. Register a remote-only project and limit this worker to its ID. Run on the
   hub with the service started. Replace capitalized IDs with the actual values.

   ```sh
   catdori project add app app --remote-only --worktree --base main \
     --test-arg go --test-arg test --test-arg ./...
   catdori worker add east build-east /srv/projects --project PROJECT_ID --slots 2 --weight 1
   catdori worker status WORKER_ID
   catdori model list
   catdori task create --project PROJECT_ID --kind question "Summarize the project"
   ```

   A remote-only project uses its registered relative path under the worker root.
   An absolute project path is local. To also run it on an SSH worker, register
   the project with an explicit `--path-on WORKER_ID=relative/path` for each
   eligible worker. The configured root may be a symlink. Paths below it must
   use real directories, including every intermediate directory. Avoid aliases,
   bind mounts and overlapping checkouts. Ensure every eligible worker has the
   right repository and starting revision. Without an explicit project list,
   the worker permits every project with a matching path. Local project names
   are resolved at registration. Register changes explicitly if an ancestor or
   checkout is later replaced by a symlink.
   The hub tracks and pins the ledger identity after discovery. Do not register
   several aliases for the same worker.

### Health and failure handling

- `catdori worker probe WORKER_ID` asks the hub to refresh status. Periodic probes
  read OS, architecture, CPU, available memory, disk, executables and active count.
  Linux also checks hierarchical cgroup v2 memory and CPU limits. Disk reports the
  volume with less free space among the worker root and state. RAM and disk fields
  use MiB. Unknown capacity stops new admissions. OMP discovery uses real RPC
  without issuing a model prompt. A discovered executable alone cannot prove a
  provider login will work. A missing optional Superkit path allows base OMP
  discovery. A Superkit workflow still requires a loaded extension and its
  expected runtime commands.
- The hub reserves its attempt ID before delivery. The worker records the exact
  request digest before spawning a detached process. A database claim and an OS
  lock authorize one execution per ID. Only unclaimed startup can be relaunched
  under that ID, at most three launches with five-second spacing. A cancellation
  arriving first leaves a tombstone. A refused assignment with a valid attempt
  ID leaves a failed receipt and request digest. Restoring a missing checkout
  cannot revive the refused ID. If another request already reserved the ID,
  the recorded assignment or cancellation wins. Use a fresh attempt ID only
  for a deliberate retry. No PID from a stale record is signaled.
- New OMP controls are accepted during an active turn, tool execution or
  dialog. A queued or preparing worker may accept them later. Once the turn
  ends, Git operations such as commit and verification reject new controls.
  Cancellation remains available. Repeat the same control ID and payload
  after a lost reply. Acknowledgment confirms queue admission. If delivery
  remains unconfirmed at completion, the worker records a warning in the
  event log or, when the log is full, in the receipt. Check the transcript
  before issuing another command.
- Each executor refreshes its heartbeat every three seconds. The progress time
  advances on useful work, separately from heartbeats and state-only reports.
  Worker tools and pending dialogs have distinct stages. The hub reconnects to
  the original identity and replays persisted events by sequence. If the link
  drops, work may **continue and incur cost** until completion or the configured
  timeout. Cancellation or approval requires a working connection. Do not move
  the job by hand to a second worker during a partition.
- A missing executor lease after claim produces a `lost` receipt. The hub stops
  automatic retry. Inspect the worker's Git status, transcript, processes and any
  externally visible effects before explicitly retrying. Detached commands and
  external systems cannot guarantee exactly-once side effects. A host reboot,
  service manager or login policy can terminate the executor. Test disconnect and
  service restart behavior with the target site's actual system policy.
- If the host key or worker identity changes, verify the host and restore the
  original ledger and checked-out projects before continuing. Never delete the
  ledger or replace the worker to bypass an uncertain attempt. A hub backup
  does not capture remote files. Preserve the OMP profile, project Git metadata,
  linked worktrees and worker state together when making a stopped-worker backup.
- To decommission, drain the worker, reconcile outstanding work, confirm no jobs
  are active, then remove it from the hub and revoke its SSH key on the worker.

   ```sh
   catdori worker drain WORKER_ID
   catdori worker status WORKER_ID
   catdori worker remove WORKER_ID
   ```

### State and limits

Local state lives under the selected hub data directory in `worker/`.
SSH workers default to `~/.catdori/worker`. Set `CATDORI_WORKER_ROOT` on the
worker to enforce an allowed project root when no `--root` is supplied.
Use owner-only storage (0700 on Unix) and appropriate profile ACLs on Windows.
The primary remote target is a POSIX host. The OpenSSH client always requires
known host keys and disables tty, interactive authentication, forwarding and
connection sharing. Each invocation sends one versioned JSON request and receives
one response.

The ledger stores private payloads while active, sequenced events, control
delivery keys, and a final result. Acknowledged results and event details become
eligible for periodic pruning after seven days. Tombstones remain to prevent
replay. OMP session files are retained for resume and need separate retention
planning. Protect state and backups, including SQLite WAL files. They may contain
repository content or prompt data. The worker protocol bounds each frame to
16 MiB, an event to 2 MiB, the event log to 128 MiB per attempt and the final
receipt to 8 MiB. A control message may use at most 64 KiB of encoded JSON,
including its ID and escape sequences. Each attempt permits up to 256 pending
messages. Cancellation remains available while the inbox is full. OMP has
additional input limits. The worker uses the hub's task timeout or 24 hours
if unspecified.

## 한국어 운영 가이드

### 배치와 등록

허브 하나가 로컬 워커와 SSH 워커를 관리합니다. 원격 워커에는 허브와 같은
CatDori 버전, OpenSSH 서버, Git, OMP, 프로젝트 의존성, 해당 서버의 OMP 제공자
인증과 Git 설정이 필요합니다. 저장소와 개발 도구는 각 서버에 준비합니다.
허브의 봇 토큰과 GitHub 토큰은 전송하지 않습니다.

서버마다 전용 일반 사용자와 별도 키를 사용합니다. 테스트 명령과 OMP 도구는
워커 사용자 권한으로 실행됩니다. SSH 강제 명령은 진입점만 제한합니다.
서로 신뢰하지 않는 저장소는 다른 사용자나 VM으로 분리하고 민감한 파일과
운영 서버 소켓에 접근할 권한을 부여하지 마세요. SQLite WAL과 파일 잠금을
지원하는 로컬 디스크를 사용하고 프로젝트와 워커 상태 디렉터리를 분리합니다.

1. 위 예시의 `/srv/projects/app`에 프로젝트를 준비합니다. 비대화형 로그인에서도
   OMP와 Bun을 찾는지 확인합니다. 커밋을 만들 경우 워커의 Git 사용자도 설정합니다.
2. 신뢰할 수 있는 별도 경로에서 받은 호스트 키 지문을 대조하고 허브의 SSH
   설정에 별칭을 등록합니다. 개인 키는 허브에 두고 워커에는 공개 키만 등록합니다.
   위의 `restrict,command=` 예시로 프로젝트 루트를 제한할 수 있습니다.
3. 사용자 지정 OMP 경로를 쓰면 위 실행 스크립트를 강제 명령으로 지정합니다.
   표준 출력으로 배너를 쓰지 않아야 합니다. 선택 확장은
   `CATDORI_SUPERKIT_PATH`로 지정합니다. 선택 경로가 없어도 기본 OMP 탐색은
   진행되며 Superkit 워크플로에는 실제로 로드된 확장과 명령이 필요합니다.
4. 위의 `catdori project add`와 `catdori worker add`를 순서대로 실행합니다.
   `--remote-only`는 상대 경로를 워커 루트 아래로 해석합니다. 절대 경로는
   로컬 전용입니다. SSH에서도 실행하려면 프로젝트 등록 시 워커별로
   `--path-on 워커ID=상대경로`를 지정합니다. 루트 자체에는 심볼릭 링크를
   사용할 수 있지만 그 아래 중간 경로와 최종 디렉터리에는 사용할 수 없습니다.
   별칭, 바인드 마운트와 경로가 겹치는 체크아웃을 피하세요. 각 서버에서
   저장소와 시작 리비전을 확인하세요. `--project` 제한이 없으면 해당 워커에
   경로가 지정된 모든 프로젝트를 허용합니다. 로컬에서는 등록할 때 실제 경로를
   기록합니다. 이후 경로를 심볼릭 링크로 교체했다면 프로젝트 정보를 갱신하세요.
5. `catdori worker status`와 `catdori model list`로 상태와 모델을 확인하고
   읽기 전용 질문부터 실행합니다. `catdori worker probe 워커ID`로 갱신을 요청합니다.
   CPU, 메모리, 디스크, 도구와 실행 수를 확인하며, Linux는 cgroup v2 상위
   제한도 반영합니다. 용량을 확인할 수 없으면 새 작업을 배정하지 않습니다.

### 장애 대응과 자료 보존

- 워커가 실행 ID와 요청 해시를 기록하고 전용 프로세스가 데이터베이스와
  운영체제 잠금으로 실행권을 확보합니다. 실행 전 시작 실패에만 같은 ID로
  5초 간격, 최대 3회까지 프로세스를 시작합니다. 취소가 먼저 도착하면
  뒤늦게 전달된 요청도 실행하지 않습니다. 유효한 실행 ID로 보낸 작업을
  워커가 거절하면 요청 해시와 실패 결과를 남깁니다. 누락된 프로젝트를
  복구해도 같은 ID로는 실행되지 않습니다. 이미 승인되거나 취소된 ID는 기존
  기록이 우선합니다. 의도적으로 다시 실행할 때만 새 실행 ID를 사용합니다.
- 새 OMP 제어 요청은 대화 실행 중, 도구 실행 중 또는 승인·응답 대기 중에
  받습니다. 실행 준비 중에는 나중에 다시 보낼 수 있습니다. 대화가 끝나고
  커밋이나 검증을 진행할 때는 새 제어 요청을 거절합니다. 취소는 계속
  가능합니다. 응답이 끊기면 같은 제어 ID와 내용으로 재전송하세요. 접수
  응답은 대기열에 저장했다는 의미입니다. 종료 시 전달을 확인하지 못한
  메시지는 이벤트에 경고를 남기며, 로그가 가득 찼다면 최종 결과에
  기록합니다. 다시 지시하기 전에 대화 기록을 확인하세요.
- 실행 중 상태 신호는 3초마다 갱신합니다. 도구 실행, 승인 대기와 실제 진행
  시각을 구분합니다. 연결이 끊어져도 기존 작업은 시간 제한까지 계속 실행되어
  비용이 발생할 수 있습니다. 취소와 승인 전달에는 재연결이 필요합니다.
  같은 작업을 다른 서버에서 직접 다시 실행하지 마세요.
- 재연결 시 허브는 원래 워커의 저장된 이벤트를 순번대로 수집합니다. 실행자가
  최종 결과를 기록하지 못하고 종료되면 `lost`로 분류하고 자동 재시도를
  중단합니다. Git 변경, 세션 기록, 남은 프로세스와 외부 작업 결과를 확인한 뒤
  명시적으로 재시도합니다. SSH 로그인 정책, 서비스 관리 방식이나 서버 재부팅에
  따라 분리된 프로세스도 종료될 수 있으므로 배포 환경에서 실험이 필요합니다.
- 호스트 키 또는 워커 식별자가 달라지면 서버를 먼저 확인하고 원래 워커 상태와
  프로젝트를 복구합니다. 확인되지 않은 작업이 있을 때 DB를 삭제하지 마세요.
  사용 종료 시 `worker drain`으로 신규 배정을 중지한 뒤 기존 작업을 정리하고
  `worker remove`를 수행한 후 서버에서도 공개 키를 폐기합니다.
- 로컬 상태는 허브 데이터 경로의 `worker/`, 원격 기본값은
  `~/.catdori/worker`입니다. Unix는 0700, Windows는 전용 ACL로 보호합니다.
  허브가 수신을 확인한 이벤트와 결과는 7일 경과 후 순차적으로 정리합니다.
  중복 방지 기록과 재개용 OMP 세션은 유지합니다. 허브 백업은 원격 파일을
  포함하지 않습니다. 워커를 정지한 상태에서 세션, 작업 트리, Git 메타데이터,
  워커 DB와 WAL을 함께 안전하게 백업하세요.
- 제어 메시지는 식별자와 이스케이프 문자를 포함해 JSON 기준 최대 64 KiB입니다.
  시도별로 최대 256개를 대기시킬 수 있습니다. 가득 찬 경우에도 취소할 수
  있습니다. 프레임은 16 MiB, 개별 이벤트는 2 MiB, 시도별 이벤트는 128 MiB,
  최종 결과는 8 MiB까지 저장합니다. 작업 제한 시간은 허브 설정을 따르며
  미지정 시 기본값은 24시간입니다.
