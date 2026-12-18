import { useId, useState } from "react";
import { ArrowRight, FolderGit2, Gauge, Pencil, Plus, RefreshCw, Server, Trash2 } from "lucide-react";
import { useDashboard } from "../context.ts";
import { useLocale } from "../locale.tsx";
import { latest, link, matches, terminal, workerStats } from "../domain.ts";
import { request, resource } from "../api.ts";
import { useAction, useList } from "../live.ts";
import type { Project, Worker } from "../types.ts";
import {
  Back, CreateTask, Empty, ErrorMessage, Meta, NoResults, PageTitle, Paged, Panel, Progress, SearchBox, Spinner, Status,
} from "../components/UI.tsx";
import { TaskRows } from "./Tasks.tsx";
import { ProjectLessons } from "./ProjectLessons.tsx";

function ProjectDetail({ item }: { item: Project }) {
  const { all, workers, admin, show } = useDashboard();
  const { t, date, term } = useLocale();
  const tasks = latest(all.tasks.filter(t => t.project_id === item.id));
  return <>
    <Back page="projects" />
    <PageTitle title={item.name} description={item.path}>
      {admin && <button type="button" className="btn" onClick={() => show({ kind: "project", project: item })}>
        <Pencil size={15} />{t("수정", "Edit")}</button>}
      <CreateTask project={item.id} />
    </PageTitle>
    <div className="two-col">
      <Panel title={t("프로젝트 정보", "Project details")}>
        <Meta items={[
          ["ID", item.id],
          [t("등록", "Added"), date(item.created_at, "full")],
          [t("허용 모델", "Allowed models"), item.allowed_models?.length ?
            <div className="stack tiny">{item.allowed_models.map(id => <code key={id} className="plain">{id}</code>)}</div> :
            t("제한 없음", "Unrestricted")],
          [t("Persistent 모드", "Persistent mode"), term(item.persistent ? "enabled" : "disabled")],
          [t("도구 승인", "Tool approval"), item.auto_approve ? t("자동 승인", "Automatic") : t("허브 설정", "Hub default")],
          [t("테스트 명령", "Test command"), item.test?.length ? <code>{JSON.stringify(item.test)}</code> : "—"],
          [t("워크트리 격리", "Isolated worktree"), term(item.worktree ? "enabled" : "disabled")],
          ...Object.entries(item.paths ?? {}).map(([id, path]): [string, string] => [workers.get(id)?.name ?? id, path]),
        ]} />
      </Panel>
      <Panel title="GitHub" aside={item.repo && <a className="text-button" href={link("github", "", { repo: item.repo })}>
        {t("PR 확인", "Pull requests")}<ArrowRight size={14} /></a>}>
        <Meta items={[
          [t("저장소", "Repository"), item.repo], [t("기본 브랜치", "Base branch"), item.base],
          ["Auto PR", term(item.auto_pr ? "enabled" : "disabled")],
          [t("병합 권한 (Auto-merge)", "Merge permission (Auto-merge)"), term(item.auto_merge ? "enabled" : "disabled")],
          [t("필수 검사", "Required checks"), item.required_checks?.join(", ")],
        ]} />
      </Panel>
    </div>
    <ProjectLessons key={item.id} project={item.id} />
    <Panel title={term("tasks")} aside={<span className="count">{tasks.length}</span>}>
      {tasks.length ? <TaskRows tasks={tasks} /> : <Empty title={t("이 프로젝트에 작업이 없습니다", "No tasks in this project")} />}
    </Panel>
  </>;
}

