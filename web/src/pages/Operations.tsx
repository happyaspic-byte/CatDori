import { useState } from "react";
import { ArrowRight, CalendarClock, Check, Download, Pause, Play, Plus, ScrollText, ShieldCheck, Trash2, X } from "lucide-react";
import { useDashboard } from "../context.ts";
import { useLocale } from "../locale.tsx";
import { link, matches, newest } from "../domain.ts";
import { request, resource } from "../api.ts";
import type { Approval, Log } from "../types.ts";
import { Back, Empty, Field, IconButton, NoResults, PageTitle, Paged, Panel, ReadOnlyNotice, SearchBox, Status } from "../components/UI.tsx";

function ApprovalCard({ item }: { item: Approval }) {
  const { t, date, term } = useLocale();
  const { admin, tasks, show } = useDashboard();
  const [answer, setAnswer] = useState("");
  const [text, setText] = useState("");
  const task = tasks.get(item.task_id);
  const submit = (approve: boolean) => {
    const label = approve ? t("승인", "Approve") : t("거절", "Reject");
    const value = item.options?.length ? answer : text.trim();
    show({
      kind: "confirm", title: label, label, danger: !approve,
      body: (task?.title ?? item.task_id) + "\n\n" + item.question + (approve && value ? "\n\n" + t("응답 ", "Answer ") + value : ""),
      action: () => request(resource("approvals", item.id, approve ? "approve" : "reject"), "POST", approve ? { answer: value } : {}),
    });
  };
  return <Panel title={task ? <a href={link("tasks", task.id)}>{task.title}</a> : item.task_id}
    aside={<Status value={item.status} />} icon={ShieldCheck}>
    <div className="panel-body stack">
      <div className="between"><small>{item.kind} · {date(item.created_at, "full")}</small>
        {item.session_id && <a className="text-button" href={link("sessions", item.session_id)}>{term("sessions")}<ArrowRight size={14} /></a>}</div>
      <pre className="request-text" tabIndex={0} dir="auto">{item.question}</pre>
      {item.status === "pending" && admin ? <>
        {item.options?.length ? <Field label={t("응답 선택", "Select answer")}>
          <select value={answer} onChange={e => setAnswer(e.target.value)}>
            <option disabled value="">{t("선택하세요", "Choose an answer")}</option>
            {item.options.map((option, i) => <option key={i} value={option}>{option}</option>)}
          </select>
        </Field> : <Field label={t("응답", "Answer")}><textarea rows={2} value={text} onChange={e => setText(e.target.value)} /></Field>}
        <div className="row end">
          <button type="button" className="btn outline-danger" onClick={() => submit(false)}><X size={15} />{t("거절", "Reject")}</button>
          <button type="button" className="btn primary" disabled={item.options?.length ? !answer : item.kind === "question" && !text.trim()}
            onClick={() => submit(true)}><Check size={16} />{t("승인", "Approve")}</button>
        </div>
      </> : item.answer && <pre className="plain">{item.answer}</pre>}
    </div>
  </Panel>;
}
export function Approvals() {
  const { data, admin, tasks, route } = useDashboard();
  const { t, term } = useLocale();
  const [status, setStatus] = useState("pending");
  const [q, setQ] = useState("");
  const items = newest(data.approvals.filter(a =>
    route.id ? route.id === a.id : (!status || a.status === status) && matches(q, a.question, a.task_id, tasks.get(a.task_id)?.title)));
  return <>
    {route.id && <Back page="approvals" />}
    <PageTitle description={t("에이전트가 보낸 질문과 도구 실행 요청의 출처를 확인한 후 응답하세요.",
      "Verify the source of each question or tool request before responding.")} />
    {!admin && <ReadOnlyNotice adminOnly />}
    {!route.id && <div className="toolbar">
      <SearchBox value={q} set={setQ} label={t("질문, 작업 검색", "Search request or task")} />
      <select aria-label={t("요청 상태", "Request status")} value={status} onChange={e => setStatus(e.target.value)}>
        <option value="">{t("모든 요청", "All requests")}</option>
        {["pending", "approved", "rejected", "expired"].map(state => <option key={state} value={state}>{term(state)}</option>)}
      </select>
    </div>}
    {items.length ? <Paged items={items} size={10}>{rows => rows.map(item => <ApprovalCard key={item.id} item={item} />)}</Paged> :
      <Panel><Empty title={t("표시할 요청이 없습니다", "No requests to display")} icon={ShieldCheck} /></Panel>}
  </>;
}
export function Schedules() {
  const { data, canRun, show, projects } = useDashboard();
  const { t, date, term } = useLocale();
  const [q, setQ] = useState("");
  const items = data.schedules.filter(s => matches(q, s.name, s.cron, projects.get(s.project_id)?.name));
  return <>
    <PageTitle description={t("반복 작업의 실행 주기를 UTC 기준으로 지정합니다.", "Schedule recurring tasks with UTC cron expressions.")}>
      {canRun && <button type="button" className="btn primary" disabled={!projects.size} onClick={() => show({ kind: "schedule" })}>
        <Plus size={16} />{t("일정 추가", "New schedule")}</button>}
    </PageTitle>
    <div className="toolbar"><SearchBox value={q} set={setQ} label={t("일정 검색", "Search schedules")} /></div>
    {!projects.size ? <Panel><Empty title={t("먼저 프로젝트를 등록하세요", "Connect a project first")} icon={CalendarClock}>
      <a className="btn" href={link("projects")}>{term("projects")}</a>
    </Empty></Panel> : !items.length ? <Panel><Empty title={t("표시할 일정이 없습니다", "No schedules to display")} icon={CalendarClock} /></Panel> :
      <div className="tiles">{items.map(item => {
        const toggle = item.enabled ? t("비활성화", "Disable") : t("활성화", "Enable");
        return <Panel key={item.id} title={item.name} aside={<Status value={item.enabled ? "enabled" : "disabled"} />} icon={CalendarClock}>
          <div className="panel-body stack">
            <a href={link("projects", item.project_id)}>{projects.get(item.project_id)?.name}</a>
            <code className="self">{item.cron} UTC</code>
            <div className="stack tiny">
              <small>{t("다음 실행 (현지 시각)", "Next (local)")} · {item.enabled ? date(item.next_at, "full") : "—"}</small>
              <small>{t("최근 실행", "Last run")} · {date(item.last_at, "full")}</small>
            </div>
            <details className="advanced"><summary>{t("작업 지시", "Instructions")}</summary><pre className="plain">{item.prompt}</pre></details>
            {canRun && <div className="between">
              <button type="button" className="btn small" onClick={() => show({
                kind: "confirm", title: toggle, body: item.name + " · " + item.cron + " UTC", label: toggle,
                action: () => request(resource("schedules", item.id), "PATCH", { enabled: !item.enabled }),
              })}>{item.enabled ? <Pause size={14} /> : <Play size={14} />}{toggle}</button>
              <IconButton label={t("일정 삭제", "Delete schedule")} icon={Trash2} onClick={() => show({
                kind: "confirm", title: t("일정 삭제", "Delete schedule"), label: t("삭제", "Delete"), body: item.name, danger: true,
                action: () => request(resource("schedules", item.id), "DELETE"),
              })} />
            </div>}
          </div>
        </Panel>;
      })}</div>}
  </>;
}

