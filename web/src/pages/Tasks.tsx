import { TaskEvidence } from "./GitHub.tsx";
import { AttemptHistory } from "./AttemptHistory.tsx";
import { TaskGuidance, reviewOnlyRetry } from "./TaskGuidance.tsx";
import { useState } from "react";
import type { ReactNode } from "react";
import {
  Archive, ArchiveRestore, ArrowRight, Ban, Bot, ChevronRight, Flag, GitBranch, ListChecks, Network, Pause, Pencil, Play, RotateCcw,
} from "lucide-react";
import { actionsFor, editable, filterArchived, latest, link, matches, terminal } from "../domain.ts";
import type { ArchiveFilter } from "../domain.ts";
import { taskStates } from "../types.ts";
import type { Task, TaskState } from "../types.ts";
import { useDashboard } from "../context.ts";
import { useLocale } from "../locale.tsx";
import { useAction } from "../live.ts";
import { request, resource } from "../api.ts";
import {
  Back, CopyButton, CreateTask, Empty, ErrorMessage, Meta, NoResults, PageTitle,
  Paged, Panel, Progress, SearchBox, Spinner, Status,
} from "../components/UI.tsx";

function TaskActions({ task, reviewOnly }: { task: Task; reviewOnly: boolean }) {
  const { canRun, show, refresh, notify, connection } = useDashboard();
  const { t, term } = useLocale();
  const { pending, run, error } = useAction();
  const icons = { pause: Pause, cancel: Ban, resume: Play, retry: RotateCcw };
  if (!canRun) return null;
  const archived = !!task.archived_at;
  const canArchive = archived || terminal.includes(task.status);
  return <>
    {!archived && editable.includes(task.status) && <button type="button" className="btn" disabled={pending}
      onClick={() => show({ kind: "task", task })}><Pencil size={15} />{t("수정", "Edit")}</button>}
    {!archived && actionsFor(task.status).map(action => {
      const Icon = icons[action];
      const label = action === "retry" && reviewOnly ? t("리뷰 재시도", "Retry review") : term(action);
      const submit = async () => {
        await request(resource("tasks", task.id, action), "POST");
      };
      return <button type="button" key={action} className={"btn " + (action === "cancel" ? "outline-danger" : "primary")}
        disabled={pending || connection === "offline"} onClick={() => {
          if (action === "cancel") show({
            kind: "confirm", title: term(action), body: task.title + "\n\n" +
              t("이 작업을 중단하고 남은 단계를 취소합니다.", "Stop the task and cancel its remaining steps."),
            danger: true, label: term(action), action: submit,
          });
          else void run(async () => {
            await submit();
            refresh();
            notify(t("요청을 처리했습니다.", "Request completed."));
          });
        }}>{pending ? <Spinner /> : <Icon size={15} />}{label}</button>;
    })}
    {canArchive && <button type="button" className="btn" disabled={pending || connection === "offline"}
      onClick={() => void run(async () => {
        await request(resource("tasks", task.id, archived ? "unarchive" : "archive"), "POST");
        refresh();
        notify(archived ? t("보관을 해제했습니다.", "Task restored from the archive.") : t("작업을 보관했습니다.", "Task archived."));
      })}>{pending ? <Spinner /> : archived ? <ArchiveRestore size={15} /> : <Archive size={15} />}{archived ? t("보관 해제", "Unarchive") : t("보관", "Archive")}</button>}
    <ErrorMessage error={error} />
  </>;
}

function DependencyGraph({ task }: { task: Task }) {
  const { t } = useLocale();
  const { all, tasks } = useDashboard();
  const before = task.dependencies ?? [];
  const after = all.tasks.filter(item => item.dependencies?.includes(task.id));
  function column(title: string, ids: string[]) {
    return <div className="graph-col">
      <h3>{title} · {ids.length}</h3>
      {ids.map(id => {
        const item = tasks.get(id);
        if (!item) return <span key={id}>{id}</span>;
        return <a key={id} href={link("tasks", item.id)} className="graph-node">
          <strong>{item.title}</strong><Status value={item.status} />
        </a>;
      })}
      {!ids.length && <small>{t("없음", "None")}</small>}
    </div>;
  }
  return <Panel title={t("작업 의존성", "Task dependencies")} icon={Network}>
    <div className="dependency-graph">
      {column(t("선행 작업", "Prerequisites"), before)}
      <ArrowRight size={18} />
      <div className="graph-node focal"><h3>{t("현재 작업", "Current task")}</h3><strong>{task.title}</strong><Status value={task.status} /></div>
      <ArrowRight size={18} />
      {column(t("후속 작업", "Dependents"), after.map(item => item.id))}
    </div>
  </Panel>;
}

