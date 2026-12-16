# 백업과 복원 · Backup and restore

## 한국어

**백업은 자격 증명을 포함하는 비공개 ZIP 파일이다.** 관리자 토큰, 메신저 설정, 프로젝트와 대화 기록 등이 들어 있다. 파일을 암호화된 저장소에 보관하고 전달 시에도 암호화한다. 자체 암호화와 전자 서명은 제공하지 않는다. SHA-256은 전송·보관 중 손상을 확인한다. 출처를 신뢰할 수 있는 보관본만 복원한다.

### 백업 범위

| 포함 | 별도 보존 |
|---|---|
| `hub.db`의 일관된 SQLite 스냅숏, `config.json`, `admin.token`, 형식과 SHA-256을 기록한 `manifest.json` | 프로젝트 파일과 Git 작업 트리, SSH 설정, OMP 프로필·세션, 워커 실행 영수증과 작업 디렉터리, 별도 발급한 사용자 토큰 파일, 실행 바이너리와 서비스 설정 |

워커 상태는 로컬 워커를 포함해 각 워커에 남는다. 추가 사용자 토큰의 해시는 설정에 복원되지만 발급 당시의 토큰 파일은 별도 보관해야 한다. 백업 이후 폐기한 사용자 권한이나 이전 자격 증명이 복구될 수 있으므로 활성화 전에 점검한다.

### 백업 만들기

활성 실행 시도가 없는 시점에 백업한다. 실행 중인 허브에서도 SQLite `VACUUM INTO`로 커밋된 WAL 내역이 반영된 시점 사본을 만들 수 있다. 스냅숏에 활성 실행 기록이 있으면 거부한다. 진행 중인 작업을 종료하거나 격리된 워커가 복귀해 상태가 확인될 때까지 기다린다. 허브를 중지해도 워커 작업은 계속될 수 있다.

```sh
umask 077
mkdir -p "$HOME/catdori-backups"
cd "$HOME/catdori-backups"
catdori backup before-update.zip
sha256sum --check before-update.zip.sha256
```

ZIP과 인접한 `.sha256` 파일을 함께 보존한다. Unix에서는 두 파일 모두 0600, 데이터 디렉터리는 0700을 유지한다. Windows에서는 저장 폴더 접근을 운영자 계정으로 제한한다. 백업은 기존 경로를 덮어쓰지 않는다. 하드 링크를 지원하는 로컬 파일 시스템을 사용한다. 복원 허용 크기는 압축 전 DB 8 GiB, 설정 4 MiB, 토큰 4 KiB다. DB 원본 외에 스냅숏과 압축본을 만들 여유 공간을 확보한다.

### 복원 후 검토

1. 기존 환경도 별도 이름으로 먼저 백업한다. 실행 중인 작업이 없고 모든 워커의 상태가 확인됐을 때 허브를 중지한다. 아래 명령은 현재 데이터 디렉터리의 설정과 허브 상태를 교체한다. 별도 디렉터리에 복원할 때는 `--home`을 각 명령에 동일하게 지정하고 기존 인스턴스와 같은 포트를 사용하지 않는다.
2. 파일 두 개를 같은 경로에 놓고 복원한다. 복원 과정은 체크섬, ZIP 항목 및 크기, 관리자의 토큰과 설정 일치 여부, DB 형식·무결성, 복원 대상과 원본의 실행 기록을 검사한다.
3. 첫 실행의 `health`는 `restore_review`를 반환한다. 상태 조회는 허용하고 자동 배치, 스케줄, 봇 처리와 API 변경은 보류한다. 대시보드에서 복원된 대기열, 스케줄, PR 상태와 사용자 목록을 검토한다.

```sh
catdori stop
catdori restore before-update.zip --yes
catdori start
catdori health
catdori task list
catdori worker list
catdori dashboard
```

**이전 백업에는 백업 시점 이후 처리한 업무와 중복 방지 기록이 없다.** 실제 워커의 실행·종료 기록, OMP 세션, Git 커밋과 열린 PR, 채팅 명령, 변경된 설정을 대조한다. 미처리로 보이는 스케줄과 메시지가 다시 실행될 위험이 있다. 불일치가 있으면 활성화하지 말고 더 최신 보관본이나 별도 보존한 원본으로 돌아간다. 확실히 확인한 경우에만 다음 명령을 실행한다.

```sh
catdori stop
catdori restore --activate --yes
catdori start
catdori health
```

복원 중 비정상 종료되면 데이터 디렉터리의 `.restore-in-progress`가 기동을 막는다. 이 디렉터리를 삭제하지 않는다. 중지 상태에서 동일한 `catdori restore before-update.zip --yes`를 다시 실행한다. 새 압축 파일을 읽기 전에 이전 파일로 되돌린다. 복원 도중 다른 프로그램이 파일을 바꾸었거나 롤백 자료가 손상된 경우 자동 복구를 멈춘다. 해당 디렉터리 전체를 따로 보존하고 새 비공개 경로에서 정상 보관본을 검증한다.

## English runbook

Treat the ZIP as a **plaintext secret**. Keep it on encrypted storage and protect its transport. The adjacent `.sha256` and the entry digests detect corruption. They cannot authenticate a maliciously replaced archive. Restore only trusted backups. Use private permissions on both files (0600 on Unix) and the home directory (0700, or restrictive Windows ACLs).

- The first shell block creates a named snapshot without replacing existing files. Use a local filesystem supporting hard links and enough space for the database image and compressed copy. SQLite `VACUUM INTO` includes committed WAL frames while the hub runs. An active attempt in the snapshot prevents backup. Stopping the hub alone may leave a worker running.
- The ZIP contains `hub.db`, `config.json`, `admin.token` and a versioned manifest with per-entry hashes. Limits before compression are 8 GiB for SQLite, 4 MiB for configuration and 4 KiB for the token. Preserve repositories, worktrees, SSH files, OMP profiles and sessions, local and remote worker receipts, issued non-admin token files, service definitions and executables separately.
- Before the second shell block, save the current installation under a different backup name, reconcile workers and stop the hub. Restore requires the ZIP and its adjacent checksum, and no active dispatch in either database. Restoration checks entry paths and hashes, administrator identity, SQLite schema and integrity. It replaces only the managed hub files and clears stale SQLite sidecars. For a different destination, use the same `--home` on every command and avoid a conflicting listen port.
- Expect `restore_review` from health after the first start. Dispatch, schedules, bots and mutation APIs remain paused. Compare the read-only dashboard with actual worker state, Git commits and PRs, OMP sessions, schedules, prior chat commands and access grants. An older snapshot has **lost all deduplication state after its creation** and can re-enable revoked users. If reconciliation is uncertain, stay paused and choose a newer snapshot. Run the last block only after reviewing all possible repeat actions.
- An interrupted install leaves `.restore-in-progress`. Keep it intact and rerun the restore offline. The previous installation is recovered before reading the supplied archive. If the journal is damaged or files changed unexpectedly, preserve the entire home and recover a trusted snapshot into a separate private directory.
