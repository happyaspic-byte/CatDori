import { useEffect, useMemo, useState } from "react";
import type { ReactNode } from "react";
import { Activity, ChevronDown, History, RefreshCw } from "lucide-react";
import { HubError, request, resource } from "../api.ts";
import { useDashboard } from "../context.ts";
import { attemptActive, attemptHistory, link, matches, terminal } from "../domain.ts";
import { useLocale } from "../locale.tsx";
import type { Attempt, Task } from "../types.ts";
import { ReceiptDetails, Sha } from "../components/Receipt.tsx";
import { ErrorMessage, IconButton, Meta, NoResults, Paged, Panel, SearchBox, Spinner, Status } from "../components/UI.tsx";
import { reviewPartLabel } from "./TaskGuidance.tsx";

type Result = { revision: symbol; items?: Attempt[]; error?: unknown };

// Poll only the open task. A delayed response for a previous run must never
// replace a more recent state, even if the task ID is unchanged after a retry.
function useAttempts(task: Task) {
  const { connection } = useDashboard();
  const [result, setResult] = useState<Result>();
  const [requestNumber, setRequestNumber] = useState(0);
  const offline = connection === "offline";
  const id = task.id;
  const active = ["running", "waiting", "review"].includes(task.status);
  const finishedVersion = terminal.includes(task.status) ? task.updated_at : "";
  const revision = useMemo(() => Symbol(), [id, task.attempts, task.status, finishedVersion, offline, requestNumber]);
  useEffect(() => {
    if (offline) return;
    let timer: number | undefined;
    let controller: AbortController | undefined;
    function stop() {
      window.clearTimeout(timer);
      controller?.abort();
    }
    async function load() {
      if (document.hidden) return;
      controller = new AbortController();
      const { signal } = controller;
      try {
        const items = await request<Attempt[]>(resource("tasks", id, "attempts"), "GET", undefined, signal);
        if (signal.aborted) return;
        if (!Array.isArray(items) || items.some(item => !item?.id || item.task_id !== id)) throw new HubError(502);
        setResult({ revision, items });
        if (active || items.some(attemptActive)) timer = window.setTimeout(load, 5000);
      } catch (error) {
        if (signal.aborted) return;
        setResult({ revision, error });
        if (active && (!(error instanceof HubError) || error.status >= 500 || error.status === 429)) {
          timer = window.setTimeout(load, 15_000);
        }
      }
    }
    function visibilityChanged() {
      stop();
      setResult(undefined);
      void load();
    }
    document.addEventListener("visibilitychange", visibilityChanged);
    void load();
    return () => {
      stop();
      document.removeEventListener("visibilitychange", visibilityChanged);
    };
  }, [active, id, offline, revision]);
  return { offline, result: result?.revision === revision ? result : undefined,
    reload: () => setRequestNumber(n => n + 1) };
}

function verificationFailed(item: Attempt) {
  return item.state === "succeeded" && item.error?.startsWith("verification:");
}

function AttemptRow({ item, retryReason }: { item: Attempt; retryReason: string }) {
  const { t, term, date, num } = useLocale();
  const { all, workers } = useDashboard();
  const active = attemptActive(item);
  const worker = workers.get(item.worker_id);
  const agentKnown = all.agents.some(a => a.id === item.agent_id);
  const sessionKnown = all.sessions.some(s => s.id === item.session_id);
  const retry = item.attempt_number > 1;
  const part = reviewPartLabel(item.review_part, t);
  const passed = item.test?.passed && item.test.exit_code === 0;
  const when = active ? item.heartbeat : item.finished_at;
  return <details className="attempt">
    <summary>
      <ChevronDown size={15} />
      <span className="stack tiny">
        <span className="row wrap">
          <strong>{term(item.role || item.mode)}</strong>
          {part && <span className="tag">{part}</span>}
          {item.attempt_number > 0 && <small>{retry
            ? t(`재시도 ${item.attempt_number - 1}회차`, `Retry ${item.attempt_number - 1}`) : t("첫 시도", "First attempt")}</small>}
          {!part && item.stage && <span className="tag">{term(item.stage)}</span>}
        </span>
        <small>{[worker?.name || item.worker_id, item.model].filter(Boolean).join(" · ")}</small>
      </span>
      <Status value={item.state} />
      <span className="attempt-foot row wrap">
        {when && <small className="inline">{active && <Activity size={13} />}{active ? t("하트비트", "Heartbeat") : t("종료", "Finished")}
          <time dateTime={when} title={date(when, "full")}>{date(when)}</time></small>}
        {item.test && <small className={passed ? "passed" : "failed"}>
          {passed ? t("테스트 통과", "Tests passed") : t("테스트 실패", "Tests failed")}</small>}
        {verificationFailed(item) && <small className="failed">{t("검증 실패", "Verification failed")}</small>}
      </span>
    </summary>
    {item.state === "lost" && <div className="attempt-note"><p className="notice warn">
      {t("최종 결과가 없습니다. 다시 실행하기 전에 워커에서 이미 적용된 변경을 확인하세요.",
        "No final result was received. Check the worker for changes before retrying.")}
    </p></div>}
    {retryReason && <div className="attempt-note"><small>{t("이전 시도 오류", "Previous attempt error")}</small>
      <pre className="plain" dir="auto">{retryReason}</pre></div>}
    {item.error && <div className="attempt-note"><small>{t("오류 또는 중단 사유", "Error or stop reason")}</small>
      <pre className="plain" dir="auto">{item.error}</pre></div>}
    <Meta items={[
      [t("실행 ID", "Attempt ID"), <code>{item.id}</code>],
      [term("worker"), worker ? <a href={link("workers", worker.id)}>{worker.name}</a> : item.worker_id],
      [t("에이전트", "Agent"), agentKnown ? <a href={link("agents", item.agent_id)}>{item.agent_id}</a> : item.agent_id],
      [term("session_id"), sessionKnown ? <a href={link("sessions", item.session_id)}>{item.session_id}</a> : item.session_id],
      [t("실행 모드", "Mode"), term(item.mode)],
      [term("model"), item.model],
      [t("워크플로", "Workflow"), item.workflow],
      [t("단계", "Stage"), term(item.stage)],
      [t("시작", "Started"), date(item.started_at, "full")],
      [t("최근 하트비트", "Last heartbeat"), date(item.heartbeat, "full")],
      [t("최근 진행", "Last progress"), date(item.last_progress, "full")],
      [t("종료", "Finished"), date(item.finished_at, "full")],
      [t("이벤트 커서", "Event cursor"), num(item.cursor)],
      [t("응답 누락", "Missed polls"), num(item.misses)],
      ...(item.sha ? [["SHA", <Sha sha={item.sha} />] as [string, ReactNode]] : []),
    ]} />
    {item.test && <ReceiptDetails label={t("테스트 기록", "Test receipt")} receipt={item.test} />}
  </details>;
}

