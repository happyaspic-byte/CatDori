import { useEffect, useState } from "react";
import { ArrowRight, CircleDot, ExternalLink, GitPullRequest, Plus, RefreshCw, RotateCcw } from "lucide-react";
import { useDashboard } from "../context.ts";
import { useLocale } from "../locale.tsx";
import { gitURL, latest, link, matches, terminal } from "../domain.ts";
import { useAction, useList } from "../live.ts";
import { request, resource } from "../api.ts";
import type { Issue, Project, Pull, Task } from "../types.ts";
import {
  Back, CopyButton, Empty, ErrorMessage, Field, Meta, NoResults, PageTitle, Paged, Panel,
  SearchBox, Spinner, Status,
} from "../components/UI.tsx";

type Receipt = { sha: string; passed: boolean; exit_code: number; duration_ms: number; output_sha256: string; command_sha256: string };
type Evidence = {
  author: string; reviewer: string; test_sha: string; review_sha: string; pushed_sha: string; merged_sha: string;
  pull_id: string;
  test: null | Receipt; regression?: Receipt; revert?: Receipt; uncertain?: boolean;
};

function Sha({ sha }: { sha: string }) {
  return sha ? <span className="row"><code>{sha}</code><CopyButton value={sha} /></span> : "—";
}
export function TaskEvidence({ task }: { task: Task }) {
  const { t } = useLocale();
  const { admin, show, all } = useDashboard();
  const [evidence, setEvidence] = useState<Evidence>();
  const [error, setError] = useState<unknown>(null);
  const [count, setCount] = useState(0);
  useEffect(() => {
    const controller = new AbortController();
    setError(null);
    request<Evidence>(resource("tasks", task.id, "evidence"), "GET", undefined, controller.signal)
      .then(data => { if (!controller.signal.aborted) setEvidence(data); })
      .catch(e => { if (!controller.signal.aborted) setError(e); });
    return () => controller.abort();
  }, [task.id, task.updated_at, count]);
  const e = evidence;
  const current = !!e && e.test?.passed && e.test.exit_code === 0 && !!e.test_sha && e.test_sha === task.commit && e.test.sha === task.commit;
  const reviewed = !!e && !!e.review_sha && e.review_sha === task.commit && !!e.reviewer && !!e.author && e.reviewer !== e.author;
  const canRevert = admin && e?.merged_sha && !e.revert && !e.uncertain && terminal.includes(task.status) && !all.agents.some(a => a.task_id === task.id && a.role === "rollback");
  return <Panel title={t("커밋 검증 근거", "Commit evidence")} icon={GitPullRequest}>
    <ErrorMessage error={error} retry={() => setCount(n => n + 1)} />
    {!e && !error && <Spinner />}
    {e && <>
      <Meta items={[
        [t("작성 세션", "Author session"), e.author && <a href={link("sessions", e.author)}>{e.author}</a>],
        [t("검토 세션", "Review session"), e.reviewer && <a href={link("sessions", e.reviewer)}>{e.reviewer}</a>],
        [t("검토 SHA", "Review SHA"), <Sha sha={e.review_sha} />],
        [t("테스트 SHA", "Test SHA"), <Sha sha={e.test_sha} />],
        [t("게시 SHA", "Pushed SHA"), <Sha sha={e.pushed_sha} />],
        [t("병합 SHA", "Merged SHA"), <Sha sha={e.merged_sha} />],
        [t("현재 커밋 테스트", "Current commit test"), current ? t("통과", "Passed") : t("미확인", "Unverified")],
        [t("독립 리뷰", "Independent review"), reviewed ? t("확인됨", "Verified") : t("미확인", "Unverified")],
      ]} />
      {e.uncertain && <p className="notice warn">{t("원격 변경 결과를 확인하지 못했습니다. GitHub에서 상태를 확인하세요.",
        "Remote change unconfirmed. Verify the current state on GitHub.")}</p>}
      {([
        [t("테스트 기록", "Test receipt"), e.test],
        [t("병합 후 회귀 테스트", "Post-merge regression"), e.regression],
        [t("로컬 되돌리기 테스트", "Local revert test"), e.revert],
      ] as const).map(([label, receipt]) => receipt && <details key={label} className="advanced evidence-details">
        <summary>{label} · {receipt.passed && receipt.exit_code === 0 ? t("통과", "Passed") : t("실패", "Failed")}</summary>
        <Meta items={[
          ["SHA", <Sha sha={receipt.sha} />],
          ["Exit code", receipt.exit_code], [t("소요 시간", "Duration"), receipt.duration_ms + " ms"],
          ["Output SHA256", <Sha sha={receipt.output_sha256} />], ["Command SHA256", <Sha sha={receipt.command_sha256} />],
        ]} />
      </details>)}
      {e.revert && <p className="notice warn">{t("되돌리기는 로컬에만 적용됩니다. 최종 검증 전까지 상위 작업은 실패 상태로 유지됩니다.",
        "The revert is local only. The parent task stays failed until final verification.")}</p>}
      {canRevert && <div className="panel-body"><button type="button" className="btn outline-danger" onClick={() => show({
        kind: "confirm", title: t("변경 되돌리기 준비", "Prepare revert"), label: t("준비", "Prepare"), danger: true,
        body: t("되돌릴 브랜치를 로컬에만 생성하고 테스트합니다. 게시 전 별도 리뷰가 필요하며 최종 검증 전까지 상위 작업은 실패 상태로 유지됩니다.",
          "Prepare and test a local revert only. Publication requires independent review. The parent task stays failed until final verification.") + "\n\n" + e.merged_sha,
        action: () => request(resource("tasks", task.id, "rollback"), "POST"),
      })}><RotateCcw size={15} />{t("되돌리기 준비", "Prepare revert")}</button></div>}
    </>}
  </Panel>;
}