export function Projects() {
  const { all, admin, show, route, projects, select } = useDashboard();
  const { t, date } = useLocale();
  const [search, setSearch] = useState("");
  const list = all.projects.filter(p => matches(search, p.name, p.path, p.repo, p.id));
  const counts = new Map<string, { open: number; total: number }>();
  for (const task of all.tasks) {
    const item = counts.get(task.project_id) ?? { open: 0, total: 0 };
    item.total++;
    if (!terminal.includes(task.status)) item.open++;
    counts.set(task.project_id, item);
  }
  const item = projects.get(route.id);
  if (route.id) return item ? <ProjectDetail item={item} /> : <><Back page="projects" /><NoResults /></>;
  return <>
    <PageTitle description={t("허브에 등록된 프로젝트와 Git 정책을 관리합니다.", "Manage projects and Git policies on the hub.")}>
      {admin && <button type="button" className="btn primary" onClick={() => show({ kind: "project" })}><Plus size={17} />{t("프로젝트 추가", "Add project")}</button>}
    </PageTitle>
    <div className="toolbar"><SearchBox value={search} set={setSearch} label={t("프로젝트, 경로, 저장소 검색", "Search project, path, repository")} /></div>
    {list.length ? <div className="tiles">
      {list.map(p => {
        const { open, total } = counts.get(p.id) ?? { open: 0, total: 0 };
        return <Panel key={p.id} icon={FolderGit2} title={<a className="truncate" href={link("projects", p.id)} onClick={() => select(p.id)}>{p.name}</a>}
          aside={<CreateTask project={p.id} small />}>
          <div className="panel-body stack">
            <code className="plain">{p.path}</code>
            <div className="row wrap"><small>{p.repo || t("저장소 미연결", "No repository")}</small>
              {!!p.allowed_models?.length && <span className="tag">{t(`허용 모델 ${p.allowed_models.length}개`, `${p.allowed_models.length} allowed models`)}</span>}
              {p.persistent && <span className="tag">Persistent</span>}
              {p.auto_approve && <span className="tag">{t("도구 자동 승인", "Auto-approve tools")}</span>}
              {p.worktree && <span className="tag">Worktree</span>}
              {p.auto_pr && <span className="tag">Auto PR</span>}
              {p.auto_merge && <span className="tag">Auto Merge</span>}
            </div>
            <div className="between rule">
              <span>{t(`진행 중 ${open} / 전체 ${total}`, `${open} open / ${total} total`)}</span>
              <small>{date(p.created_at)}</small>
            </div>
            <a className="text-button self" href={link("projects", p.id)} onClick={() => select(p.id)}>{t("프로젝트 열기", "Open project")}<ArrowRight size={14} /></a>
          </div>
        </Panel>;
      })}
    </div> : all.projects.length ? <NoResults reset={() => setSearch("")} /> :
      <Panel><Empty title={t("등록된 프로젝트가 없습니다", "No projects yet")} icon={FolderGit2}
        hint={t("프로젝트 경로를 등록하면 작업과 Git 이력을 함께 추적할 수 있습니다.", "Register a directory to track tasks and Git changes together.")} /></Panel>}
  </>;
}

function WorkerBars({ item }: { item: Worker }) {
  const { t, bytes, num } = useLocale();
  const stats = workerStats(item);
  const levels = [
    ["CPU", stats.cpu, item.cpus ? num(item.cpus) + " cores" : "", ""],
    ["RAM", stats.ram, stats.ram !== null ? bytes(item.memory_mb - item.available_mb) + " / " + bytes(item.memory_mb) : "", "blue-fill"],
    [t("디스크", "Disk"), stats.disk, stats.disk !== null ? bytes(item.disk_mb - item.free_mb) + " / " + bytes(item.disk_mb) : "", "green-fill"],
  ] as const;
  return <div className="stack small">{levels.map(([name, value, description, color]) => <div className="usage-bar" key={name}>
    <div className="between"><strong>{name}</strong><small>{description}</small></div>
    <Progress value={value} color={color} label={item.name + " " + name} />
  </div>)}</div>;
}

