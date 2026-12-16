import { useState } from "react";
import { ArrowRight, ChartNoAxesCombined, Wallet } from "lucide-react";
import { useDashboard } from "../context.ts";
import { useLocale } from "../locale.tsx";
import { link, matches, summarize, usageBy, usageSince } from "../domain.ts";
import type { Period, UsageGroup, UsageTotals } from "../domain.ts";
import { Empty, NoResults, PageTitle, Paged, Panel, Progress, SearchBox } from "../components/UI.tsx";

function Cost({ item, limit }: { item: UsageTotals; limit?: number }) {
  const { t, usd } = useLocale();
  return <>{usd(item.cost, !item.unknown || item.count !== item.unknown)}
    {limit !== undefined && " / " + (limit ? usd(limit) : t("무제한", "No limit"))}
    {item.unknown > 0 && <small>{t(`미확인 ${item.unknown}건 제외`, `${item.unknown} unpriced`)}</small>}
  </>;
}
function Budget({ label, limit, item }: { label: string; limit: number; item: UsageTotals }) {
  const percent = limit ? 100 * item.cost / limit : null;
  return <div className="stack small">
    <div className="between"><span>{label}</span><strong><Cost item={item} limit={limit} /></strong></div>
    {percent !== null && <Progress label={label} value={percent} color={percent > 90 ? "red-fill" : ""} />}
  </div>;
}
export function Usage() {
  const { data, all, tasks, projects, workers, lastUpdate, route } = useDashboard();
  const { t, term, num } = useLocale();
  const focus = route.query.get("task");
  const [period, setPeriod] = useState<Period>(focus ? "all" : "month");
  const [group, setGroup] = useState<UsageGroup>(focus ? "attempt_id" : "model");
  const [q, setQ] = useState("");
  const [retries, setRetries] = useState(false);
  const entries = usageSince(data.usage.filter(u => !focus || u.task_id === focus), period, lastUpdate);
  const selected = retries ? entries.filter(entry => (entry.attempt_number ?? 0) > 1) : entries;
  const total = summarize(selected);
  const day = summarize(usageSince(all.usage, "today", lastUpdate));
  const month = summarize(usageSince(all.usage, "month", lastUpdate));
  function name(id: string) {
    if (!id) return term("unknown");
    switch (group) {
      case "project_id": return projects.get(id)?.name || id;
      case "worker_id": return workers.get(id)?.name || id;
      case "task_id": return tasks.get(id)?.title || id;
      default: return id;
    }
  }
  function href(id: string) {
    if (!id) return undefined;
    switch (group) {
      case "project_id": return link("projects", id);
      case "worker_id": return link("workers", id);
      case "task_id": return link("usage", "", { task: id });
      case "session_id": return link("sessions", id);
    }
  }
  const items = usageBy(selected, group).filter(item => matches(q, item.key, name(item.key),
    item.attempt?.task_id, tasks.get(item.attempt?.task_id ?? "")?.title));
  function count(value: number, item: UsageTotals) {
    if (item.missing === item.count && item.count > 0 && !value) return "—";
    return num(value);
  }
  function attemptLabel(attempt?: number) {
    if (!attempt) return term("unknown");
    return attempt === 1 ? t("첫 시도", "First attempt") : t(`재시도 ${attempt - 1}회차`, `Retry ${attempt - 1}`);
  }
  return <>
    <PageTitle description={focus ? tasks.get(focus)?.title || focus :
      t("UTC 기준으로 집계합니다. 비용 미확인 건은 합계에서 제외됩니다.", "UTC totals exclude records with unknown cost.")}>
      {focus && <a href={link("usage")} className="btn">{t("작업 필터 해제", "Clear task filter")}</a>}
      <div className="segments">
        {(["today", "week", "month", "all"] as const).map(p => <button type="button" key={p}
          aria-pressed={period === p} onClick={() => setPeriod(p)}>{term(p)}</button>)}
      </div>
    </PageTitle>
    <div className="two-col">
      <Panel title={term(period) + " · UTC"} icon={ChartNoAxesCombined}>
        <div className="panel-body stack">
          <div className="billing"><strong><Cost item={total} /></strong><span>{count(total.tokens, total)} {t("토큰", "tokens")}</span>
            {retries && <span>{t("재시도만", "Retries only")}</span>}</div>
          {total.missing > 0 && <small className="notice warn">{t(`토큰 미확인 ${num(total.missing)}건이 있어 일부 수치가 추정값이거나 누락되었습니다.`,
            `${num(total.missing)} incomplete token records. Counts may include estimates or omit usage.`)}</small>}
          <div className="token-grid">
            {[
              [t("입력", "Input"), total.input], [t("출력", "Output"), total.output],
              [t("추론", "Reasoning"), total.reasoning],
              [t("캐시 읽기", "Cache read"), total.read], [t("캐시 쓰기", "Cache write"), total.write],
            ].map(([label, n]) => <span key={label}><small>{label}</small><strong>{count(Number(n), total)}</strong></span>)}
          </div>
          {total.reasoning > 0 && <small>{t("추론 토큰은 출력에 포함될 수 있어 별도로 더하지 않습니다.",
            "Reasoning may be included in output and is not added separately.")}</small>}
        </div>
      </Panel>
      <Panel title={t("허브 전체 예산", "Hub-wide budgets")} icon={Wallet}
        aside={<a className="text-button" href={link("settings")}>{term("settings")}<ArrowRight size={14} /></a>}>
        <div className="panel-body stack">
          <Budget label={t("일간", "Daily")} limit={all.settings.daily_budget} item={day} />
          <Budget label={t("월간", "Monthly")} limit={all.settings.monthly_budget} item={month} />
        </div>
      </Panel>
    </div>
    <div className="toolbar">
      <select aria-label={t("집계 기준", "Group by")} value={group} onChange={e => { setGroup(e.target.value as UsageGroup); setQ(""); }}>
        {["model", "provider", "project_id", "worker_id", "task_id", "session_id", "attempt_id"].map(k => <option value={k} key={k}>{term(k)}</option>)}
      </select>
      <SearchBox value={q} set={setQ} />
      <label className="inline"><input type="checkbox" checked={retries} onChange={e => setRetries(e.target.checked)} />
        {t("재시도만", "Retries only")}</label>
    </div>
    <Panel>
      {!entries.length ? <Empty icon={ChartNoAxesCombined} title={t("해당 기간에 기록된 사용량이 없습니다", "No usage reported in this period")} /> :
        !items.length ? <NoResults /> : <Paged items={items}>{rows => <div className="data-table usage-table" tabIndex={0} role="region" aria-label={term("usage")}>
          <table><thead><tr><th>{term(group)}</th><th>{t("입력", "Input")}</th><th>{t("출력", "Output")}</th><th>{t("추론", "Reasoning")}</th>
            <th>{t("캐시 읽기 / 쓰기", "Cache read / write")}</th><th>{t("총 토큰", "Tokens")}</th><th>USD</th></tr></thead>
            <tbody>{rows.map(item => <tr key={item.key}>
              <td>{group === "attempt_id" && <div className="stack tiny">
                <strong>{attemptLabel(item.attempt?.attempt_number)}</strong>
                {item.attempt?.task_id && <a href={link("tasks", item.attempt.task_id)}>{tasks.get(item.attempt.task_id)?.title || item.attempt.task_id}</a>}
              </div>}
                {href(item.key) ? <a href={href(item.key)}>{name(item.key)}</a> : name(item.key)}
                {item.key && name(item.key) !== item.key && <small>{item.key}</small>}</td>
              <td>{count(item.input, item)}</td><td>{count(item.output, item)}</td><td>{count(item.reasoning, item)}</td>
              <td>{count(item.read, item)} / {count(item.write, item)}</td>
              <td>{count(item.tokens, item)}{item.missing > 0 && <small>{t(`미확인 ${item.missing}건`, `${item.missing} incomplete`)}</small>}</td>
              <td><Cost item={item} /></td>
            </tr>)}</tbody>
          </table>
        </div>}</Paged>}
    </Panel>
  </>;
}
