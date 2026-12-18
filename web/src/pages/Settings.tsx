import { useEffect, useRef, useState } from "react";
import { Bot, Languages, Pencil, SlidersHorizontal, Users } from "lucide-react";
import { useDashboard } from "../context.ts";
import { useLocale } from "../locale.tsx";
import { request } from "../api.ts";
import { changes } from "../domain.ts";
import { useAction } from "../live.ts";
import { roles } from "../types.ts";
import { CheckField, ErrorMessage, Field, IconButton, Meta, PageTitle, Paged, Panel, ReadOnlyNotice, Spinner } from "../components/UI.tsx";

function PolicyEditor() {
  const { all, admin, refresh, notify, connection } = useDashboard();
  const { t } = useLocale();
  const { pending, run, error } = useAction();
  const s = all.settings;
  const [daily, setDaily] = useState(String(s.daily_budget));
  const [monthly, setMonthly] = useState(String(s.monthly_budget));
  const [agents, setAgents] = useState(String(s.max_agents));
  const [timeout, setTimeoutSec] = useState(String(s.timeout_sec));
  const [approval, setApproval] = useState(s.approval_mode);
  const [superkit, setSuperkit] = useState(s.superkit);
  const body = changes(s, { daily_budget: Number(daily), monthly_budget: Number(monthly), max_agents: Number(agents),
    timeout_sec: Number(timeout), approval_mode: approval, superkit });
  return <Panel title={t("허브 정책", "Hub policies")} icon={SlidersHorizontal}>
    <form className="panel-body stack" onSubmit={event => {
      event.preventDefault();
      if (admin && connection !== "offline") void run(async () => {
        await request("settings", "PATCH", body);
        refresh();
        notify(t("허브 정책을 저장했습니다.", "Hub policies saved."));
      });
    }}>
      <fieldset disabled={!admin || pending} className="form-grid">
        <Field label={t("일간 예산 (USD)", "Daily budget (USD)")}>
          <input type="number" step="any" min={0} required value={daily} onChange={e => setDaily(e.target.value)} />
        </Field>
        <Field label={t("월간 예산 (USD)", "Monthly budget (USD)")}>
          <input type="number" step="any" min={0} required value={monthly} onChange={e => setMonthly(e.target.value)} />
        </Field>
        <small className="wide">{t("예산이 0이면 제한이 없습니다. 매일 또는 매월 UTC 기준으로 초기화됩니다.",
          "Set 0 for no limit. Budgets reset each day or month in UTC.")}</small>
        <Field label={t("최대 에이전트 수", "Maximum agents")}
          hint={t("전체 워커가 공유하는 동시 실행 한도입니다.", "All workers share this concurrency limit.")}>
          <input type="number" min={1} max={32} required value={agents} onChange={e => setAgents(e.target.value)} />
        </Field>
        <Field label={t("실행 시간 제한 (초)", "Timeout (seconds)")}>
          <input type="number" min={30} max={604800} required value={timeout} onChange={e => setTimeoutSec(e.target.value)} />
        </Field>
        <Field label={t("승인 정책", "Approval policy")} wide
          hint={t("프로젝트별로 설정한 도구 실행 자동 승인이 우선합니다.",
            "Projects with auto-approval enabled in Edit project use their own policy.")}>
          <select value={approval} onChange={e => setApproval(e.target.value)}>
            <option value="write">{t("읽기·쓰기 허용, 실행 시 요청", "Allow reads and writes, ask before execution")}</option><option value="always-ask">{t("항상 요청", "Always ask")}</option>
          </select>
        </Field>
        <div className="wide"><CheckField label={t("Superkit 활성화", "Enable Superkit")} checked={superkit} set={setSuperkit}
          hint={t("워커에 Superkit 도구가 설치되어 있어야 합니다.", "Requires Superkit tools on the worker.")} /></div>
      </fieldset>
      <ErrorMessage error={error} />
      {admin ? <button className="btn primary self" type="submit" disabled={!Object.keys(body).length || pending || connection === "offline"}>
        {pending && <Spinner />}{t("정책 저장", "Save policies")}</button> : <ReadOnlyNotice adminOnly />}
    </form>
  </Panel>;
}

