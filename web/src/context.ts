import { createContext, useContext } from "react";
import type { LucideIcon } from "lucide-react";
import {
  Bot, Boxes, CalendarClock, ChartNoAxesCombined, Columns3, FolderGit2, GitPullRequest,
  LayoutDashboard, ListChecks, MessagesSquare, ScrollText, Server, Settings2, ShieldCheck, Workflow,
} from "lucide-react";
import type { Page, Route } from "./domain.ts";
import type { Connection } from "./live.ts";
import type { Issue, Project, Session, Snapshot, Task, Worker } from "./types.ts";

export const icons: Record<Page, LucideIcon> = {
  overview: LayoutDashboard, projects: FolderGit2, tasks: ListChecks, kanban: Columns3,
  sessions: MessagesSquare, agents: Bot, workers: Server, models: Boxes, workflows: Workflow,
  approvals: ShieldCheck, github: GitPullRequest, schedules: CalendarClock, logs: ScrollText,
  usage: ChartNoAxesCombined, settings: Settings2,
};

export type Overlay =
  | { kind: "search" } | { kind: "navigation" } | { kind: "worker"; worker?: Worker }
  | { kind: "project"; project?: Project }
  | { kind: "task"; task?: Task; project?: string; model?: string; workflow?: string; issue?: Issue }
  | { kind: "schedule"; project?: string }
  | { kind: "model"; session: Session }
  | { kind: "role"; role: string }
  | { kind: "confirm"; title: string; body: string; label: string; action: () => Promise<void>; danger?: boolean };

export interface Dashboard {
  all: Snapshot;
  data: Snapshot;
  route: Route;
  project: string;
  select: (project: string) => void;
  projects: Map<string, Project>;
  tasks: Map<string, Task>;
  workers: Map<string, Worker>;
  admin: boolean;
  canRun: boolean;
  show: (overlay: Overlay) => void;
  close: () => void;
  notify: (message: string) => void;
  connection: Connection;
  lastUpdate: number;
  refresh: () => void;
  logout: () => Promise<void>;
}
export const DashboardContext = createContext<Dashboard | null>(null);
export function useDashboard() {
  const value = useContext(DashboardContext);
  if (!value) throw new Error("DashboardContext missing");
  return value;
}
