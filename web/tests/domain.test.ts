import { strict as assert } from "node:assert";
import { test } from "node:test";
import {
  actionsFor, activity, archiveFilters, attemptActive, attemptHistory, changes, day, dependenciesOf, divPct, filterArchived, gitURL, hasOMPWorker, hasRedaction, link, matches, periodStart,
  route, scopeByProject, summarize, usageBy, usageSince, workerStats,
} from "../src/domain.ts";
import { HubError, resource, validate } from "../src/api.ts";
import type { Attempt, Project, Snapshot, Task, Usage, Worker } from "../src/types.ts";

test("route helpers preserve Korean keys, nested model ids and filter parameters", () => {
  const id = "공급자/model?#1";
  const parsed = route(link("models", id, { q: "작업 1" }));
  assert.equal(parsed.page, "models");
  assert.equal(parsed.id, id);
  assert.equal(parsed.query.get("q"), "작업 1");
  assert.equal(route("#/unknown").page, "overview");
  assert.equal(route("#/tasks/%no").id, "");
});

test("all search terms must match, independent of order and case", () => {
  assert.ok(matches("서버   sh", "SSH", "서버"));
  assert.ok(matches("", "test"));
  assert.equal(matches("CI tests", "ci", "message"), false);
});

test("only GitHub links are offered, resource ids keep the expected route structure", () => {
  assert.equal(gitURL("https://github.com/owner/repo/issues/1"), "https://github.com/owner/repo/issues/1");
  assert.equal(gitURL("https://example.org/"), undefined);
  assert.equal(gitURL("bad link"), undefined);
  assert.equal(resource("sessions", "session 1", "messages"), "sessions/session%201/messages");
  assert.throws(() => resource("tasks", "a/b"), HubError);
});

test("snapshot validation accepts nil Go slices and rejects unexpected roles and layouts", () => {
  const data = { user: { role: "admin" }, settings: {}, tasks: null, projects: [], sessions: [], agents: [],
    workers: [], models: [], workflows: [], approvals: [], pulls: [], schedules: [], logs: [], usage: [],
  } as unknown as Snapshot;
  assert.deepEqual(validate(data).tasks, []);
  assert.throws(() => validate({} as Snapshot), HubError);
  assert.throws(() => validate({ ...data, user: { name: "x", role: "other" } } as unknown as Snapshot), HubError);
  assert.throws(() => validate({ ...data, projects: undefined } as unknown as Snapshot), HubError);
});

test("PATCH omits masked and unchanged fields while preserving deliberate zero or empty values", () => {
  const base = { prompt: "[redacted]", priority: 45, dependencies: ["a"], model: "p/m" };
  assert.deepEqual(changes(base, { ...base, dependencies: ["a"], priority: 0, model: "" }), { priority: 0, model: "" });
  assert.deepEqual(changes(base, { dependencies: [] }), { dependencies: [] });
});

test("task action states track the hub", () => {
  assert.deepEqual(actionsFor("completed"), []);
  assert.deepEqual(actionsFor("failed"), ["retry"]);
  assert.deepEqual(actionsFor("running"), ["pause", "cancel"]);
  assert.deepEqual(actionsFor("waiting"), ["cancel"]);
  assert.deepEqual(actionsFor("paused"), ["resume", "cancel"]);
});

test("archive filters hide archived tasks by default and select them on demand", () => {
  const tasks = [{ id: "a" }, { id: "b", archived_at: "2026-01-01T00:00:00.000000000Z" }] as Task[];
  assert.deepEqual([...archiveFilters], ["hide", "all", "only"]);
  assert.deepEqual(filterArchived(tasks, "hide").map(task => task.id), ["a"]);
  assert.deepEqual(filterArchived(tasks, "all").map(task => task.id), ["a", "b"]);
  assert.deepEqual(filterArchived(tasks, "only").map(task => task.id), ["b"]);
  assert.equal(filterArchived(tasks, "all"), tasks);
});

