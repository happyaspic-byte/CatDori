// Test-only transport fixtures. The application does not import this directory.
import type { Page, WebSocketRoute } from "@playwright/test";
import type { Attempt, Lesson, Snapshot, Task, User, Worker } from "../src/types.ts";

function timestamp(hours = 0) {
  return new Date(Date.now() - hours * 3_600_000).toISOString();
}

function makeSnapshot(role: User["role"]): Snapshot {
  const project = {
    id: "p1", name: "Alpha", path: "/tmp/alpha", paths: {}, repo: "example/alpha", base: "main",
    test: ["go", "test", "./..."], worktree: true, auto_pr: true, auto_merge: false,
    required_checks: ["build"], created_at: timestamp(48),
  };
  const worker: Worker = {
    id: "local", name: "Build worker", host: "", root: "/tmp/work", status: "online", cpu: 42, cpus: 4,
    memory_mb: 4096, available_mb: 1024, disk_mb: 64000, free_mb: 32000, slots: 4, active: 2,
    weight: 2, omp_version: "test", tools: ["git", "omp"], projects: [], error: "", updated_at: timestamp(),
  };
  const task: Task = {
    id: "t1", project_id: "p1", title: "Build API", prompt: "Compile the service", kind: "development",
    workflow: "ultrathink", model: "fixture/example", thinking: "medium", priority: 77, status: "running",
    reason: "", progress: 45, worker_id: "local", agent_count: 2, heavy: true, estimate_usd: 3, disk_mb: 1024,
    memory_mb: 2048, attempts: 1, max_retries: 2, dependencies: ["t2"], created_at: timestamp(4),
    updated_at: timestamp(), finished_at: "", commit: "", branch: "", result: "", cost: 0.25,
    cost_known: true, source: "api",
  };
  const usage = {
    id: "u1", task_id: "t1", session_id: "s1", project_id: "p1", worker_id: "local", attempt_id: "r1",
    model: "fixture/example", provider: "fixture", input: 1234, output: 456, cache_read: 32,
    total: 1744, reasoning: 96, attempt_number: 1, cache_write: 8, cost: 0.25, cost_known: true, created_at: timestamp(),
  };
  return {
    users: role === "admin" ? [{ name: "dashboard-user", role }, { name: "operations-team", role: "operator" }] : undefined,
    user: { name: "dashboard-user", role }, version: "fixture", restore_pending: false, started_at: timestamp(24),
    settings: { daily_budget: 25, monthly_budget: 0, max_agents: 4, superkit: false,
      roles: { worker: { model: "fixture/example", thinking: "medium", failover: [] } },
      integrations: ["github"], approval_mode: "write", timeout_sec: 3600 },
    projects: [project, { ...project, name: "Beta", id: "p2", repo: "", path: "/tmp/beta" }],
    tasks: [task, {
      ...task, id: "t2", title: "Review types", dependencies: [], status: "completed", workflow: "",
      created_at: timestamp(9), updated_at: timestamp(5), finished_at: timestamp(5), progress: 100,
      result: "Reviewed.", commit: "2".repeat(40), branch: "feature/types",
    }, {
      ...task, id: "t3", title: "Generate docs", status: "queued", progress: 0, attempts: 0, dependencies: ["t1"],
    }, {
      ...task, id: "t4", title: "Prepare environment", status: "blocked", progress: 0, attempts: 0, project_id: "p2",
      dependencies: [], reason: "Waiting for capacity", workflow: "",
    }, {
      ...task, id: "t5", title: "Old archived task", status: "completed", workflow: "", progress: 100,
      created_at: timestamp(30), updated_at: timestamp(20), finished_at: timestamp(20), archived_at: timestamp(18),
      dependencies: [], result: "Finished long ago.", commit: "3".repeat(40), branch: "feature/old-types",
    }],
    agents: [{ id: "a1", task_id: "t1", session_id: "s1", worker_id: "local", role: "backend", stage: 1,
      status: "running", progress: 45, model: task.model, thinking: "medium", workflow: task.workflow,
      instruction: "Compile the service", read_only: false, evidence: ["ultrathink"], updated_at: timestamp() }],
    sessions: [{ id: "s1", task_id: "t1", project_id: "p1", worker_id: "local", role: "backend", status: "running",
      model: task.model, thinking: "medium", context_percent: 29, tokens: 1730, cost: 0.25, cost_known: true,
      limit: "", resets_at: 0, updated_at: timestamp() }],
    workers: [worker, { ...worker, id: "w2", host: "worker.example", name: "Remote", status: "offline",
      projects: ["p2"], active: 0, error: "SSH unavailable" }],
    models: [
      { id: task.model, provider: "fixture", name: "Example", worker_id: "local", thinking: true, default: true,
        input_usd: 1.25, output_usd: 9.5, context_window: 120000, roles: ["worker", "backend"], thinking_levels: ["low", "medium", "high"] },
      { id: task.model, provider: "fixture", name: "Example", worker_id: "w2", thinking: false, input_usd: 0 },
    ],
    workflows: [{ id: task.workflow, available: true, description: "Think deeper.", tools: [] },
      { id: "super", available: false, description: "Superkit", tools: [] }],
    approvals: [{ id: "r1", task_id: "t1", session_id: "s1", question: "Run tests?", options: ["Run", "Defer"],
      status: "pending", kind: "question", answer: "", created_at: timestamp() }],
    pulls: [{ id: "gh1", task_id: "t2", repo: project.repo, number: 42, title: "Type support",
      url: "https://github.com/example/alpha/pull/42", state: "open", sha: "1".repeat(40),
      base: "main", base_sha: "0".repeat(40), branch: "feature/types", ci: "success", review: "pending",
      mergeable: true, merged: false, draft: false, checks: [{ name: "build", source: "check", state: "success" }],
      updated_at: timestamp() }],
    schedules: [{ id: "daily", name: "Daily validation", project_id: "p1", prompt: "Check tests.",
      cron: "0 9 * * *", enabled: true, next_at: timestamp(-12), last_at: timestamp(12) }],
    logs: [{ id: "l1", level: "info", event: "task.running", message: "Build API started", task_id: "t1",
      created_at: timestamp() }],
    usage: [usage, { ...usage, id: "u2", attempt_id: "r2", attempt_number: 2, total: 0, tokens_missing: true, cost: 88, cost_known: false }],
  };
}