function CopyValue({ value, label }: { value: string; label: string }) {
  return <span className="row" role="group" aria-label={label}><code>{value}</code><CopyButton value={value} /></span>;
}

function TaskGit({ item }: { item: Task }) {
  const { data, projects } = useDashboard();
  const { t, term } = useLocale();
  const project = projects.get(item.project_id);
  const pulls = data.pulls.filter(p => p.task_id === item.id);
  if (!item.commit && !item.branch && !project?.worktree) return null;
  const branch = t("브랜치", "Branch");
  const commit = t("커밋", "Commit");
  const inspect = t("읽기 전용 명령", "Read-only CLI");
  const hasBranch = item.branch && /^[a-zA-Z0-9_][a-zA-Z0-9_-]*(?:[./][a-zA-Z0-9_-]+)*$/.test(item.branch);
  const hasCommit = /^[a-f0-9]{40}$/.test(item.commit);
  // Match the CLI's canonical UUID check before interpolating a shell argument.
  const canInspect = hasCommit && /^[a-f0-9]{8}-(?:[a-f0-9]{4}-){3}[a-f0-9]{12}$/.test(item.id);
  return <Panel title="Git" icon={GitBranch}>
    <Meta items={[
      [branch, hasBranch ? <CopyValue value={item.branch} label={branch} /> : item.branch],
      [commit, hasCommit ? <CopyValue value={item.commit} label={commit} /> : item.commit],
      ...(canInspect ? [[inspect, <CopyValue value={"catdori task inspect " + item.id} label={inspect} />] as [string, ReactNode]] : []),
      ["Auto PR", term(project?.auto_pr ? "enabled" : "disabled")],
      ["Auto Merge", term(project?.auto_merge ? "enabled" : "disabled")],
      ["PR", pulls.length ? pulls.map(p => <a key={p.id} href={link("github", p.id)}>#{p.number} · {p.state}</a>) : "—"],
    ]} />
  </Panel>;
}

function TaskDetail({ item }: { item: Task }) {
  const { data, projects, workers } = useDashboard();
  const { t, term, date, usd, bytes } = useLocale();
  const project = projects.get(item.project_id);
  const agents = data.agents.filter(a => a.task_id === item.id).sort((a, b) => a.stage - b.stage);
  const approvals = data.approvals.filter(a => a.task_id === item.id && a.status === "pending");
  const reviewOnly = reviewOnlyRetry(item, agents);
  return <>
    <Back page="tasks" />
    <PageTitle title={item.title}><TaskActions task={item} reviewOnly={reviewOnly} /></PageTitle>
    <div className="detail-grid">
      <div className="stack">
        <Panel title={t("진행 상황", "Progress")} aside={<span className="row wrap">{item.archived_at && <Status value="archived" />}<Status value={item.status} /></span>}>
          <div className="panel-body stack">
            <Progress label={t("진행률", "Task progress")} value={item.progress} />
            <TaskGuidance task={item} reviewOnly={reviewOnly} />
            {approvals.map(a => <a className="notice warn" key={a.id} href={link("approvals", a.id)}>
              <strong>{term("pending")}</strong><span className="truncate">{a.question}</span><ChevronRight size={17} />
            </a>)}
            <div className="row wrap">
              <a className="text-button" href={link("sessions", "", { task: item.id })}>{term("sessions")} <ArrowRight size={14} /></a>
              <a className="text-button" href={link("logs", "", { task: item.id })}>{term("logs")} <ArrowRight size={14} /></a>
              <a className="text-button" href={link("usage", "", { task: item.id })}>{term("usage")} <ArrowRight size={14} /></a>
            </div>
          </div>
        </Panel>
        <Panel title={t("작업 지시", "Instructions")} aside={<CopyButton value={item.prompt} />}>
          <pre className="prose">{item.prompt}</pre>
        </Panel>
        {item.result && <Panel title={item.commit ? t("에이전트 보고", "Agent report") : t("실행 결과", "Result")} aside={<CopyButton value={item.result} />}>
          <pre className="prose">{item.result}</pre>
        </Panel>}
        <Panel title={term("agents")} icon={Bot} aside={<span className="count">{agents.length}</span>}>
          {agents.length ? <div className="compact-list">{agents.map(a => <a href={link("agents", a.id)} key={a.id}>
            <span><strong className="truncate">{a.stage} · {term(a.role)}</strong>
              <small className="truncate">{a.model || term("auto")} · {a.workflow || term("none")}</small></span>
            <Progress label={term(a.role)} value={a.progress} /><Status value={a.status} />
          </a>)}</div> : <Empty title={t("배정된 에이전트가 없습니다", "No agents assigned")} />}
        </Panel>
        <AttemptHistory task={item} />
        <DependencyGraph task={item} />
        {item.commit && <TaskEvidence task={item} />}
      </div>
      <div className="stack">
        {item.commit && <TaskGit item={item} />}
        <Panel title={t("작업 정보", "Task details")}>
          <Meta items={[
            ["ID", <span className="row"><code>{item.id}</code><CopyButton value={item.id} /></span>],
            [term("project_id"), project && <a href={link("projects", project.id)}>{project.name}</a>],
            [t("유형", "Type"), term(item.kind)],
            [t("우선순위", "Priority"), item.priority],
            [term("worker"), item.worker_id && <a href={link("workers", item.worker_id)}>{workers.get(item.worker_id)?.name ?? item.worker_id}</a>],
            [term("model"), item.model || term("auto")],
            [t("추론 수준", "Thinking"), item.thinking || term("auto")],
            [t("워크플로", "Workflow"), item.workflow || term("auto")],
            [t("리소스", "Resources"), item.heavy ? t("고부하", "Heavy") : t("표준", "Standard")],
            ["RAM", bytes(item.memory_mb)], [t("디스크", "Disk"), bytes(item.disk_mb)],
            [t("실행 시도", "Attempts"), item.attempts],
            [t("재시도 한도", "Retry limit"), item.max_retries],
            [t("예상 비용/턴", "Estimate/turn"), usd(item.estimate_usd, item.estimate_usd > 0)],
            [t("비용", "Cost"), usd(item.cost, item.cost_known)],
            [t("요청 출처", "Source"), item.source],
            [t("생성", "Created"), date(item.created_at, "full")],
            [t("업데이트", "Updated"), date(item.updated_at, "full")],
            [t("종료", "Finished"), date(item.finished_at, "full")],
            [t("보관", "Archived"), date(item.archived_at ?? "", "full")],
          ]} />
        </Panel>
        {!item.commit && <TaskGit item={item} />}
      </div>
    </div>
  </>;
}

export function TaskRows({ tasks }: { tasks: Task[] }) {
  const { projects } = useDashboard();
  const { t, term, date } = useLocale();
  return <Paged items={tasks}>{rows => <div className="data-table">
    <table className="task-table">
      <thead><tr><th>{term("task_id")}</th><th>{t("상태", "Status")}</th><th>{t("우선순위", "Priority")}</th>
        <th>{t("진행률", "Progress")}</th><th>{t("업데이트", "Updated")}</th></tr></thead>
      <tbody>{rows.map(task => <tr key={task.id}>
        <td><a className="row-title" href={link("tasks", task.id)}>{task.title}</a>
          <small>{projects.get(task.project_id)?.name} · {term(task.kind)}</small>
        </td>
        <td><span className="row wrap"><Status value={task.status} />{task.archived_at && <Status value="archived" />}</span></td>
        <td><span className="row"><Flag size={14} />{task.priority}</span></td>
        <td><Progress value={task.progress} label={task.title} /></td>
        <td><time dateTime={task.updated_at} title={date(task.updated_at, "full")}>{date(task.updated_at)}</time></td>
      </tr>)}</tbody>
    </table>
  </div>}</Paged>;
}

const stages: TaskState[][] = [["queued"], ["running"], ["blocked", "waiting", "paused"], ["review"], ["completed", "failed", "canceled"]];
function Board({ items, archive }: { items: Task[]; archive: ArchiveFilter }) {
  const { projects, canRun, refresh, notify, connection } = useDashboard();
  const { t, term } = useLocale();
  const { pending, run, error } = useAction();
  const [selected, setSelected] = useState<Set<string>>(new Set());
  const labels = [term("queued"), term("running"), t("주의 필요", "Attention"), term("review"), t("종료", "Finished")];
  // Archived tasks are read-only history; only active finished work can be selected.
  const selectable = canRun && archive !== "only"
    ? items.filter(task => terminal.includes(task.status) && !task.archived_at).map(task => task.id) : [];
  const selectableIds = new Set(selectable);
  const chosen = selectable.filter(id => selected.has(id));
  const allSelected = selectable.length > 0 && chosen.length === selectable.length;
  const toggle = (id: string) => setSelected(current => {
    const next = new Set(current);
    if (next.has(id)) next.delete(id); else next.add(id);
    return next;
  });
  const toggleAll = () => setSelected(current => {
    const next = new Set(current);
    if (allSelected) selectable.forEach(id => next.delete(id));
    else selectable.forEach(id => next.add(id));
    return next;
  });
  const archiveSelected = () => void run(async () => {
    const ids = chosen;
    for (const id of ids) await request(resource("tasks", id, "archive"), "POST");
    setSelected(new Set());
    refresh();
    notify(ids.length === 1 ? t("1개 작업을 보관했습니다.", "1 task archived.") : t(`${ids.length}개 작업을 보관했습니다.`, `${ids.length} tasks archived.`));
  });
  return <div className="board">
    {stages.map((group, i) => {
      const tasks = items.filter(task => group.includes(task.status));
      const finished = i === stages.length - 1;
      return <section key={labels[i]}>
        <h2><span className={"dot " + group[0]} />{labels[i]}<span className="count">{tasks.length}</span></h2>
        {finished && selectable.length > 0 && <div className="board-actions">
          <label className="board-select"><input type="checkbox" checked={allSelected}
            ref={element => { if (element) element.indeterminate = chosen.length > 0 && !allSelected; }}
            onChange={toggleAll} />{t("전체 선택", "Select all")}</label>
          <button type="button" className="btn small" disabled={pending || !chosen.length || connection === "offline"}
            onClick={archiveSelected}>{pending ? <Spinner /> : <Archive size={15} />}{t(`보관 (${chosen.length})`, `Archive (${chosen.length})`)}</button>
        </div>}
        {finished && <ErrorMessage error={error} />}
        <Paged items={tasks} size={12}>{rows => rows.map(task => {
          const checkable = selectableIds.has(task.id);
          return <div key={task.id} className={"kanban-task panel" + (checkable && selected.has(task.id) ? " selected" : "")}>
            {checkable && <label className="kanban-check">
              <input type="checkbox" checked={selected.has(task.id)} onChange={() => toggle(task.id)}
                aria-label={t(`${task.title} 선택`, `Select ${task.title}`)} />
            </label>}
            <a href={link("tasks", task.id)} className="kanban-body">
              <div className="between"><small className="truncate">{projects.get(task.project_id)?.name}</small><span className="inline"><Flag size={13} />{task.priority}</span></div>
              <strong>{task.title}</strong>
              <span className="row wrap"><Status value={task.status} />{task.archived_at && <Status value="archived" />}</span>
              <Progress label={task.title} value={task.progress} />
              <small className="between"><span className="inline"><Bot size={14} />{task.agent_count}</span>
                {!!task.dependencies?.length && <span className="inline"><Network size={14} />{task.dependencies.length}</span>}
              </small>
            </a>
          </div>;
        })}</Paged>
        {!tasks.length && <p className="board-empty">{t("작업 없음", "No tasks")}</p>}
      </section>;
    })}
  </div>;
}

export function Tasks() {
  const { route, data, tasks } = useDashboard();
  const { t, term } = useLocale();
  const board = route.page === "kanban";
  const [search, setSearch] = useState("");
  const [status, setStatus] = useState(route.query.get("status") ?? "");
  const [archive, setArchive] = useState<ArchiveFilter>("hide");
  const [order, setOrder] = useState(board ? "priority" : "latest");
  const archivedCount = data.tasks.filter(task => !!task.archived_at).length;
  const visible = latest(filterArchived(data.tasks, archive).filter(task => (!status || task.status === status) &&
    matches(search, task.title, task.id, task.kind, task.branch, task.status, term(task.status), task.model, task.workflow)));
  if (order === "priority") visible.sort((a, b) => b.priority - a.priority);
  if (order === "oldest") visible.sort((a, b) => Date.parse(a.created_at) - Date.parse(b.created_at));
  const item = tasks.get(route.id);
  if (route.id) return item ? <TaskDetail item={item} /> : <><Back page="tasks" /><Empty title={t("작업을 찾을 수 없습니다", "Task not found")} /></>;
  const reset = () => { setSearch(""); setStatus(""); setArchive("hide"); };
  return <>
    <PageTitle description={t(`작업 ${data.tasks.length - archivedCount}개 · 보관 ${archivedCount}개`, `${data.tasks.length - archivedCount} tasks · ${archivedCount} archived`)}><CreateTask /></PageTitle>
    <div className="toolbar">
      <SearchBox value={search} set={setSearch} label={t("제목, ID, 모델 검색", "Search title, ID, model")} />
      <select aria-label={t("작업 상태", "Task status")} value={status} onChange={e => setStatus(e.target.value)}>
        <option value="">{t("모든 상태", "All statuses")}</option>
        {taskStates.map(s => <option key={s} value={s}>{term(s)}</option>)}
      </select>
      <select aria-label={t("보관함", "Archive")} value={archive} onChange={e => setArchive(e.target.value as ArchiveFilter)}>
        <option value="hide">{t("보관된 작업 숨김", "Hide archived")}</option>
        <option value="all">{t("모든 작업", "All tasks")}</option>
        <option value="only">{t("보관된 작업만", "Archived only")}</option>
      </select>
      <select aria-label={t("정렬", "Sort")} value={order} onChange={e => setOrder(e.target.value)}>
        <option value="latest">{t("최근 변경순", "Last updated")}</option>
        <option value="priority">{t("높은 우선순위순", "Highest priority")}</option>
        <option value="oldest">{t("오래된 순", "Oldest created")}</option>
      </select>
      <div className="segments">
        <a href={link("tasks")} aria-current={board ? undefined : "page"}>{t("목록", "List")}</a>
        <a href={link("kanban")} aria-current={board ? "page" : undefined}>{term("kanban")}</a>
      </div>
    </div>
    {!data.tasks.length ? <Panel><Empty icon={ListChecks} title={t("아직 작업이 없습니다", "No tasks yet")}
      hint={t("작업 지시를 입력하면 모델과 실행 전략을 자동으로 선택합니다.", "Enter a task and CatDori selects a model and strategy.")} /></Panel> :
      !visible.length ? (archive === "hide" && archivedCount > 0 && !search && !status
        ? <Panel><Empty icon={Archive} title={t("활성 작업이 없습니다", "No active tasks")}
          hint={t("모든 작업이 보관되어 있습니다. 보관함에서 확인할 수 있습니다.", "All tasks are archived. Show the archive to view them.")}>
          <button type="button" className="text-button" onClick={() => setArchive("only")}>{t("보관함 보기", "View archive")}</button></Empty></Panel>
        : <NoResults reset={reset} />) :
      board ? <Board items={visible} archive={archive} /> : <Panel><TaskRows tasks={visible} /></Panel>}
  </>;
}
