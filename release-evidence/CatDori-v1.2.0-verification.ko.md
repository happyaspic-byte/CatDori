# CatDori 1.2.0 검증 기록

[PR #7](https://github.com/happyaspic-byte/CatDori/pull/7)에서 v1.1.1의 리뷰 크기 제한과 대시보드의 작업 안내를 개선했습니다. 기준 커밋은 `4a52c17850506fdb3ed24ff8605e324ad44016aa`, 검토 커밋은 `edc59086a58b223742cc37f5990f4aa09f460156`입니다. 두 독립 검토에서 이전 세션의 모델 변경과 허브 한도 안내에 대한 수정 사항을 확인하고 승인했습니다. 검토 기록은 `Review-backend.ko.md`와 `Review-operations.ko.md`에 있습니다.

[PR 검사](https://github.com/happyaspic-byte/CatDori/actions/runs/50341228280)와 [병합 후 검사](https://github.com/happyaspic-byte/CatDori/actions/runs/50342848339)를 통과했습니다. 배포 대상인 main 병합 커밋 `f8d000dc039786427f575c81f8b67718769089bc`의 파일 트리가 검토 커밋과 일치합니다.

## 이전 버전에서 실패한 작업의 복구

임시 Git 저장소에 두 개의 텍스트 파일을 준비했습니다. 실제 OMP 19.7.0이 로컬 모의 모델의 응답을 받아 파일을 수정하고 CatDori가 별도 워크트리에 커밋했습니다.

1. 공개된 1.1.1 Linux amd64 실행 파일에서 모델 요청 세 건으로 작성 단계를 마쳤습니다. 96 KiB 제한 때문에 리뷰 요청은 시작되지 않았습니다.
2. 같은 허브 데이터로 1.2.0을 시작하고 재시도했습니다. 첫 부분은 승인하고 두 번째 부분은 반려했습니다. 이때 첫 부분의 승인은 남고 전체 커밋의 리뷰 승인은 비어 있었습니다.
3. 허브를 재시작한 후 다시 요청했습니다. 두 번째 부분과 마지막 종합 리뷰를 마쳤습니다. 각 시나리오에서 총 일곱 건의 모델 요청으로 작성 커밋을 그대로 승인했습니다. 원래 기본 브랜치에는 변경이 없었습니다.

저장소의 `TestCompiledLargeReview`는 테스트 명령이 있는 프로젝트에서 검증 기록과 로컬 워크트리 경로를 대조했습니다. 추가로 임시 Go 테스트 두 개를 빌드 시 연결했습니다. 이 경우는 테스트 명령을 생략하고 장기 자율 개발, orchestrate, Persistent, 도구 자동 승인, 모델 자동 선택을 사용했습니다. 허용한 네 ID 중 두 개를 모의 공급자에 등록했습니다. 테스트 기록은 비어 있었고 리뷰만 완료됐습니다.

추가 테스트 중 하나는 실제 배포본의 한국어 대시보드에 로그인해 두 번의 중단 지점에서 각각 **리뷰 재시도**를 눌렀습니다. 누를 때마다 요청이 한 번씩 전송됐고 완료 시 버튼이 사라졌습니다. 최종 이력에는 첫 부분 한 번, 두 번째 부분 두 번, 종합 리뷰 한 번이 기록됐습니다. 360px 너비에서도 가로 넘침이 없었습니다. 추가 테스트는 소스 트리 밖에서 실행했습니다.

루프백 OpenSSH를 사용하는 별도 테스트에서는 허브와 원래 SSH 워커를 함께 업그레이드했습니다. 첫 부분을 승인하고 두 번째 부분을 반려한 뒤 워커만 이전 버전으로 되돌려 재시도했습니다. 허브는 모델에 요청을 보내기 전에 작업을 보류했습니다. 같은 워커의 새 버전을 다시 확인하자 원래 커밋과 승인 기록을 유지한 채 남은 부분과 종합 리뷰를 마쳤습니다. 원격 워크트리는 로컬 경로로 반환되지 않았습니다.

## 프로젝트 등록과 대기열

별도 임시 테스트로 375px 너비의 한국어 대시보드에서 GitHub HTTPS 주소를 붙여넣었습니다. 복제 주소가 저장소 이름으로 변환됐습니다. PR 자동 생성과 자동 병합을 켜고 테스트 명령과 필수 CI 검사를 비워 두자 두 항목으로 이동하는 안내가 표시됐습니다. 게시 설정을 모두 끄고 저장한 뒤 실제 허브에서 저장값을 확인했습니다.

작업 두 개를 넣고 첫 번째 모델 응답을 보류했습니다. 두 번째 작업에 허브 전체 한도와 설정 링크가 나타났습니다. 허브 한도를 열고 워커 슬롯을 한 개로 설정하자 슬롯 대기 안내와 워커 링크로 바뀌었습니다. 첫 번째 응답 후 두 번째 작업도 자동으로 시작해 두 작업이 총 두 번의 요청으로 완료됐습니다.

## 로컬 검사와 측정

- Debian 13 Linux amd64에서 CPU 할당량 4코어, 메모리 한도 32 GiB, go1.27.5, Node.js v24.22.3, Git 2.56.1과 Chromium 156.0.8078.79를 사용했습니다.
- 검토 커밋과 통합 커밋에서 `make check`, 대시보드 단위 검사 16개, Playwright 34개, 실제 허브 브라우저 시나리오 한 개를 통과했습니다. `make check`는 빌드, 타입, Go vet와 경쟁 상태 검사, 설치 및 기본 실행 검사를 포함합니다.
- 검토 커밋에서 실환경 연동 관련 최상위 테스트 10개를 선별해 실행했습니다. 통합 커밋의 Linux amd64 배포본으로 실행한 `go test -race` 묶음은 최상위 테스트 136개를 통과했습니다. 이 중 컴파일한 허브 시나리오는 15개입니다. 실행 대상은 OMP 19.7.0 독립 실행판, Superkit 0.7.6과 루프백 OpenSSH입니다. 모델 응답은 로컬에서 모의했습니다.
- 새 임시 홈에서 로컬 배포 파일로 설치하고 OMP 19.7.0을 공식 배포처에서 받아 체크섬을 확인했습니다. 설정, 시작, 상태 조회, 백업 파일 해시 확인과 중지를 수행했습니다.
- 로컬 파일과 SHA-256을 지정해 1.1.1에서 중지 상태 업데이트, 실행 중 롤백과 재시작 업데이트를 검증했습니다. 설치 파일이 배포본과 일치하고 프로젝트의 모델 네 개, Persistent와 자동 승인 설정이 보존됐습니다.
- 임시 홈에서 프로젝트와 OMP를 연결하지 않은 허브를 한 번 기동했습니다. 20ms 간격으로 확인한 첫 HTTP 정상 응답까지 26.5ms가 걸렸습니다. CLI 상태 조회와 첫 대시보드 응답 직후 허브 RSS는 22,576 KiB였습니다. 다른 검사가 동시에 진행된 환경의 단일 관측값입니다.

| 통합 검사 패키지 | 경과 시간 |
| --- | ---: |
| `internal/omp` | 465.760초 |
| `internal/worker` | 207.612초 |
| `internal/worker/workertest` | 1.044초 |
| `tests/e2e` | 261.667초 |

## 배포 파일

GitHub Actions의 고정된 npm판 OMP 연동 검사를 포함해 아래 작업이 통과했습니다. Linux amd64는 패키지 작업에서 실행했습니다. 여섯 환경에서 버전, 시작, 상태, 인증하지 않은 API 요청의 거부, 대시보드와 라이선스, 재시작 및 중지를 확인했습니다.

| 작업 | 실행 환경 | 결과 |
| --- | --- | --- |
| [verify](https://github.com/happyaspic-byte/CatDori/actions/runs/50342848339/job/155299681564) | ubuntu-24.04 | 통과 |
| [release / package](https://github.com/happyaspic-byte/CatDori/actions/runs/50342848339/job/155301391066) | ubuntu-24.04 | 통과 |
| [release / Native smoke (windows-arm64)](https://github.com/happyaspic-byte/CatDori/actions/runs/50342848339/job/155314720067) | windows-11-arm | 통과 |
| [release / Native smoke (windows-amd64)](https://github.com/happyaspic-byte/CatDori/actions/runs/50342848339/job/155314720087) | windows-2025 | 통과 |
| [release / Native smoke (darwin-arm64)](https://github.com/happyaspic-byte/CatDori/actions/runs/50342848339/job/155314720124) | macos-15 | 통과 |
| [release / Native smoke (linux-arm64)](https://github.com/happyaspic-byte/CatDori/actions/runs/50342848339/job/155314720149) | ubuntu-24.04-arm | 통과 |
| [release / Native smoke (darwin-amd64)](https://github.com/happyaspic-byte/CatDori/actions/runs/50342848339/job/155314720217) | macos-15-intel | 통과 |

`make package VERSION=1.2.0`의 로컬 결과와 GitHub Actions 아티팩트 `17249271711`의 10개 파일을 바이트 단위로 대조했습니다. 아카이브 해시는 `sha256:a22b01a40749770898aa567bf02ed97d3b4871862cd25c6eee078c8d6a0891bf`입니다. `SHA256SUMS`는 배포 파일 9개를, `REPORTS.sha256`은 별도 보고서 5개를 확인합니다. 세부 기록은 `CatDori-v1.2.0-verification.json`에 있습니다.

## 검증 범위

부하 시험과 장시간 시험(`TestSoak`)은 생략했습니다. 유료 모델, 실제 외부 메신저, 다른 저장소에 대한 자동 게시, 운영 서버와 장거리 SSH 연결은 검증 범위에 포함하지 않았습니다. Linux amd64 외 대상은 위 기본 실행 검사를 수행했습니다. 이 기록은 태그 생성 전 검증까지 포함합니다. 공개 설치와 업데이트는 게시 후 별도로 확인합니다.

[설치 및 운영](https://github.com/happyaspic-byte/CatDori/blob/v1.2.0/README.ko.md) · [업데이트 및 실패한 리뷰 복구](https://github.com/happyaspic-byte/CatDori/blob/v1.2.0/docs/releases/v1.2.0.md)
