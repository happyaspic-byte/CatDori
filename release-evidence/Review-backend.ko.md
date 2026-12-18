# CatDori 1.2.0 독립 코드 검토 · Git 검토와 실행 제어

**판정은 승인입니다.** PR #7의 변경 파일 51개에서 병합을 막아야 할 결함을 발견하지 못했습니다. 첫 검토의 사용성 개선 제안 두 건도 반영됐습니다. 이 판정은 아래 커밋 간 변경에 한정됩니다.

- 기준 커밋은 `4a52c17850506fdb3ed24ff8605e324ad44016aa`입니다.
- 검토한 최종 커밋은 `edc59086a58b223742cc37f5990f4aa09f460156`입니다.

## 검토 범위와 근거

| 영역 | 확인한 동작 |
| --- | --- |
| Git 변경 분할 | `internal/gitops/review.go`와 `review_parts.go`는 변경 내용 전체에 민감 정보 처리를 적용하고 파일, 변경 블록, 줄 순서로 나눕니다. 각 부분의 원문과 JSON 크기를 검사하고 두 커밋, 원본 변경, 순서와 파일 목록을 해시에 포함합니다. 분할이 불가능하면 검토를 중단합니다. |
| 독립 승인 | `internal/worker/review.go`와 `internal/hub/large_review.go`는 부분 승인과 종합 승인을 구분합니다. 원래 워커와 브랜치, 커밋, 시작점, 승인 순서, 작성 세션과의 분리를 검사합니다. 부분 승인만으로 게시를 시작할 수 없습니다. |
| 재시도와 비용 | `internal/hub/receipt.go`, `duty.go`와 `gate.go`에서 완료 기록, 진행 상태, 새 세션을 저장하는 흐름을 살폈습니다. 다음 단계도 배정 및 비용 예약 절차를 거칩니다. 종합 승인이 현재 커밋과 일치해야 게시 단계로 넘어갑니다. |
| 워커 호환성 | 워커가 분할 검토 지원을 알리지 않으면 기존 요청 형식을 사용합니다. 이미 시작한 분할 검토는 원래 워커에서 지원이 복구될 때까지 보류합니다. |
| CLI와 대시보드 | `task inspect`는 로컬 워크트리 등록 정보와 커밋을 다시 비교합니다. 미커밋 파일의 상태는 판단하지 않습니다. 작업 이력, 입력 안내, 대기 사유, 한영 사용 문서와 관련 테스트 코드도 검토했습니다. |

## 첫 검토에서 제안한 개선 사항

1. **낮은 우선순위 · 해결**. 이전 부분 리뷰에 모델 변경 버튼이 남아 있었습니다. 이제 `internal/hub/large_review.go`와 `tasks.go`가 세션별 부분 번호를 보존합니다. `Execution.tsx`는 현재 에이전트에 연결된 세션에서만 변경 버튼을 표시합니다. 화면 갱신으로 세션이 교체되면 `Forms.tsx`가 이미 열려 있던 변경 창의 제출도 막습니다. `TestSplitReviewPublication`에서 부분별 세션 기록을 확인했습니다.
2. **낮은 우선순위 · 해결**. 워커에 빈 슬롯이 있어도 허브의 전체 한도에 도달하면 작업이 대기하는 이유를 알기 어려웠습니다. 이제 `internal/hub/queries.go`가 배정에 쓰는 활성 예약 수를 `active_attempts`로 제공합니다. `TestHubWideCapacity`에서 워커의 오래된 사용량이 허브 수치에 더해지지 않고 예약이 풀리면 다음 작업이 시작됨을 확인했습니다. `TaskGuidance.tsx`와 `Infrastructure.tsx`는 허브 전체 한도와 설정 링크를 표시합니다.

## 직접 실행한 검사

최종 커밋을 `git archive`로 추출한 뒤 Go 1.27.5, Linux amd64 환경에서 검사했습니다.

```sh
git diff --check 4a52c17850506fdb3ed24ff8605e324ad44016aa...edc59086a58b223742cc37f5990f4aa09f460156
export GOMAXPROCS=1
nice -n 10 go test -mod=readonly -count=1 -race -p 1 \
  -run 'Test(SplitReview|Review|PartialReview|WorkerWait|WorkerSlot|InvalidReview|Inspect|PublicationPipeline|RuntimeReview|HubWideCapacity)' \
  -v ./internal/gitops ./internal/hub ./internal/worker ./internal/cli
```

공백 검사가 통과했고 네 패키지의 최상위 테스트 35개가 통과했습니다. 실행한 범위에서 건너뛴 테스트나 경쟁 상태 보고는 없었습니다.

독립 검토용 테스트 세 개를 Go의 `-overlay`로 연결해 추가 시나리오 아홉 건도 확인했습니다. 명령의 `D`는 임시 검사 파일이 있는 디렉터리입니다. 이 추가 테스트는 배포 소스에 포함되지 않습니다.

```sh
nice -n 10 go test -mod=readonly -count=1 -race -p 1 \
  -overlay="$D/overlay2.json" -run '^TestExtra' -v ./internal/hub
```

- 종합 검토에서 메타데이터 누락, 다른 해시, 거절, HEAD 불일치, 이전 부분 재전송, 다른 커밋을 각각 거부했습니다. 명시적 재시도는 기존 종합 검토 세션에서 이어졌고 유효한 승인을 받은 커밋만 게시 대상으로 예약됐습니다.
- 취소나 일시정지 요청 직후 종합 승인이 도착해도 자동 게시가 시작되지 않았습니다. 운영자가 명시적으로 재시도하거나 재개하자 저장된 커밋으로 게시 단계가 예약됐습니다.
- 워커가 완료를 알렸더라도 남은 이벤트가 있으면 마지막 페이지까지 확인한 후 한 번만 승인을 반영했습니다.

## 한계

이 독립 검토에서는 임시 Git 저장소, 로컬 데이터베이스와 모의 워커 결과를 사용했습니다. 브라우저 테스트는 코드만 검토했습니다. 유료 공급자, 실서비스 SSH 연결, 실제 원격 게시, 부하·장시간 시험, 병합 후 통합과 플랫폼별 실행 파일 검증은 실행 범위에서 제외했습니다.
