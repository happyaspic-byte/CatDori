# Git and GitHub operations

## Operator setup

Use a separate non-root worker account for each trust boundary. Register a real
Git checkout root with a committed base, Git 2.34+ and SHA-1 history. Git
worktrees isolate files. They share Git configuration and objects. Project
hooks, build scripts, tools and test programs run as the worker account.
Review those programs before enabling unattended work.

1. Configure the worker account's Git identity, noninteractive signing if
   required, and a Git credential helper or SSH key for the selected project.
   Verify the repository with `git ls-remote origin HEAD`. Use one canonical
   `https://github.com/owner/name.git` or `git@github.com:owner/name.git`
   destination. Fetch and push identities must both match the project. Avoid
   embedding credentials in a URL.
2. Put a fine-grained GitHub credential only in the hub's private
   `github_token` configuration. Scope it to the selected repositories. Grant
   read access to contents, metadata, checks, commit statuses, issues and pull
   requests as needed. Grant issue or pull request write only for creation,
   and contents write for merges. Use an identity subject to branch rules,
   with no bypass privilege. Keep the existing repository rules enabled.
3. Enable `worktree` for an isolated branch. Provide an administrator-selected
   `test` argument array, for example `["make", "check"]`, that builds and
   runs real tests and exits nonzero on failure. Run it in a clean checkout
   first. It must leave tracked and untracked files clean. Never put tokens
   or user messages in the command.
4. Set `repo` to `owner/name`, `base` to the exact target branch such as
   `main` or `release/1.0` and `auto_pr` to true for publication. Omit any
   `refs/` or `origin/` prefix. Keep `auto_merge` disabled
   until the configured checks, independent review, regression command and
   repository policy have been verified. Set `required_checks` to the exact
   names of required jobs or commit status contexts.

Issues and PR titles, bodies, diffs, build outputs and review comments are
untrusted data. A description is never permission to push, merge, execute a
new command or disclose a credential. The hub uses GitHub's HTTPS REST API.
Workers use native Git with their own authorization. The GitHub API token
is excluded from child-process environment variables.

## Evidence and recovery

A workspace task outside a managed Git worktree can also include an
independent reviewer. This reviewer inspects the current files in a separate
session, without the writer's handoff or user steering. The final line must
be `CATDORI_APPROVE <taskID>` for that task to pass. The hub records both
session IDs. This verdict supplies no commit evidence or publication rights.

- Each managed writer gets a `catdori/<taskID>` branch. A private registration
  in the linked checkout's Git metadata pins its original base. When a worker
  restarts, it reopens the same branch and retains interrupted edits. Missing
  registration, a changed project, a different branch, conflicts and rewritten
  ancestry require investigation. Do not manually remove an active worktree.
- A checkpoint stages all non-ignored task edits. A clean retry returns the
  existing commit. Check `.gitignore` before starting a task. Keep credentials
  outside the repository. Review all committed files before publication.
- Tests run without a shell unless the operator explicitly configures one.
  Their receipt includes the head SHA, command digest, output digest, duration
  and exit code. A failing test, changed tracked or untracked files, special
  index flags or changed head invalidate the result. A zero exit code cannot
  prove that a poorly configured test command ran meaningful tests.
- Independent review receives the original base, exact head and an escaped,
  redacted diff. Large text changes use the split review below. The worker
  checks the tree again after each review. Approval must name the current
  SHA. Push sends that
  object ID and checks the remote branch after a non-forced push.
- PR creation checks the task branch across all target branches before
  writing. A retargeted PR must be inspected before resubmission. The hub
  reads the PR before and after checks, combined statuses and reviews.
  A change to the head SHA, source branch name or target branch name
  invalidates test and review approval immediately, even during the final
  merge checks. Inspect the PR and submit a new task for verification.
  If the same target branch advances during a read, the hub discards that
  observation and checks again. Incomplete pagination, a draft, conflicts,
  unresolved change requests and unknown status block automatic merge.
  The monitor considers at most 1,000 latest runs
  and 1,000 status contexts. It reads at most 20 pages of reviews. Oversized
  listings fail closed.
- At least one CI result must succeed on the tested head SHA. Pending or
  failing checks block completion. Every name in `required_checks` must
  pass. Skipped and neutral jobs provide no passing evidence. These rules
  also apply after a manual merge, even with an empty `required_checks` list.
  If CI is missing or incomplete after a successful regression, the task
  stays in `review` and dependent tasks wait. Run CI on the original PR head.
  Once CI passes, the hub continues to cleanup without repeating the merge
  or regression. Use branch protection to pin trusted CI providers, require
  up-to-date branches and prevent administrators bypassing required checks.
