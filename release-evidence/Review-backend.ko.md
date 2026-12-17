# OMP 재시도 알림 수정 독립 검수

**승인** · 변경 범위에서 병합을 막을 결함은 발견하지 않았습니다.

- 검수 커밋 `e10d846a846d8a4dd67c5ced4d1f4fbcdbfdb832`
- 비교 커밋 `0ce78a8b62375f1c18df06db847d204e829d3455`

## 확인 결과

Go SDK `b9a42ecc92b3`의 `client.go`와 `wire.go`를 대조했습니다. SDK는 `delayMs`를 정수로 읽으며 해석에 실패한 알림의 원본을 보존합니다. `internal/omp/events.go`는 이 중 `auto_retry_start`만 다시 해석합니다. 표시용 지연 시간만 밀리초 단위로 올림하고, 필수 항목과 자료형은 같은 SDK로 다시 검사합니다. 기존 정수 알림 처리와 OMP의 실제 재시도 일정은 유지됩니다.

알림에 시도 번호와 최대 횟수, 대기 시간만 표시합니다. 재해석에 실패해도 공급자의 오류 본문과 원본 프레임을 출력하지 않습니다. 알림 기록 실패는 호출자에게 전달합니다. 재시도 소진, 공급자 오류, 비용 한도와 종료 중 사용량 처리 경로도 확인했습니다.

## 검증 범위

후보 커밋에서 `git diff --check`와 다음 상위 테스트 6개가 모두 통과했습니다.

```sh
go test -mod=readonly -count=1 -timeout=2m -v ./internal/omp \
  -run '^(TestAutoRetryStart|TestFailedNativeRetryOutcome|TestPromptCompletion|TestCollectUsageOnShutdown|TestCostRefusalSettlement|TestUncertainHistoryUsage)$'
```

`TestRealOMPAutomaticRetry`의 재현 및 수정 후 실행 기록도 검토했습니다. 모의 공급자가 HTTP 500을 여섯 번 반환한 뒤 일곱 번째 요청에서 복구되는 사례입니다. 이 검수에서 유료 모델을 호출하지 않았으며, 실제 운영 환경에서 재시도를 유발한 최초 오류는 해당 공급자 기록으로 확인해야 합니다.
