# 사용자 systemd 서비스 · systemd user service

## Ubuntu 운영 절차

설치 계정의 일반 로그인 세션에서 실행한다. 사용자 systemd 관리자와 D-Bus가 필요하다. 같은 계정의 여러 데이터 디렉터리가 같은 서비스 이름을 사용할 수 없다. 사용자 서비스 하나를 선택하고 별도 인스턴스는 독립 계정에서 운영한다.

```sh
catdori setup --systemd
catdori start
catdori health
systemctl --user status catdori.service
journalctl --user -u catdori.service -n 100 --no-pager
```

`setup --systemd`는 사용자 기본 대상에 서비스를 등록해 이후 사용자 관리자 시작 시 자동 실행한다. 지금 시작하려면 `catdori start`를 실행한다. `install.sh --systemd`는 설치 직후 시작과 상태 확인까지 수행한다. 기본적으로 계정 로그인과 사용자 관리자 수명에 따른다. 재부팅 후 로그인 전에도 실행하려면 운영자가 해당 호스트의 사용자 관리자 지속 실행 정책(linger)을 검토해야 한다. 설치 과정에서 전역 설정이나 로그인 정책을 바꾸지 않는다.

### 설정과 권한

- 유닛 파일은 `$XDG_CONFIG_HOME/systemd/user`에 저장한다. 기본 경로는 `~/.config/systemd/user`다. `CATDORI_HOME`의 기본값은 `~/.catdori`다. 설치 위치, 설정 디렉터리, 데이터 경로를 변경하면 기존 등록을 자동 인수하지 않는다.
- 등록 당시의 `PATH`와 XDG 설정 경로를 반영한다. `PATH`에는 신뢰할 수 있는 절대 경로만 넣는다. 빈 항목과 현재 디렉터리를 뜻하는 상대 경로는 거부한다. OMP와 Superkit 경로를 정하려면 `setup --systemd --omp "$OMP_PATH" --superkit "$SUPERKIT_PATH"` 옵션을 사용한다. 셸 시작 파일에만 있는 환경 변수는 사용자 관리자가 자동으로 읽지 않는다. 자격 증명은 OMP 설정이나 비공개 CatDori 설정에서 관리한다.
- 공백, 한글, `%`, `$`가 들어간 경로를 지원한다. 실행 파일 경로의 작은따옴표·큰따옴표·역슬래시와 모든 경로의 제어 문자는 허용하지 않는다. 서비스는 셸 없이 실행한다.
- Hub는 `NoNewPrivileges=yes`, `UMask=0077`, `Restart=on-failure`로 동작한다. `KillMode=process`를 지정해 Hub 중지 신호를 메인 프로세스에만 전달한다. 분리된 워커는 기존 작업을 계속할 수 있다. 서비스 중지는 작업 취소와 별개다. 재시작하면 워커 기록과 실행 상태를 대조한다. 호스트 종료나 로그아웃 후 워커 생존은 운영체제 정책에 좌우된다.

### 자동 업데이트와 제거

설정을 변경하기 전 활동 중인 작업을 확인하고 Hub를 멈춘다. 자동 업데이트는 선택 사항이다.

```sh
catdori task list
catdori stop
catdori setup --yes --auto-update
catdori start
systemctl --user list-timers catdori-update.timer
journalctl --user -u catdori-update.service -n 100 --no-pager
```

타이머는 실행 중인 `catdori.service`가 있을 때만 동작한다. 점검을 위해 중지한 허브는 그대로 둔다. 매주 최대 2시간의 임의 지연 후 `catdori update --restart`를 호출한다. 놓친 일정은 다음 활성화 때 실행될 수 있다. 후보가 현재 파일과 같으면 Hub를 재시작하지 않는다. [업데이트와 롤백](update.md)에 무결성 검사와 복구 절차를 정리했다. 자동 업데이트를 끄려면 `systemctl --user disable --now catdori-update.timer`를 실행한다. `setup --systemd`만 다시 실행하면 기존 타이머의 활성화 상태를 유지한다.