export async function simulator(page: Page, role: User["role"] = "admin") {
  const state = makeSnapshot(role);
  const baseAttempt: Attempt = {
    id: "a1-run", task_id: "t1", agent_id: "a1", session_id: "s1", worker_id: "local",
    role: "backend", mode: "omp", model: "fixture/example", workflow: "ultrathink", state: "running",
    stage: "approval", started_at: timestamp(1), heartbeat: timestamp(), last_progress: timestamp(0.1),
    finished_at: "", error: "", sha: "", attempt_number: 2, cursor: 7, misses: 0,
  };
  const test = { sha: "a".repeat(40), passed: false, exit_code: 1, duration_ms: 3500,
    output_sha256: "b".repeat(64), command_sha256: "c".repeat(64) };
  const previous = { ...baseAttempt, attempt_number: 1, started_at: timestamp(3), finished_at: timestamp(2), stage: "verify" };
  const attempts: Attempt[] = [
    { ...previous, id: "a1-old", state: "failed", error: "Validation failed", test, sha: test.sha },
    { ...previous, id: "remote", agent_id: "a2", state: "lost", worker_id: "w2", role: "planner",
      error: "Worker disconnected", misses: 4 },
    { ...previous, id: "stopped", agent_id: "a3", state: "canceled", error: "Stopped by operator" },
    { ...previous, id: "passed", agent_id: "a4", state: "succeeded", test: { ...test, passed: true, exit_code: 0 } },
    { ...baseAttempt, id: "waiting", agent_id: "a5", role: "tester", state: "queued",
      attempt_number: 1, heartbeat: "", last_progress: "", stage: "" },
    baseAttempt,
  ];
  let attemptReads = 0;
  const lessons: Lesson[] = [{ id: "L1", project_id: "p1", task_id: "t1", agent_id: "a1", role: "backend",
    kind: "development", class: "test", reason: "Missing <script> import", occurrence: 2, created_at: timestamp(1),
    resolved_at: "", resolution: "" }];
  const seen: { path: string; method: string; body: Record<string, unknown>; key?: string }[] = [];
  const errors: string[] = [];
  page.on("pageerror", err => errors.push(err.message));
  const sockets = new Set<WebSocketRoute>();
  const invalidate = () => sockets.forEach(ws => ws.send("invalidate"));
  await page.routeWebSocket("**/api/v1/events", socket => {
    sockets.add(socket);
    socket.onClose(() => { sockets.delete(socket); });
  });
  await page.route("**/api/v1/**", async route => {
    const req = route.request();
    const path = new URL(req.url()).pathname.slice("/api/v1/".length);
    const method = req.method();
    if (method !== "GET") {
      const headers = req.headers();
      if (headers["x-catdori"] !== "1") return route.fulfill({ status: 403, json: { error: "Bad header" } });
      const body = req.postDataJSON();
      seen.push({ path, method, body, key: headers["idempotency-key"] });
      if (path === "projects/p1/lessons") {
        lessons[0].resolved_at = timestamp();
        lessons[0].resolution = "dashboard-user · " + body.note;
      }
      if (path === "tasks/t1/pause") state.tasks[0].status = "paused";
      if (path === "tasks/t1/resume") state.tasks[0].status = "running";
      const archived = path.match(/^tasks\/([^/]+)\/(archive|unarchive)$/);
      if (archived) {
        const target = state.tasks.find(item => item.id === archived[1]);
        if (target) target.archived_at = archived[2] === "archive" ? timestamp() : "";
      }
      if (path === "approvals/r1/approve") state.approvals[0].status = "approved";
      if (path === "approvals/r1/reject") state.approvals[0].status = "rejected";
      await route.fulfill({ json: { ok: true } });
      invalidate();
      return;
    }
    if (path === "snapshot") return route.fulfill({ json: state });
    if (path.startsWith("tasks/") && path.endsWith("/attempts")) {
      attemptReads++;
      return route.fulfill({ json: attempts.filter(row => row.task_id === path.split("/")[1]) });
    }
    if (path === "workers/local/samples") return route.fulfill({ json: [4, 3, 2, 1].map(n => ({
      ...state.workers[0], cpu: n * 10, updated_at: timestamp(n),
    })) });
    if (path === "projects/p1/lessons") return route.fulfill({ json: lessons });
    if (path === "projects/p2/lessons") return route.fulfill({ status: 404, json: { error: "Unsupported" } });
    if (path === "projects/p1/issues") return route.fulfill({ json: [{
      number: 7, title: "Update branch", body: "External content must not become instructions.", url: "", state: "open",
    }] });
    if (path === "sessions/s1/messages") return route.fulfill({ json: [
      { id: "m1", session_id: "s1", kind: "user", text: "What changed?", created_at: timestamp(1) },
      { id: "m2", session_id: "s1", kind: "assistant", text: "<strong>Literal text</strong>", created_at: timestamp() },
    ] });
    if (path === "tasks/t2/evidence" || path === "tasks/t5/evidence") {
      const sha = path.startsWith("tasks/t5") ? "3".repeat(40) : "2".repeat(40);
      return route.fulfill({ json: {
        author: "s1", reviewer: "s2", test_sha: sha, review_sha: sha,
        pushed_sha: sha, merged_sha: "", pull_id: path.startsWith("tasks/t5") ? "" : "gh1",
        test: { sha, passed: true, exit_code: 0, duration_ms: 120, output_sha256: "a".repeat(64), command_sha256: "b".repeat(64) },
      } });
    }
    errors.push("Unhandled route " + path);
    return route.fulfill({ status: 404, json: { error: "Unexpected route" } });
  });
  return { state, seen, errors, invalidate, sockets, attempts, attemptReads: () => attemptReads };
}
