# 바이너리 업데이트와 롤백 · Binary updates and rollback

## 운영 절차

설치 계정으로 실행한다. 파일을 교체할 수 있는 신뢰하는 개인 디렉터리와 현재 바이너리 및 새 바이너리를 각각 복사할 여유 공간이 필요하다. 여러 Hub가 한 실행 파일을 공유한다면 모두 중지한다. 실행 결과가 확인되지 않은 워커 작업은 먼저 Hub에서 정리한다. 업그레이드 전 릴리스 노트에서 데이터 형식 호환성을 확인하고 비공개 위치에 백업한다.

`install.sh`로 설치한 실행 파일을 다른 홈의 Hub도 사용 중이면 업데이트·롤백의 파일 교체와 `uninstall --yes`가 중단된다. 다른 홈의 Hub는 계속 실행된다. 이번 작업으로 중지한 Hub는 재시작을 시도한다. `catdori --home "$OTHER_HOME" stop`으로 다른 Hub를 각각 중지한 뒤 다시 시도한다. 이동식 실행 파일이나 이 잠금 기능이 없는 구버전은 사용 중인 Hub를 자동으로 감지하지 못하므로 직접 확인한다.

```sh
catdori task list
catdori version
catdori stop
catdori backup "$PRIVATE_BACKUP_PATH"
catdori update
catdori version
catdori start
catdori health
catdori status
```

`PRIVATE_BACKUP_PATH`에는 새 백업 경로를 지정한다. `catdori update`는 공개 GitHub의 최신 정식 릴리스를 조회한다. 다른 방법이 필요하면 위의 업데이트 명령 한 줄을 다음 중 하나로 교체한다. `RELEASE_TAG`에는 실제 `vX.Y.Z` 또는 `vX.Y.Z-rc.N` 태그를, `TRUSTED_SHA256`에는 신뢰한 경로로 별도 확인한 SHA-256 64자리 16진수를 사용한다.

```sh
catdori update --release "$RELEASE_TAG"
catdori update --release "$RELEASE_TAG" --sha256 "$TRUSTED_SHA256"
catdori update --file "$LOCAL_BINARY" --sha256 "$TRUSTED_SHA256"
```

- `--file`은 오프라인 환경과 비공개 배포에 적합하다. SHA-256이 필수이며 특정 릴리스 태그와 함께 지정할 수 없다. 실행 대상과 같은 OS·아키텍처의 단일 Go 실행 파일을 지정한다. 압축 파일이나 심볼릭 링크는 지원하지 않는다.
- 현재 인스턴스 중지와 재시작까지 관리하려면 `catdori update --restart`를 사용한다. 후보를 내려받고 검증하는 동안 서비스는 계속 실행된다. 기존 파일과 바이트가 같으면 서비스를 중단하지 않고 JSON에서 `"changed": false`를 반환한다. 실제 교체 직전에 후보를 다시 검사하며 시작 검증에 실패하면 이전 바이너리 복구를 시도한다. 장애 후에는 `catdori version`, `catdori health`, `catdori logs`를 직접 확인한다.
- Linux에서 주간 자동 업데이트는 `catdori setup --yes --auto-update`로 등록한다. 사용자 systemd 타이머가 매주 최대 2시간의 임의 지연 후 `catdori.service`가 실행 중일 때만 `update --restart`를 실행한다. `systemctl --user status catdori-update.timer`로 상태를 확인하고 `systemctl --user disable --now catdori-update.timer`로 중지할 수 있다. 중단 시간을 허용할 수 없거나 릴리스를 고정해야 하면 수동으로 관리한다.
- 이전 실행 파일로 되돌리려면 다음 순서를 사용한다. 서비스가 실행 중이면 `catdori rollback --restart`로 중지와 재시작까지 요청할 수 있다.

```sh
catdori stop
catdori rollback
catdori version
catdori start
catdori health
```

롤백은 실행 파일 한 버전만 되돌린다. SQLite, 설정, 세션, 작업 저장소는 그대로 유지된다. 이전 바이너리가 현재 데이터와 호환되지 않으면 서비스를 중지한 상태에서 백업을 검토한다. 데이터 복원은 별도 절차이며 작업 상태와 외부 변경을 대조한 후 자동화를 재개해야 한다.

## 검증 범위와 장애 대응

릴리스 조회는 `api.github.com/repos/happyaspic-byte/CatDori/releases`에서 시작한다. 초안과 알 수 없는 태그를 거부하고 최신 버전 조회에서는 시험 릴리스를 제외한다. `catdori-GOOS-GOARCH`(Windows는 `.exe` 포함)와 `SHA256SUMS`를 고정된 GitHub 다운로드 경로에서 가져온다. HTTPS 및 허용된 GitHub 자산 호스트만 사용하며 저장된 GitHub 토큰을 전송하지 않는다. API 제한, 비공개 저장소, 미게시 릴리스, 잘못된 메타데이터는 업데이트를 중단시킨다.

두 자산의 GitHub 메타데이터 크기와 SHA-256, GNU 체크섬 목록의 해당 항목, 선택한 사용자 해시, 실제 파일을 대조한다. 메타데이터와 체크섬 목록은 각 1 MiB, 실행 파일은 512 MiB까지 허용한다. Go 빌드 정보의 명령 경로와 운영체제 및 아키텍처를 확인한다. 검증 중에 후보를 실행하지 않는다. GitHub와 게시자의 계정을 신뢰해야 한다. 같은 릴리스의 체크섬만으로는 게시자 신원이나 소스 코드의 안전성을 독립적으로 입증할 수 없다.