`install.sh`로 설치한 실행 파일은 활성 작업 및 업데이트가 끝난 뒤 `catdori uninstall --yes`로 제거한다. 등록된 타이머와 서비스, 설치 마커와 실행 파일을 제거하고 데이터 디렉터리와 프로젝트는 보존한다. 보존된 바이너리 복구 파일은 설치 경로 옆 `.catdori.updates/`에 남을 수 있다.

### 문제 해결

- 사용자 관리자에 연결할 수 없으면 로그인 세션, 사용자 D-Bus, `XDG_RUNTIME_DIR`를 확인한다. 사용자 관리자가 없는 환경에서는 systemd 옵션을 생략하고 `catdori start` 또는 `catdori serve`로 실행한다.
- 등록 기록 `$CATDORI_HOME/systemd-user`는 실행 파일과 유닛 경로, 생성한 파일의 SHA-256을 연결한다. 관련 없는 유닛, 수정본, 심볼릭 링크, 이름 충돌이나 전용 드롭인이 감지되면 관리 작업을 중지한다. `systemctl --user cat catdori.service`로 실제 내용을 확인하고 올바른 설치 경로, 데이터 디렉터리 및 계정을 선택한다.
- 일반적인 등록·제거 오류에서는 파일과 활성화 상태를 원래대로 복구하려고 시도한다. 강제 종료나 전원 장애로 중단된 경우, 또는 복구 오류가 함께 출력된 경우에는 유닛·등록 기록·타이머와 실제 프로세스를 확인한 후 다시 시도한다. 다른 유닛을 임의로 덮어쓰거나 삭제하지 않는다.

## Operator guide

Use a normal login session for the installation account on Linux. A systemd user manager and user D-Bus are required. Unit names are fixed per user. Use separate accounts for additional managed Hubs.

Run the first command block above. `catdori setup --systemd` enables automatic startup at the user manager's default target. Run `catdori start` to start immediately. The installer with `--systemd` also starts the service and checks health. For operation before login after reboot, review the host's user lingering policy. Installation does not change global or login policy.

- Units live in `$XDG_CONFIG_HOME/systemd/user`, normally `~/.config/systemd/user`. The default data directory is `~/.catdori`. Keep the installation, configuration and data paths consistent.
- Registration records PATH and the XDG configuration directory. Use trusted absolute PATH entries without empty items or relative directories. Supply explicit tool locations with `catdori setup --systemd --omp "$OMP_PATH" --superkit "$SUPERKIT_PATH"`. User services do not automatically read interactive shell startup files. Manage credentials in OMP or private CatDori configuration.
- Spaces, Unicode, percent and dollar characters are supported. Avoid single or double quotes and backslashes in the executable path, and control characters in any path. Commands run without a shell.
- The service sets `NoNewPrivileges=yes`, `UMask=0077` and `Restart=on-failure`. With `KillMode=process`, stopping the Hub signals its main process only. Detached workers can continue existing attempts. Cancel tasks explicitly if necessary. On restart the Hub reconciles worker records. Host shutdown and logout policies can still terminate workers.
- To opt into weekly updates, check active jobs and run the second command block. The updater checks that `catdori.service` is active before running. A stopped hub stays stopped. The persistent timer adds up to two hours of jitter and can catch up after downtime. Identical bytes leave the running Hub untouched. See [updates and rollback](update.md). Run `systemctl --user disable --now catdori-update.timer` to opt out. Repeating `setup --systemd` alone preserves the existing timer state.
- Once jobs and updates have finished, `catdori uninstall --yes` removes the installer-managed binary, install marker and managed units. Data and project files are retained. Binary recovery files can remain under the sibling `.catdori.updates/` directory.
- If the manager is unavailable, check your login session, user D-Bus and `XDG_RUNTIME_DIR`. Without a user manager, omit the systemd options and use `catdori start` or `catdori serve`.
- The private `$CATDORI_HOME/systemd-user` receipt binds the executable, unit location and SHA-256 hashes. Management refuses unrelated files, modified contents, links, conflicting units and unit-specific overrides. Inspect `systemctl --user cat catdori.service` and verify the installation paths, account and data directory.
- Normal errors trigger attempts to restore prior files and manager state. After abrupt termination, power loss or a reported rollback failure, inspect the unit files, receipt, timer and running processes before retrying. Preserve unrelated units.
