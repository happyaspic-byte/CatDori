import { useEffect, useId, useRef, useState } from "react";
import type { ButtonHTMLAttributes, ReactNode } from "react";
import {
  ArrowRight, Check, ChevronRight, CircleAlert, ClipboardCheck, Copy, Inbox, LoaderCircle,
  Moon, Plus, Search, Sun, X,
} from "lucide-react";
import type { LucideIcon } from "lucide-react";
import { link } from "../domain.ts";
import type { Page } from "../domain.ts";
import { useLocale } from "../locale.tsx";
import { icons, useDashboard } from "../context.ts";
import { useErrorMessage } from "../live.ts";

export function Mark() {
  return <span className="brand"><img src="/catdori.svg" width="32" height="32" alt="" />CatDori</span>;
}
export function IconButton({ label, icon: Icon, size = 18, className = "", ...props }: {
  label: string; icon: LucideIcon; size?: number;
} & ButtonHTMLAttributes<HTMLButtonElement>) {
  return <button type="button" title={label} aria-label={label} className={"icon-button " + className} {...props}>
    <Icon size={size} />
  </button>;
}
export function Spinner() {
  const { t } = useLocale();
  return <span className="spin" role="status"><LoaderCircle size={17} /><span className="sr-only">{t("불러오는 중", "Loading")}</span></span>;
}
export function Preferences() {
  const { theme, setTheme, lang, setLang, t } = useLocale();
  const light = theme === "light";
  return <>
    <button type="button" className="lang-button" title={t("Switch to English", "한국어로 전환")} lang={lang === "ko" ? "en" : "ko"}
      aria-label={t("EN · Switch to English", "한 · 한국어로 전환")} onClick={() => setLang(lang === "ko" ? "en" : "ko")}>
      {lang === "ko" ? "EN" : "한"}
    </button>
    <IconButton label={light ? t("다크 모드", "Dark mode") : t("라이트 모드", "Light mode")}
      icon={light ? Moon : Sun} onClick={() => setTheme(light ? "dark" : "light")} />
  </>;
}
export function ErrorMessage({ error, retry }: { error?: unknown; retry?: () => void }) {
  const message = useErrorMessage();
  const { t } = useLocale();
  return error ? <div className="notice negative" role="alert">
    <CircleAlert size={17} /><span>{typeof error === "string" ? error : message(error)}</span>
    {retry && <button type="button" className="text-button" onClick={retry}>{t("다시 시도", "Retry")}</button>}
  </div> : null;
}
export function Modal({ title, children, onClose, className = "", busy }: {
  title: string; children: ReactNode; onClose: () => void; className?: string; busy?: boolean;
}) {
  const dialog = useRef<HTMLDialogElement>(null);
  const id = useId();
  const { t } = useLocale();
  useEffect(() => {
    const element = dialog.current!;
    element.showModal();
    element.querySelector<HTMLElement>("[data-focus]")?.focus();
    return () => element.close();
  }, []);
  return <dialog className={className} ref={dialog} aria-labelledby={id} onCancel={e => {
    e.preventDefault();
    if (!busy) onClose();
  }} onClick={e => {
    if (!busy && e.target === e.currentTarget && (className === "finder" || className === "drawer")) onClose();
  }}>
    <div className="modal-shell">
      <div className="modal-header">
        <h2 id={id}>{title}</h2>
        <IconButton icon={X} label={t("닫기", "Close")} disabled={busy} onClick={onClose} />
      </div>
      {children}
    </div>
  </dialog>;
}
export function FormFooter({ label, onClose, pending, error, disabled, danger }: {
  label: string; onClose: () => void; pending: boolean; error: string | null; disabled?: boolean; danger?: boolean;
}) {
  const { t } = useLocale();
  return <div className="modal-footer">
    <ErrorMessage error={error} />
    <div className="row end">
      <button type="button" className="btn" disabled={pending} onClick={onClose}>{t("닫기", "Close")}</button>
      <button type="submit" className={danger ? "btn danger" : "btn primary"} disabled={disabled || pending}>{pending && <Spinner />}{label}</button>
    </div>
  </div>;
}
export function Field({ label, hint, children, wide }: { label: string; hint?: string; children: ReactNode; wide?: boolean }) {
  return <label className={"field" + (wide ? " wide" : "")}>
    <span>{label}</span>
    {children}
    {hint && <small>{hint}</small>}
  </label>;
}
export function CheckField({ label, hint, checked, set, disabled }: {
  label: string; hint?: string; checked: boolean; set: (checked: boolean) => void; disabled?: boolean;
}) {
  return <label className="check-field"><input type="checkbox" checked={checked} disabled={disabled} onChange={e => set(e.target.checked)} />
    <span>{label}{hint && <small>{hint}</small>}</span>
  </label>;
}
export function SearchBox({ value, set, label }: { value: string; set: (value: string) => void; label?: string }) {
  const { t } = useLocale();
  const name = label ?? t("검색", "Search");
  return <label className="search-box"><Search size={16} />
    <input type="search" value={value} placeholder={name} aria-label={name} onChange={e => set(e.target.value)} />
  </label>;
}
export function Panel({ title, children, aside, icon: Icon, className = "" }: {
  title?: ReactNode; children: ReactNode; aside?: ReactNode; icon?: LucideIcon; className?: string;
}) {
  return <section className={"panel " + className}>
    {(title || aside) && <header className="panel-title">
      <h2>{Icon && <Icon size={17} />}{title}</h2>
      {aside}
    </header>}
    {children}
  </section>;
}
export function Empty({ title, hint, icon: Icon = Inbox, children }: {
  title: string; hint?: string; icon?: LucideIcon; children?: ReactNode;
}) {
  return <div className="empty">
    <span className="empty-icon"><Icon size={22} /></span>
    <strong>{title}</strong>
    {hint && <p>{hint}</p>}
    {children}
  </div>;
}
export function NoResults({ reset }: { reset?: () => void }) {
  const { t } = useLocale();
  return <Empty title={t("일치하는 결과가 없습니다", "No matches")} icon={Search}>
    {reset && <button className="text-button" type="button" onClick={reset}>{t("필터 초기화", "Clear filters")}</button>}
  </Empty>;
}

