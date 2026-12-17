# CatDori 1.1.0 백엔드 독립 검수

**판정은 승인입니다.** 검토한 변경에서 배포를 막을 결함을 발견하지 않았습니다.
이 판정은 아래 후보 커밋의 소스와 검토 범위에 한정합니다.

| 기준 | Git 식별자 |
| --- | --- |
| 검수 후보 | `b717c9cbd03d8f2770c2a0a8d34a720ce846a8e7` |
| 후보 소스 트리 | `b707fe8a4dd7a97c5a2c8bb16a32968cd03e3e1e` |
| 변경 전 기본 브랜치 | `53539947bb0c264cbf1b799e22cff537e02af0b5` |
| 이전 배포 v1.0.0 | `ecf4b8eb90f12a9fab5bc6edf18420c64da24886` |

기본 브랜치와의 차이는 버전 파일과 문서 네 개입니다. 이전 배포에서 추가된 모델 선택과 승인 정책의 동작도 검토했습니다. Go 모듈, 웹 패키지와 OMP 시험용 의존성 명세 및 잠금 파일은 v1.0.0과 같습니다.

## 정책과 실패 처리

- **모델 배정** — `internal/hub/project_models.go`, `duty.go`, `tasks.go`에서 허용 목록과 워커가 제공하는 모델의 교집합을 확인했습니다. 자동 선택은 허용된 역할 모델을 우선하고 나머지는 순환 배정합니다. 교집합이 비면 작업을 보류합니다. 재시도 시 대체 모델이 없으면 기존 모델을 유지하고, 명시적으로 고정한 모델은 자동 교체하지 않습니다. 실행 중 모델 변경 시 해당 워커의 배정 시점 목록을 확인합니다.
- **OMP 연동** — `internal/omp/run.go`, `budget.go`, `observer.ts`의 모델 확인, 보조 역할 설정, 위임 작업 모델 제한을 검토했습니다. 모델 제한이 있는 프로젝트에서는 자동 컨텍스트 확장과 압축을 끄고 수동 압축도 거부합니다. 공급자 내부의 요청 재배정과 독립 외부 서비스는 이 정책의 범위 밖입니다.
- **도구 권한** — `internal/hub/mutations.go`, `duty.go`, `internal/worker/run.go`, `internal/omp/process.go`를 대조했습니다. 관리자만 프로젝트 설정을 변경하며, Persistent 선택과 작업 문구는 자동 승인 권한을 부여하지 않습니다. 명시적 허용이 있는 수정 작업에서만 OMP의 `yolo` 모드를 요청합니다. 읽기 전용 작업과 독립 검토에서는 자동 승인이 꺼집니다. OMP 19.7.0의 명시적인 도구별 거부 및 확인 설정은 유지되지만 기본 확인 없이 셸 명령이 실행될 수 있습니다. 운영자, 일정, 메신저를 포함해 요청자와 프로젝트를 신뢰하는 경우에만 켜세요.
- **기존 데이터** — v1.0.0과 후보의 `Project`, `Job`, `Request` 선언을 비교했습니다. 기존 필드의 순서와 JSON 태그가 같고 신규 필드는 모두 `omitempty`입니다. 새 설정이 비활성인 기존 프로젝트는 `internal/hub/scope.go`에서 계산하는 정책 해시 입력을 유지합니다. 정책 변경 시 미완료 작업과 활성 일정을 확인하고, 이전 정책의 작업을 재개하지 않도록 검사합니다. 워커는 알 수 없는 요청 필드를 거부하므로 허브와 워커를 함께 업데이트하세요. v1.0.0으로 복귀하면 새 모델 제한을 적용할 수 없습니다.

## 직접 검증한 범위

깨끗한 후보 체크아웃에서 두 비교 기준에 대한 `git diff --check`가 통과했습니다. Linux amd64와 Go 1.27.5에서 다음 명령으로 허브 9개와 OMP 어댑터 3개, 총 12개 상위 테스트가 통과했습니다. 실패와 건너뛴 항목은 없습니다.

```sh
GOMAXPROCS=2 go test -count=1 -mod=readonly -p 1 -timeout=3m -v \
  ./internal/hub ./internal/omp \
  -run '^(TestPersistentProjectDispatch|TestPersistentAuthorizationAndPolicy|TestProjectModel.*|TestPersistentAndApprovalArguments|TestScopedCompactControl)$'
```

후보 패키지의 `BUILD.json`에서 소스 커밋과 `dirty: false`를 확인했습니다. `sha256sum --check --strict SHA256SUMS`로 파일 9개의 일치를 확인했고 Linux amd64 실행 파일의 `version` 결과는 `1.1.0`입니다.

실제 OMP와 컴파일된 허브의 연동 테스트 코드는 검토했습니다. 이 검수에서 유료 모델이나 실제 메신저를 사용하지 않았으며, 장시간 실행, 다른 운영체제의 실행, 병합 후 빌드와 공개 업데이트 경로의 검증 결과는 최종 배포 기록에서 확인해야 합니다.
