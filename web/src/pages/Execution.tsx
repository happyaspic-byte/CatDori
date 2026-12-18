import { useEffect, useRef, useState } from "react";
import { ArrowDown, ArrowRight, Bot, Boxes, CircleCheck, MessagesSquare, Pencil, Send, Workflow } from "lucide-react";
import { useDashboard } from "../context.ts";
import { link, latest, matches } from "../domain.ts";
import { useLocale } from "../locale.tsx";
import { useAction, useList } from "../live.ts";
import { request, resource } from "../api.ts";
import { reviewPartLabel } from "./TaskGuidance.tsx";
import type { Agent, Message, Session } from "../types.ts";
import {
  Back, CopyButton, CreateTask, Empty, ErrorMessage, Meta, NoResults, PageTitle, Paged, Panel,
  Progress, SearchBox, Spinner, Status,
} from "../components/UI.tsx";

function Chat({ session }: { session: Session }) {
  const { canRun, tasks, all, lastUpdate, refresh, connection } = useDashboard();
  const { t, date, term } = useLocale();
  const task = tasks.get(session.task_id);
  const agent = all.agents.find(a => a.session_id === session.id);
  const sendable = canRun && !!agent && !!task && (agent.role !== "reviewer" || task.kind === "review") && (
    task.status === "running" && session.status === "running" ||
    task.status === "completed" && task.agent_count === 1 && !task.commit && agent.read_only
  );
  const { items, error, reload } = useList<Message>(
    resource("sessions", session.id, "messages"),
    session.status === "running" ? String(Math.floor(lastUpdate / 2500)) : session.updated_at,
  );
  const [text, setText] = useState("");
  const [q, setQ] = useState("");
  const { pending, run, error: sendError } = useAction();
  const list = useRef<HTMLDivElement>(null);
  const atEnd = useRef(true);
  function bottom() {
    const el = list.current;
    if (el) el.scrollTop = el.scrollHeight;
  }
  useEffect(() => {
    if (atEnd.current && !q) bottom();
  }, [items, q]);
  const shown = items?.filter(message => matches(q, message.text, message.kind, term(message.kind)));
  return <Panel title={t("대화 기록", "Conversation")} icon={MessagesSquare} className="chat"
    aside={<button type="button" className="text-button" onClick={bottom}>{t("최신 메시지", "Latest")}<ArrowDown size={14} /></button>}>
    <div className="chat-controls"><SearchBox label={t("대화 내용 검색", "Search messages")} value={q} set={setQ} /></div>
    <ErrorMessage error={error} retry={reload} />
    <div ref={list} className="messages" role="log" aria-label={t("세션 대화", "Session messages")} tabIndex={0}
      onScroll={e => {
        const el = e.currentTarget;
        atEnd.current = el.scrollHeight - el.clientHeight - el.scrollTop < 60;
      }}>
      {!items && !error && <Spinner />}
      {items && !items.length && <Empty title={t("아직 메시지가 없습니다", "No messages yet")} />}
      {!!items?.length && !shown?.length && <NoResults reset={() => setQ("")} />}
      {shown?.map(m => <article className={"message " + m.kind} key={m.id}>
        <div className="row"><strong>{term(m.kind)}</strong><small>{date(m.created_at, "full")}</small><CopyButton value={m.text} /></div>
        <pre dir="auto">{m.text}</pre>
      </article>)}
    </div>
    {sendable ? <form className="compose" onSubmit={e => {
      e.preventDefault();
      if (text.trim() && connection !== "offline") void run(async () => {
        await request(resource("sessions", session.id, "message"), "POST", { text: text.trim() });
        setText("");
        atEnd.current = true;
        reload();
        refresh();
      });
    }}>
      <ErrorMessage error={sendError} />
      <div className="row">
        <textarea rows={2} aria-label={t("메시지", "Message")} placeholder={t("추가 지시를 입력하세요", "Send follow-up instructions")}
          disabled={pending} value={text} onChange={e => setText(e.target.value)} />
        <button type="submit" className="btn primary" disabled={pending || !text.trim() || connection === "offline"}>
          {pending ? <Spinner /> : <Send size={16} />}{t("전송", "Send")}
        </button>
      </div>
    </form> : <p className="chat-hint">{t("현재 읽기 전용인 세션입니다.", "This session is currently read only.")}</p>}
  </Panel>;
}