function PullDetails({ item }: { item: Pull }) {
  const { t, date } = useLocale();
  const { tasks, canRun, notify, refresh } = useDashboard();
  const { pending, run, error } = useAction();
  const task = tasks.get(item.task_id);
  return <>
    <Back page="github" />
    <PageTitle title={"#" + item.number + " " + item.title} description={item.repo}>
      {gitURL(item.url) && <a className="btn" href={gitURL(item.url)} target="_blank" rel="noopener noreferrer">GitHub<ExternalLink size={15} /></a>}
      {canRun && !item.merged && <button type="button" className="btn primary" disabled={pending} onClick={() => void run(async () => {
        await request(resource("pulls", item.id, "refresh"), "POST");
        refresh();
        notify(t("상태 갱신을 요청했습니다.", "Refresh requested."));
      })}>{pending ? <Spinner /> : <RefreshCw size={15} />}{t("상태 갱신", "Refresh status")}</button>}
    </PageTitle>
    <ErrorMessage error={error} />
    {task?.commit && item.sha !== task.commit && <div className="notice warn">{t("현재 PR 커밋과 작업 커밋이 다릅니다. 새 검증이 필요합니다.",
      "PR head differs from the task commit. Revalidation is required.")}</div>}
    <div className="two-col">
      <div className="stack">
        <Panel title="Pull request" aside={<Status value={item.merged ? "merged" : item.state} />}>
          <Meta items={[
            [t("작업", "Task"), task && <a href={link("tasks", task.id)}>{task.title}</a>],
            [t("브랜치", "Branch"), item.branch + " → " + item.base],
            ["Head SHA", <Sha sha={item.sha} />],
            ["Base SHA", <Sha sha={item.base_sha} />],
            ["CI", <Status value={item.ci} />], [t("GitHub 리뷰", "GitHub review"), item.review],
            [t("병합 가능", "Mergeable"), item.mergeable ? t("예", "Yes") : t("아니요 또는 미확인", "No or unknown")],
            [t("업데이트", "Updated"), date(item.updated_at, "full")],
          ]} />
        </Panel>
        <Panel title={t("CI 검사", "CI checks")}>
          {item.checks?.length ? <div className="panel-body stack">
            {item.checks.map((c, i) => <div className="between" key={i}><span>{c.name} · {c.source}</span><Status value={c.state} /></div>)}
          </div> : <Empty title={t("검사 결과가 없습니다", "No checks reported")} />}
        </Panel>
      </div>
      {task && <TaskEvidence task={task} />}
    </div>
  </>;
}