function History({ worker }: { worker: Worker }) {
  const { t, date, num } = useLocale();
  const { items, error, reload } = useList<Worker>(resource("workers", worker.id, "samples"), worker.updated_at);
  const [key, setKey] = useState<"cpu" | "ram" | "disk">("cpu");
  const gradient = useId();
  const points = (items ?? []).flatMap(item => {
    const value = workerStats(item)[key];
    const time = Date.parse(item.updated_at);
    return value !== null && Number.isFinite(time) ? [{ time, value }] : [];
  }).sort((a, b) => a.time - b.time);
  const start = points[0]?.time;
  const end = points.at(-1)?.time ?? start;
  const line = points.map(p => `${(p.time - start) * 600 / Math.max(1, end - start)},${140 - p.value * 1.4}`).join(" ");
  return <Panel title={t("리소스 추이", "Resource history")} icon={Gauge} aside={<div className="segments">
    {(["cpu", "ram", "disk"] as const).map(k => <button type="button" key={k} aria-pressed={key === k}
      onClick={() => setKey(k)}>{k.toUpperCase()}</button>)}
  </div>}>
    <ErrorMessage error={error} retry={reload} />
    {!items && !error && <Spinner />}
    {items && (points.length < 2 ? <Empty title={t("측정값 수집 중", "Waiting for samples")}
      hint={t("측정값이 두 개 이상이면 추이를 표시합니다.", "The chart appears after at least two readings.")} /> :
      <div className="history">
        <svg viewBox="-48 -8 660 162" role="img" aria-label={key.toUpperCase() + " " + date(start) + " – " + date(end)}>
          <defs><linearGradient id={gradient} x1="0" y1="0" x2="0" y2="1">
            <stop offset="0" stopColor="currentColor" stopOpacity=".32" />
            <stop offset="1" stopColor="currentColor" stopOpacity=".02" />
          </linearGradient></defs>
          {[0, 25, 50, 75, 100].map(n => <g key={n}>
            <text x="-9" y={144 - 1.4 * n} textAnchor="end">{n}%</text>
            <path d={`M0 ${140 - 1.4 * n}h600`} stroke="var(--line)" strokeDasharray="4 3" />
          </g>)}
          <polygon points={"0,140 " + line + " 600,140"} fill={`url(#${gradient})`} />
          <polyline points={line} fill="none" stroke="currentColor" strokeWidth="2" strokeLinejoin="round" />
        </svg>
        <div className="between"><small>{date(start)}</small><small>{date(end)}</small></div>
        <details><summary>{t(`측정값 ${points.length}개 보기`, `View ${points.length} samples`)}</summary>
          <div className="choice-list"><Paged items={points.slice().reverse()} size={60}>{rows => rows.map((p, i) =>
            <div key={i} className="between"><small>{date(p.time, "full")}</small><span>{num(p.value)}%</span></div>
          )}</Paged></div>
        </details>
      </div>)}
  </Panel>;
}

function WorkerDetail({ item }: { item: Worker }) {
  const { t, date, term } = useLocale();
  const { admin, show, projects, data, refresh, notify, connection } = useDashboard();
  const { pending, run, error } = useAction();
  const tasks = latest(data.tasks.filter(t => t.worker_id === item.id));
  const draining = item.status === "draining";
  const toggle = draining ? t("배정 재개", "Resume assignments") : t("신규 배정 중지", "Drain");
  return <>
    <Back page="workers" />
    <PageTitle title={item.name} description={item.host || t("로컬 워커", "Local worker")}>
      {admin && <>
        <button type="button" className="btn" disabled={pending} onClick={() => show({ kind: "worker", worker: item })}>
          <Pencil size={15} />{term("settings")}</button>
        <button type="button" className="btn" disabled={pending} onClick={() => show({
          kind: "confirm", title: toggle, body: item.name, label: toggle,
          action: () => request(resource("workers", item.id), "PATCH", { status: draining ? "unknown" : "draining" }),
        })}>{toggle}</button>
        <button type="button" className="btn primary" disabled={pending || connection === "offline"} onClick={() => void run(async () => {
          await request(resource("workers", item.id, "probe"), "POST");
          notify(t("상태 확인을 요청했습니다.", "Probe requested."));
          refresh();
        })}>{pending ? <Spinner /> : <RefreshCw size={15} />}{t("상태 확인", "Probe")}</button>
      </>}
    </PageTitle>
    <ErrorMessage error={error || item.error} />
    <div className="detail-grid">
      <div className="stack">
        <History worker={item} />
        <Panel title={term("tasks")}>
          {tasks.length ? <TaskRows tasks={tasks} /> : <Empty title={t("배정된 작업이 없습니다", "No assigned tasks")} />}
        </Panel>
      </div>
      <div className="stack">
        <Panel title={term("worker")} aside={<Status value={item.status} />}>
          <div className="panel-body"><WorkerBars item={item} /></div>
          <Meta items={[
            ["ID", item.id],
            [t("슬롯 사용", "Slots in use"), item.active + " / " + item.slots],
            [t("가중치", "Weight"), item.weight],
            [t("루트 경로", "Root path"), item.root],
            ["OMP", item.omp_version || term("unknown")],
            [t("도구", "Tools"), item.tools?.join(", ")],
            [term("projects"), item.projects?.length ? item.projects.map(id => projects.get(id)?.name ?? id).join(", ") : term("all")],
            [t("측정 시각", "Measured"), date(item.updated_at, "full")],
          ]} />
        </Panel>
        {admin && item.host && <button type="button" className="btn outline-danger self" disabled={item.active > 0} onClick={() => show({
          kind: "confirm", danger: true, title: t("워커 제거", "Remove worker"),
          body: t(`${item.name} 워커를 허브에서 제거합니다.`, `Remove ${item.name} from the hub?`),
          label: t("제거", "Remove"), action: async () => {
            await request(resource("workers", item.id), "DELETE");
            location.hash = link("workers");
          },
        })}><Trash2 size={15} />{t("워커 제거", "Remove worker")}</button>}
      </div>
    </div>
  </>;
}