test("dependency traversal identifies indirect prerequisites and descendants without looping", () => {
  const rows = [
    { id: "a", dependencies: [] }, { id: "b", dependencies: ["a"] },
    { id: "c", dependencies: ["a"] }, { id: "d", dependencies: ["b", "c"] },
    { id: "e", dependencies: ["e"] },
  ] as Task[];
  assert.deepEqual([...dependenciesOf(rows, "d", "up")].sort(), ["a", "b", "c"]);
  assert.deepEqual([...dependenciesOf(rows, "a", "down")].sort(), ["b", "c", "d"]);
  assert.deepEqual([...dependenciesOf(rows, "e", "down")], []);
});

test("worker utilization distinguishes missing capacity from an idle sample", () => {
  const row = { cpu: 0, status: "online", memory_mb: 200, available_mb: 50, disk_mb: 0, free_mb: 0 } as Worker;
  assert.deepEqual(workerStats(row), { cpu: 0, ram: 75, disk: null });
  assert.deepEqual(workerStats({ ...row, status: "offline" }), { cpu: null, ram: null, disk: null });
  assert.equal(divPct(45, 0), null);
  assert.equal(divPct(55, 50), 100);
  assert.equal(divPct(-1, 55), 0);
});

const now = Date.parse("2026-06-04T22:45:00Z");
const entry = {
  task_id: "task", created_at: "2026-06-04T00:00:00Z", model: "one", attempt_id: "first",
  cost_known: true, cost: 0.5, input: 1, output: 2, cache_read: 3, cache_write: 4,
} as Usage;
const usage = [
  entry,
  { ...entry, cost_known: false, cost: 999, model: "two", attempt_id: "retry" },
  { ...entry, created_at: "2026-05-31T23:59:59Z" },
];

test("unknown costs are excluded from known totals and remain visible in per-model, per-attempt counts", () => {
  assert.deepEqual(summarize(usage), { cost: 1, unknown: 1, count: 3, input: 3, output: 6, read: 9, write: 12, tokens: 30, reasoning: 0, missing: 0 });
  assert.deepEqual(usageBy(usage, "model").map(row => [row.key, row.cost, row.unknown]), [["one", 1, 0], ["two", 0, 1]]);
  assert.deepEqual(usageBy(usage, "attempt_id").map(row => [row.key, row.tokens]), [["first", 20], ["retry", 10]]);
});

test("daily and monthly windows are UTC and include their boundary", () => {
  assert.equal(periodStart("today", now), Date.parse("2026-06-04T00:00:00Z"));
  assert.equal(periodStart("week", now), Date.parse("2026-06-04T00:00:00Z") - 6 * day);
  assert.equal(usageSince(usage, "month", now).length, 2);
  assert.equal(usageSince(usage, "today", now).length, 2);
});

test("activity uses actual timestamps and excludes future and out-of-window records", () => {
  const iso = (timestamp: number) => new Date(timestamp).toISOString();
  const tasks = [
    { created_at: iso(now - day * 2), finished_at: iso(now - 1000), status: "completed" },
    { created_at: iso(now - 3000), finished_at: iso(now - 2000), status: "failed" },
    { created_at: iso(now + 1000), status: "running" },
  ] as Task[];
  const hourly = activity(tasks, now, false);
  assert.equal(hourly.length, 24);
  assert.equal(hourly.reduce((n, p) => n + p.created, 0), 1);
  assert.equal(hourly.at(-1)?.completed, 1);
  assert.equal(hourly.at(-1)?.failed, 1);
  const daily = activity(tasks, now, true);
  assert.equal(daily.length, 7);
  assert.equal(daily.reduce((n, p) => n + p.created, 0), 2);
});

