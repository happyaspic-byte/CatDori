import { useState } from "react";
import { Activity, ArrowUpRight, Check, CircleDashed, Clock3, ListChecks, Server, ShieldCheck, Wallet } from "lucide-react";
import type { LucideIcon } from "lucide-react";
import { useDashboard } from "../context.ts";
import { activity, divPct, latest, link, newest, summarize, usageSince, workerStats } from "../domain.ts";
import { useLocale } from "../locale.tsx";
import { SignalArt } from "../components/SignalArt.tsx";
import { AllLink, CreateTask, Empty, PageTitle, Panel, Progress, Status } from "../components/UI.tsx";
import type { Log, Task, Worker } from "../types.ts";

function Stat({ icon: Icon, title, value, detail, href, color }: {
  icon: LucideIcon; title: string; value: string; detail: string; href: string; color: string;
}) {
  return <a className={"panel stat " + color} href={href}>
    <span className="stat-title"><span><Icon size={17} /></span>{title}<ArrowUpRight size={15} /></span>
    <strong className="number">{value}</strong>
    <small>{detail}</small>
  </a>;
}

function Onboarding() {
  const { t } = useLocale();
  const { data, admin, canRun, show } = useDashboard();
  return <section className="onboarding">
    <div>
      <h2>{data.projects.length ? t("첫 작업을 시작하세요", "Start your first task") :
        t("프로젝트를 연결하세요", "Connect your first project")}</h2>
      <p>{data.projects.length ?
        t("작업을 생성하면 CatDori가 필요한 에이전트와 워커를 배정합니다.",
          "Create a task to let CatDori assign agents and workers.") :
        admin ? t("허브의 디렉터리 또는 SSH 워커의 프로젝트 경로를 등록하세요.",
          "Add an existing project directory on this hub or an SSH worker.") :
          t("관리자에게 첫 프로젝트 등록을 요청하세요.", "Ask an administrator to connect a project.")}</p>
      <ol>{[t("프로젝트 추가", "Add project"), t("작업 생성", "Create task"), t("결과 검토", "Review results")].map((label, i) =>
        <li key={i} data-ready={i === 0 && data.projects.length > 0}>
          <span>{i === 0 && data.projects.length ? <Check size={12} /> : i + 1}</span>
          {i === 0 && admin && !data.projects.length ? <button type="button" onClick={() => show({ kind: "project" })}>{label}</button> :
            i === 1 && canRun && !!data.projects.length ? <button type="button" onClick={() => show({ kind: "task" })}>{label}</button> : label}
        </li>
      )}</ol>
    </div>
    <SignalArt />
  </section>;
}

function ActivityChart({ tasks }: { tasks: Task[] }) {
  const { t, locale, term, date } = useLocale();
  const { lastUpdate } = useDashboard();
  const [weekly, setWeekly] = useState(false);
  const points = activity(tasks, lastUpdate, weekly);
  const keys = ["created", "completed", "failed"] as const;
  const max = Math.max(4, ...points.flatMap(p => keys.map(key => p[key])));
  const scale = Math.ceil(max / 4) * 4;
  const formatter = new Intl.DateTimeFormat(locale, weekly ? { weekday: "short" } : { hour: "2-digit", hour12: false });
  const label = (key: (typeof keys)[number]) => key === "created" ? t("생성", "Created") : term(key);
  return <Panel title={t("작업 추이", "Task activity")} icon={Activity} className="activity-panel"
    aside={<div className="segments">
      <button type="button" aria-pressed={!weekly} onClick={() => setWeekly(false)}>{t("24시간", "24h")}</button>
      <button type="button" aria-pressed={weekly} onClick={() => setWeekly(true)}>{t("7일", "7d")}</button>
    </div>}>
    <div className="legend">{keys.map(key => <span key={key}><i className={key} />{label(key)}
      <strong>{points.reduce((sum, point) => sum + point[key], 0)}</strong>
    </span>)}</div>
    <div className="plot">
      <div className="plot-axis" aria-hidden="true">{[4, 3, 2, 1, 0].map(n => <span key={n}>{scale / 4 * n}</span>)}</div>
      <div className="plot-body">
        {points.map((point, i) => <div className="bar-group" key={point.time} tabIndex={0} role="img"
          aria-label={date(point.time) + " · " + keys.map(k => label(k) + " " + point[k]).join(", ")}>
          {keys.map(key => <span key={key} className={key} style={{ height: point[key] / scale * 100 + "%" }} />)}
          <small>{(weekly || i % 4 === 0) && formatter.format(point.time)}</small>
          <div className="tooltip" aria-hidden="true">
            <strong>{date(point.time)}</strong>
            {keys.map(key => <span key={key}>{label(key)} <b>{point[key]}</b></span>)}
          </div>
        </div>)}
      </div>
    </div>
  </Panel>;
}