function SessionDetail({ item }: { item: Session }) {
  const { all, canRun, projects, tasks, workers, show } = useDashboard();
  const scoped = !!projects.get(item.project_id)?.allowed_models?.length;
  const agent = all.agents.find(a => a.task_id === item.task_id && a.session_id === item.id);
  const requested = agent?.thinking;
  const { t, date, num, usd, term } = useLocale();
  const task = tasks.get(item.task_id);
  return <>
    <Back page="sessions" />
    <PageTitle title={[term(item.role), reviewPartLabel(item.review_part, t), task?.title || item.id].filter(Boolean).join(" · ")}>
      {canRun && agent && item.status === "running" && <>
        {(["state", "compact"] as const).map(action => {
          if (scoped && action === "compact") return null;
          const label = action === "state" ? t("상태 요청", "Request state") : t("컨텍스트 압축", "Compact context");
          return <button type="button" key={action} className="btn" onClick={() => show({
            kind: "confirm", title: label, body: action === "state" ? item.id :
              t("OMP가 이 세션을 요약합니다. 모델 사용 비용이 발생할 수 있습니다.", "OMP will summarize this session. This may incur model charges."),
            label, action: () => request(resource("sessions", item.id, action), "POST"),
          })}>{label}</button>;
        })}
      </>}
      {canRun && agent && <button type="button" className="btn" onClick={() => show({ kind: "model", session: item })}><Pencil size={15} />
        {t("모델 변경", "Change model")}</button>}
    </PageTitle>
    <div className="detail-grid">
      <Chat session={item} />
      <Panel title={t("세션 상태", "Session status")} aside={<Status value={item.status} />}>
        <Meta items={[
          ["ID", <span className="row"><code>{item.id}</code><CopyButton value={item.id} /></span>],
          [term("task_id"), task && <a href={link("tasks", task.id)}>{task.title}</a>],
          [term("worker"), item.worker_id && <a href={link("workers", item.worker_id)}>{workers.get(item.worker_id)?.name}</a>],
          [term("model"), item.model || term("auto")],
          [t("추론 수준", "Thinking"), item.thinking || term("auto")],
          ...(requested === "persistent" && item.thinking !== requested ?
            [[t("요청한 추론 수준", "Requested thinking"), "Persistent"] as [string, string]] : []),
          ...(scoped ? [[t("컨텍스트 압축", "Compaction"), t("허용 모델 제한으로 사용 안 함",
            "Disabled for project model lists")] as [string, string]] : []),
          [t("컨텍스트", "Context"), <Progress value={item.context_percent} label={t("컨텍스트 사용률", "Context usage")} />],
          [t("토큰", "Tokens"), num(item.tokens)],
          [t("비용", "Cost"), usd(item.cost, item.cost_known)],
          [t("공급자 한도", "Provider limit"), item.limit || term("unknown")],
          [t("한도 초기화", "Limit resets"), item.resets_at ? date(item.resets_at * 1000, "full") : "—"],
          [t("업데이트", "Updated"), date(item.updated_at, "full")],
        ]} />
      </Panel>
    </div>
  </>;
}

