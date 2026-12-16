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
  redacted diff. A binary, invalid UTF-8, empty or over-96-KiB encoded change
  set needs manual inspection or a smaller task. The worker checks the tree
  again after review. Approval must name the current SHA. Push sends that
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
검증해야 합니다. 독립 검수에 사용할 수 없는 이진 파일, UTF-8 오류, 빈 변경 또는
인코딩 후 96 KiB 초과 변경은 수동 검토하거나 작업을 분할하세요.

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
