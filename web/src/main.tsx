import { Component, StrictMode, useEffect, useMemo, useState } from "react";
import type { ReactNode } from "react";
import { createRoot } from "react-dom/client";
import "@fontsource-variable/noto-sans-kr";
import "./styles.css";
import { PreferencesProvider } from "./locale.tsx";
import { DashboardContext } from "./context.ts";
import type { Overlay } from "./context.ts";
import { indexById, route, scopeByProject } from "./domain.ts";
import type { Snapshot } from "./types.ts";
import { useHub } from "./live.ts";
import { ErrorMessage, Mark, Spinner } from "./components/UI.tsx";
import { Login } from "./components/Login.tsx";
import { Drawer, Finder, Shell } from "./components/Shell.tsx";
import { EditDialog } from "./components/Forms.tsx";
import { Overview } from "./pages/Overview.tsx";
import { Projects, Workers } from "./pages/Infrastructure.tsx";
import { Tasks } from "./pages/Tasks.tsx";
import { Execution, Models, Workflows } from "./pages/Execution.tsx";
import { Approvals, Schedules, Logs } from "./pages/Operations.tsx";
import { GitHub } from "./pages/GitHub.tsx";
import { Usage } from "./pages/Usage.tsx";
import { Settings } from "./pages/Settings.tsx";

const screens = {
  overview: Overview, projects: Projects, tasks: Tasks, kanban: Tasks, sessions: Execution, agents: Execution,
  workers: Workers, models: Models, workflows: Workflows, approvals: Approvals, github: GitHub,
  schedules: Schedules, logs: Logs, usage: Usage, settings: Settings,
};

function Dashboard({ all, hub }: { all: Snapshot; hub: ReturnType<typeof useHub> }) {
  const [overlay, show] = useState<Overlay | null>(null);
  const [toast, notify] = useState("");
  const [hash, setHash] = useState(location.hash);
  const [project, select] = useState("");
  const current = useMemo(() => route(hash), [hash]);
  const Screen = screens[current.page];
  const data = useMemo(() => scopeByProject(all, project), [all, project]);
  const tasks = useMemo(() => indexById(all.tasks), [all.tasks]);
  const projects = useMemo(() => indexById(all.projects), [all.projects]);
  const workers = useMemo(() => indexById(all.workers), [all.workers]);
  useEffect(() => {
    function navigate() {
      setHash(location.hash);
      show(null);
      window.scrollTo(0, 0);
      document.getElementById("content")?.focus({ preventScroll: true });
    }
    function shortcut(event: KeyboardEvent) {
      if (event.key.toLowerCase() === "k" && (event.ctrlKey || event.metaKey)) {
        event.preventDefault();
        show(current => current ?? { kind: "search" });
      }
    }
    window.addEventListener("hashchange", navigate);
    window.addEventListener("keydown", shortcut);
    return () => {
      window.removeEventListener("hashchange", navigate);
      window.removeEventListener("keydown", shortcut);
    };
  }, []);
  useEffect(() => {
    if (!toast) return;
    const id = window.setTimeout(() => notify(""), 3200);
    return () => window.clearTimeout(id);
  }, [toast]);
  const close = () => show(null);
  const { connection, lastUpdate, logout, refresh } = hub;
  return <DashboardContext.Provider value={{
    all, data, route: current, project, select, tasks, projects, workers, notify, show, close,
    admin: !all.restore_pending && all.user.role === "admin", canRun: !all.restore_pending && all.user.role !== "viewer",
    connection, lastUpdate, logout, refresh,
  }}>
    <Shell toast={toast} clear={() => notify("")}><Screen key={hash + ":" + project} /></Shell>
    {overlay && (overlay.kind === "search" ? <Finder /> : overlay.kind === "navigation" ? <Drawer /> : <EditDialog item={overlay} />)}
  </DashboardContext.Provider>;
}
function App() {
  const hub = useHub();
  if (hub.auth === "guest") return <Login login={hub.login} />;
  if (!hub.data) return <main className="loading-screen"><Mark />
    {hub.error ? <ErrorMessage error={hub.error} retry={hub.refresh} /> : <Spinner />}
  </main>;
  return <Dashboard key={hub.data.user.name + ":" + hub.data.user.role} all={hub.data} hub={hub} />;
}
class ErrorBoundary extends Component<{ children: ReactNode }> {
  state = { failed: false };
  static getDerivedStateFromError() { return { failed: true }; }
  render() {
    if (!this.state.failed) return this.props.children;
    return <main className="loading-screen">
      <Mark /><p role="alert">화면을 표시할 수 없습니다. Could not display the dashboard.</p>
      <button className="btn" type="button" onClick={() => location.reload()}>새로고침 · Reload</button>
    </main>;
  }
}
createRoot(document.getElementById("root")!).render(
  <StrictMode><ErrorBoundary><PreferencesProvider><App /></PreferencesProvider></ErrorBoundary></StrictMode>,
);
