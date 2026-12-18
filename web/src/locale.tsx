import { createContext, useContext, useEffect, useMemo, useState } from "react";
import type { ReactNode } from "react";
import type { Language, Theme } from "./types.ts";
import type { Page } from "./domain.ts";

type Names = readonly [ko: string, en: string];
const pageNames: Record<Page, Names> = {
  overview: ["개요", "Overview"],
  projects: ["프로젝트", "Projects"],
  tasks: ["작업", "Tasks"],
  kanban: ["칸반", "Kanban"],
  sessions: ["세션", "Sessions"],
  agents: ["에이전트", "Agents"],
  workers: ["워커", "Workers"],
  models: ["모델", "Models"],
  workflows: ["워크플로", "Workflows"],
  approvals: ["승인", "Approvals"],
  github: ["GitHub", "GitHub"],
  schedules: ["일정", "Schedules"],
  logs: ["로그", "Logs"],
  usage: ["사용량 및 비용", "Usage & Costs"],
  settings: ["설정", "Settings"],
};
const terms: Record<string, Names> = {
  ...pageNames,
  queued: ["대기열", "Queued"],
  running: ["실행 중", "Running"],
  paused: ["일시 정지", "Paused"],
  waiting: ["응답 대기", "Waiting"],
  blocked: ["보류", "Blocked"],
  review: ["코드 리뷰", "Review"],
  completed: ["완료", "Completed"],
  succeeded: ["성공", "Succeeded"],
  lost: ["결과 미확인", "Lost"],
  run: ["실행", "Run"],
  prepare: ["준비", "Prepare"],
  commit: ["커밋", "Commit"],
  push: ["원격 게시", "Push"],
  omp: ["OMP", "OMP"],
  approval: ["승인 확인", "Approval"],
  verify: ["검증", "Verification"],
  regression: ["회귀 테스트", "Regression"],
  cleanup: ["정리", "Cleanup"],
  rollback: ["되돌리기", "Revert"],
  failed: ["실패", "Failed"],
  canceled: ["취소됨", "Canceled"],
  archived: ["보관됨", "Archived"],
  archive: ["보관", "Archive"],
  unarchive: ["보관 해제", "Unarchive"],
  pending: ["승인 대기", "Pending"],
  approved: ["승인됨", "Approved"],
  rejected: ["거절됨", "Rejected"],
  expired: ["만료됨", "Expired"],
  online: ["온라인", "Online"],
  offline: ["오프라인", "Offline"],
  draining: ["작업 정리 중", "Draining"],
  unknown: ["미확인", "Unknown"],
  ready: ["준비됨", "Ready"],
  available: ["사용 가능", "Available"],
  unavailable: ["사용 불가", "Unavailable"],
  enabled: ["사용 중", "Enabled"],
  disabled: ["사용 안 함", "Disabled"],
  idle: ["유휴", "Idle"],
  active: ["활성", "Active"],
  open: ["열림", "Open"],
  closed: ["닫힘", "Closed"],
  merged: ["병합됨", "Merged"],
  success: ["성공", "Success"],
  failure: ["실패", "Failure"],
  info: ["정보", "Info"],
  warn: ["경고", "Warning"],
  error: ["오류", "Error"],
  user: ["사용자", "User"],
  assistant: ["어시스턴트", "Assistant"],
  tool: ["도구", "Tool"],
  system: ["시스템", "System"],
  viewer: ["조회자", "Viewer"],
  operator: ["운영자", "Operator"],
  admin: ["관리자", "Admin"],
  role: ["역할", "Role"],
  lead: ["리드", "Lead"],
  architect: ["설계", "Architect"],
  planner: ["계획", "Planner"],
  researcher: ["조사", "Researcher"],
  backend: ["백엔드", "Backend"],
  frontend: ["프론트엔드", "Frontend"],
  worker: ["워커", "Worker"],
  reviewer: ["리뷰어", "Reviewer"],
  tester: ["테스트", "Tester"],
  documentation: ["문서", "Documentation"],
  question: ["단순 질의", "Question"],
  edit: ["단일 파일 수정", "Single file edit"],
  development: ["일반 개발", "Development"],
  refactor: ["리팩터링", "Refactor"],
  analysis: ["구조 분석", "Analysis"],
  migration: ["마이그레이션", "Migration"],
  performance: ["성능 최적화", "Performance"],
  test: ["테스트", "Test"],
  autonomous: ["장기 자율 개발", "Autonomous"],
  auto: ["자동 선택", "Automatic"],
  none: ["없음", "None"],
  pause: ["일시 정지", "Pause"],
  resume: ["재개", "Resume"],
  retry: ["재시도", "Retry"],
  cancel: ["작업 취소", "Cancel task"],
  today: ["오늘", "Today"],
  week: ["최근 7일", "Last 7 days"],
  month: ["이번 달", "This month"],
  all: ["전체", "All"],
  project_id: ["프로젝트", "Project"],
  attempt_id: ["실행 시도", "Attempt"],
  task_id: ["작업", "Task"],
  session_id: ["세션", "Session"],
  worker_id: ["워커", "Worker"],
  model: ["모델", "Model"],
  provider: ["공급자", "Provider"],
};
function makeLocale(lang: Language) {
  const locale = lang === "ko" ? "ko-KR" : "en-US";
  const money = new Intl.NumberFormat("en-US", {
    style: "currency", currency: "USD", minimumFractionDigits: 2, maximumFractionDigits: 4,
  });
  const numbers = new Intl.NumberFormat(locale, { maximumFractionDigits: 1 });
  const t = (ko: string, en: string) => lang === "ko" ? ko : en;
  function term(key: string) {
    if (!key) return "—";
    const names = Object.hasOwn(terms, key) ? terms[key] : undefined;
    return names ? t(...names) : key;
  }
  const full = new Intl.DateTimeFormat(locale, { dateStyle: "medium", timeStyle: "medium", hour12: false });
  const short = new Intl.DateTimeFormat(locale, { month: "short", day: "numeric", hour: "2-digit", minute: "2-digit", hour12: false });
  const time = new Intl.DateTimeFormat(locale, { hour: "2-digit", minute: "2-digit", second: "2-digit", hour12: false });
  function date(value: string | number, kind: "short" | "full" | "time" = "short") {
    const ts = typeof value === "string" ? Date.parse(value) : value;
    if (!Number.isFinite(ts)) return "—";
    return (kind === "full" ? full : kind === "time" ? time : short).format(ts);
  }
  function usd(cost: number, known = true) {
    if (!known || !Number.isFinite(cost)) return term("unknown");
    return cost > 0 && cost < 0.0001 ? "<$0.0001" : money.format(cost);
  }
  const num = (value: number) => Number.isFinite(value) ? numbers.format(value) : "—";
  const bytes = (mb: number) => mb >= 1024 ? num(mb / 1024) + " GiB" : num(mb) + " MiB";
  return { lang, locale, t, term, date, usd, num, bytes };
}
type Preferences = ReturnType<typeof makeLocale> & {
  theme: Theme;
  setTheme: (value: Theme) => void;
  setLang: (value: Language) => void;
};

const LocaleContext = createContext<Preferences | null>(null);
export function PreferencesProvider({ children }: { children: ReactNode }) {
  const [lang, setLang] = useState<Language>(document.documentElement.lang === "en" ? "en" : "ko");
  const [theme, setTheme] = useState<Theme>(document.documentElement.dataset.theme === "dark" ? "dark" : "light");
  const value = useMemo(() => ({ ...makeLocale(lang), theme, setTheme, setLang }), [lang, theme]);
  useEffect(() => {
    document.documentElement.lang = lang;
    document.documentElement.dataset.theme = theme;
    try {
      localStorage.setItem("catdori.lang", lang);
      localStorage.setItem("catdori.theme", theme);
    } catch {
      // In private mode, preferences only last until the tab reloads.
    }
  }, [lang, theme]);
  return <LocaleContext.Provider value={value}>{children}</LocaleContext.Provider>;
}

export function useLocale() {
  const value = useContext(LocaleContext);
  if (!value) throw new Error("PreferencesProvider missing");
  return value;
}