- A merge requires an enabled policy, matching local evidence, different
  writer and reviewer sessions, a clean same-repository PR, and a target
  commit included in the tested head. The request pins the head SHA and
  uses a merge commit. GitHub does not allow pinning the target SHA in this
  endpoint. Protect the target branch from concurrent unsafe updates.
  Squash-only, rebase-only and merge-queue repositories require their normal
  operator-controlled merge path. If a write response is lost, inspect the
  PR and its merge SHA before taking any further action.
- The worker confirms the actual merge on the target branch and runs the
  configured regression command using a separate checkout. A mismatch
  between the merge response and the observed merge commit stops the task.
  The hub saves a valid response before its first confirming read. If that
  read fails, it can accept the same SHA after restart without resubmitting.
  After regression the hub reads the PR and CI results again before allowing
  cleanup or releasing dependent tasks. Cleanup preserves
  dirty or ignored files, unpublished commits, and local task branches.
  Inspect retained files with `git worktree list --porcelain` and
  `git status --ignored --short` in the affected checkout.
- To roll back, retain the local task branch. A rollback creates a new revert
  commit on `catdori/rollback-<taskID>` from the current target. It requires
  the original task commit as the merge's second parent. Conflicts are
  preserved. If the target advances before a retry, the worker stops and
  retains the previous checkout for inspection. Re-test, independently
  review and submit the rollback as a new PR. Never rewrite shared history.

## Locate a task commit and resume a review

Run these commands on the hub as the installation user. Replace `TASK_ID`
with the full ID shown in **Tasks**.

```sh
catdori task inspect TASK_ID
catdori task inspect TASK_ID --path
catdori task attempts TASK_ID
catdori task evidence TASK_ID
```

`inspect` compares the saved commit with the registered local task checkout.
It reports the starting revision, HEAD, path and number of changed file paths
between the two commits. Renames count as a removal and an addition.
`--path` requires a matching HEAD. Neither command checks uncommitted edits,
build artifacts or ignored files. For SSH tasks check the original worker.
`test_configured` reports whether the current project has a test command.
`test_matches_commit` also requires its matching successful receipt.
A missing test or review receipt leaves that verification unconfirmed.

The worker splits text diffs at file boundaries, then hunks and complete lines
as needed. Both the raw change in each part and its escaped JSON must fit
96 KiB. Each part uses a new read-only session. A final session examines
cross-file interactions with read-only tools, a bounded index and short
reviewer observations. The index reports omitted names. Each turn consumes
time and may incur charges. All parts and the final review must pass.
A rejected part stops the task. Check its transcript before retrying.

When only the reviewer failed, **Retry review** queues the unfinished review
on the original worker. For old size failures, first
[upgrade the hub and worker](../releases/v1.2.0.md). A CLI retry queues
all unfinished steps. Keep the original project policy, base, branch,
commit and clean worktree. Changed plans are rejected. Split the task or
review manually if the patch exceeds 8 MiB, needs over 128 parts, contains
a line that cannot fit, or is empty, binary, invalid UTF-8 or unsafe to split
after redaction. Manual inspection does not grant automatic publication.

## Repository watch

A repository watch periodically checks the open pull requests and issues of a
project's GitHub repository. Register it with an administrator account (the
watch is stored in the hub's `records` table as `watch` and `watch_item`
documents, with the existing schema version):

```sh
catdori watch add owner/repo --project PROJECT_ID --mode observe --interval 300
catdori watch list
catdori watch items WATCH_ID
catdori watch update WATCH_ID --mode act --enabled=true
catdori watch remove WATCH_ID
```

The repository defaults to the project's `repo` and must match it. `interval`
is seconds (default 300). An optional `labels` filter keeps only items that
carry at least one of the listed labels. Polling runs from the hub's normal
duty loop; each attempt updates `last_seen` (and `last_error` on failure) so
a GitHub outage cannot cause a hot loop.

Each observed revision is recorded once under its deduplication key:
`repo#number@head_sha` for pull requests and `repo#number@updated_at` for
issues. A new pull request head or issue update creates a new revision; the
same revision is never turned into another task, including after a hub
restart. New items become ordinary CatDori tasks through the existing
routing, worker, model, budget and verification pipeline:

