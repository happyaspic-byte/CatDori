# CatDori 1.1.0 검증 기록

[프로젝트별 모델 설정과 Persistent 모드](https://github.com/happyaspic-byte/CatDori/pull/4)를 포함한 [릴리스 PR](https://github.com/happyaspic-byte/CatDori/pull/5)의 두 커밋을 구분해서 검증했습니다.

- 검수 후보 [b717c9cbd03d8f2770c2a0a8d34a720ce846a8e7](https://github.com/happyaspic-byte/CatDori/commit/b717c9cbd03d8f2770c2a0a8d34a720ce846a8e7)
- 기본 브랜치 [0ce78a8b62375f1c18df06db847d204e829d3455](https://github.com/happyaspic-byte/CatDori/commit/0ce78a8b62375f1c18df06db847d204e829d3455)
- 동일 소스 트리 `b707fe8a4dd7a97c5a2c8bb16a32968cd03e3e1e`
- [후보 빌드와 브라우저 검사](https://github.com/happyaspic-byte/CatDori/actions/runs/50059680042) · [통합 후 CI와 플랫폼별 검사](https://github.com/happyaspic-byte/CatDori/actions/runs/50071075189)
- [백엔드 독립 검수](https://github.com/happyaspic-byte/CatDori/releases/download/v1.1.0/Review-backend.ko.md) · [운영과 배포 독립 검수](https://github.com/happyaspic-byte/CatDori/releases/download/v1.1.0/Review-operations.ko.md)

## 확인한 기능

- 자동 모델 배정과 재시도에 프로젝트별 허용 목록을 적용합니다. 워커에서 사용할 수 있는 허용 모델이 없으면 작업을 보류합니다.
- Persistent 모드는 목표를 달성하고 검증할 때까지 시도하도록 지시합니다. 모델과 연결 방식이 지원하면 OMP의 Persistent도 요청합니다.
- 관리자가 도구 실행 자동 승인을 따로 켜면 수정 가능한 작업에서 일반 파일 변경과 셸 명령을 허용합니다. 기존 프로젝트의 승인 권한은 유지됩니다.

## 로컬 시험 결과

| 커밋 | Go 기본 + 별도 실행 | 웹 단위 | 브라우저 | OMP 단독 실행 파일 | npm OMP | 안정성 시험 완료 건수 / 요청 건수 |
| --- | ---: | ---: | ---: | ---: | ---: | ---: |
| `b717c9c` | 234 + 64 | 16 | 25 | 131 | 131 | 30 / 30 |
| `0ce78a8` | 234 + 64 | 16 | 25 | 131 | 131 | 30 / 30 |

Go 시험 건수는 상위 시험 기준입니다. 기본 실행 시 생략된 시험은 실제 OMP와 SSH 또는 한 시간 안정성 시험에서 실행했습니다. 두 OMP 배포본은 같은 범위를 일부 중복 검증하므로 표의 숫자는 합산하지 않습니다. 두 리비전에서 각각 Go 경쟁 상태 검사, 정적 검사, 웹 빌드와 설치 검사도 통과했습니다. 브라우저 시험은 대시보드 24건과 내장 허브 1건입니다.

## 한 시간 안정성 시험

| 커밋 | 시간 | 표본 | p50 | p95 | 최댓값 | 허브 최대 RSS (KiB) | 최대 파일 디스크립터 |
| --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| `b717c9c` | 1h0m0s | 3514 | 2.107172ms | 33.222418ms | 265.411356ms | 27616 | 20 |
| `0ce78a8` | 1h0m0s | 3522 | 1.876545ms | 19.505989ms | 281.961206ms | 27244 | 20 |

지연 시간은 로컬 허브의 스냅숏 요청으로 측정했습니다. 메모리 사용량은 허브 프로세스만 집계합니다. 2분마다 작업 하나를 요청했고 대기 중 추가 모델 호출과 기록 수 불일치가 없었습니다. 실행 환경은 Debian GNU/Linux 13 (trixie) x86_64, CPU 할당량 4코어, 메모리 한도 32 GiB였습니다. Go 1.27.5와 Node.js 24.22.3을 사용했습니다.

## 설치와 업그레이드

신규 설치 환경에서 OMP 설치, 초기화, 허브 시작과 재시작, 상태 조회, 동일 버전 유지와 제거 후 데이터 보존을 확인했습니다. 기존 v1.0.0 설치 환경에서 로컬 파일로 업데이트한 뒤 실행 파일 롤백과 재업데이트, 백업 복구를 확인했습니다. 프로젝트와 대기 중인 작업, 요청 중복 방지와 기존 권한이 유지됐습니다. 새 프로젝트의 허용 모델과 Persistent 및 도구 자동 승인 설정도 재시작 후 유지됐습니다.

## 플랫폼별 확인

통합 커밋의 GitHub Actions 보관 파일 SHA-256은 `a6cf4f8732188bb86db0365d69a318401939ec6cbcf42c15f99018e61980d510`입니다. 배포 파일 10개가 현지 빌드와 바이트 단위로 일치했습니다. 검수 후보와 통합 커밋의 실행 파일 6개, 설치 스크립트와 고지문도 일치했습니다.

- [release / package](https://github.com/happyaspic-byte/CatDori/actions/runs/50071075189/job/154368320463) · ubuntu-24.04 · 통과
- [release / Native smoke (windows-arm64)](https://github.com/happyaspic-byte/CatDori/actions/runs/50071075189/job/154380790768) · windows-11-arm · 통과
- [release / Native smoke (darwin-arm64)](https://github.com/happyaspic-byte/CatDori/actions/runs/50071075189/job/154380790828) · macos-15 · 통과
- [release / Native smoke (darwin-amd64)](https://github.com/happyaspic-byte/CatDori/actions/runs/50071075189/job/154380790833) · macos-15-intel · 통과
- [release / Native smoke (linux-arm64)](https://github.com/happyaspic-byte/CatDori/actions/runs/50071075189/job/154380790834) · ubuntu-24.04-arm · 통과
- [release / Native smoke (windows-amd64)](https://github.com/happyaspic-byte/CatDori/actions/runs/50071075189/job/154380790863) · windows-2025 · 통과

Linux amd64는 패키지 작업에서 실행합니다. 플랫폼별 시험은 체크섬, 버전, 임시 홈 초기화, 인증, 내장 대시보드와 고지문 제공, 재시작과 종료를 확인합니다.

## 시험 범위와 유의 사항

- 실제 OMP 19.7.0과 Superkit 0.7.6을 사용했습니다. 응답과 요금은 로컬 모의 모델에서 제공했습니다. 고객의 유료 모델, 계정, 외부 게이트웨이의 지원 여부는 확인하지 않았습니다.
- Astra 6.3의 네이티브 Persistent 선택은 OMP의 Codex 모델 목록과 상태에서 확인했습니다. 유료 Astra 추론은 수행하지 않았습니다. 지원하지 않는 경로에서는 목표와 검증 지시만 적용됩니다.
- 허용 모델을 지정하면 OMP의 컨텍스트 압축, 자동 컨텍스트 확장과 선택적 조언 기능을 끕니다. 공급자 내부의 모델 변경과 독립 외부 서비스는 별도 설정이 필요합니다.
- 도구 실행 자동 승인은 일정과 메신저 요청에도 적용됩니다. 운영자와 프로젝트를 신뢰할 때만 켜세요. 명시적인 도구 규칙과 읽기 전용 세션, 사용자 질문, 시간 및 비용 한도와 병합 검사는 유지됩니다.
- 메신저와 CatDori 제품의 GitHub 연동은 모의 API를 사용했습니다. CatDori 개발 저장소의 PR, CI와 릴리스 작업에는 실제 GitHub를 사용했습니다.
- 전체 통합 시험은 Linux amd64에서 실행했습니다. SSH 시험은 일시적인 루프백 서버를 사용했습니다. 다른 다섯 환경은 플랫폼별 실행 시험을 거쳤습니다. 실제 사용자의 서버와 systemd 사용자 세션은 변경하지 않았습니다.
- v1.0.0으로 롤백하면 새 프로젝트 정책을 집행할 수 없습니다. 자동화를 재개하기 전에 설정을 확인하세요.

## 진단 및 재검증 기록

최종 확인 범위에서 미해결 배포 차단 결함이 없었습니다.

[상세 JSON](https://github.com/happyaspic-byte/CatDori/releases/download/v1.1.0/CatDori-v1.1.0-verification.json)에 시험별 상태, 실행 시각, 환경, 측정값, 명령과 빌드 정보를 기록했습니다. [한국어 TOON 요약](https://github.com/happyaspic-byte/CatDori/releases/download/v1.1.0/CatDori-v1.1.0-summary.ko.toon)도 제공합니다. 배포 파일의 검증에는 `SHA256SUMS`, 보고서의 검증에는 `REPORTS.sha256`을 사용하세요.