function AgentDetail({ item }: { item: Agent }) {
  const { tasks, workers } = useDashboard();
  const { t, term, date } = useLocale();
  return <>
    <Back page="agents" />
    <PageTitle title={term(item.role)} description={item.id}>
      {item.session_id && <a className="btn primary" href={link("sessions", item.session_id)}>{t("세션 열기", "Open session")}<ArrowRight size={15} /></a>}
    </PageTitle>
    <div className="detail-grid">
      <div className="stack">
        <Panel title={t("실행 단계", "Execution stage") + " " + item.stage} aside={<Status value={item.status} />}>
          <div className="panel-body stack">
            <Progress label={t("진행률", "Progress")} value={item.progress} />
            <pre className="plain">{item.instruction || term("none")}</pre>
          </div>
        </Panel>
        <Panel title={t("실행 증거", "Execution evidence")} icon={CircleCheck}>
          {item.evidence?.length ?
            <ul className="evidence">{item.evidence.map((value, index) => <li key={index}><code>{value}</code></li>)}</ul> :
            <Empty title={t("아직 수집된 증거가 없습니다", "No evidence recorded yet")} />}
        </Panel>
      </div>
      <Panel title={t("배정 정보", "Assignment")}>
        <Meta items={[
          [term("task_id"), <a href={link("tasks", item.task_id)}>{tasks.get(item.task_id)?.title || item.task_id}</a>],
          [term("worker"), item.worker_id && <a href={link("workers", item.worker_id)}>{workers.get(item.worker_id)?.name}</a>],
          [term("model"), item.model || term("auto")],
          [t("추론 수준", "Thinking"), item.thinking || term("auto")],
          [t("워크플로", "Workflow"), item.workflow || term("auto")],
          [t("대체 모델", "Failover"), item.failover?.join(" → ")],
          [t("액세스", "Access"), item.read_only ? t("읽기 전용", "Read only") : t("쓰기 가능", "Write")],
          [t("업데이트", "Updated"), date(item.updated_at, "full")],
        ]} />
      </Panel>
    </div>
  </>;
}

export function Execution() {
  const { data, route, tasks, workers } = useDashboard();
  const { t, term, date } = useLocale();
  const [q, setQ] = useState("");
  const [role, setRole] = useState("");
  const isAgent = route.page === "agents";
  const all: (Session | Agent)[] = isAgent ? data.agents : data.sessions;
  const taskId = route.query.get("task");
  const item = all.find(entry => entry.id === route.id);
  if (route.id) {
    if (!item) return <><Back page={route.page} /><Empty title={t("기록을 찾을 수 없습니다", "Record not found")} /></>;
    return "stage" in item ? <AgentDetail item={item} /> : <SessionDetail item={item} />;
  }
  const part = (row: Session | Agent) => "stage" in row ? "" : reviewPartLabel(row.review_part, t);
  const filtered = latest(all.filter(row => (!taskId || row.task_id === taskId) && (!role || role === row.role) &&
    matches(q, row.role, part(row), row.id, row.task_id, tasks.get(row.task_id)?.title, row.model, row.status, term(row.status), term(row.role))));
  return <>
    <PageTitle description={isAgent ? t("역할별 진행 상황과 실행 증거를 확인합니다.", "Inspect role assignments, progress and execution evidence.") :
      t("세션을 열어 대화와 컨텍스트 사용량을 확인하세요.", "Open a session to inspect messages and context usage.")} />
    <div className="toolbar">
      <SearchBox value={q} set={setQ} label={t("작업, 모델, ID 검색", "Search task, model or ID")} />
      <select aria-label={term("role")} value={role} onChange={e => setRole(e.target.value)}>
        <option value="">{t("모든 역할", "All roles")}</option>
        {[...new Set(all.map(a => a.role))].filter(Boolean).map(name => <option key={name} value={name}>{term(name)}</option>)}
      </select>
      {taskId && <a href={link(route.page)} className="text-button">{t("작업 필터 해제", "Clear task filter")}</a>}
    </div>
    <Panel>
      {!all.length ? <Empty icon={isAgent ? Bot : MessagesSquare} title={isAgent ? t("배정된 에이전트가 없습니다", "No agents assigned") :
        t("아직 세션이 없습니다", "No sessions yet")}><CreateTask /></Empty> :
        !filtered.length ? <NoResults /> : <Paged items={filtered}>{items => <div className="data-table">
          <table><thead><tr><th>{term("role")} · {term("task_id")}</th><th>{t("상태", "Status")}</th>
            <th>{term("model")}</th><th>{isAgent ? t("진행률", "Progress") : t("컨텍스트", "Context")}</th>
            <th>{t("업데이트", "Updated")}</th></tr></thead>
          <tbody>{items.map(row => <tr key={row.id}>
            <td><a className="row-title" href={link(route.page, row.id)}>
              {"stage" in row ? row.stage + " · " : ""}{[term(row.role), part(row), tasks.get(row.task_id)?.title ?? row.id].filter(Boolean).join(" · ")}
            </a><small>{row.id}</small></td>
            <td><Status value={row.status} /><small>{workers.get(row.worker_id)?.name}</small></td>
            <td>{row.model || term("auto")}<small>{row.thinking}</small></td>
            <td><Progress value={"progress" in row ? row.progress : row.context_percent} label={term(row.role)} /></td>
            <td>{date(row.updated_at)}</td>
          </tr>)}</tbody></table>
        </div>}</Paged>}
    </Panel>
  </>;
}