export function PageTitle({ title, description, children }: { title?: string; description?: string; children?: ReactNode }) {
  const { route } = useDashboard();
  const { term } = useLocale();
  return <div className="page-title">
    <div><h1>{title ?? term(route.page)}</h1>{description && <p>{description}</p>}</div>
    {children && <div className="row wrap">{children}</div>}
  </div>;
}
export function CreateTask({ project, workflow, model, small = false }: { project?: string; workflow?: string; model?: string; small?: boolean }) {
  const { all, show, canRun, admin } = useDashboard();
  const { t } = useLocale();
  if (!canRun) return null;
  if (!all.projects.length) {
    return admin ? <button type="button" className="btn primary" onClick={() => show({ kind: "project" })}>
      <Plus size={17} />{t("프로젝트 추가", "Add project")}
    </button> : null;
  }
  const label = t("작업 생성", "New task");
  const open = () => show({ kind: "task", project, workflow, model });
  return small ? <IconButton label={label} icon={Plus} onClick={open} /> :
    <button type="button" className="btn primary" onClick={open}><Plus size={17} />{label}</button>;
}
export function AllLink({ page, label }: { page: Page; label?: string }) {
  const { t, term } = useLocale();
  return <a className="text-button" href={link(page)} aria-label={label ?? t(`${term(page)} 전체 보기`, `View all ${term(page)}`)}>
    {label ?? t("전체 보기", "View all")}<ArrowRight size={14} />
  </a>;
}
export function Back({ page }: { page: Page }) {
  const { term } = useLocale();
  const Icon = icons[page];
  return <a className="text-button back" href={link(page)}><Icon size={15} />{term(page)}<ChevronRight size={14} /></a>;
}
export function CopyButton({ value }: { value: string }) {
  const { t } = useLocale();
  const [state, setState] = useState<"ready" | "copied" | "failed">("ready");
  useEffect(() => {
    if (state === "ready") return;
    const id = window.setTimeout(() => setState("ready"), 2500);
    return () => window.clearTimeout(id);
  }, [state]);
  const label = state === "ready" ? t("복사", "Copy") : state === "copied" ? t("복사됨", "Copied") : t("직접 복사해 주세요", "Copy manually");
  return <span className="inline">
    <IconButton label={label} size={15} icon={state === "ready" ? Copy : state === "copied" ? Check : CircleAlert}
      onClick={async () => {
        try {
          await navigator.clipboard.writeText(value);
          setState("copied");
        } catch {
          setState("failed");
        }
      }} />
    <span role="status" className={state === "failed" ? "muted" : "sr-only"}>{state !== "ready" && label}</span>
  </span>;
}
export function Status({ value }: { value: string }) {
  const { term } = useLocale();
  const status = (value || "unknown").toLowerCase();
  let tone = "neutral";
  if (["running", "active", "info", "open", "review"].includes(status)) tone = "blue";
  if (["completed", "succeeded", "enabled", "online", "success", "approved", "ready", "available", "merged"].includes(status)) tone = "green";
  if (["queued", "pending", "waiting", "blocked", "warn", "draining"].includes(status)) tone = "amber";
  if (["failed", "lost", "failure", "offline", "error", "rejected"].includes(status)) tone = "red";
  return <span className={"badge " + tone}><span className="dot" />{term(status)}</span>;
}

export function Progress({ value, label, color = "", show = true }: { value: number | null; label: string; color?: string; show?: boolean }) {
  const { num } = useLocale();
  const level = value !== null && Number.isFinite(value) ? Math.max(0, Math.min(100, Math.round(value))) : null;
  return <span className="progress">
    <span className="track" role="progressbar" aria-label={label} aria-valuenow={level ?? undefined}
      aria-valuetext={level === null ? "—" : undefined}>
      <span className={color} style={{ width: (level ?? 0) + "%" }} />
    </span>
    {show && <span className="number">{level === null ? "—" : num(level) + "%"}</span>}
  </span>;
}
export function Meta({ items }: { items: [string, ReactNode][] }) {
  return <dl className="meta">{items.map(([label, item]) =>
    <div key={label}><dt>{label}</dt><dd>{item === "" || item == null ? "—" : item}</dd></div>
  )}</dl>;
}
export function Paged<T>({ items, children, size = 30 }: { items: T[]; children: (visible: T[]) => ReactNode; size?: number }) {
  const [count, setCount] = useState(size);
  const { t, num } = useLocale();
  return <>
    {children(items.slice(0, count))}
    {items.length > count && <div className="more"><button type="button" className="btn" onClick={() => setCount(old => old + size)}>
      {t("더 보기", "Load more")} · {num(count)} / {num(items.length)}
    </button></div>}
  </>;
}
export function ReadOnlyNotice({ adminOnly = false }: { adminOnly?: boolean }) {
  const { t } = useLocale();
  const { all } = useDashboard();
  return <p className="subtle"><ClipboardCheck size={15} />{all.restore_pending
    ? t("복원 검토 중에는 변경할 수 없습니다.", "Changes are disabled during restore review.")
    : adminOnly ? t("관리자만 변경할 수 있습니다.", "Only admins can change this.")
    : t("조회 전용 계정입니다.", "You have read-only access.")}</p>;
}
