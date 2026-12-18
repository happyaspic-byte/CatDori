# Ubuntu에서 CatDori 설치와 운영

허브 한 대로 시작합니다. 허브에는 CLI, 대시보드, SQLite와 로컬 워커가 들어 있습니다. 모델 호출은 작업이 배정된 워커의 OMP가 담당합니다. SSH 워커와 메신저는 첫 작업을 확인한 뒤 추가할 수 있습니다.

| 목적 | 바로 가기 |
| --- | --- |
| 처음 설치 | [설치](#설치) → [OMP 준비](#omp-준비) → [첫 실행](#첫-실행) → [첫 작업](#첫-작업) |
| 서버에 상시 배치 | [서비스와 계정](#서비스와-계정) · [SSH 워커](#ssh-워커) · [메신저](#메신저) |
| 운영 중 점검 | [작업 제어와 비용](#작업-제어와-비용) · [백업과 변경 관리](#백업과-변경-관리) · [장애 대응](#장애-대응) |

## 설치

Ubuntu amd64 또는 arm64의 **전용 일반 사용자**로 Bash를 실행하세요. 설치된 바이너리를 쓰는 데 Go나 Node.js는 필요하지 않습니다. 온라인 설치에는 CA 인증서와 `curl`, 아래 예제에는 `sha256sum`, `awk`, `jq`를 사용합니다. 필요하면 시스템 관리자가 `apt-get install ca-certificates curl coreutils gawk jq git openssh-client`로 준비할 수 있습니다. `install.sh`와 `catdori`는 `sudo` 없이 실행하세요.

SQLite WAL, 파일 잠금과 하드 링크를 지원하는 로컬 디스크를 사용합니다. 허브 데이터, OMP 프로필과 프로젝트 디렉터리를 분리하세요. **로컬 워커의 도구와 테스트는 허브 사용자 권한으로 실행됩니다.** 워크트리를 사용해도 이 계정이 읽을 수 있는 비밀 파일에 접근할 수 있습니다. 신뢰 범위가 다르면 별도 사용자나 VM에 워커를 두세요.

### 공개 릴리스로 설치

[공식 Releases](https://github.com/happyaspic-byte/CatDori/releases)에서 실제 게시된 정식 태그와 자산을 확인하세요. 게시 전이거나 비공개 배포라면 다음 절의 로컬 배포본을 사용합니다. 두 방법 중 하나만 실행하세요.

다음 명령은 지정한 태그에서 설치 스크립트와 체크섬을 먼저 받습니다. 같은 배포본의 체크섬은 손상을 확인합니다. 게시자와 배포 경로도 신뢰할 수 있어야 합니다. 별도 신뢰 경로에서 확인한 소문자 SHA-256이 있으면 실행 전 `INSTALL_SHA256`에 스크립트 해시를, `BINARY_SHA256`에 해당 아키텍처의 **CatDori 바이너리** 해시를 지정하세요.

```bash
(
  set -euo pipefail
  umask 077
  read -r -p '릴리스 태그(vX.Y.Z) ' tag
  [[ $tag =~ ^v[0-9]+\.[0-9]+\.[0-9]+$ ]]
  cd "$(mktemp -d)"
  base="https://github.com/happyaspic-byte/CatDori/releases/download/$tag"
  for name in install.sh SHA256SUMS; do
    curl --proto '=https' --proto-redir '=https' -fsSL "$base/$name" -o "$name"
  done
  awk '$2 == "install.sh" {print $1 "  install.sh"}' SHA256SUMS | sha256sum --check --strict -
  if [[ -n ${INSTALL_SHA256:-} ]]; then
    printf '%s  install.sh\n' "$INSTALL_SHA256" | sha256sum --check --strict -
  fi
  args=(--version "$tag")
  if [[ -n ${BINARY_SHA256:-} ]]; then args+=(--sha256 "$BINARY_SHA256"); fi
  bash ./install.sh "${args[@]}"
)
```

설치기는 OS와 CPU에 맞는 파일의 해시와 버전을 확인합니다. 기본 위치는 `~/.local/bin/catdori`입니다. 기존 설치는 덮어쓰지 않습니다. `omp`가 PATH와 설치 대상 디렉터리에 없으면 공식 OMP 19.7.0 단독 실행 파일을 별도로 받아 고정된 체크섬 목록과 대조합니다. 원격 전용 허브 등에서 생략하려면 `args`에 `--no-omp`를 추가하세요.

### 오프라인 설치

신뢰하는 배포자가 제공한 **같은 빌드**의 `install.sh`, `SHA256SUMS`와 `catdori-linux-amd64` 또는 `catdori-linux-arm64`를 전용 디렉터리에 복사하고 그 디렉터리에서 실행합니다. `dpkg --print-architecture`로 Ubuntu 아키텍처를 확인할 수 있습니다. 압축을 풀 필요가 없습니다. 소스에서 직접 패키징하는 경우 검토한 체크아웃에서 `make package`로 생성한 `dist/`를 사용합니다. 기본 빌드 버전은 `dev`입니다.

```bash
(
  set -euo pipefail
  awk '$2 == "install.sh" {print $1 "  install.sh"}' SHA256SUMS | sha256sum --check --strict -
  bash ./install.sh --from-dir . --no-omp
)
```

`--from-dir`은 CatDori 파일의 출처만 지정합니다. 외부 다운로드 없이 설치하려면 `--no-omp`도 지정하세요. 위 명령에도 별도 검증한 바이너리 해시를 `--sha256 "$BINARY_SHA256"`로 추가할 수 있습니다. 로컬에서 작업을 실행하려면 OMP와 모델 접근 수단을 별도로 준비합니다.

두 설치 방법 모두 성공 후 아래 명령으로 확인합니다. 새 로그인에서도 같은 PATH를 사용하도록 계정 설정을 확인하세요.

```bash
export PATH="$HOME/.local/bin:$PATH"
command -v catdori
catdori version
```

## OMP 준비

작업을 실행할 **각 워커 계정**에서 신뢰하는 디렉터리로 이동한 뒤 `omp --version`, `omp models`를 확인합니다. `omp`를 열고 외부 제공자는 `/login`으로 인증하세요. 로컬 모델은 `/model`에서 고르고 필요한 MCP 인증까지 마칩니다. 이미 쓰는 프로필에 기본 모델이 있으면 그대로 사용할 수 있습니다.

- 기준 버전은 OMP 19.7.0입니다. 19.x 중 19.7.0 이상에서 버전 검사를 통과해도 실제 RPC v2 연결을 확인해야 합니다. 단독 실행 파일에는 런타임이 포함됩니다. npm 설치는 비대화형 PATH에도 Bun이 필요합니다.
- 기본 프로필은 보통 `~/.omp/agent`입니다. `PI_CODING_AGENT_DIR` 또는 이름 있는 프로필을 사용하면 서비스 계정에서도 동일한 설정을 선택해야 합니다. `CATDORI_HOME`은 허브 데이터 경로만 바꿉니다.
- 제공자, 모델, 역할, MCP, 스킬과 확장은 OMP에서 관리합니다. 9router-go 등 호환 게이트웨이의 `models.yml` 예시와 npm 설치법은 [OMP 가이드](omp.md)를 참고하세요. 허브의 봇·GitHub 토큰과 모델 제공자 키를 구분하세요.
- Superkit은 선택 사항입니다. 검증한 전체 패키지 디렉터리를 설정 마법사에서 지정하거나 OMP 프로필에 한 번 등록합니다. 대시보드 **설정**에서도 Superkit을 켜세요. `catdori doctor`의 `superkit`은 로컬 탐지 결과이고 `catdori workflows`의 `available`은 허브 정책과 워커 기능을 반영합니다. 실제 실행 증거는 해당 작업의 **에이전트**에서 확인합니다.

## 첫 실행

첫 줄의 마법사를 마친 뒤 나머지 명령을 차례로 실행하세요. 중간에 오류가 나면 다음 단계로 넘어가기 전에 [장애 대응](#장애-대응)을 확인하세요.

```bash
catdori setup
catdori start
catdori health
catdori dashboard
```

1. 대화형 터미널에서 `setup`을 실행합니다. 기본 `omp`를 쓰려면 첫 질문에서 Enter를 누르세요. Superkit과 봇, GitHub는 나중에 연결해도 됩니다. 봇에는 프로젝트 ID가 필요하므로 처음에는 건너뛰세요. 비표시 입력란에만 토큰을 입력합니다.
2. `start`는 백그라운드에서 허브를 시작합니다. `health`의 `status`가 `ok`인지 확인하세요. `restore_review`이면 [복원 검토](backup.md)가 남아 있습니다. `health`가 정상이어도 모델, 봇, SSH 인증은 별도 확인이 필요합니다.
3. `dashboard`가 출력한 URL을 열고 안내된 비공개 파일의 **내용**으로 로그인합니다. 기본 주소는 `http://127.0.0.1:7737/`입니다. 원격 허브라면 개인 PC에서 `ssh -N -L 127.0.0.1:17737:127.0.0.1:7737 사용자@허브주소`로 터널을 열고 `http://127.0.0.1:17737/`에 접속하세요. 토큰을 URL에 넣지 마세요. [대시보드 사용법](dashboard.md)

```bash
catdori status
catdori worker list
catdori doctor
catdori model list
catdori workflows
```

로컬 실행 시 `doctor`의 `protocol`이 `2`이고 `models`가 1 이상인지, `worker status local`에서 `online`이고 `error`가 비었는지 확인합니다. 첫 탐색이 끝나기 전에는 `unknown`일 수 있습니다. 원격 전용 허브는 로컬 OMP가 없으면 `doctor`가 실패할 수 있습니다. 이때는 [SSH 워커](#ssh-워커)의 상태와 모델 목록으로 확인하세요.

`catdori init`은 데이터 경로와 관리자 자격 증명만 초기화합니다. `setup`에 초기화가 포함됩니다. 마법사 없이 설정하려면 허브를 중지하고 `catdori setup --yes --listen 127.0.0.1:7738 --omp "$(command -v omp)"`처럼 지정하세요. `--json`을 쓰거나 입력이 터미널이 아니어도 마법사를 건너뜁니다. 이미 설정한 항목은 명시적으로 변경할 때까지 유지됩니다.

## 첫 작업

아래는 `$HOME/src/app`에 이미 있는 Go 프로젝트 예시입니다. 실제 경로와 브랜치, 테스트 명령으로 바꿔 같은 Bash 세션에서 실행하세요. Git 2.34 이상, 커밋이 있는 SHA-1 저장소 루트, 워커의 Git 작성자 설정과 프로젝트 도구가 필요합니다. 이미 등록한 프로젝트라면 추가 명령을 건너뛰고 `catdori project list`에서 확인한 ID를 `PROJECT_ID`에 지정하세요.

```bash
APP="$HOME/src/app"
git -C "$APP" status --short
git -C "$APP" rev-parse --verify 'main^{commit}'
```

기준 커밋과 저장소 훅, 테스트 스크립트, `.gitignore`를 검토하세요. 빌드나 테스트로 추적 파일이 바뀌거나 미추적 파일이 생기면 검증이 실패할 수 있습니다. `--test-arg`에는 실행 파일과 각 인수를 따로 지정합니다.

```bash
PROJECT_ID=$(catdori project add app "$APP" --worktree --base main \
  --test-arg go --test-arg test --test-arg ./... --json | jq -er '.id')
catdori project list
```

### 읽기 전용 질문

아래부터 실제 모델 호출로 요금이 발생할 수 있습니다. **설정**에서 예산을 먼저 검토하세요. 프로젝트별 첫 질문에 고유한 요청 ID를 사용합니다. 응답이 유실되면 같은 계정으로 같은 ID와 본문을 다시 보내 기존 작업을 조회할 수 있습니다. 새로운 요청에는 다른 ID를 쓰세요.

```bash
TASK_ID=$(catdori task create --project "$PROJECT_ID" --kind question --workflow none \
  --request-id "intro-$PROJECT_ID" --json 'README를 읽고 이 프로젝트의 목적을 한 문장으로 알려 줘.' | jq -er '.id')
catdori task status "$TASK_ID"
SESSION_ID=$(catdori session list --json | jq -er --arg t "$TASK_ID" '.[] | select(.task_id == $t) | .id')
catdori session inspect "$SESSION_ID"
catdori session messages "$SESSION_ID"
catdori usage
```

생성 명령은 즉시 작업 ID를 반환합니다. `task status`를 다시 조회해 `status`가 `completed`이고 `result`에 답이 있는지 확인하세요. `question`은 한 세션에서 `read`, `grep`, `glob`만 사용합니다. 여러 세션인 작업은 `catdori session list`에서 역할에 맞는 ID를 선택하세요. 읽기 전용 분석에는 `--kind analysis --workflow none`을 사용합니다.

### 변경과 독립 검수

다음 예시는 첫 질문이 성공한 뒤 **실제 변경과 커밋**을 만듭니다. `--worktree`를 켜면 작업별 `catdori/<작업 ID>` 브랜치에서 무시되지 않은 변경을 커밋합니다. 끄면 원래 디렉터리를 직접 수정할 수 있습니다. 위 등록 예시는 자동 PR과 자동 병합이 모두 꺼져 있습니다.

```bash
EDIT_ID=$(catdori task create --project "$PROJECT_ID" --kind edit --workflow none \
  --depends "$TASK_ID" --request-id "doc-$TASK_ID" --retries 0 --json \
  'README에 현재 코드에 맞는 테스트 실행 방법을 한 단락 추가해 줘.' | jq -er '.id')
catdori task status "$EDIT_ID"
catdori approval list
catdori task evidence "$EDIT_ID"
```

- **프로젝트 → 수정**에서 [Persistent 모드와 도구 실행 자동 승인](dashboard.md#persistent-모드와-도구-실행-자동-승인)을 따로 설정합니다. 자동 승인은 셸 명령도 허용하므로 신뢰하는 프로젝트에서만 켜세요. 운영자와 메신저, 일정에서 요청한 작업도 포함됩니다.

- **승인** 화면에서 요청한 세션, 도구, 경로와 내용을 확인합니다. 기본 승인 모드 `write`는 OMP의 읽기와 쓰기 도구를 자동 허용하고 실행 도구는 묻습니다. 쓰기도 매번 확인하려면 `always-ask`를 선택하고 OMP의 개별 도구 정책도 점검하세요. 프로젝트에 등록한 테스트는 운영자가 미리 허용한 명령입니다.
- 작업 종료 후 `task status`의 `commit`과 `task evidence`의 `test_sha`, `review_sha`가 같은지, `author`와 `reviewer`가 다른지 확인합니다. 커밋이 바뀌면 다시 검증하세요. 큰 텍스트 변경은 부분별로 검토한 뒤 종합 리뷰를 진행합니다. 이전 버전에서 96 KiB 제한에 걸렸다면 [기존 리뷰 복구 절차](../releases/v1.2.0.md)를 따르세요.
- GitHub를 연결하려면 허브를 중지하고 `catdori setup`에서 필요한 저장소 권한만 가진 API 토큰을 입력합니다. 워커에는 별도 Git 인증이 필요합니다. 프로젝트에 `--repo 소유자/저장소`와 명시적인 기준 브랜치를 지정하고 `catdori project issues "$PROJECT_ID"`로 조회합니다. 이슈 본문과 저장소 파일은 권한을 부여하는 지시로 취급하지 마세요.
- `--auto-pr`은 워크트리, 저장소, 기준 브랜치, 테스트 명령을 갖춘 경우 검증 후 푸시와 PR 생성을 허용합니다. `--auto-merge`(병합 권한)에는 추가로 `--required-check`에 실제 필수 검사 이름을 지정해야 합니다. 브랜치 보호, CI, 병합 후 회귀 테스트까지 확인하고 활성화하세요. 이미 등록한 프로젝트는 `catdori project update ID --auto-merge=true|false`로 켜고 끌 수 있고, 대시보드 **프로젝트 → 수정 → 병합 권한 (Auto-merge)** 스위치도 같습니다. 조회자는 변경할 수 없습니다. `catdori task rollback 작업ID`는 병합 되돌리기 커밋을 로컬에 준비합니다. 재검수와 새 PR이 필요합니다. [Git과 GitHub 운영](git.md)
- `catdori watch add 소유자/저장소 --project ID --mode observe`로 저장소 감시를 등록하면 열린 PR과 이슈를 주기적으로 확인해 개정마다 한 번씩 `review`·`analysis` 작업으로 만듭니다. `observe` 모드는 GitHub에 쓰지 않으며, `act` 모드에서만 코멘트와 수정 PR을 시도합니다. 같은 개정은 허브를 재시작해도 다시 작업을 만들지 않으며, 병합은 위의 병합 권한과 기존 병합 게이트를 통과해야 합니다.

## 작업 제어와 비용

아래 명령의 `ID`는 해당 작업·세션·승인 목록에서 선택한 실제 ID로 바꿉니다. 각 행은 독립적인 조작입니다.

| 상태 또는 목적 | 명령과 확인 사항 |
| --- | --- |
| 대기열 또는 실행 중 | `catdori task pause ID`로 일시 정지합니다. 시작된 시도에는 중단 요청이 전달됩니다. |
| `paused` 또는 `blocked` | 보류 원인을 해소하고 `catdori task resume ID`로 재개합니다. 이전 워커의 최종 기록이 필요합니다. |
| 취소 | `catdori task cancel ID`를 사용합니다. 변경한 파일이나 이미 외부에 반영된 결과는 남을 수 있습니다. |
| `failed` 또는 `canceled` | 실행 이력과 실제 결과를 대조한 뒤 `catdori task retry ID`로 재시도합니다. 프로젝트 정책이 바뀌면 새 작업이 필요합니다. |
| 진행 중 세션 | `catdori session state ID`로 갱신을 요청하고 `catdori session inspect ID`로 조회합니다. `catdori session send ID "진행 상황을 알려 줘"`로 추가 지시를 보낼 수 있습니다. 독립 검수에는 허용되지 않습니다. |
| 모델 변경 | `catdori model list`에서 해당 워커의 정확한 모델 ID를 골라 `catdori model set ID 제공자/모델 --thinking medium`으로 변경합니다. 지원 수준과 다음 요청에 적용된 값을 세션에서 확인하세요. |
| 승인 또는 질문 | 관리자만 `catdori approval approve ID`, `catdori approval reject ID`로 처리합니다. 단순 질문에는 `catdori approval approve ID "답변"`을 씁니다. 민감한 값을 넣지 마세요. |

작업 우선순위는 0–100 중 큰 수가 우선이며 기본값은 50입니다. `--depends`는 같은 프로젝트의 성공한 작업을 요구합니다. 일시적 장애의 자동 재시도는 `--retries`로 0–5회 중 선택하며 기본 1회입니다. 역할별 모델·추론 수준·대체 순서는 **설정**에서 선택합니다. [워크플로별 필수 도구와 배치 기준](routing.md)을 확인하세요.

**사용량 및 비용**에서 시도별 토큰과 비용을 확인합니다. UTC 일간·월간 예산은 허브 전체에 적용되고 0이면 제한이 없습니다. `--estimate`는 시도당 예상 USD입니다. 단가나 사용량을 모를 때는 `cost_known`을 확인하세요. 미확인 비용, 진행 중인 한 번의 호출과 제공자의 추가 요청 때문에 실제 청구액이 예산을 넘을 수 있습니다. 제공자 측 한도도 설정하세요.

## 서비스와 계정

기본 데이터 디렉터리는 `~/.catdori`입니다. 변경하려면 모든 명령에서 같은 `--home 절대경로` 또는 `CATDORI_HOME`을 사용하세요. Unix에서는 심볼릭 링크를 피하고 디렉터리는 0700, 설정과 토큰은 0600을 유지합니다.

| 파일 | 관리 방법 |
| --- | --- |
| `admin.token`, `user-*.token` | 관리자와 개별 사용자의 비밀 토큰입니다. 비공개로 전달하고 셸 명령 인수, 로그, 메신저에 값을 넣지 마세요. |
| `config.json` | 허브 사용자 토큰의 해시, 리스닝 주소, OMP 경로와 **평문 봇·GitHub 토큰**이 들어갈 수 있습니다. 허브 중지 후 변경합니다. |
| `hub.db`와 WAL, `worker/` | 작업, 대화, 실행 이력과 로컬 워커 상태입니다. 실행 중 DB 파일만 복사하거나 편집하지 마세요. |
| `control.json` | 실행 중인 허브의 로컬 CLI 제어용 포트와 TLS 인증서입니다. CLI는 이 파일로 연결을 확인합니다. |

사용자 관리는 허브를 중지한 상태에서 합니다. 다음 예시는 조회 계정을 하나 추가하고 실제 권한을 확인합니다. 마지막 결과의 `user.role`이 `viewer`인지 확인하세요. 토큰 파일 경로가 비어 있으면 CLI는 기본 관리자 토큰을 사용합니다.

```bash
catdori stop
VIEWER=$(catdori user add observer --role viewer --json | jq -er '.token_file')
catdori start
catdori --token-file "${VIEWER:?}" health
```

- `viewer`는 조회, `operator`는 작업·세션·일정 관리, `admin`은 프로젝트·워커·승인·허브 설정까지 관리합니다. 허브 권한은 모든 프로젝트에 걸쳐 적용됩니다. 조회자도 대화와 결과를 볼 수 있습니다.
- 사용자에게는 본인 토큰만 안전하게 전달하세요. 허브 데이터 디렉터리 접근을 공유하면 관리자 자격 증명까지 읽을 수 있습니다. 별도 사용자는 브라우저로 접속합니다. 브라우저 로그인은 12시간 유효하며 허브 재시작 시 다시 로그인해야 합니다.
- 권한 폐기 시 허브를 멈추고 `catdori user revoke observer`를 실행한 뒤 시작합니다. 기본 `admin`은 폐기할 수 없습니다. 발급한 파일 사본도 별도로 관리하세요.

### 자동 시작

일반 로그인 세션에서 사용자 systemd와 D-Bus가 동작하는지 확인합니다. 다음 예시는 이미 실행 중인 허브를 사용자 서비스로 전환합니다.

```bash
catdori stop
catdori setup --yes --systemd
catdori start
catdori health
systemctl --user status catdori.service
```

등록 당시 PATH를 사용하므로 신뢰하는 절대 경로만 넣으세요. 로그인 전 자동 시작에는 호스트의 사용자 관리자 지속 실행 정책이 필요합니다. 설치기는 이 정책을 변경하지 않습니다. systemd가 없으면 `catdori start` 또는 전경 실행용 `catdori serve`를 사용하세요. [서비스 등록과 로그 확인](systemd.md)

## SSH 워커

워커에 같은 버전의 CatDori, Git, OMP, 해당 프로필과 저장소, 테스트 도구를 먼저 준비합니다. 허브에 전용 SSH 키와 별칭을 등록하고 독립적으로 확인한 호스트 키를 고정합니다. 비대화형 SSH에서도 `catdori worker-agent`를 실행할 수 있어야 합니다. [SSH 설정과 강제 명령 예시](workers.md)를 따라 프로젝트 루트를 제한하세요.

아래는 `build-east` 별칭의 원격 서버에 `/srv/projects/app`이 있는 경우입니다. 허브에서 실행하세요. 원격 전용 프로젝트의 `app`은 워커 루트 아래 상대 경로입니다.

```bash
REMOTE_ID=$(catdori project add remote-app app --remote-only --worktree --base main \
  --test-arg go --test-arg test --test-arg ./... --json | jq -er '.id')
WORKER_ID=$(catdori worker add east build-east /srv/projects --project "${REMOTE_ID:?}" \
  --slots 2 --weight 1 --json | jq -er '.id')
catdori worker probe "$WORKER_ID"
catdori worker status "$WORKER_ID"
catdori model list
```

- `--project`를 생략하거나 허용 목록을 비우면 경로가 일치하는 모든 프로젝트를 허용합니다. `worker status`의 `projects`에 의도한 ID가 있는지 확인하세요. 같은 프로젝트를 로컬과 원격에서 함께 실행하려면 위 원격 전용 등록 대신 로컬 프로젝트 등록 시 `--path-on "$WORKER_ID=app"`으로 경로를 지정하고 워커의 허용 목록과 실제 체크아웃을 맞추세요.
- `probe`는 상태 갱신을 요청합니다. `status`의 `updated_at`, `error`, OMP 버전, 가용 메모리와 디스크를 확인하세요. SSH 워커는 기본 1슬롯, 가중치 1이며 로컬 워커는 기본 2슬롯입니다.
- 점검 전 `catdori worker drain "$WORKER_ID"`로 신규 배정을 중지하세요. 진행 중인 작업이 끝나고 최종 결과가 확인되면 `worker resume`으로 다시 열거나 `worker remove`로 등록을 해제합니다. 폐기할 때는 서버의 SSH 키도 철회하세요.

## 메신저

프로젝트를 먼저 만든 뒤 `catdori project list`에서 ID를 확인합니다. `catdori stop` → `catdori setup` → `catdori start` 순서로 연결합니다. 마법사에서 사용할 서비스에만 `y`로 답하고 비표시 토큰, 프로젝트 ID, 채널·대화 ID와 관리자 **사용자 ID**를 입력합니다. 기존 경로를 교체하면 그 프로젝트의 멤버 목록도 교체됩니다.

| 서비스 | 관리자 준비 |
| --- | --- |
| Discord | Message Content Intent를 켜고 비공개 `#catdori`, `#catdori-work`, `#catdori-ops`, `#catdori-alerts`를 만듭니다. 채널 이름 대신 실제 ID를 입력하고 필요한 스레드·파일 권한을 부여하세요. |
| Telegram | BotFather 봇과 대화를 시작합니다. 다른 웹훅·폴링을 중지하고 그룹은 음수 부호를 포함한 대화 ID를 씁니다. 포럼 주제에는 관리 권한이 필요합니다. |
| Slack | Socket Mode와 Interactivity를 켜고 앱 토큰과 봇 토큰을 각각 준비합니다. 필요한 방의 이벤트와 범위만 허용합니다. |

봇은 외부로 연결하므로 공개 웹훅 포트를 열 필요가 없습니다. 채널 멤버는 명령 권한이 없어도 결과를 볼 수 있습니다. 프로젝트별로 채널을 분리하고 사용자 허용 목록을 구분하세요. 허가한 본 채널에서 `!status`로 확인합니다. 일반 대화는 사용자별 메인 세션, `!task 요청 내용`은 독립 작업입니다. `catdori status`에 서비스명이 보이는 것만으로는 연결을 확인할 수 없습니다. [메신저 권한과 연결 진단](messaging.md)을 참고하세요.

## 백업과 변경 관리

**허브를 중지해도 워커는 계속 실행되고 요금이 발생할 수 있습니다.** 먼저 일정과 신규 요청을 멈추고 `catdori task list`, `catdori worker list`로 진행 중인 시도와 연결이 끊긴 워커를 확인하세요. 모든 실행 결과를 대조한 뒤 점검에 들어갑니다. 자동 업데이트를 쓰는 경우 점검 시간과 겹치지 않게 하세요.

### 백업

```bash
catdori stop
umask 077
mkdir -p "$HOME/catdori-backups"
cd "$HOME/catdori-backups"
ARCHIVE="hub-$(date -u +%Y%m%dT%H%M%SZ).zip"
catdori backup "$ARCHIVE"
sha256sum --check "$ARCHIVE.sha256"
```

ZIP과 인접한 `.sha256`을 암호화된 저장소에 함께 보관합니다. ZIP에는 허브 DB, 설정, 관리자 토큰이 **평문**으로 들어갑니다. 프로젝트, 작업 트리, OMP 프로필·세션, SSH 설정, 로컬·원격 워커 상태, 개별 사용자 토큰 파일과 서비스 설정은 별도로 보존하세요. 백업만 했다면 `catdori start`와 `catdori health`로 마칩니다.

### 복원

기존 상태를 다른 이름으로 백업한 뒤 복원할 ZIP이 있는 디렉터리로 이동하고 `ARCHIVE`에 해당 파일명을 지정하세요. 아래 명령은 **현재 허브의 DB와 설정, 관리자 토큰을 교체**합니다.

```bash
catdori stop
catdori restore "$ARCHIVE" --yes
catdori start
catdori health
catdori task list
catdori worker list
```

`restore_review` 동안에는 자동 배치, 일정, 봇과 API 변경이 보류됩니다. 백업 이후 발송, 실행, 병합, 권한 폐기 기록이 사라질 수 있습니다. 실제 워커 기록, Git·PR 상태, 대기열, 일정과 사용자 권한을 대조하세요. **중복 실행 위험을 해소한 뒤에만** 아래 명령으로 자동화를 재개합니다. [복원 검증과 중단 복구](backup.md)

```bash
catdori stop
catdori restore --activate --yes
catdori start
catdori health
```

### 업데이트, 롤백, 제거

- 릴리스 노트와 데이터 호환성을 확인하고 백업합니다. 허브를 멈춘 상태에서 `catdori update`로 최신 공개 정식 버전을 받거나 `catdori update --release "$RELEASE_TAG"`로 게시된 태그를 선택합니다. 오프라인에서는 `catdori update --file "$LOCAL_BINARY" --sha256 "$BINARY_SHA256"`로 신뢰하는 실행 파일과 별도 확인한 해시를 지정합니다. `catdori version`, `catdori start`, `catdori health`, `catdori status`로 검증하세요.
- 실행 중인 단일 허브는 `catdori update --restart`로 중지·교체·시작을 요청할 수 있습니다. 문제 발생 시 `catdori rollback --restart`로 직전 실행 파일을 복구합니다. DB와 설정은 그대로 남습니다. [업데이트와 롤백](update.md)
- 주간 자동 업데이트를 켜려면 허브 중지 후 `catdori setup --yes --auto-update`를 실행하고 `catdori start`로 시작합니다. 사용자 systemd 서비스도 함께 등록됩니다. `systemctl --user list-timers catdori-update.timer`로 확인하고 `systemctl --user disable --now catdori-update.timer`로 해제합니다. 고정 버전이나 정해진 중단 시간이 필요하면 수동으로 운영하세요.
- `install.sh`로 설치했다면 진행 중인 업데이트와 워커 시도가 끝난 뒤 `catdori uninstall --yes`로 관리 중인 서비스·타이머와 CatDori 실행 파일을 제거합니다. 데이터 디렉터리, 프로젝트, OMP와 자격 증명은 남습니다. 사용을 종료하면 외부 서비스에서도 토큰과 키를 폐기하세요.

## 장애 대응

```bash
catdori health --json | jq -e '.status == "ok"'
catdori status
catdori task list
catdori worker list
catdori approval list
catdori logs
```

| 증상 | 우선 확인할 사항 |
| --- | --- |
| 설치 파일 404, 체크섬 불일치 | 공개 여부, 정확한 태그, 아키텍처와 같은 배포본의 자산인지 확인합니다. 검증에 실패한 파일은 실행하지 마세요. |
| `local hub endpoint unavailable`, 시작 직후 종료 | 계정과 `--home`, 포트 중복, 데이터 권한을 확인합니다. 백그라운드 실행은 데이터 경로의 `service.log`, systemd는 `journalctl --user -u catdori.service -n 100 --no-pager`를 봅니다. 포트는 루프백 IP와 1~65535만 허용합니다. |
| `health`는 정상인데 모델이 없음 | 작업 계정으로 `omp models`와 기본 모델, PATH, Bun, 프로필을 확인합니다. `catdori doctor`의 `omp_error`, `worker_error`, `health_error`를 각각 살핍니다. 서비스 환경이 대화형 셸과 다르면 워커 결과도 확인하세요. |
| `blocked` 또는 `waiting` | `catdori task status ID`의 `reason`, 의존 작업, 미응답 승인, 워커 경로·허용 목록, 메모리·디스크·슬롯, 필수 도구와 예산을 봅니다. 긴 테스트의 경우 하트비트와 도구 실행 상태도 확인합니다. |
| 연결 단절, `worker receipt pending`, `lost` | 원래 워커의 호스트 키, 실행 기록과 세션을 보존하고 재연결합니다. Git 변경, 남은 프로세스와 외부 결과가 확인될 때까지 다른 워커로 복제하거나 재시도하지 마세요. |
| 같은 오류가 반복됨 | `catdori project lessons "$PROJECT_ID"`로 이력과 해결 기록을 조회합니다. 로그나 대화 내보내기에 민감한 내용이 남을 수 있으니 공유 전에 다시 검토하세요. |
| `restore_review` 또는 복원 중단 | 위 검토 절차를 따르세요. `.restore-in-progress`가 남으면 삭제하지 말고 [복원 가이드](backup.md)에 따라 허브 중지 상태에서 같은 복원을 재시도하세요. |

`catdori task create --help`처럼 각 명령에 `--help`를 붙여 세부 옵션을 확인합니다. 자동화에서는 `--json`의 결과와 종료 코드를 함께 보세요. `health`는 복원 검토 상태에서도 응답하므로 `status` 값까지 검사합니다. 명령의 `--timeout` 기본 30초는 HTTP 요청 제한입니다. 워커에 보낸 시도별 실행 제한은 허브 **설정**에서 관리하며 기본값은 6시간입니다.
