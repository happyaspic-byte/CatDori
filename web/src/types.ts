// Payloads are snapshots of the hub's state. All times use RFC 3339, or "" if absent.
export type Language = "ko" | "en";
export type Theme = "light" | "dark";
export type User = { name: string; role: "admin" | "operator" | "viewer" };

export type Project = {
  id: string;
  name: string;
  path: string;
  paths: Record<string, string>;
  repo: string;
  base: string;
  test: string[];
  worktree: boolean;
  auto_pr: boolean;
  auto_merge: boolean;
  required_checks: string[];
  allowed_models?: string[];
  persistent?: boolean;
  auto_approve?: boolean;
  created_at: string;
};

export type Lesson = {
  id: string;
  project_id: string;
  task_id: string;
  agent_id: string;
  role: string;
  kind: string;
  class: string;
  reason: string;
  occurrence: number;
  created_at: string;
  resolved_at: string;
  resolution: string;
};

export const taskStates = [
  "queued", "running", "paused", "waiting", "blocked", "review", "completed", "failed", "canceled",
] as const;
export const taskKinds = [
  "question", "edit", "development", "refactor", "analysis", "migration", "performance",
  "test", "review", "autonomous",
] as const;
export const thinkingLevels = ["auto", "off", "minimal", "low", "medium", "high", "xhigh", "max", "persistent"] as const;
export const roles = [
  "lead", "architect", "planner", "researcher", "backend", "frontend", "worker", "reviewer",
  "tester", "documentation",
] as const;

export type TaskState = (typeof taskStates)[number];
export type ReviewPlan = { parts: number; bytes: number; digest: string };
export type ReviewPart = ReviewPlan & { number: number };
export type Task = {
  id: string;
  project_id: string;
  title: string;
  prompt: string;
  kind: string;
  workflow: string;
  model: string;
  thinking: string;
  priority: number;
  status: TaskState;
  reason: string;
  progress: number;
  worker_id: string;
  agent_count: number;
  heavy: boolean;
  estimate_usd: number;
  disk_mb: number;
  memory_mb: number;
  attempts: number;
  max_retries: number;
  dependencies: string[];
  created_at: string;
  updated_at: string;
  finished_at: string;
  archived_at?: string;
  commit: string;
  branch: string;
  review_progress?: ReviewPlan & { approved: number; complete: boolean };
  result: string;
  cost: number;
  cost_known: boolean;
  source: string;
};

export type TestReceipt = {
  sha: string;
  passed: boolean;
  exit_code: number;
  duration_ms: number;
  output_sha256: string;
  command_sha256: string;
};
export type Attempt = {
  id: string;
  task_id: string;
  attempt_number: number;
  agent_id: string;
  session_id: string;
  worker_id: string;
  role: string;
  mode: string;
  model: string;
  workflow: string;
  state: "queued" | "running" | "succeeded" | "failed" | "lost" | "canceled";
  stage: string;
  started_at: string;
  heartbeat: string;
  last_progress: string;
  finished_at: string;
  error: string;
  sha: string;
  cursor: number;
  misses: number;
  review_part?: ReviewPart;
  test?: TestReceipt;
};

export type Session = {
  review_part?: ReviewPart;
  id: string;
  task_id: string;
  project_id: string;
  worker_id: string;
  role: string;
  status: string;
  model: string;
  thinking: string;
  context_percent: number;
  limit: string;
  resets_at: number;
  tokens: number;
  cost: number;
  cost_known: boolean;
  updated_at: string;
};
export type Message = {
  id: string;
  session_id: string;
  kind: "user" | "assistant" | "system" | "tool";
  text: string;
  created_at: string;
};

export type Agent = {
  id: string;
  task_id: string;
  session_id: string;
  worker_id: string;
  role: string;
  stage: number;
  instruction: string;
  read_only: boolean;
  failover?: string[];
  status: string;
  progress: number;
  model: string;
  thinking: string;
  workflow: string;
  evidence: string[];
  updated_at: string;
};

export type Worker = {
  id: string;
  name: string;
  host: string;
  root: string;
  status: "online" | "offline" | "draining" | "unknown";
  cpu: number;
  cpus: number;
  memory_mb: number;
  available_mb: number;
  disk_mb: number;
  free_mb: number;
  slots: number;
  active: number;
  weight: number;
  omp_version: string;
  tools: string[];
  projects: string[];
  error: string;
  updated_at: string;
};

export type Model = {
  id: string;
  provider: string;
  name: string;
  thinking: boolean;
  thinking_levels?: string[];
  roles?: string[];
  context_window?: number;
  input_usd?: number;
  output_usd?: number;
  default?: boolean;
  worker_id: string;
};
export type Workflow = {
  id: string;
  available: boolean;
  description: string;
  tools: string[];
};
export type Approval = {
  id: string;
  task_id: string;
  session_id: string;
  kind: string;
  question: string;
  options: string[];
  status: "pending" | "approved" | "rejected" | "expired";
  answer: string;
  created_at: string;
};
export type Pull = {
  id: string;
  task_id: string;
  repo: string;
  number: number;
  url: string;
  title: string;
  state: string;
  sha: string;
  base: string;
  branch: string;
  base_sha: string;
  merge_sha?: string;
  draft: boolean;
  checks: { name: string; source: string; state: string }[];
  ci: string;
  review: string;
  mergeable: boolean;
  merged: boolean;
  updated_at: string;
};
export type Issue = { number: number; title: string; body: string; url: string; state: string };
export type Schedule = {
  id: string;
  name: string;
  project_id: string;
  prompt: string;
  cron: string;
  enabled: boolean;
  next_at: string;
  last_at: string;
};
export type Log = {
  id: string;
  level: "info" | "warn" | "error";
  event: string;
  message: string;
  task_id: string;
  created_at: string;
};
export type Usage = {
  id: string;
  task_id: string;
  session_id: string;
  project_id: string;
  worker_id: string;
  model: string;
  provider: string;
  input: number;
  output: number;
  total?: number;
  reasoning?: number;
  tokens_missing?: boolean;
  attempt_id: string;
  attempt_number?: number;
  cache_read: number;
  cache_write: number;
  cost: number;
  cost_known: boolean;
  created_at: string;
};
export type Policy = { model: string; thinking: string; failover: string[] };
export type Settings = {
  daily_budget: number;
  monthly_budget: number;
  max_agents: number;
  approval_mode: string;
  timeout_sec: number;
  superkit: boolean;
  roles: Record<string, Policy>;
  integrations: string[];
};
export type Snapshot = {
  active_attempts?: number;
  user: User;
  users?: User[];
  version: string;
  restore_pending: boolean;
  started_at: string;
  projects: Project[];
  tasks: Task[];
  sessions: Session[];
  agents: Agent[];
  workers: Worker[];
  models: Model[];
  workflows: Workflow[];
  approvals: Approval[];
  pulls: Pull[];
  schedules: Schedule[];
  logs: Log[];
  usage: Usage[];
  settings: Settings;
};