export function Models() {
  const { data, workers, route, project, projects } = useDashboard();
  const allowed = projects.get(project)?.allowed_models;
  const { t, term, num, usd } = useLocale();
  const [q, setQ] = useState(route.id);
  const [provider, setProvider] = useState("");
  const [role, setRole] = useState("");
  const [thinking, setThinking] = useState(false);
  const [defaults, setDefaults] = useState(false);
  const groups = new Map<string, typeof data.models>();
  const roles = new Set<string>();
  for (const model of data.models) {
    model.roles?.forEach(value => roles.add(value));
    if (provider && model.provider !== provider || role && !model.roles?.includes(role) ||
      defaults && !model.default || thinking && !model.thinking && !model.thinking_levels?.length ||
      !matches(q, model.id, model.provider, model.name, model.worker_id, workers.get(model.worker_id)?.name,
        model.thinking_levels?.join(" "), model.roles?.map(term).join(" "))) continue;
    // Keep worker-specific defaults, price and capability differences visible.
    const key = JSON.stringify([model.id, model.name, model.provider, model.thinking, model.thinking_levels,
      model.roles, model.context_window, model.input_usd, model.output_usd, model.default]);
    const group = groups.get(key) ?? [];
    group.push(model);
    groups.set(key, group);
  }
  const rate = (amount?: number) => amount && amount > 0 ? usd(amount) : term("unknown");
  return <>
    <PageTitle description={t("워커별 OMP 모델입니다. 입력 및 출력 단가는 각각 100만 토큰 기준입니다.",
      "Models reported by OMP. Input and output prices are in USD per million tokens.")}>
      <a href={link("settings", "roles")} className="btn">{t("역할별 모델", "Models by role")}<ArrowRight size={15} /></a>
    </PageTitle>
    <div className="toolbar">
      <SearchBox value={q} set={setQ} label={t("모델 및 워커 검색", "Search models and workers")} />
      <select aria-label={term("provider")} value={provider} onChange={e => setProvider(e.target.value)}>
        <option value="">{t("모든 공급자", "All providers")}</option>
        {[...new Set(data.models.map(m => m.provider))].filter(Boolean).map(name => <option key={name} value={name}>{name}</option>)}
      </select>
      {!!roles.size && <select aria-label={term("role")} value={role} onChange={e => setRole(e.target.value)}>
        <option value="">{t("모든 역할", "All roles")}</option>
        {[...roles].sort().map(name => <option key={name} value={name}>{term(name)}</option>)}
      </select>}
      <label className="inline"><input type="checkbox" checked={thinking} onChange={e => setThinking(e.target.checked)} />{t("추론 지원", "Thinking supported")}</label>
      <label className="inline"><input type="checkbox" checked={defaults} onChange={e => setDefaults(e.target.checked)} />{t("기본 모델만", "Defaults only")}</label>
    </div>
    {!data.models.length ? <Panel><Empty icon={Boxes} title={t("감지된 모델이 없습니다", "No models detected")}
      hint={t("워커에서 OMP 공급자를 설정한 뒤 상태를 다시 확인하세요.", "Configure OMP providers on a worker and probe it again.")}>
      <a href={link("workers")} className="btn">{term("workers")}</a>
    </Empty></Panel> : !groups.size ? <NoResults reset={() => {
      setQ(""); setProvider(""); setRole(""); setThinking(false); setDefaults(false);
    }} /> : <Paged items={[...groups.entries()]}>{items => <div className="tiles">
      {items.map(([key, list]) => {
        const m = list[0];
        return <Panel key={key} className="model-card" title={m.name || m.id} aside={allowed?.length && !allowed.includes(m.id)
          ? <small>{t("프로젝트에서 제외됨", "Excluded by project")}</small> : <CreateTask model={m.id} small />}>
          <div className="panel-body stack tiny">
            <div className="between"><small>{m.provider}</small>
              {m.default && <span className="badge green">{t("기본 모델", "Default")}</span>}</div>
            <div className="between"><code className="plain">{m.id}</code><CopyButton value={m.id} /></div>
          </div>
          <Meta items={[
            [t("컨텍스트", "Context"), m.context_window && m.context_window > 0 ? num(m.context_window) + t(" 토큰", " tokens") : term("unknown")],
            [t("입력 / 출력", "Input / output"), rate(m.input_usd) + " / " + rate(m.output_usd)],
            [t("추론", "Thinking"), m.thinking_levels?.join(" · ") || (m.thinking ? t("지원", "Supported") : "—")],
            [term("role"), m.roles?.map(term).join(", ")],
            [term("workers"), <div className="row wrap">{list.map(({ worker_id: id }) => id &&
              <a href={link("workers", id)} key={id}>{workers.get(id)?.name || id}</a>)}</div>],
          ]} />
        </Panel>;
      })}
    </div>}</Paged>}
  </>;
}