function Issues({ project }: { project: Project }) {
  const { t } = useLocale();
  const { admin, canRun, show } = useDashboard();
  const path = resource("projects", project.id, "issues");
  const { items, error, reload } = useList<Issue>(path);
  const [title, setTitle] = useState("");
  const [body, setBody] = useState("");
  const [q, setQ] = useState("");
  const filtered = items?.filter(i => matches(q, i.title, i.number));
  return <>
    {admin && <details className="advanced panel issue-form">
      <summary>{t("GitHub 이슈 생성", "Create GitHub issue")}</summary>
      <form className="stack" onSubmit={e => {
        e.preventDefault();
        if (!title.trim()) return;
        show({
          kind: "confirm", title: t("GitHub에 이슈 게시", "Publish issue to GitHub"), label: t("게시", "Publish"),
          body: project.repo + "\n" + title + "\n\n" + body,
          action: async () => {
            await request(path, "POST", { title: title.trim(), body });
            setTitle("");
            setBody("");
            reload();
          },
        });
      }}>
        <Field label={t("제목", "Title")}><input required value={title} onChange={e => setTitle(e.target.value)} /></Field>
        <Field label={t("본문", "Body")}><textarea rows={4} value={body} onChange={e => setBody(e.target.value)} /></Field>
        <button type="submit" className="btn primary self" disabled={!title.trim()}>{t("게시 전 확인", "Review before posting")}</button>
      </form>
    </details>}
    <div className="toolbar">
      <SearchBox value={q} set={setQ} label={t("이슈 검색", "Search issues")} />
      <button type="button" className="btn" onClick={reload}><RefreshCw size={15} />{t("새로고침", "Refresh")}</button>
    </div>
    <ErrorMessage error={error} retry={reload} />
    {!items && !error && <Spinner />}
    {items && filtered && (!filtered.length ? <Panel><Empty title={t("이슈가 없습니다", "No issues")} /></Panel> :
      <Paged items={filtered}>{rows => rows.map(issue =>
        <Panel key={issue.number} title={"#" + issue.number + " " + issue.title} icon={CircleDot} aside={<Status value={issue.state} />}>
          <div className="panel-body stack">
            <pre className="plain">{issue.body}</pre>
            <div className="row wrap">
              {gitURL(issue.url) && <a className="text-button" href={gitURL(issue.url)} target="_blank" rel="noopener noreferrer">GitHub<ExternalLink size={14} /></a>}
              {canRun && <button type="button" className="btn" onClick={() => show({ kind: "task", project: project.id, issue })}>
                <Plus size={15} />{t("작업 생성", "New task")}</button>}
            </div>
          </div>
        </Panel>
      )}</Paged>)}
  </>;
}

export function GitHub() {
  const { data, route, project } = useDashboard();
  const { t } = useLocale();
  const [issues, setIssues] = useState(false);
  const [q, setQ] = useState("");
  const [repo, setRepo] = useState(route.query.get("repo") ?? "");
  const projects = data.projects.filter(p => p.repo && (!project || project === p.id));
  const selected = projects.find(p => p.repo === repo) ?? (projects.length === 1 ? projects[0] : undefined);
  const selectedPull = data.pulls.find(p => p.id === route.id);
  const pulls = latest(data.pulls.filter(p => (!selected || p.repo === selected.repo) && matches(q, p.title, p.repo, p.number, p.sha, p.state)));
  if (route.id) return selectedPull ? <PullDetails item={selectedPull} /> : <><Back page="github" /><NoResults /></>;
  return <>
    <PageTitle description={t("PR, 검토 결과와 커밋별 CI 상태를 확인합니다.", "Track pull requests, reviews and checks for each commit.")} />
    <div className="toolbar">
      <div className="segments">
        <button type="button" aria-pressed={!issues} onClick={() => setIssues(false)}>Pull requests</button>
        <button type="button" aria-pressed={issues} onClick={() => setIssues(true)}>Issues</button>
      </div>
      <select aria-label={t("저장소", "Repository")} value={selected?.repo ?? ""} onChange={e => setRepo(e.target.value)}>
        <option value="">{issues ? t("저장소 선택", "Select repository") : t("모든 저장소", "All repositories")}</option>
        {projects.map(p => <option key={p.id} value={p.repo}>{p.repo}</option>)}
      </select>
      {!issues && <SearchBox value={q} set={setQ} label={t("PR, 커밋 검색", "Search PR or SHA")} />}
    </div>
    {issues ? selected ? <Issues key={selected.id} project={selected} /> : <Panel><Empty icon={CircleDot}
      title={t("이슈를 볼 저장소를 선택하세요", "Select a repository to browse issues")} /></Panel> :
      !pulls.length ? <Panel><Empty icon={GitPullRequest} title={t("표시할 PR이 없습니다", "No pull requests")}
        hint={t("프로젝트의 GitHub 저장소와 PR 자동 생성 정책을 확인하세요.", "Check the project's GitHub repository and auto PR settings.")}>
        <a className="btn" href={link("projects")}>{t("프로젝트 보기", "View projects")}<ArrowRight size={15} /></a>
      </Empty></Panel> : <Panel><Paged items={pulls}>{rows => <div className="data-table"><table>
        <thead><tr><th>Pull request</th><th>{t("상태", "Status")}</th><th>Head SHA</th><th>CI</th><th>{t("리뷰", "Review")}</th></tr></thead>
        <tbody>{rows.map(item => <tr key={item.id}>
          <td><a className="row-title" href={link("github", item.id)}>#{item.number} {item.title}</a><small>{item.repo}</small></td>
          <td><Status value={item.merged ? "merged" : item.state} /></td><td><code>{item.sha.slice(0, 10)}</code></td>
          <td><Status value={item.ci} /></td><td>{item.review || "—"}</td>
        </tr>)}</tbody>
      </table></div>}</Paged></Panel>}
  </>;
}
