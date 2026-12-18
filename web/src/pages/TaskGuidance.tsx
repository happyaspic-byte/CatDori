import { ArrowRight, Layers } from "lucide-react";
import { useDashboard } from "../context.ts";
import { link } from "../domain.ts";
import type { Page } from "../domain.ts";
import { useLocale } from "../locale.tsx";
import type { Agent, ReviewPart, ReviewPlan, Task } from "../types.ts";

type Translate = ReturnType<typeof useLocale>["t"];

// The retry endpoint queues every incomplete step. Only promise a review-only
// retry when the whole plan is visible and its writer has already committed.
export function reviewOnlyRetry(task: Task, agents: Agent[]) {
  if (task.status !== "failed" || !/^[0-9a-f]{40}$/.test(task.commit) || task.review_progress?.complete ||
      agents.length !== task.agent_count) return false;
  const pending = agents.filter(a => a.status !== "completed");
  const [reviewer] = pending;
  return pending.length === 1 && reviewer.status === "failed" && reviewer.role === "reviewer" && reviewer.read_only &&
    agents.some(a => a.status === "completed" && a.read_only === false && a.stage < reviewer.stage);
}

function validPlan(plan: ReviewPlan) {
  return Number.isSafeInteger(plan.parts) && plan.parts >= 2 && plan.parts <= 128 &&
    Number.isSafeInteger(plan.bytes) && plan.bytes > 0 && plan.bytes <= 8 * 1024 * 1024 && /^[a-f0-9]{64}$/.test(plan.digest);
}

export function reviewPartLabel(part: ReviewPart | undefined, t: Translate) {
  if (!part || !validPlan(part) || !Number.isInteger(part.number) || part.number < 1 || part.number > part.parts + 1) return "";
  if (part.number === part.parts + 1) return t("종합 리뷰", "Final review");
  return t("부분 리뷰", "Review part") + " " + part.number + "/" + part.parts;
}

function ReviewProgress({ task }: { task: Task }) {
  const { t, num } = useLocale();
  const plan = task.review_progress;
  if (!plan || !validPlan(plan) || !Number.isInteger(plan.approved) || plan.approved < 0 || plan.approved > plan.parts) return null;
  const { approved, parts, bytes } = plan;
  const count = approved + "/" + parts;
  const size = bytes < 1024 * 1024 ? num(bytes / 1024) + " KiB" : num(bytes / (1024 * 1024)) + " MiB";
  const done = approved === parts && plan.complete === true;
  const stopped = task.status === "failed" || task.status === "canceled";
  return <div className="between wrap" role="status">
    <div className="row wrap">
      <strong className="inline"><Layers size={15} />{t("분할 리뷰", "Review by part")}</strong>
      <span>{t(count + "개 승인", count + " approved")}</span>
      <small>{size}</small>
    </div>
    {approved === parts && <span className={"badge " + (done ? "green" : "amber")}>
      {done ? t("종합 리뷰 완료", "Final review complete") : stopped
        ? t("종합 리뷰 미완료", "Final review incomplete") : t("종합 리뷰 대기", "Final review pending")}
    </span>}
  </div>;
}

type Guidance = [message: string, page?: Page, id?: string];