test("filtering a project scopes its tasks, usage, approvals, worker and related logs", () => {
  const projects = [{ id: "p" }, { id: "q" }];
  const tasks = [{ project_id: "p", id: "t" }, { project_id: "q", id: "u" }];
  const refs = [{ task_id: "t" }, { task_id: "u" }];
  const data = { projects, tasks, agents: refs, sessions: tasks, usage: tasks, logs: refs, approvals: refs,
    pulls: refs, schedules: tasks, models: [{ worker_id: "x" }, { worker_id: "y" }],
    workers: [{ id: "x", projects: [] }, { id: "y", projects: ["q"] }],
  } as unknown as Snapshot;
  assert.equal(scopeByProject(data, ""), data);
  const filtered = scopeByProject(data, "p");
  assert.deepEqual(filtered.projects, projects);
  for (const items of [filtered.tasks, filtered.usage, filtered.approvals, filtered.workers, filtered.models, filtered.logs]) {
    assert.equal(items.length, 1);
  }
  assert.equal(data.tasks.length, 2);
});


test("the OMP advisory checks local paths, explicit SSH mappings and worker scopes", () => {
  const local = { id: "local", host: "", status: "online", omp_version: "test", projects: [] } as unknown as Worker;
  const ssh = { ...local, id: "remote", host: "builder" };
  const project = { id: "p", path: "/srv/app", paths: {} } as Project;
  assert.ok(hasOMPWorker([local], project));
  assert.equal(hasOMPWorker([ssh], project), false);
  assert.ok(hasOMPWorker([ssh], { ...project, paths: { remote: "app" } }));
  assert.ok(hasOMPWorker([ssh], { ...project, path: "app" }));
  assert.equal(hasOMPWorker([local], { ...project, path: "app" }), false);
  assert.equal(hasOMPWorker([{ ...local, projects: ["other"] }], project), false);
  assert.equal(hasOMPWorker([{ ...local, omp_version: "" }], project), false);
});

test("reported totals take precedence, reasoning is not double counted and retry attribution is per attempt", () => {
  const records = [
    { ...entry, total: 11, reasoning: 1, attempt_number: 1 },
    { ...entry, total: 0, reasoning: 2, attempt_number: 1 },
    { ...entry, attempt_id: "retry", attempt_number: 2, tokens_missing: true },
    { ...entry, attempt_id: "historical" },
  ];
  const sum = summarize(records);
  assert.deepEqual([sum.tokens, sum.reasoning, sum.missing], [41, 3, 1]);
  assert.deepEqual(usageBy(records, "attempt_id").map(row => [row.key, row.attempt?.attempt_number, row.tokens]),
    [["first", 1, 21], ["retry", 2, 10], ["historical", undefined, 10]]);
  assert.equal(usageBy(records, "task_id")[0].attempt, undefined);
});

test("execution history prioritizes live stages and links only consecutive retries from the same task and agent", () => {
  const items = [
    { task_id: "t", agent_id: "a1", id: "r1", attempt_number: 1, state: "failed", error: "tool unavailable" },
    { task_id: "t", agent_id: "a2", id: "r2", attempt_number: 1, state: "lost", error: "worker disconnected" },
    { task_id: "other", agent_id: "a1", id: "r3", attempt_number: 1, state: "failed", error: "unrelated" },
    { task_id: "t", agent_id: "a1", id: "r4", attempt_number: 2, state: "running" },
    { task_id: "t", agent_id: "a2", id: "r5", attempt_number: 3, state: "queued" },
    { task_id: "t", agent_id: "a3", id: "r6", attempt_number: 1, state: "succeeded" },
  ] as Attempt[];
  const history = attemptHistory(items, "t");
  assert.deepEqual(history.map(row => row.item.id), ["r5", "r4", "r6", "r2", "r1"]);
  assert.deepEqual(history.map(row => row.retryReason), ["", "tool unavailable", "", "", ""]);
  assert.equal(items[0].id, "r1");
  assert.deepEqual(history.filter(row => attemptActive(row.item)).map(row => row.item.state), ["queued", "running"]);
});

test("display masks are detected in partial prompts and individual command arguments", () => {
  assert.equal(hasRedaction("  Start [redacted] and continue\n"), true);
  assert.equal(["go", "test", "--key=[redacted]"].some(hasRedaction), true);
  assert.equal(hasRedaction("redacted records"), false);
});