function download(items: Log[]) {
  const url = URL.createObjectURL(new Blob([JSON.stringify(items, null, 2)], { type: "application/json" }));
  const anchor = document.createElement("a");
  anchor.href = url;
  anchor.download = "catdori-logs-" + new Date().toISOString().slice(0, 10) + ".json";
  anchor.click();
  window.setTimeout(() => URL.revokeObjectURL(url), 1000);
}
export function Logs() {
  const { data, route, tasks } = useDashboard();
  const { t, term, date } = useLocale();
  const [q, setQ] = useState("");
  const [level, setLevel] = useState("");
  const [frozen, setFrozen] = useState<Log[] | null>(null);
  const task = route.query.get("task");
  const items = newest((frozen ?? data.logs).filter(l => (!level || level === l.level) && (!task || task === l.task_id)
    && matches(q, l.event, l.message, l.task_id, tasks.get(l.task_id)?.title)));
  return <>
    <PageTitle description={t("허브의 최근 이벤트 최대 500건을 표시합니다.", "Browse up to 500 recent hub events.")}>
      <button type="button" className="btn" disabled={!items.length} onClick={() => download(items)}><Download size={15} />JSON</button>
      <button type="button" className="btn" onClick={() => setFrozen(frozen ? null : data.logs)}>
        {frozen ? <Play size={15} /> : <Pause size={15} />}{frozen ? t("실시간 재개", "Resume stream") : t("흐름 정지", "Pause stream")}</button>
    </PageTitle>
    <div className="toolbar">
      <SearchBox value={q} set={setQ} label={t("이벤트, 메시지, 작업 검색", "Search event, message or task")} />
      <select aria-label={t("로그 수준", "Log level")} value={level} onChange={e => setLevel(e.target.value)}>
        <option value="">{t("모든 수준", "All levels")}</option>
        {["info", "warn", "error"].map(l => <option key={l} value={l}>{term(l)}</option>)}
      </select>
      {task && <a className="text-button" href={link("logs")}>{t("작업 필터 해제", "Clear task filter")}</a>}
    </div>
    <Panel title={t("이벤트", "Events")} icon={ScrollText} aside={<span className="count">{items.length}</span>}>
      {!data.logs.length ? <Empty title={t("아직 로그가 없습니다", "No logs yet")} /> :
        !items.length ? <NoResults /> : <Paged items={items} size={60}>{rows => <div className="log-list">
          {rows.map(item => <div key={item.id} className="log-line">
            <time dateTime={item.created_at}>{date(item.created_at, "full")}</time>
            <Status value={item.level} />
            <div><strong>{item.event}</strong>{item.task_id && <a href={link("tasks", item.task_id)}>{tasks.get(item.task_id)?.title || item.task_id}</a>}
              <pre className="plain" dir="auto">{item.message}</pre>
            </div>
          </div>)}
        </div>}</Paged>}
    </Panel>
  </>;
}