export function Settings() {
  const { all, route, admin, show } = useDashboard();
  const { t, term, date, lang, setLang, theme, setTheme } = useLocale();
  const section = useRef<HTMLDivElement>(null);
  const s = all.settings;
  useEffect(() => {
    if (route.id === "roles") section.current?.scrollIntoView({ block: "start" });
  }, [route.id]);
  return <>
    <PageTitle description={t("허브 전체에 적용되는 정책과 이 브라우저의 화면 설정을 관리합니다.",
      "Manage policies for the entire hub and display preferences in this browser.")} />
    <div className="two-col">
      <PolicyEditor key={[s.daily_budget, s.monthly_budget, s.max_agents, s.timeout_sec, s.approval_mode, s.superkit].join()} />
      <div className="stack">
        <Panel title={t("화면 설정", "Display")} icon={Languages}>
          <div className="panel-body stack">
            <div className="between"><span>{t("언어", "Language")}</span>
              <div className="segments">
                <button type="button" lang="ko" aria-pressed={lang === "ko"} onClick={() => setLang("ko")}>한국어</button>
                <button type="button" lang="en" aria-pressed={lang === "en"} onClick={() => setLang("en")}>English</button>
              </div>
            </div>
            <div className="between"><span>{t("테마", "Theme")}</span>
              <div className="segments">
                <button type="button" aria-pressed={theme === "light"} onClick={() => setTheme("light")}>{t("라이트", "Light")}</button>
                <button type="button" aria-pressed={theme === "dark"} onClick={() => setTheme("dark")}>{t("다크", "Dark")}</button>
              </div>
            </div>
          </div>
        </Panel>
        <Panel title={t("허브 정보", "Hub info")}>
          <Meta items={[
            [t("사용자", "User"), all.user.name + " · " + term(all.user.role)],
            [t("버전", "Version"), all.version],
            [t("시작 시각", "Started"), date(all.started_at, "full")],
            [t("연동 서비스", "Integrations"), s.integrations?.join(", ") || term("none")],
            [t("라이선스", "Licenses"), <a href="/licenses.txt" target="_blank" rel="noopener">{t("대시보드 라이선스", "Dashboard notices")}</a>],
          ]} />
        </Panel>
      </div>
    </div>
    {all.user.role === "admin" && !!all.users?.length &&
      <Panel title={t("허브 사용자", "Hub users")} icon={Users} aside={<span className="count">{all.users.length}</span>}>
        <Paged items={all.users}>{users => <div className="data-table" tabIndex={0} role="region" aria-label={t("허브 사용자", "Hub users")}>
          <table><thead><tr><th>{t("사용자 이름", "Username")}</th><th>{t("권한", "Access")}</th></tr></thead>
            <tbody>{users.map(user => <tr key={user.name}>
              <td><strong>{user.name}</strong>{user.name === all.user.name && <small>{t("현재 계정", "Signed in")}</small>}</td>
              <td>{term(user.role)}</td>
            </tr>)}</tbody>
          </table>
        </div>}</Paged>
        <div className="panel-body"><small>{t("계정과 권한은 허브에서 관리하세요.", "Manage accounts and access on the hub.")} <code>catdori user</code></small></div>
      </Panel>}
    <div ref={section} className="role-settings">
      <Panel title={t("역할별 모델", "Models by role")} icon={Bot}>
        <div className="data-table" tabIndex={0} role="region" aria-label={t("역할별 모델", "Models by role")}>
          <table><thead><tr><th>{term("role")}</th><th>{term("model")}</th><th>{t("추론 수준", "Thinking")}</th>
            <th>{t("대체 모델", "Failover")}</th>{admin && <th>{t("수정", "Edit")}</th>}</tr></thead>
          <tbody>{roles.map(role => {
            const policy = s.roles?.[role];
            return <tr key={role}>
              <td><strong>{term(role)}</strong></td><td>{policy?.model || term("auto")}</td>
              <td>{policy?.thinking || term("auto")}</td><td>{policy?.failover?.join(" → ") || "—"}</td>
              {admin && <td><IconButton icon={Pencil} size={15} label={term(role) + " " + t("모델 수정", "edit model")}
                onClick={() => show({ kind: "role", role })} /></td>}
            </tr>;
          })}</tbody></table>
        </div>
      </Panel>
    </div>
  </>;
}