function WorkerList({ items }: { items: Worker[] }) {
  const { t, num } = useLocale();
  const { project } = useDashboard();
  const active = items.reduce((n, w) => n + w.active, 0);
  const slots = items.reduce((n, w) => n + (w.status === "online" ? w.slots : 0), 0);
  return <Panel title={t("워커 상태", "Worker status")} aside={<AllLink page="workers" />} icon={Server}>
    {items.length > 0 ? <div className="panel-body worker-list">
      <div className="slot-summary">
        <span>{t("실행 세션", "Active sessions")}<b className="number">{num(active)}</b></span>
        <span>{t("온라인 슬롯", "Online slots")}<b className="number">{num(slots)}</b></span>
      </div>
      {items.slice(0, 4).map(w => {
        const stats = workerStats(w);
        return <a href={link("workers", w.id)} key={w.id} className="worker-mini">
          <div className="between"><strong className="truncate">{w.name}</strong><Status value={w.status} /></div>
          <div className="worker-mini-bars">
            <span>CPU <Progress value={stats.cpu} label={w.name + " CPU"} /></span>
            <span>RAM <Progress value={stats.ram} label={w.name + " RAM"} color="blue-fill" /></span>
          </div>
        </a>;
      })}
      {project && <small>{t("선택한 프로젝트에 허용된 워커의 전체 부하입니다.", "Total load on workers available to this project.")}</small>}
    </div> : <Empty title={t("사용 가능한 워커가 없습니다", "No workers available")} />}
  </Panel>;
}

function RecentTasks({ tasks }: { tasks: Task[] }) {
  const { t, date, term } = useLocale();
  const { projects } = useDashboard();
  return <Panel title={t("최근 작업", "Recent tasks")} aside={<AllLink page="tasks" />} icon={ListChecks}>
    {tasks.length ? <div className="compact-list">{tasks.map(task =>
      <a href={link("tasks", task.id)} key={task.id}>
        <span><strong className="truncate">{task.title}</strong>
          <small className="truncate">{projects.get(task.project_id)?.name} · {date(task.updated_at)}</small></span>
        <Progress value={task.progress} label={term("tasks") + " " + task.title} />
        <Status value={task.status} />
      </a>
    )}</div> : <Empty icon={ListChecks} title={t("등록된 작업이 없습니다", "No tasks yet")}
      hint={t("여기에서 에이전트의 작업 진행률을 확인할 수 있습니다.", "Follow agent progress here as tasks run.")} />}
  </Panel>;
}
function RecentLogs({ items }: { items: Log[] }) {
  const { t, date, term } = useLocale();
  return <Panel title={t("최근 이벤트", "Latest events")} aside={<AllLink page="logs" />} icon={Clock3}>
    {items.length ? <ol className="timeline">{items.map(item => <li key={item.id}>
      <span className={"timeline-dot " + item.level} title={term(item.level)} />
      <div>
        <div className="between"><strong className="truncate">{item.event}</strong><small>{date(item.created_at, "time")}</small></div>
        <p>{item.message}</p>
      </div>
    </li>)}</ol> : <Empty title={t("아직 이벤트가 없습니다", "No events yet")} />}
  </Panel>;
}