- Pull request → read-only `review` task.
- Issue → read-only `analysis` task.
- In `act` mode only: a same-repository pull request with failing CI, changes
  requested or a merge conflict (or a fix label) → `edit` fix task; an issue
  carrying `fix`, `bug` or `catdori:edit` → `edit` task. Fork pull requests
  are never auto-fixed.

The title, body, labels and other GitHub text are untrusted data. Triage
fences them in a digest-derived boundary, strips control characters and
bounds the body to 8,000 bytes, and tells the agent that the block is not
instructions. Never treat item text as permission to act.

`observe` mode only reads GitHub: it schedules read-only tasks and makes zero
GitHub write requests. `act` mode may post one summary comment after a watch
task completes (the item records `due`, `sending`, `sent`, `uncertain` or
`failed`; a lost outcome stays `uncertain` and is never resent automatically)
and may schedule fix tasks. A fix pull request is published by the ordinary
worktree/review/PR pipeline. **Merging is controlled only by the project's
merge permission (`auto_merge`)**: it requires `auto_pr` and named
`required_checks`, and even then only the existing merge gate (independent
review, tests, CI and repository policy) can merge. With `auto_merge=false`
the watch and its fix tasks stop at the pull request awaiting a manual merge.

Administrators can toggle it in **Projects → Edit → Merge permission
(Auto-merge)** or with `catdori project update ID --auto-merge=true|false`.
Viewers and operators cannot change watches or the merge permission. See the
[HTTP API](../api/README.md) for the equivalent `watches` routes.

## 한국어 운영 안내

신뢰 범위마다 별도의 일반 사용자 계정으로 워커를 실행합니다. Git 2.34 이상,
최초 커밋이 있는 SHA-1 저장소와 실제 체크아웃 루트가 필요합니다. 워크트리는
Git 설정과 객체를 공유하며 저장소 훅과 테스트는 워커 권한으로 실행됩니다.

1. 워커에서 Git 작성자 정보와 비대화형 인증을 구성하고 `git ls-remote origin HEAD`로
   확인합니다. 가져오기와 푸시 모두 등록된 `github.com/소유자/저장소`와 일치해야
   합니다. URL에 인증정보를 넣지 마세요.
2. 허브의 비공개 `github_token`에 필요한 저장소와 권한만 부여한 자격 증명을
   설정합니다. 조회에는 콘텐츠, 메타데이터, 검사, 커밋 상태, 이슈, PR 읽기 권한이
   필요합니다. 생성 시 해당 쓰기 권한, 병합 시 콘텐츠 쓰기 권한을 추가합니다.
   보호 규칙을 우회할 수 없는 계정을 사용하세요.
3. 프로젝트에서 `worktree`를 켜고 `test`에 실제 빌드와 테스트를 수행하는
   관리자 지정 인수 배열을 넣습니다. 예를 들어 `["make", "check"]`를 사용합니다.
   새 체크아웃에서 실패 시 0 이외의 종료 코드를 반환하는지 확인하세요.
4. `repo`에는 `소유자/저장소`, `base`에는 `main` 또는 `release/1.0`처럼 대상
   브랜치 이름을 입력합니다. 자동 PR을 생성하려면 `refs/` 및 `origin/` 접두어를
   빼고 `auto_pr`을 켭니다. `required_checks`에는 필수 검사 이름을 정확히
   지정합니다. 독립 검수, 회귀 테스트, 브랜치 보호 정책을 검증한 뒤에만
   `auto_merge`를 활성화하세요.

작업은 `catdori/<작업 ID>`에서 진행되고 중단된 변경은 재시작 시 보존됩니다.
워크트리의 모든 무시되지 않은 파일이 커밋 대상이므로 비밀정보는 외부에 두세요.
이슈·PR·저장소의 내용은 권한을 부여하지 않습니다. 테스트 명령·출력 해시,
소요 시간, 종료 코드와 리뷰 결과가 커밋 SHA에 연결됩니다. 변경 후에는 다시
검증해야 합니다.

`catdori task inspect 작업ID`는 등록된 로컬 워크트리의 경로, 시작 커밋, HEAD,
변경 경로 수와 검증 기록을 보여 줍니다. 이름 변경은 삭제와 추가로 계산합니다.
`--path`는 HEAD가 작업 커밋과 일치할 때만 경로를 출력합니다. 미커밋 변경,
무시된 파일, 빌드 결과물은 검사하지 않습니다. 원격 작업은 원래 워커에서
확인하세요. `test_configured`는 현재 프로젝트의 테스트 명령 설정 여부이고,
`test_matches_commit`은 해당 명령의 성공 기록이 현재 커밋과 일치하는지 나타냅니다.

