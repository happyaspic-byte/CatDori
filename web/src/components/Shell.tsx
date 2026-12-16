import { useEffect, useRef, useState } from "react";
import type { ReactNode } from "react";
import {
  Bell, Check, ChevronRight, CircleAlert, FolderGit2, LogOut, PanelLeft, Search, X,
} from "lucide-react";
import { icons, useDashboard } from "../context.ts";
import { hasOMPWorker, link, matches, pages } from "../domain.ts";
import type { Page } from "../domain.ts";
import { useLocale } from "../locale.tsx";
import { IconButton, Mark, Modal, NoResults, Preferences } from "./UI.tsx";

function Menu({ compact = false }: { compact?: boolean }) {
  const { all, data, route, logout, close, show } = useDashboard();
  const { term, t } = useLocale();
  const pending = data.approvals.filter(a => a.status === "pending").length;
  const labels = [t("워크스페이스", "Workspace"), t("실행 환경", "Runtime"), t("운영", "Operations")];
  const groups = [pages.slice(0, 5), pages.slice(5, 9), pages.slice(9)];
  return <>
    <a href={link("overview")} className="brand-link" onClick={close} aria-label="CatDori"><Mark /></a>
    <nav aria-label={t("메인 메뉴", "Main menu")}>
      {groups.map((group, index) => <div key={index} className="menu-group">
        <div className="nav-title">{labels[index]}</div>
        {group.map(page => {
          const Icon = icons[page];
          return <a href={link(page)} key={page} onClick={close} aria-current={route.page === page ? "page" : undefined}
            title={compact ? term(page) : undefined} aria-label={compact ? term(page) : undefined}>
            <Icon size={18} /><span>{term(page)}</span>
            {page === "approvals" && pending > 0 && <span className="count">{pending}</span>}
          </a>;
        })}
      </div>)}
    </nav>
    <div className="identity">
      <span className="avatar">{Array.from(all.user.name)[0]?.toUpperCase()}</span>
      <span className="identity-name"><strong className="truncate">{all.user.name}</strong><small>{term(all.user.role)}</small></span>
      <IconButton icon={LogOut} size={17} label={t("로그아웃", "Sign out")} onClick={() => show({
        kind: "confirm", title: t("로그아웃", "Sign out"),
        body: t("이 브라우저에서 로그아웃합니다. 허브의 실행 중인 작업은 계속됩니다.",
          "Sign out in this browser? Tasks running on the hub will continue."),
        label: t("로그아웃", "Sign out"), action: logout,
      })} />
    </div>
  </>;
}

export function Drawer() {
  const { t } = useLocale();
  const { close } = useDashboard();
  return <Modal className="drawer" title={t("메뉴", "Menu")} onClose={close}><Menu /></Modal>;
}

export function Finder() {
  const { all, route, close, select } = useDashboard();
  const { t, term } = useLocale();
  const [q, setQ] = useState("");
  const results: { title: string; page: Page; id?: string; project?: string }[] = [];
  for (const page of pages) if (matches(q, page, term(page))) results.push({ title: term(page), page });
  if (q.trim()) {
    for (const p of all.projects) if (matches(q, p.name, p.repo, p.id)) results.push({ title: p.name, page: "projects", id: p.id, project: p.id });
    for (const item of all.tasks) if (matches(q, item.title, item.id, item.status, item.branch, term(item.status))) {
      results.push({ title: item.title, page: "tasks", id: item.id, project: item.project_id });
    }
    for (const s of all.sessions) if (matches(q, s.id, s.role, s.model, term(s.role))) results.push({ title: term(s.role) + " · " + s.id, page: "sessions", id: s.id, project: s.project_id });
    for (const w of all.workers) if (matches(q, w.name, w.host, w.id)) results.push({ title: w.name, page: "workers", id: w.id, project: "" });
    for (const m of all.models) if (matches(q, m.id, m.name)) results.push({ title: m.id, page: "models", id: m.id, project: "" });
  }
  const shown = results.slice(0, 40);
  const [selected, setSelected] = useState(0);
  const index = Math.min(selected, Math.max(0, shown.length - 1));
  const active = useRef<HTMLAnchorElement>(null);
  function choose(i: number) {
    const result = shown[i];
    if (!result) return;
    if (result.project !== undefined) select(result.project);
    close();
  }
  useEffect(() => { active.current?.scrollIntoView({ block: "nearest" }); }, [index]);
  return <Modal className="finder" title={t("빠른 검색", "Quick search")} onClose={close}>
    <div className="find-input">
      <Search size={21} />
      <input data-focus value={q} onChange={e => { setQ(e.target.value); setSelected(0); }} type="search"
        aria-label={t("빠른 검색", "Quick search")}
        placeholder={t("메뉴, 프로젝트, 작업, 세션 검색…", "Search pages, projects, tasks, sessions…")}
        onKeyDown={e => {
          if (e.nativeEvent.isComposing || !shown.length) return;
          if (e.key === "ArrowDown" || e.key === "ArrowUp") {
            e.preventDefault();
            setSelected((index + (e.key === "ArrowDown" ? 1 : -1) + shown.length) % shown.length);
          }
          if (e.key === "Enter") {
            e.preventDefault();
            active.current?.click();
          }
        }} />
    </div>
    <div className="find-results">
      {!shown.length && <NoResults />}
      {shown.map(({ page, title, id }, i) => {
        const Icon = icons[page];
        return <a key={i} ref={index === i ? active : null} href={link(page, id)} className={index === i ? "selected" : ""}
          onClick={() => choose(i)} onFocus={() => setSelected(i)}>
          <Icon size={17} /><span className="truncate">{title}</span>
          {id ? <small>{term(page)}</small> : route.page === page && <Check size={15} />}
        </a>;
      })}
    </div>
    <div className="find-footer" role="status">{t(`${results.length}개 결과`, `${results.length} results`)}
      {!!shown.length && <> · {shown[index].title}</>}</div>
  </Modal>;
}

