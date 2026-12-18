import type { Attempt, Project, Snapshot, Task, TaskState, Usage, Worker } from "./types.ts";

export const pages = [
  "overview", "projects", "tasks", "kanban", "sessions", "agents", "workers", "models",
  "workflows", "approvals", "github", "schedules", "logs", "usage", "settings",
] as const;
export type Page = (typeof pages)[number];
export type Route = { page: Page; id: string; query: URLSearchParams };

export function route(hash: string): Route {
  // Parse a fragment as data. Never treat anything inside it as a URL or API path.
  const [path, query] = hash.replace(/^#\/?/, "").split("?", 2);
  const [page, id = ""] = path.split("/", 2);
  let decoded = "";
  try {
    decoded = decodeURIComponent(id);
  } catch {
    // A malformed bookmark still opens its page.
  }
  return {
    page: pages.find(name => name === page) ?? "overview",
    id: decoded,
    query: new URLSearchParams(query),
  };
}
export function link(page: Page, id = "", query?: Record<string, string>) {
  const search = new URLSearchParams(query).toString();
  return `#/${page}${id ? "/" + encodeURIComponent(id) : ""}${search ? "?" + search : ""}`;
}
export function matches(term: string, ...fields: (string | number | undefined)[]) {
  const value = fields.join(" ").toLowerCase();
  return term.trim().toLowerCase().split(/\s+/).every(word => value.includes(word));
}
export function indexById<T extends { id: string }>(items: T[]) {
  return new Map(items.map(item => [item.id, item]));
}
export function latest<T extends { updated_at: string }>(items: T[]) {
  return [...items].sort((a, b) => Date.parse(b.updated_at) - Date.parse(a.updated_at));
}
export function newest<T extends { created_at: string }>(items: T[]) {
  return [...items].sort((a, b) => Date.parse(b.created_at) - Date.parse(a.created_at));
}
export function divPct(used: number, total: number): number | null {
  if (!Number.isFinite(used) || !Number.isFinite(total) || total <= 0) return null;
  return Math.max(0, Math.min(100, 100 * used / total));
}
export function workerStats(w: Worker) {
  if (w.status !== "online" && w.status !== "draining") return { cpu: null, ram: null, disk: null };
  return {
    cpu: w.cpu >= 0 ? divPct(w.cpu, 100) : null,
    ram: divPct(w.memory_mb - w.available_mb, w.memory_mb),
    disk: divPct(w.disk_mb - w.free_mb, w.disk_mb),
  };
}
export function gitURL(url: string) {
  // Only offer links to the GitHub service. Titles, bodies and log text stay plain text.
  try {
    const u = new URL(url);
    if (u.origin === "https://github.com" && !u.username && !u.password) return u.href;
  } catch {
    // A malformed link does not affect rendering of the record.
  }
  return undefined;
}

export const editable: TaskState[] = ["queued", "paused", "blocked"];
export const terminal: TaskState[] = ["completed", "failed", "canceled"];
export const archiveFilters = ["hide", "all", "only"] as const;
export type ArchiveFilter = (typeof archiveFilters)[number];
export function filterArchived(tasks: Task[], filter: ArchiveFilter) {
  if (filter === "all") return tasks;
  if (filter === "only") return tasks.filter(task => !!task.archived_at);
  return tasks.filter(task => !task.archived_at);
}
export type TaskAction = "pause" | "resume" | "retry" | "cancel";

export function actionsFor(status: TaskState): TaskAction[] {
  if (status === "completed") return [];
  if (status === "failed" || status === "canceled") return ["retry"];
  if (status === "paused" || status === "blocked") return ["resume", "cancel"];
  if (status === "review" || status === "waiting") return ["cancel"];
  return ["pause", "cancel"];
}

export function dependenciesOf(tasks: Task[], id: string, direction: "up" | "down") {
  const related = new Map<string, string[]>();
  for (const t of tasks) {
    if (direction === "up") related.set(t.id, t.dependencies ?? []);
    else for (const dep of t.dependencies ?? []) {
      const next = related.get(dep) ?? [];
      next.push(t.id);
      related.set(dep, next);
    }
  }
  const queue = [id];
  const found = new Set<string>();
  while (queue.length) {
    const next = queue.pop()!;
    if (found.has(next)) continue;
    found.add(next);
    queue.push(...(related.get(next) ?? []));
  }
  found.delete(id);
  return found;
}

export type UsageTotals = ReturnType<typeof summarize>;
export function summarize(entries: Usage[]) {
  let cost = 0, unknown = 0, input = 0, output = 0, read = 0, write = 0;
  let tokens = 0, missing = 0, reasoning = 0;
  for (const entry of entries) {
    if (entry.cost_known && Number.isFinite(entry.cost)) cost += entry.cost;
    else unknown++;
    // Providers may count reasoning in output. Never add it a second time.
    tokens += entry.total && entry.total > 0
      ? entry.total : entry.input + entry.output + entry.cache_read + entry.cache_write;
    if (entry.tokens_missing) missing++;
    reasoning += entry.reasoning ?? 0;
    input += entry.input;
    output += entry.output;
    read += entry.cache_read;
    write += entry.cache_write;
  }
  return { cost, unknown, input, output, read, write, tokens, missing, reasoning, count: entries.length };
}
export type UsageGroup = "attempt_id" | "project_id" | "worker_id" | "provider" | "model" | "session_id" | "task_id";
export function usageBy(entries: Usage[], by: UsageGroup) {
  const grouped = new Map<string, Usage[]>();
  for (const entry of entries) {
    const items = grouped.get(entry[by]) ?? [];
    items.push(entry);
    grouped.set(entry[by], items);
  }
  return [...grouped.entries()]
    .map(([key, list]) => ({
      key, ...summarize(list),
      attempt: by === "attempt_id" && key ? list.find(entry => (entry.attempt_number ?? 0) > 0) : undefined,
    }))
    .sort((a, b) => b.cost - a.cost || b.tokens - a.tokens);
}
export const day = 86_400_000;
export type Period = "today" | "week" | "month" | "all";
export function periodStart(period: Period, now: number) {
  const date = new Date(now);
  const today = Math.floor(now / day) * day;
  if (period === "today") return today;
  if (period === "week") return today - 6 * day;
  if (period === "month") return Date.UTC(date.getUTCFullYear(), date.getUTCMonth(), 1);
  return 0;
}
export function usageSince(usage: Usage[], period: Period, now: number) {
  const start = periodStart(period, now);
  return usage.filter(u => Date.parse(u.created_at) >= start);
}

// Open-ended current bucket, anchored to local wall time for display. Aggregations use
// elapsed hours to keep 24 distinct samples across daylight-saving time transitions.
export function activity(tasks: Task[], now: number, weekly: boolean) {
  const step = weekly ? day : day / 24;
  const count = weekly ? 7 : 24;
  const last = new Date(now);
  if (weekly) last.setHours(0, 0, 0, 0);
  else last.setMinutes(0, 0, 0);
  const buckets = Array.from({ length: count }, (_, i) => {
    const start = new Date(last);
    if (weekly) start.setDate(last.getDate() - (count - 1 - i));
    else start.setTime(last.valueOf() - step * (count - 1 - i));
    return { time: start.valueOf(), created: 0, completed: 0, failed: 0 };
  });
  for (const t of tasks) {
    const started = Date.parse(t.created_at);
    const created = buckets.findLast(b => b.time <= started);
    if (created && started <= now) created.created++;
    if (t.status !== "completed" && t.status !== "failed") continue;
    const ended = Date.parse(t.finished_at);
    const bucket = buckets.findLast(b => b.time <= ended);
    if (bucket && ended <= now) bucket[t.status]++;
  }
  return buckets;
}

// Advisory display only. The hub additionally checks identity, leases, tools and capacity.
export function hasOMPWorker(items: Worker[], project?: Project) {
  const absolute = project && (/^(?:\/|[A-Za-z]:[\\/]|\\\\)/.test(project.path));
  return items.some(w => {
    if (w.status !== "online" || !w.omp_version) return false;
    if (!project) return true;
    if (w.projects?.length && !w.projects.includes(project.id)) return false;
    return w.host ? !absolute || !!project.paths?.[w.id] : !!absolute;
  });
}

export function scopeByProject(data: Snapshot, project: string): Snapshot {
  if (!project) return data;
  const applies = (item: { project_id: string }) => item.project_id === project;
  const tasks = data.tasks.filter(applies);
  const ids = new Set(tasks.map(t => t.id));
  const related = (item: { task_id: string }) => ids.has(item.task_id);
  const workers = data.workers.filter(w => !w.projects?.length || w.projects.includes(project));
  const workerIds = new Set(workers.map(w => w.id));
  return {
    ...data, tasks, workers,
    models: data.models.filter(m => !m.worker_id || workerIds.has(m.worker_id)),
    sessions: data.sessions.filter(applies),
    agents: data.agents.filter(related),
    approvals: data.approvals.filter(related),
    pulls: data.pulls.filter(related),
    schedules: data.schedules.filter(applies),
    logs: data.logs.filter(related),
    usage: data.usage.filter(applies),
  };
}

// Exclude unchanged fields from PATCH. The snapshot can contain masked values.
export function changes<T extends object>(before: T, draft: Partial<T>): Partial<T> {
  const result: Partial<T> = {};
  for (const key of Object.keys(draft) as (keyof T)[]) {
    if (JSON.stringify(before[key]) !== JSON.stringify(draft[key])) result[key] = draft[key];
  }
  return result;
}

export function hasRedaction(text: string) {
  return text.includes("[redacted]");
}

export function attemptActive(item: Attempt) {
  return item.state === "queued" || item.state === "running";
}

// The hub returns oldest first. Repeated steps from other agents may be interleaved.
export function attemptHistory(items: Attempt[], taskId: string) {
  const preceding = new Map<string, Attempt>();
  const rows = items.filter(item => item.task_id === taskId).map(item => {
    const previous = item.agent_id && preceding.get(item.agent_id);
    preceding.set(item.agent_id, item);
    const retryReason = item.attempt_number > 1 && previous && previous.attempt_number === item.attempt_number - 1
      ? previous.error : "";
    return { item, retryReason };
  });
  // Keep live stages in view, then show the latest results first.
  return rows.reverse().sort((a, b) => Number(attemptActive(b.item)) - Number(attemptActive(a.item)));
}