function guidance(task: Task, reviewOnly: boolean, t: Translate): Guidance {
  const reason = task.reason;
  switch (reason) {
    case "waiting for an online worker":
      return [t("온라인 워커가 없습니다. 워커 연결 상태를 확인하세요.", "No worker is online. Check worker connections."), "workers"];
    case "waiting for the original worker":
      return [t("원래 워커가 다시 연결되어야 작업을 이어갈 수 있습니다.",
        "Reconnect the original worker to continue this task."), "workers", task.worker_id];
    case "waiting for the original worker to support split reviews":
      return [t("분할 리뷰를 이어가려면 원래 워커를 1.2.0 이상으로 업데이트하세요.",
        "Update the original worker to 1.2.0 or later to continue the split review."), "workers", task.worker_id];
    case "waiting for a worker with project access":
      return [t("워커에서 이 프로젝트에 접근할 수 없습니다. 프로젝트 경로와 워커 권한을 확인하세요.",
        "Check the project path and worker permissions. No available worker has project access."), "projects", task.project_id];
    case "waiting for OMP on a worker":
      return [t("워커에 OMP가 설치되어 있고 실행 가능한지 확인하세요.", "Check that OMP is installed and available on the worker."), "workers"];
    case "waiting for a worker with the selected models":
      return [t("선택한 모델을 지원하는 워커가 없습니다. 워커별 모델 목록을 확인하세요.",
        "No available worker supports the selected models. Check the model list for each worker."), "models"];
    case "waiting for an online worker with an allowed project model":
      return [t("이 프로젝트에서 허용한 모델을 사용할 수 있는 워커가 없습니다. 워커의 모델 목록을 확인하세요. 사용 가능해지면 자동으로 시작합니다.",
        "Waiting for a worker with an allowed project model. Check its model list. The task starts automatically when eligible."), "models"];
    case "waiting for a worker with the required workflow tools":
      return [t("워커에 필요한 도구가 없습니다. 워크플로의 필수 도구를 확인하세요.",
        "The worker is missing tools. Check the workflow requirements."), "workflows"];
    case "waiting for a free worker slot":
      return [t("이 작업을 실행할 수 있는 워커의 슬롯이 모두 사용 중입니다. 슬롯이 비면 자동으로 시작합니다.",
        "All eligible worker slots are busy. The task starts automatically when a slot opens."), "workers"];
    case "waiting for worker resources":
      return [t("워커에 여유 리소스가 부족합니다. CPU, 메모리, 디스크 사용량을 확인하세요.",
        "Worker resources are limited. Check CPU, memory and disk usage."), "workers"];
    case "waiting for an eligible worker, selected model, OMP capabilities or capacity":
      return [t("작업을 실행할 수 있는 워커가 없습니다. 슬롯, 모델, OMP 설정을 확인하세요.",
        "No worker is available for this task. Check slots, models and OMP settings."), "workers"];
    case "budget limit or active cost reservations":
      return [t("예산 한도와 실행 중인 작업의 예약 비용을 확인하세요.",
        "Check the budget limit and cost reservations for active tasks."), "usage"];
    case "review diff exceeds 96 KiB; split the task or review manually":
    case "encoded diff exceeds 96 KiB; split the task or review manually":
    case "review diff exceeds 96 KiB; upgrade the hub and worker to review in parts":
      return [t("이전 버전의 리뷰 한도(96 KiB)를 초과했습니다. 허브와 원래 워커를 1.2.0 이상으로 업데이트하세요.",
        "The change exceeds the old 96 KiB review limit. Update the hub and original worker to 1.2.0 or later.") +
        (reviewOnly ? t(" ‘리뷰 재시도’를 누르면 기존 커밋을 그대로 검토합니다.",
          " Choose Retry review to review the existing commit without rerunning the author.") : ""), "workers", task.worker_id];
    case "review diff exceeds 8 MiB; split the task or review manually":
    case "review requires more than 128 parts; split the task or review manually":
      return [t("자동 리뷰 한도(8 MiB 또는 128개 부분)를 초과했습니다. 작업을 더 작게 나누거나 직접 검토하세요.",
        "The change exceeds the automated review limit of 8 MiB or 128 parts. Split the task or review manually.")];
    case "review line exceeds the 96 KiB part budget; split the task or review manually":
    case "review part exceeds 96 KiB; split the task or review manually":
      return [t("96 KiB 이내로 나눌 수 없는 변경이 있습니다. 긴 줄을 나누거나 직접 검토하세요.",
        "A change cannot fit into a 96 KiB part. Split long lines or review manually.")];
    case "empty change set requires manual review":
      return [t("검토할 변경이 없습니다. 커밋 내용을 직접 확인하세요.", "The change set is empty. Inspect the commit manually.")];
    case "binary or non-UTF-8 changes require manual review":
      return [t("바이너리 또는 UTF-8이 아닌 변경이 있어 직접 검토해야 합니다.",
        "Binary or non-UTF-8 changes require manual review.")];
    case "unrecognized Git patch requires manual review":
    case "unrecognized hunk requires manual review":
    case "redaction spans a review boundary; split the task or review manually":
      return [t("변경 내용을 안전하게 나눌 수 없습니다. 작업을 분리하거나 직접 검토하세요.",
        "These changes cannot be split safely. Split the task or review manually.")];
    case "independent review does not cover this commit":
      return [t("현재 커밋의 독립 리뷰를 확인할 수 없습니다. 작성 세션과 리뷰 세션을 확인하세요.",
        "The independent review could not be verified for this commit. Check the author and review sessions."), "sessions"];
    case "review plan changed; inspect the original worktree before retrying":
      return [t("리뷰 대상이 달라졌습니다. 재시도 전에 원래 워커에서 워크트리와 커밋을 확인하세요.",
        "The review plan changed. Check the original worktree and commit before retrying."), "workers", task.worker_id];
    case "independent reviewer did not approve this commit; inspect review transcript":
    case "independent reviewer did not approve this workspace task; inspect the review transcript":
      return [t("독립 리뷰를 통과하지 못했습니다. 리뷰 세션에서 사유를 확인하세요.",
        "The independent reviewer did not approve this change. Check the review session."), "sessions"];
  }
  const part = /^independent reviewer did not approve review part (\d+\/\d+); inspect review transcript$/.exec(reason);
  if (part) return [t("부분 리뷰 " + part[1] + "에서 승인을 받지 못했습니다. 리뷰 세션에서 사유를 확인하세요.",
    "Review part " + part[1] + " was not approved. Check the review session."), "sessions"];
  const prerequisite = task.dependencies?.find(id => reason === "dependency " + id + " is not complete");
  if (prerequisite) return [t("선행 작업이 완료되어야 시작할 수 있습니다.", "A prerequisite must finish first."), "tasks", prerequisite];
  return [reason];
}

export function TaskGuidance({ task, reviewOnly }: { task: Task; reviewOnly: boolean }) {
  const { t, term } = useLocale();
  const { all, tasks, workers, canRun } = useDashboard();
  const active = all.active_attempts;
  const limit = all.settings.max_agents;
  const atLimit = task.status === "queued" && !task.reason && !all.restore_pending &&
    active !== undefined && limit > 0 && active >= limit &&
    !task.dependencies?.some(id => tasks.get(id)?.status !== "completed");
  const [message, page, id]: Guidance = atLimit
    ? [t(`허브 전체 실행 한도(${active}/${limit})에 도달했습니다. 설정에서 최대 에이전트 수를 확인하세요.`,
      `The hub has reached its concurrency limit (${active}/${limit}). Check Maximum agents in Settings.`), "settings"]
    : guidance(task, reviewOnly && canRun && !task.archived_at, t);
  const target = page === "workers" && id && !workers.has(id) ? "" : id;
  return <>
    <ReviewProgress task={task} />
    {message && <div className={"notice wrap" + (task.status === "failed" ? " warn" : "")}>
      <span>{message}</span>
      {page && <a className="text-button" href={link(page, target, page === "sessions" ? { task: task.id } : undefined)}>
        {page === "tasks" ? t("선행 작업", "Prerequisite") : term(page)} <ArrowRight size={14} />
      </a>}
    </div>}
  </>;
}
