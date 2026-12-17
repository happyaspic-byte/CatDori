# CatDori 1.1.1 배포 검증

[PR #6](https://github.com/happyaspic-byte/CatDori/pull/6)의 검수 커밋은 `e10d846a846d8a4dd67c5ced4d1f4fbcdbfdb832`입니다. 백엔드 및 운영 검수 의견은 별도 첨부했습니다.
[PR 검사](https://github.com/happyaspic-byte/CatDori/actions/runs/50086948508)와 [병합 후 검사](https://github.com/happyaspic-byte/CatDori/actions/runs/50087425902)가 통과했습니다.
기준 버전은 1.1.0이며 배포 대상은 `4a52c17850506fdb3ed24ff8605e324ad44016aa`입니다.

## 재현과 수정

OMP 19.7.0은 재시도 대기 시간을 소수 밀리초로 알릴 수 있습니다. 기존 SDK가 이 값을 정수로 해석하지 못하면 CatDori가 작업을 중단했습니다. 수정 후에는 해당 알림의 표시 시간만 올림한 뒤 SDK로 나머지 필드를 확인합니다. 실제 재시도는 OMP가 처리합니다.

- 단독 실행판과 npm판에서 로컬 모의 공급자가 HTTP 500을 여섯 차례 보낸 뒤 일곱 번째 요청에서 응답하도록 했습니다. 검수 커밋과 병합 커밋 모두 재시도 알림 한 건을 기록하고 같은 턴에서 완료했습니다.
- 병합 커밋에 임시 시험 코드를 적용한 별도 실행에서 모델 제한, Persistent 모드와 도구 자동 승인을 함께 사용했습니다. HTTP 요청 여덟 건을 거쳐 한 턴에 완료했습니다. 재시도 소진 사례에서는 작업이 실패로 끝나고 작업 트리에 변경이 남지 않았습니다.
- 병합 커밋에서 만든 사전 패키지로 Linux amd64의 업데이트와 롤백, 데이터 복원을 확인했습니다.

## 패키지

소스의 VERSION 파일은 1.1.0을 가리킵니다. 깨끗한 병합 커밋에서 `make package VERSION=1.1.1`로 배포 버전을 지정했습니다.
go1.27.5와 Node.js v24.22.3를 사용했고 [GitHub 빌드](https://github.com/happyaspic-byte/CatDori/actions/runs/50104989249)의 파일 10개 모두 로컬 빌드와 바이트 단위로 일치했습니다.
Linux, macOS, Windows의 amd64와 arm64에서 각각 체크섬 검증, 시작, 상태 확인, 비인증 API 거부, 대시보드 로딩, 재시작과 종료를 확인했습니다.

`SHA256SUMS`의 SHA-256은 `504290f156570e915471b65209b44bc594cb9c9738b256a861e5c0b6672f5bcb`입니다. 보고서의 체크섬은 REPORTS.sha256에 있습니다.

## 범위와 운영

이번 패치에서 장시간 시험과 부하 시험을 새로 실행하지 않았습니다. 실제 유료 공급자와 운영 서버는 시험하지 않았습니다. 공급자 측 오류가 계속되면 재시도 횟수를 모두 사용할 수 있습니다. 이 경우 공급자 기록을 확인하세요.

작업을 정리하고 백업한 뒤 `catdori update --restart`를 실행합니다. `catdori version`과 `catdori health`를 확인합니다. 기존 실패 작업은 세션, 워크트리와 이미 반영된 외부 변경을 확인한 후 재시도하세요. `catdori rollback --restart`는 실행 파일 한 버전을 되돌립니다.