const workflowText = new Map([
  ["ultrathink", "현재 모델이 지원하는 범위 안에서 OMP에 더 깊은 추론을 요청합니다."],
  ["orchestrate", "독립적인 작업을 OMP 서브에이전트에게 위임합니다."],
  ["workflowz", "OMP 작업과 평가 커널을 함께 사용합니다."],
  ["jevify", "OMP 평가 커널의 판정 도구로 여러 항목을 분류합니다."],
  ["super", "Superkit의 목표 정책을 현재 작업에 적용합니다."],
  ["superstack", "세션에 맞춰 Superkit 스킬을 선택합니다."],
  ["super-plan", "Superkit과 OMP로 계획을 세웁니다. 구현 단계는 포함하지 않습니다."],
  ["super-run", "승인된 계획을 Superkit과 OMP 서브에이전트로 실행합니다."],
  ["super-research", "출처를 조사하고 doc/super-research/에 기록합니다."],
  ["super-graph", "작업 의존성과 증거를 doc/super-graph/에서 관리합니다."],
]);

export function Workflows() {
  const { data } = useDashboard();
  const { t, term } = useLocale();
  const [q, setQ] = useState("");
  const filtered = data.workflows.filter(w => matches(q, w.id, w.description, workflowText.get(w.id), w.tools?.join(" ")));
  return <>
    <PageTitle description={t("워크플로를 요청한 뒤 에이전트의 실행 증거에서 실제 활성화를 확인하세요.",
      "Request a workflow and verify activation in the agent’s execution evidence.")}>
      <a href={link("settings")} className="btn">Superkit · {term(data.settings.superkit ? "enabled" : "disabled")}</a>
    </PageTitle>
    <div className="toolbar"><SearchBox value={q} set={setQ} label={t("키워드 또는 도구 검색", "Search keyword or tool")} /></div>
    {!data.workflows.length ? <Panel><Empty icon={Workflow} title={t("워크플로 정보가 없습니다", "No workflows reported")} /></Panel> :
      !filtered.length ? <NoResults /> : <div className="tiles">{filtered.map(w => {
        const agents = latest(data.agents.filter(agent => agent.workflow === w.id));
        return <Panel key={w.id} icon={Workflow} title={w.id} aside={<Status value={w.available ? "available" : "unavailable"} />}>
          <div className="panel-body stack">
            <p>{t(workflowText.get(w.id) ?? w.description, w.description)}</p>
            <div className="row wrap"><small>{t("필수 도구", "Required tools")}</small>
              {w.tools?.length ? w.tools.map(tool => <code key={tool}>{tool}</code>) : "—"}</div>
            <div className="between">
              {agents.length > 0 ? <a className="text-button" href={link("agents", agents[0].id)}>
                {t("최근 에이전트", "Latest agent")} <ArrowRight size={14} />
              </a> : <small>{t("실행 기록 없음", "No executions")}</small>}
              {w.available && <CreateTask workflow={w.id} small />}
            </div>
          </div>
        </Panel>;
      })}</div>}
  </>;
}