export function Overview() {
  const { data, all, project, lastUpdate } = useDashboard();
  const { t, num, usd, locale } = useLocale();
  const running = data.tasks.filter(task => task.status === "running").length;
  const queued = data.tasks.filter(task => task.status === "queued").length;
  const pending = data.approvals.filter(item => item.status === "pending").length;
  const online = data.workers.filter(w => w.status === "online").length;
  const active = data.agents.filter(a => a.status === "running").length;
  const today = summarize(usageSince(data.usage, "today", lastUpdate));
  const budget = divPct(today.cost, all.settings.daily_budget);
  const now = new Intl.DateTimeFormat(locale, { weekday: "long", year: "numeric", month: "long", day: "numeric" });
  return <>
    <PageTitle description={now.format(lastUpdate)}><CreateTask /></PageTitle>
    {!all.tasks.length && <Onboarding />}
    <div className="stats">
      <Stat icon={CircleDashed} color="orange" title={t("실행 중인 작업", "Running tasks")} value={num(running)}
        detail={t(`대기 ${num(queued)}개 · 활성 에이전트 ${num(active)}개`, `${num(queued)} queued · ${num(active)} active ${active === 1 ? "agent" : "agents"}`)}
        href={link("tasks", "", { status: "running" })} />
      <Stat icon={ShieldCheck} color="violet" title={t("승인 대기", "Approvals pending")} value={num(pending)}
        detail={pending ? t("확인이 필요합니다", "Needs your attention") : t("대기 중인 요청 없음", "No requests waiting")} href={link("approvals")} />
      <Stat icon={Server} color="green" title={t("온라인 워커", "Online workers")} value={num(online) + " / " + num(data.workers.length)}
        detail={t(`전체 슬롯 ${num(data.workers.reduce((n, w) => n + w.slots, 0))}개`,
          `${num(data.workers.reduce((n, w) => n + w.slots, 0))} total slots`)} href={link("workers")} />
      <Stat icon={Wallet} color="blue" title={t("오늘의 비용", "Today's cost")}
        value={usd(today.cost, !today.unknown || today.unknown !== today.count)}
        detail={today.unknown ? t(`미확인 ${today.unknown}건 제외 · UTC`, `${today.unknown} unpriced · UTC`) :
          today.missing ? t(`토큰 미확인 ${today.missing}건 · UTC`, `${today.missing} incomplete · UTC`) :
          !project && budget !== null ? t(`일간 예산의 ${num(budget)}% · UTC`, `${num(budget)}% of daily budget · UTC`) :
            t(`${num(today.tokens)} 토큰 · UTC`, `${num(today.tokens)} tokens · UTC`)}
        href={link("usage")} />
    </div>
    <div className="overview-grid">
      <div className="stack">{!!all.tasks.length && <ActivityChart tasks={data.tasks} />}
        <RecentTasks tasks={latest(data.tasks).slice(0, 6)} />
        {!all.tasks.length && <RecentLogs items={newest(data.logs).slice(0, 5)} />}
      </div>
      <div className="stack">
        <WorkerList items={data.workers} />
        {all.tasks.length ? <RecentLogs items={newest(data.logs).slice(0, 5)} /> :
          <Panel title={t("실행 환경", "Runtime")} aside={<AllLink page="models" />}>
            <div className="panel-body stack small">
              <div className="between"><small>{t("감지된 모델", "Models detected")}</small>
                <strong>{new Set(data.models.map(m => m.id)).size}</strong></div>
              <div className="between"><small>{t("사용 가능한 워크플로", "Workflows available")}</small>
                <strong>{data.workflows.filter(w => w.available).length} / {data.workflows.length}</strong></div>
              <div className="between"><small>Superkit</small>
                <Status value={data.settings.superkit ? "enabled" : "disabled"} /></div>
              {data.workers.some(w => w.error) &&
                <a className="notice warn" href={link("workers")}>{t("워커 진단 메시지가 있습니다.", "Review worker diagnostics.")}</a>}
            </div>
          </Panel>}
      </div>
    </div>
  </>;
}
