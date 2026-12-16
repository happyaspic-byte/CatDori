import { useState } from "react";
import { BookOpenCheck, ChevronDown, RefreshCw } from "lucide-react";
import { HubError, request, resource } from "../api.ts";
import { useDashboard } from "../context.ts";
import { link, matches, newest } from "../domain.ts";
import { useAction, useList } from "../live.ts";
import { useLocale } from "../locale.tsx";
import type { Lesson } from "../types.ts";
import { ErrorMessage, Field, IconButton, NoResults, Paged, Panel, SearchBox, Spinner } from "../components/UI.tsx";

function Resolution({ item, saved }: { item: Lesson; saved: () => void }) {
  const { t, date, num } = useLocale();
  const { canRun, connection, refresh, notify } = useDashboard();
  const [note, setNote] = useState("");
  const { pending, run, error } = useAction();
  if (item.resolved_at) return <div className="stack tiny rule">
    <small>{t("해결 기록", "Resolution")} · {date(item.resolved_at, "full")}</small>
    <pre className="plain" dir="auto">{item.resolution}</pre>
  </div>;
  if (!canRun) return null;
  const bytes = new TextEncoder().encode(note.trim()).byteLength;
  const disabled = pending || !bytes || bytes > 4096 || connection === "offline";
  return <form className="stack small rule" onSubmit={event => {
    event.preventDefault();
    if (disabled) return;
    void run(async () => {
      await request(resource("projects", item.project_id, "lessons"), "POST", { id: item.id, note: note.trim() });
      saved();
      refresh();
      notify(t("해결 방법을 기록했습니다.", "Resolution recorded."));
    });
  }}>
    <Field label={t("해결 방법", "Resolution note")} hint={t("원인과 검증한 해결 방법을 기록하세요. 비밀 정보는 제외하세요.",
      "Record the cause and verified fix. Leave out secrets.")}>
      <textarea rows={3} required value={note} disabled={pending} aria-invalid={bytes > 4096} onChange={e => setNote(e.target.value)} />
    </Field>
    <ErrorMessage error={error} />
    <div className="between wrap">
      <small className={bytes > 4096 ? "over-limit" : ""}>{num(bytes)} / {num(4096)} {t("바이트", "bytes")}</small>
      <button className="btn primary" disabled={disabled}>{pending && <Spinner />}{t("해결로 표시", "Mark resolved")}</button>
    </div>
  </form>;
}

export function ProjectLessons({ project }: { project: string }) {
  const { t, term, date, num } = useLocale();
  const { tasks, lastUpdate } = useDashboard();
  const [q, setQ] = useState("");
  const [filter, setFilter] = useState("");
  const { items, error, reload } = useList<Lesson>(resource("projects", project, "lessons"), String(Math.floor(lastUpdate / 15_000)));
  const list = newest((items ?? []).filter(item => item.project_id === project));
  const entries = list.filter(item => (!filter || !!item.resolved_at === (filter === "resolved")) &&
    matches(q, item.class, item.reason, item.resolution, item.role, term(item.role), item.kind, item.task_id, tasks.get(item.task_id)?.title));
  return <Panel title={t("실패 및 해결 기록", "Project lessons")} icon={BookOpenCheck}
    aside={<IconButton label={t("해결 기록 새로고침", "Refresh lessons")} icon={RefreshCw} size={16} onClick={reload} />}>
    {error instanceof HubError && error.status === 404 ? <div className="panel-body"><small>
      {t("현재 허브에서 해결 기록을 제공하지 않습니다.", "This hub does not provide project lessons.")}
    </small></div> : error ? <ErrorMessage error={error} retry={reload} /> : !items ? <Spinner /> :
      !list.length ? <div className="panel-body"><small>{t("아직 기록된 실패가 없습니다.", "No failures recorded yet.")}</small></div> : <>
        <div className="panel-body toolbar">
          <SearchBox value={q} set={setQ} label={t("실패 원인 및 해결 방법 검색", "Search causes and resolutions")} />
          <select aria-label={t("해결 상태", "Resolution status")} value={filter} onChange={e => setFilter(e.target.value)}>
            <option value="">{term("all")}</option>
            <option value="open">{t("미해결", "Unresolved")}</option>
            <option value="resolved">{t("해결됨", "Resolved")}</option>
          </select>
        </div>
        {!entries.length ? <NoResults /> : <Paged items={entries} size={8}>{rows => rows.map(item =>
          <details className="lesson" key={item.id}>
            <summary>
              <ChevronDown size={15} />
              <span className="stack tiny">
                <strong>{item.class || term(item.kind)}</strong>
                <small>{term(item.role)} · {date(item.created_at)} · {t(`${num(item.occurrence)}회 발생`, `Occurrence ${num(item.occurrence)}`)}</small>
              </span>
              {item.resolved_at ? <span className="badge green">{t("해결됨", "Resolved")}</span>
                : <span className="badge amber">{t("미해결", "Unresolved")}</span>}
            </summary>
            <div className="stack small">
              <div className="row wrap">
                <small>{term(item.kind)}</small>
                {item.task_id && <a href={link("tasks", item.task_id)}>{tasks.get(item.task_id)?.title || item.task_id}</a>}
                {item.agent_id && <a href={link("agents", item.agent_id)}>{term("agents")} · {item.agent_id}</a>}
              </div>
              <pre className="plain" dir="auto">{item.reason}</pre>
              <Resolution item={item} saved={reload} />
            </div>
          </details>)}</Paged>}
      </>}
  </Panel>;
}