export function Workers() {
  const { t, term, date } = useLocale();
  const { data, admin, show, route, workers } = useDashboard();
  const [q, setQ] = useState("");
  const [status, setStatus] = useState("");
  const selected = workers.get(route.id);
  if (route.id) return selected ? <WorkerDetail item={selected} /> : <><Back page="workers" /><NoResults /></>;
  const items = data.workers.filter(w => matches(q, w.name, w.host, w.id, w.tools?.join(" ")) && (!status || status === w.status));
  return <>
    <PageTitle description={t("워커별 자원과 동시 실행 슬롯을 확인합니다.", "Monitor resource usage and session slots by worker.")}>
      {data.active_attempts !== undefined && <a href={link("settings")} className="btn">
        <Gauge size={16} />{t("허브 전체 실행", "Hub concurrency")} {data.active_attempts}/{data.settings.max_agents}
        <ArrowRight size={14} /></a>}
      {admin && <button type="button" className="btn primary" onClick={() => show({ kind: "worker" })}><Plus size={17} />{t("SSH 워커 추가", "Add SSH worker")}</button>}
    </PageTitle>
    <div className="toolbar">
      <SearchBox value={q} set={setQ} label={t("워커, 호스트, 도구 검색", "Search worker, host or tool")} />
      <select aria-label={t("워커 상태", "Worker status")} value={status} onChange={e => setStatus(e.target.value)}>
        <option value="">{t("모든 상태", "All statuses")}</option>
        {["online", "offline", "draining", "unknown"].map(s => <option value={s} key={s}>{term(s)}</option>)}
      </select>
    </div>
    {!data.workers.length ? <Panel><Empty icon={Server} title={t("허용된 워커가 없습니다", "No workers in scope")} /></Panel> :
      !items.length ? <NoResults /> : <div className="tiles">{items.map(w =>
        <Panel key={w.id} title={<a href={link("workers", w.id)}>{w.name}</a>} icon={Server} aside={<Status value={w.status} />}>
          <div className="panel-body stack">
            <div className="between"><code className="plain">{w.host || t("로컬 워커", "Local worker")}</code>
              <small>{t("슬롯", "Slots")} {w.active}/{w.slots}</small></div>
            <WorkerBars item={w} />
            {w.error && <p className="negative notice">{w.error}</p>}
            <div className="between rule"><small>{date(w.updated_at)}</small>
              <a className="text-button" href={link("workers", w.id)}>{t("상세 보기", "View details")} <ArrowRight size={14} /></a>
            </div>
          </div>
        </Panel>
      )}</div>}
  </>;
}