- 실행 파일 옆 `.<실행 파일명>.updates/`는 잠금과 복구용 비공개 상태다. `lock`은 유지보수 작업의 중복 실행을 막고 `running`은 설치본을 사용 중인 Hub가 있는 동안 파일 교체와 제거를 막는다. 잠금 파일이 남아 있어도 프로세스가 종료되면 잠금은 해제된다. Linux에서는 디렉터리 0700과 복구 파일 0600을 유지한다. 현재 바이너리의 SHA-256과 연결된 `<sha256>.rollback` 파일에 이전 바이너리의 SHA-256, 줄바꿈, 원본 바이트를 보관한다. 같은 바이트를 재설치해도 이전 복구 기록을 유지한다. 다음 업데이트나 롤백 준비 시 현재 복구 기록을 보존하고 이전에 중단된 작업의 임시 파일과 만료된 복구 파일을 정리한다.
- 새 파일과 이전 바이너리 사본을 먼저 동기화한 후 같은 파일시스템에서 이름을 교체한다. 교체 전 실패하면 기존 실행 파일을 유지한다. 교체 후 디렉터리 동기화 또는 정리 실패가 보고되면 현재 버전을 확인하고 복구 파일을 보존한다. 복구 기록이 없거나 손상되면 신뢰한 배포본을 다시 설치한다.
- Windows에서 실행 파일 잠금이나 접근 제어로 교체가 실패할 수 있다. 기존 파일을 먼저 삭제하지 않는다. 모든 프로세스를 중지한 후 신뢰하는 외부 설치 도구로 교체한다. Windows의 디렉터리 접근 권한은 운영체제 ACL로 관리한다.

## Operator guide

Run as the installation owner in a trusted writable directory. Allow space for a staged binary and a copy of the current executable. Stop every Hub sharing this installation. Reconcile any unresolved worker attempts first. Check the release notes for data compatibility and create a private backup before upgrading. Follow the first command block above with a new backup path.

For `install.sh` installations, updates, rollbacks and `uninstall --yes` refuse to replace or remove the executable while a Hub in another home is using it. The other Hub keeps running. CatDori attempts to restart any Hub it stopped for the failed operation. Run `catdori --home "$OTHER_HOME" stop` for each other home before retrying. Check manually for portable copies and older Hubs that lack this lock.

Use plain `catdori update` for the latest public stable release. To pin a published `vX.Y.Z` or `vX.Y.Z-rc.N` tag, use `--release`. An optional `--sha256` pins a trusted digest obtained independently. Offline or private installations can use `--file` with a mandatory 64-digit hexadecimal SHA-256. Supply a raw native Go executable. Archives, symbolic links and a simultaneous tag selection are unsupported.

- `catdori update --restart` downloads and checks the candidate before stopping the instance. Identical bytes return `"changed": false` in JSON and leave the service running. CatDori verifies the staged file again before replacement and attempts to restore the previous executable if startup fails. Check `catdori version`, `catdori health` and `catdori logs` after a failure.
- On Linux, `catdori setup --yes --auto-update` registers an opt-in weekly systemd user timer. After up to two hours of randomized delay, it runs `update --restart` only if `catdori.service` is active. Inspect it with `systemctl --user status catdori-update.timer`. Disable it with `systemctl --user disable --now catdori-update.timer`. Use manual updates when downtime or version pinning matters.
- Use the rollback commands above for one offline restoration, or `catdori rollback --restart` to manage the service as well. Rollback changes only the executable. SQLite, settings, sessions and project repositories remain unchanged. If the older version is incompatible with current data, keep the service stopped while reviewing the backup. A separate data restore requires reconciling jobs and external effects before resuming automation.

### Integrity and recovery

Release discovery uses the public GitHub API for `happyaspic-byte/CatDori`. It rejects drafts and invalid tags, and excludes release candidates from `latest`. Downloads use fixed release paths for `catdori-GOOS-GOARCH` (with `.exe` on Windows) and `SHA256SUMS`. Only HTTPS and approved GitHub asset hosts are allowed. The updater sends no saved GitHub credentials. API limits, private or unpublished releases and invalid metadata stop the update.

Both assets must match their GitHub sizes and SHA-256 digests. The binary must match the GNU checksum record and any operator pin. Metadata and the checksum list are each limited to 1 MiB. The executable is limited to 512 MiB. Go build information must identify the CatDori command and the current OS and architecture. Validation never runs the candidate. This relies on trust in GitHub and the publisher. Checksums published in the same release cannot independently authenticate the publisher or its source code.

The private sibling directory `.<executable>.updates/` holds locks and recovery state. The `lock` file serializes maintenance commands. The `running` lock prevents replacement or removal while a Hub uses the installation. Locks are released when the process exits, even if these files remain. Keep directory mode 0700 and recovery mode 0600 on Linux. The file `<current-sha256>.rollback` contains the previous digest, a newline and the previous executable bytes. Reinstalling identical bytes preserves this record. Preparing the next update or rollback cleans up abandoned staging files and expired recovery records while retaining the active one.

The updater syncs staged files before a same-filesystem replacement. Pre-replacement failures leave the installed binary in place. If directory sync or cleanup fails after replacement, verify the installed version and preserve recovery files. Reinstall from a trusted distribution if the record is absent or corrupt. Windows file locks or ACLs can deny replacement of an executing file. In that case, stop all processes and install externally without first deleting the current executable. Secure the directory with Windows ACLs.
