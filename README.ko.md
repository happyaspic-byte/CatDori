# CatDori

[English](README.md) · [Ubuntu 설치와 운영](docs/operations/README.ko.md) · [릴리스](https://github.com/happyaspic-byte/CatDori/releases) · [검증 기록](docs/testing/results.ko.md) · [한국어 TOON](CatDori-v1.0.0-summary.ko.toon)

CatDori는 한 대의 허브에서 로컬·SSH 워커의 코딩 작업을 관리합니다.
Go 실행 파일 하나에 CLI, React 대시보드, REST API, WebSocket과 SQLite WAL
작업 저장소가 들어 있습니다. 에이전트 실행은 [OMP](https://github.com/can1357/oh-my-pi)가
담당하며 기존 제공자와 모델, 역할, 도구, 세션 설정을 사용합니다.
[Superkit](https://github.com/dbc-hbin/omp-superkit)은 선택 사항입니다.

예를 들어 두 에이전트가 병렬로 조사한 결과를 한 작성자에게 전달하고,
별도 Git 워크트리에서 변경한 커밋을 테스트한 뒤 독립 세션에서 검수할 수 있습니다.
PR 생성과 자동 병합은 각각 설정해야 합니다. 워커와 연결이 끊기면
원래 작업의 실행 결과를 확인할 때까지 같은 작업을 다른 워커에 보내지 않습니다.
끝난 작업은 칸반이나 작업 상세에서 보관할 수 있습니다. 보관한 작업은 기본
목록에서 숨겨지지만 검증 근거, 사용량, 리뷰 기록은 그대로 남습니다.
저장소 감시(`catdori watch`)는 등록한 GitHub 저장소의 열린 PR과 이슈를 주기적으로
확인해 개정마다 한 번만 기록하고 읽기 전용 `review`·`analysis` 작업(또는 `act`
모드의 수정 작업)으로 분류합니다. `observe` 모드는 GitHub에 쓰지 않으며, 병합은
프로젝트의 **병합 권한 (Auto-merge)** 스위치와 기존 검증 게이트를 모두 통과해야만
일어납니다.

## Ubuntu에서 시작하기

[설치 가이드](docs/operations/README.ko.md#설치)에서 공개 릴리스 또는
오프라인 설치 방법을 선택하세요. 전용 일반 계정과 로컬 디스크를 사용합니다.
공식 배포본의 `install.sh`, `SHA256SUMS`와 해당 CPU용 실행 파일을
내려받았다면 스크립트와 배포 출처를 확인한 뒤 같은 디렉터리에서 실행합니다.

```bash
awk '$2 == "install.sh" {print $1 "  install.sh"}' SHA256SUMS | sha256sum --check --strict -
bash ./install.sh --from-dir "$PWD"
export PATH="$HOME/.local/bin:$PATH"
omp --version
```

기존 OMP가 있으면 유지합니다. OMP가 없으면 설치기가 공식 19.7.0 실행 파일을
내려받아 검증합니다. 네트워크를 사용할 수 없으면 `--no-omp`를 추가하고 워커에
OMP를 별도 설치하세요. 배포한 실행 파일에는 Go나 Node.js 개발 환경이 필요하지
않습니다. Git과 해당 프로젝트의 빌드 도구는 워커에 설치하세요.

신뢰하는 디렉터리에서 `omp`를 실행해 `/login` 또는 `/model`로 사용할 모델을
준비하고 종료합니다. 메신저 연결은 프로젝트를 등록한 뒤 진행해도 됩니다.

```sh
catdori setup
catdori start
catdori health
catdori doctor
catdori dashboard
```

표시된 주소에 접속해 안내된 비공개 토큰 파일의 내용으로 로그인합니다.
기본 주소는 `http://127.0.0.1:7737/`, 토큰 파일은 `~/.catdori/admin.token`입니다.
원격 접속에는 개인 SSH 터널이나 TLS 프록시를 이용하세요. 토큰과 OMP 설정,
백업 파일을 작업 디렉터리나 채팅에 넣지 마세요.

## 첫 작업 실행하기

사용할 모델의 과금과 예산을 먼저 확인하세요. 허브 데이터 경로 밖에 있는
신뢰하는 Git 프로젝트 루트에서 실행합니다. 아래 예제는 `jq`로 ID를 가져옵니다.

```sh
project=$(catdori project add demo "$PWD" --worktree --json | jq -er .id)
catdori model list
catdori task create --project "$project" --kind question "이 저장소의 테스트 실행 방법을 찾아줘."
catdori task list
catdori session list
catdori usage --json
```

수정 작업에 검증 명령을 지정하려면 프로젝트 등록 시 각 인수를
`--test-arg`로 전달하세요. 예를 들어 `make check`가 실제로 빌드와 테스트를
수행하는 프로젝트에는 `--test-arg make --test-arg check`를 추가합니다.
테스트와 리뷰가 같은 커밋을 확인했는지는 `catdori task evidence 작업ID`에서
확인할 수 있습니다. 자동 병합 정책을 켜기 전에 [Git 운영 절차](docs/operations/git.md)를 확인하세요.

`catdori task inspect 작업ID`로 로컬 작업 폴더와 커밋, 테스트, 리뷰 상태를
확인하세요. 큰 텍스트 변경은 부분별 검토 후 종합 리뷰를 진행합니다.
이전 버전의 96 KiB 제한에 걸렸다면 [기존 리뷰를 이어서 실행](docs/releases/v1.2.0.md)할 수 있습니다.

## 운영 문서

| 작업 | 문서 |
| --- | --- |
| 계정, 설정, 예산과 장애 대응 | [한국어 운영 가이드](docs/operations/README.ko.md) |
| OMP 프로필, 9router-go, MCP와 워크플로 | [OMP](docs/operations/omp.md) · [작업 배정](docs/operations/routing.md) |
| 워커 추가와 재연결 | [SSH 워커](docs/operations/workers.md) |
| 메인 대화, 작업 스레드, 승인과 결과물 | [Discord·Telegram·Slack](docs/operations/messaging.md) |
| 작업 보드, 세션, 사용량과 해결 기록 | [대시보드](docs/operations/dashboard.md) |
| GitHub 검증, 병합 권한과 저장소 감시 | [Git과 GitHub 운영](docs/operations/git.md) |
| 서비스 등록과 자동 시작 | [systemd](docs/operations/systemd.md) |
| 데이터 및 실행 파일 복구 | [백업·복원](docs/operations/backup.md) · [업데이트·롤백](docs/operations/update.md) |
| 개발과 검증 | [빌드](docs/development/README.md) · [API](docs/api/README.md) · [테스트](docs/testing/README.md) |
| 설계와 근거 | [구조](ARCHITECTURE.md) · [참고 프로젝트 비교](docs/analysis/README.md) · [라이선스 고지](THIRD_PARTY_NOTICES.md) |

운영 권한을 가진 사용자는 실제 프로그램을 실행할 수 있습니다. 저장소, 확장과 테스트
명령을 검토하고 신뢰 범위가 다른 팀에는 독립 계정과 허브를 할당하세요.
비용이 확인되지 않은 사용량도 청구될 수 있으므로 제공자 측 한도도 설정하세요.
명령별 도움말은 `--help`로 볼 수 있으며 자동화용 결과에는 `--json`을 사용합니다.