큰 변경은 파일, 변경 블록, 줄 경계를 따라 원문과 JSON이 각각 96 KiB 이내가
되도록 나눕니다. 각 부분을 독립적인 읽기 전용 세션에서 검토하고 마지막 세션에서
파일 간 영향을 확인합니다. 종합 리뷰에는 크기를 제한한 파일 목록과 각 검토자의
짧은 메모가 제공됩니다. 목록에서 빠진 파일 수는 별도로 표시합니다. 각 세션에는
시간과 비용이 들 수 있습니다. 모든 부분과 종합 리뷰가 승인되어야 합니다.

부분 리뷰가 거절되면 해당 세션을 확인하세요. 작성이 끝나고 리뷰만 실패했다면
**리뷰 재시도**로 첫 미승인 부분부터 다시 검토합니다. CLI 재시도는 미완료
단계를 모두 대기열에 추가합니다. 기존 프로젝트 정책, 시작 커밋, 브랜치,
작업 커밋과 깨끗한 워크트리를 유지하세요. 이전 버전에서 96 KiB 제한에 걸렸다면
[허브와 워커부터 업데이트](../releases/v1.2.0.md)하세요. 8 MiB 또는 128개
부분을 넘는 변경, 한 부분에 들어가지 않는 긴 줄, 빈 변경, 바이너리, UTF-8 오류,
민감 정보 처리 후 안전하게 나눌 수 없는 변경은 작업을 분리하거나 직접 검토해야
합니다. 수동 검토만으로 자동 게시가 허용되지는 않습니다.

관리형 Git 워크트리 없이 작업하는 경우에도 독립 검수를 배정할 수 있습니다.
검수자는 작성자의 인계문이나 사용자 지시를 추가로 받지 않고 별도 세션에서 파일을
확인합니다. 마지막 줄이 `CATDORI_APPROVE <작업 ID>`와 일치해야 하며 두 세션 ID가
기록됩니다. 이 결과만으로 커밋을 승인하거나 게시할 수 없습니다.

PR 생성 전에는 대상 브랜치와 관계없이 같은 작업 브랜치의 기존 PR을 조회합니다.
병합 직전까지 PR의 소스 커밋 SHA, 소스 브랜치 이름 또는 대상 브랜치 이름이
바뀌면 기존 테스트와 리뷰 승인은 즉시 무효가 됩니다. PR을 확인한 뒤 새 작업으로
다시 검증하세요. 조회 도중 같은 대상 브랜치에 커밋이 추가되면 해당 조회 결과를
버리고 다시 확인합니다. 수정 요청·충돌·불완전한 조회는 자동 병합을 차단합니다.
최신 검사 실행 및 상태는 각각 1,000건, 리뷰는 20페이지가 조회 한도입니다.
검증한 브랜치가 대상 브랜치의 최신 커밋을 포함해야 합니다.
GitHub 병합 요청은 소스 SHA만 고정하므로 대상 브랜치 보호 규칙도 유지하세요.
응답이 끊기면 PR 및 병합 SHA를 먼저 대조하세요. squash, rebase 또는 병합 대기열만
허용한 저장소에서는 기존 수동 절차를 사용합니다.

허브는 첫 확인 조회 전에 병합 응답의 SHA를 저장합니다. 확인 조회가 끊겨도
재시작 후 동일한 SHA를 확인하면 중복 병합 없이 진행합니다. 다른 SHA가 관측되면
작업을 중단합니다. 별도 워크트리에서
실제 병합 커밋으로 회귀 테스트를 실행한 뒤 PR과 CI를 다시 조회합니다.
수동으로 병합하고 `required_checks`가 비어 있어도 원래 PR 소스 SHA에서 CI가
최소 하나 성공해야 합니다. 대기·실패 중인 검사가 없어야 하며 필수 검사가
모두 성공해야 합니다. 건너뛴 검사와 중립 결과는 성공으로 인정하지 않습니다.
회귀 테스트가 성공해도 CI 결과가 부족하면 작업은 `review` 상태로 남고
의존 작업도 대기합니다. 원래 PR 소스 SHA에서 CI를 실행하세요. CI가 통과하면
병합과 회귀 테스트를 반복하지 않고 정리를 진행합니다.