export function ConnectionState() {
  const { connection, lastUpdate } = useDashboard();
  const { t, date } = useLocale();
  const label = {
    live: t("실시간", "Live"),
    polling: t("주기적 동기화", "Polling"),
    offline: t("연결 끊김", "Disconnected"),
    connecting: t("연결 중", "Connecting"),
  }[connection];
  return <span className={"connection " + connection} title={t("마지막 동기화 ", "Last refresh ") + date(lastUpdate, "full")}>
    <span className="dot" />{label}
  </span>;
}

export function Shell({ children, toast, clear }: { children: ReactNode; toast: string; clear: () => void }) {
  const { route, data, project, select, show, connection, refresh, lastUpdate } = useDashboard();
  const { t, term, date } = useLocale();
  const [compact, setCompact] = useState(false);
  const pending = data.approvals.filter(a => a.status === "pending").length;
  const { page } = route;
  const focused = data.projects.find(p => p.id === project);
  const waiting = focused ? !hasOMPWorker(data.workers, focused) :
    data.projects.length > 0 && !data.projects.some(p => hasOMPWorker(data.workers, p));
  const shortcut = navigator.platform.includes("Mac") ? "⌘ K" : "Ctrl K";
  useEffect(() => {
    document.title = term(page) + " · CatDori";
  }, [term, page]);
  return <div className={"shell" + (compact ? " collapsed" : "")}>
    <a href="#main" className="skip" onClick={e => {
      e.preventDefault();
      document.getElementById("content")?.focus();
    }}>{t("본문으로 건너뛰기", "Skip to content")}</a>
    <aside className="sidebar"><Menu compact={compact} /></aside>
    <div className="workspace">
      <header className="topbar">
        <div className="row">
          <IconButton icon={PanelLeft} label={t("메뉴 전환", "Toggle navigation")}
            onClick={() => window.matchMedia("(max-width: 980px)").matches ? show({ kind: "navigation" }) : setCompact(!compact)} />
          <span className="divider" />
          <label className="scope">
            <FolderGit2 size={16} />
            <select aria-label={t("프로젝트 필터", "Project filter")} value={project}
              onChange={e => {
                select(e.target.value);
                if (route.id || page === "projects") location.hash = link(page, page === "projects" ? e.target.value : "");
              }}>
              <option value="">{t("모든 프로젝트", "All projects")}</option>
              {data.projects.map(p => <option value={p.id} key={p.id}>{p.name}</option>)}
            </select>
          </label>
          <span className="crumb"><ChevronRight size={14} /> {term(page)}</span>
        </div>
        <div className="row actions">
          <ConnectionState />
          <button className="find-trigger" type="button" title={t("검색", "Search") + " " + shortcut} aria-keyshortcuts="Control+k Meta+k" onClick={() => show({ kind: "search" })}>
            <Search size={16} /><span>{t("검색", "Search")}</span><kbd>{shortcut}</kbd>
          </button>
          <Preferences />
          <a className="icon-button" href={link("approvals")} aria-label={t(`승인 대기 ${pending}개`, `${pending} approvals pending`)}>
            <Bell size={18} />{pending > 0 && <span className="notification" />}
          </a>
        </div>
      </header>
      <main id="content" tabIndex={-1}>
        {data.restore_pending && <aside className="notice warn" role="alert">
          <CircleAlert size={18} />
          <div>
            <strong>{t("복원 검토 대기 중", "Restore review required")}</strong>
            <p>{t("중복 실행을 방지하려면 스냅샷의 작업 상태와 각 워커의 실행 기록을 대조하세요. 검토가 끝날 때까지 허브가 변경 요청을 보류합니다.",
              "Compare restored tasks with worker receipts to prevent duplicate execution. The hub is read only until review is complete.")}</p>
            {data.user.role === "admin" && <div className="row wrap">
              <span>{t("검토 후 순서대로 실행", "After review, run in order")}</span>
              <code>catdori stop</code><code>catdori restore --activate --yes</code><code>catdori start</code>
            </div>}
          </div>
        </aside>}
        {!data.restore_pending && waiting &&
          <aside className="notice warn">
            <CircleAlert size={18} />
            <span>{t("현재 범위에서 OMP를 사용할 수 있는 온라인 워커가 없습니다. 작업은 대기합니다.",
              "No online worker in scope reports OMP. Tasks will wait for a worker.")}</span>
            <a className="text-button" href={link("workers")}>{term("workers")}</a>
          </aside>}
        {connection === "offline" && <div role="alert" className="notice negative">
          <CircleAlert size={18} /><span>{t("연결이 끊겼습니다. 마지막 동기화 ", "Disconnected. Last refresh ")}{date(lastUpdate, "full")}</span>
          <button className="text-button" type="button" onClick={refresh}>{t("다시 연결", "Reconnect")}</button>
        </div>}
        {children}
      </main>
    </div>
    <div role="status" className={toast ? "toast" : "sr-only"}>
      {toast && <><Check size={17} /><span>{toast}</span><IconButton icon={X} size={15} label={t("알림 닫기", "Dismiss notification")} onClick={clear} /></>}
    </div>
  </div>;
}