export function AttemptHistory({ task }: { task: Task }) {
  const { t, term } = useLocale();
  const { workers } = useDashboard();
  const { offline, result, reload } = useAttempts(task);
  const { items, error } = result ?? {};
  const [filter, setFilter] = useState("");
  const [query, setQuery] = useState("");
  const rows = attemptHistory(items ?? [], task.id);
  const visible = rows.filter(({ item, retryReason }) => {
    if (filter === "active" && !attemptActive(item)) return false;
    if (filter === "retry" && !(item.attempt_number > 1)) return false;
    if (filter === "stopped" && !["lost", "canceled", "failed"].includes(item.state) && !verificationFailed(item)) return false;
    return matches(query, item.id, item.worker_id, workers.get(item.worker_id)?.name, item.role, term(item.role),
      item.state, term(item.state), item.stage, term(item.stage), item.mode, item.model, item.workflow,
      item.agent_id, item.session_id, item.sha, item.error, retryReason, reviewPartLabel(item.review_part, t));
  });
  return <Panel title={t("실행 이력", "Execution history")} icon={History} className="attempt-history"
    aside={<div className="row">{items && <span className="count">{rows.length}</span>}
      <IconButton label={t("실행 이력 새로고침", "Refresh execution history")} icon={RefreshCw} size={16}
        disabled={offline} onClick={reload} /></div>}>
    {offline ? <div className="panel-body"><small>{t("허브에 연결되면 이력을 갱신합니다.", "History will refresh when the hub reconnects.")}</small></div> :
      error instanceof HubError && error.status === 404 ? <div className="panel-body"><small>
        {t("현재 허브에서 실행 이력을 제공하지 않습니다.", "Execution history unavailable on this hub.")}</small></div> :
      error ? <ErrorMessage error={error} retry={reload} /> : !items ? <Spinner /> : !items.length ?
        <div className="panel-body"><small>{t("아직 실행 기록이 없습니다.", "No attempts recorded yet.")}</small></div> : <>
          <div className="panel-body"><small>{t("워커의 실행 결과입니다. 작업 완료 여부는 상단 진행 상황에서 확인하세요.",
            "Worker reports are shown here. See Progress above for the final task status.")}</small></div>
          {(rows.length > 3 || filter || query) && <div className="panel-body toolbar">
            <SearchBox label={t("실행, 워커, 오류 검색", "Search attempts, workers or errors")} value={query} set={setQuery} />
            <select aria-label={t("실행 필터", "Attempt filter")} value={filter} onChange={e => setFilter(e.target.value)}>
              <option value="">{term("all")}</option>
              <option value="active">{t("대기 및 실행 중", "Queued and running")}</option>
              <option value="retry">{t("재시도", "Retries")}</option>
              <option value="stopped">{t("실패 및 중단", "Failed or stopped")}</option>
            </select>
          </div>}
          {!visible.length ? <NoResults reset={() => { setQuery(""); setFilter(""); }} /> :
            <Paged items={visible} size={6}>{entries => entries.map(row => <AttemptRow key={row.item.id} {...row} />)}</Paged>}
        </>}
  </Panel>;
}