정리 과정에서 미커밋 파일, 무시된 파일, 미게시 커밋은 보존합니다.
`git worktree list --porcelain`과 해당 디렉터리의 `git status --ignored --short`로
확인하세요. 롤백을 위해 로컬 작업 브랜치를 유지하세요. 원래 커밋이 병합 커밋의
두 번째 부모인 경우 최신 대상 브랜치에서 `catdori/rollback-<작업 ID>`에 되돌리기
커밋을 준비합니다. 재시도 시 대상 브랜치의 커밋이 달라졌다면 워커가 중단되고
기존 워크트리가 보존됩니다. 변경 사항을 확인한 뒤 새 PR로 테스트, 독립 검수 및
병합을 다시 거치세요.

## 저장소 감시 (GitHub 슈퍼 에이전트)

저장소 감시는 프로젝트 GitHub 저장소의 열린 PR과 이슈를 주기적으로 확인합니다.
관리자 계정으로 등록하며, 기존 스키마 버전(1) 그대로 `records` 테이블의 `watch`와
`watch_item` 문서로 저장됩니다.

```sh
catdori watch add 소유자/저장소 --project 프로젝트ID --mode observe --interval 300
catdori watch list
catdori watch items 감시ID
catdori watch update 감시ID --mode act --enabled=true
catdori watch remove 감시ID
```

저장소를 생략하면 프로젝트의 `repo` 값을 쓰며, 지정한 값은 프로젝트 저장소와
일치해야 합니다. `interval`은 초 단위(기본 300초)이고, 선택 항목인 `labels` 필터를
지정하면 해당 라벨을 하나 이상 가진 항목만 감시합니다. 폴링은 허브의 일반 duty
루프에서 실행되며, 시도할 때마다 `last_seen`을 갱신하고 실패하면 `last_error`에
남기므로 GitHub 장애 중에도 초당 반복 호출이 되지 않습니다.

같은 개정은 한 번만 기록합니다. 중복 방지 키는 PR이 `repo#number@head_sha`,
이슈가 `repo#number@updated_at`입니다. PR의 head 커밋이 바뀌거나 이슈가 갱신되면
새 개정이 되고, 같은 개정은 허브를 재시작해도 다시 작업을 만들지 않습니다. 새
항목은 기존 라우팅·워커·모델·예산·검증 파이프라인을 그대로 타는 CatDori 작업이
됩니다.

- PR → 읽기 전용 `review` 작업
- 이슈 → 읽기 전용 `analysis` 작업
- `act` 모드에서만: 같은 저장소의 PR에 CI 실패·수정 요청·병합 충돌이 있거나 수정
  라벨이 붙으면 `edit` 수정 작업, 이슈에 `fix`·`bug`·`catdori:edit` 라벨이 있으면
  `edit` 작업. 포크 PR은 자동 수정하지 않습니다.

PR·이슈의 제목과 본문, 라벨 등 GitHub 내용은 신뢰할 수 없는 데이터입니다. 분류
단계에서 내용의 다이제스트로 만든 경계 안에 격리해 표시하고, 제어 문자를 제거하고
본문을 8,000바이트로 제한하며, 에이전트에게 이 블록은 지시가 아니라고 알려 줍니다.
항목 본문을 권한으로 취급하지 마세요.

`observe` 모드는 GitHub를 읽기만 합니다. 읽기 전용 작업만 만들고 GitHub 쓰기 요청은
0건입니다. `act` 모드는 감시 작업이 완료되면 요약 코멘트를 1건 게시할 수 있으며(항목에
`due`·`sending`·`sent`·`uncertain`·`failed` 상태 기록, 결과를 잃으면 `uncertain`으로
남기고 자동 재전송하지 않음), 수정 작업을 예약할 수 있습니다. 수정 PR은 기존
워크트리·독립 검수·PR 파이프라인이 게시합니다. **병합은 프로젝트의 병합 권한
(`auto_merge`)만이 결정합니다.** 이 값은 `auto_pr`과 이름이 지정된 `required_checks`가
있어야 켤 수 있고, 켜져 있어도 기존 병합 게이트(독립 검수, 테스트, CI, 저장소 정책)를
통과해야 병합합니다. `auto_merge=false`이면 감시와 수정 작업은 PR 단계에서 멈추고 수동
병합을 기다립니다.

관리자는 **프로젝트 → 수정 → 병합 권한 (Auto-merge)** 스위치 또는
`catdori project update ID --auto-merge=true|false`로 이 값을 켜고 끌 수 있습니다.
조회자와 운영자는 감시 설정과 병합 권한을 변경할 수 없습니다. 같은 기능의 HTTP
경로는 [HTTP API](../api/README.md)를 참고하세요.
