import { AxeBuilder } from "@axe-core/playwright";
import { expect, test } from "@playwright/test";
import type { Page } from "@playwright/test";
import { simulator } from "./simulator.ts";

const taskId = "b80dbc2e-90ff-45ff-b2ce-241de323bf42";
const plan = { parts: 3, bytes: 250 * 1024, digest: "b".repeat(64) };

async function reviewFixture(page: Page, id = taskId) {
  const model = await simulator(page);
  const { state, attempts } = model;
  const task = state.tasks[0];
  Object.assign(task, { id, status: "failed", commit: "a".repeat(40), branch: "catdori/" + id,
    reason: "review diff exceeds 96 KiB; split the task or review manually", result: "Writer finished." });
  state.approvals = [];
  Object.assign(state.agents[0], { task_id: id, status: "completed", progress: 100 });
  state.agents.push({ ...state.agents[0], id: "reader", session_id: "review", stage: 2, role: "reviewer",
    status: "failed", progress: 0, read_only: true });
  attempts.splice(0, attempts.length, { ...attempts[1], id: "part", agent_id: "reader", task_id: id,
    role: "reviewer", mode: "review", worker_id: "local", session_id: "review", state: "failed", error: task.reason });
  await page.route("**/api/v1/tasks/*/evidence", route => route.fulfill({ json: {
    author: "s1", reviewer: "", test_sha: "", review_sha: "", merged_sha: "", pushed_sha: "",
  } }));
  return { ...model, task };
}

async function openTask(page: Page, id = taskId, title = "Build API") {
  await page.goto("/#/tasks/" + encodeURIComponent(id));
  await expect(page.locator(".connection")).toHaveText("실시간");
  await expect(page.locator("h1")).toHaveText(title);
}

async function capture(page: Page, name: string) {
  if (!process.env.CATDORI_UI_CAPTURES) return;
  await page.evaluate(() => document.fonts.ready);
  await page.screenshot({ path: process.env.CATDORI_UI_CAPTURES + "/" + name + ".png", animations: "disabled" });
}

test("old size failures offer a deliberate review retry and a read-only inspect command for the preserved commit", async ({ page, context }) => {
  await context.grantPermissions(["clipboard-read", "clipboard-write"]);
  const { state, task, invalidate, seen, errors } = await reviewFixture(page);
  await openTask(page);
  const notice = page.locator(".notice").first();
  await expect(notice).toContainText("96 KiB");
  await expect(notice).toContainText("1.2.0");
  await expect(notice).toContainText("기존 커밋");
  await expect(notice.getByRole("link")).toHaveAttribute("href", "#/workers/local");
  await expect(page.getByRole("button", { name: "리뷰 재시도" })).toBeVisible();
  await expect(page.getByRole("heading", { name: "에이전트 보고" })).toBeVisible();
  await expect(page.getByText("독립 리뷰", { exact: true }).locator("..")).toContainText("미확인");
  await capture(page, "review-upgrade");
  for (const [label, value] of [["브랜치", task.branch], ["커밋", task.commit], ["읽기 전용 명령", "catdori task inspect " + taskId]]) {
    const group = page.getByRole("group", { name: label, exact: true });
    await group.getByRole("button", { name: "복사" }).click();
    await expect.poll(() => page.evaluate(() => navigator.clipboard.readText())).toBe(value);
  }
  state.agents[0].status = "queued";
  task.reason = "encoded diff exceeds 96 KiB; split the task or review manually";
  invalidate();
  await expect(page.getByRole("button", { name: "재시도", exact: true })).toBeVisible();
  await expect(notice).toContainText("96 KiB");
  await expect(notice).not.toContainText("리뷰 재시도");
  task.reason = "review diff exceeds 96 KiB; upgrade the hub and worker to review in parts";
  state.agents[0].status = "completed";
  invalidate();
  await page.getByRole("button", { name: "Switch to English" }).click();
  await expect(notice).toContainText("without rerunning the author");
  expect(seen).toEqual([]);
  await page.getByRole("button", { name: "Retry review" }).click();
  await expect.poll(() => seen.map(req => [req.method, req.path])).toEqual([["POST", "tasks/" + taskId + "/retry"]]);
  expect(errors).toEqual([]);
});

test("approval of every part still needs a final review, with searchable part attempts and separate verification", async ({ page }) => {
  const { task, attempts, state, invalidate, errors } = await reviewFixture(page);
  Object.assign(task, { reason: "", status: "running" });
  state.agents[1].status = "running";
  task.review_progress = { ...plan, approved: 1, complete: false };
  // An evidence response can be ahead of the task snapshot during a refresh.
  // Keep the independent review unverified until both views agree.
  await page.route("**/api/v1/tasks/*/evidence", route => route.fulfill({ json: {
    author: "s1", reviewer: "review", test_sha: "", review_sha: task.commit, merged_sha: "", pushed_sha: "",
  } }));
  const first = attempts[0];
  first.review_part = { ...plan, number: 1 };
  first.state = "succeeded";
  first.error = "verification: independent reviewer did not approve review part 1/3; inspect review transcript";
  attempts.push({ ...first, id: "retry", attempt_number: 2, error: "" }, ...[2, 3, 4].map(number => ({
    ...first, id: "part-" + number, error: "", review_part: { ...plan, number },
  })));
  await openTask(page);
  const progress = page.locator(".panel").first();
  await expect(progress).toContainText("1/3개 승인");
  await expect(progress).toContainText("250 KiB");
  await expect(page.locator(".attempt").filter({ hasText: "부분 리뷰 1/3" })).toHaveCount(2);
  await expect(page.locator(".attempt").filter({ hasText: "종합 리뷰" })).toHaveCount(1);
  await expect(page.locator("main")).not.toContainText(plan.digest);
  task.review_progress.approved = 3;
  invalidate();
  await expect(progress).toContainText("종합 리뷰 대기");
  await expect(progress).not.toContainText("종합 리뷰 완료");
  await expect(page.getByText("독립 리뷰", { exact: true }).locator("..")).toContainText("미확인");
  await page.getByRole("button", { name: "Switch to English" }).click();
  await page.getByRole("button", { name: "Dark mode" }).click();
  await expect(progress).toContainText("Final review pending");
  await capture(page, "review-progress");
  await page.setViewportSize({ width: 320, height: 780 });
  await capture(page, "review-mobile");
  expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(320);
  const scan = await new AxeBuilder({ page }).include(".detail-grid").withTags(["wcag2a", "wcag2aa", "wcag21a", "wcag21aa"]).analyze();
  expect(scan.violations).toEqual([]);
  task.review_progress.complete = true;
  invalidate();
  await expect(progress).toContainText("Final review complete");
  await expect(page.getByText("Independent review", { exact: true }).locator("..")).toContainText("Verified");
  await page.getByLabel("Attempt filter").selectOption("stopped");
  await expect(page.locator(".attempt summary")).toContainText("Verification failed");
  await page.getByLabel("Attempt filter").selectOption("");
  await page.getByLabel("Search attempts, workers or errors").fill("Final review");
  await expect(page.locator(".attempt")).toHaveCount(1);
  await expect(page.locator(".attempt summary")).toContainText("First attempt");
  expect(errors).toEqual([]);
});

test("ineligible changes need manual review and untrusted task IDs never form commands", async ({ page }) => {
  const { task, invalidate, seen } = await reviewFixture(page, taskId + ";echo");
  task.reason = "binary or non-UTF-8 changes require manual review";
  await openTask(page, task.id);
  const notice = page.locator(".notice").first();
  await expect(notice).toContainText("바이너리");
  await expect(page.getByText(/catdori task inspect/)).toHaveCount(0);
  task.reason = "review diff exceeds 8 MiB; split the task or review manually";
  invalidate();
  await expect(notice).toContainText("8 MiB");
  await expect(notice).not.toContainText("업데이트");
  task.reason = "independent reviewer did not approve review part 2/3; inspect review transcript";
  invalidate();
  await expect(notice).toContainText("부분 리뷰 2/3");
  await expect(notice.getByRole("link")).toHaveAttribute("href", "#/sessions?task=" + encodeURIComponent(task.id));
  expect(seen).toEqual([]);
});

test("a blocked task distinguishes capacity from missing tools and links to the matching screen", async ({ page }) => {
  const { state, invalidate, seen, errors } = await simulator(page);
  const task = state.tasks[3];
  task.reason = "waiting for a free worker slot";
  await openTask(page, task.id, task.title);
  const notice = page.locator(".notice").first();
  await expect(notice).toContainText("슬롯이 비면 자동으로 시작");
  await expect(notice.getByRole("link")).toHaveAttribute("href", "#/workers");
  task.reason = "waiting for the original worker to support split reviews";
  invalidate();
  await expect(notice).toContainText("원래 워커를 1.2.0 이상");
  await expect(notice.getByRole("link")).toHaveAttribute("href", "#/workers/local");
  await page.getByRole("button", { name: "Switch to English" }).click();
  await expect(notice).toContainText("continue the split review");
  task.reason = "waiting for a worker with the selected models";
  invalidate();
  await expect(notice).toContainText("selected models");
  await expect(notice.getByRole("link")).toHaveAttribute("href", "#/models");
  task.reason = "waiting for a worker with the required workflow tools";
  invalidate();
  await expect(notice).toContainText("missing tools");
  await notice.getByRole("link").click();
  await expect(page.locator("h1")).toHaveText("Workflows");
  expect(seen).toEqual([]);
  expect(errors).toEqual([]);

});

test("retired review sessions stay readable and cannot submit late model changes", async ({ page }) => {
  const { state, seen, invalidate, errors } = await simulator(page);
  const session = state.sessions[0];
  const reviewer = state.agents[0];
  Object.assign(session, { role: "reviewer", review_part: { ...plan, number: 1 } });
  Object.assign(reviewer, { role: "reviewer", read_only: true });
  await page.goto("/#/sessions/s1");
  await expect(page.locator(".connection")).toHaveText("실시간");
  await page.getByRole("button", { name: "모델 변경" }).click();
  const dialog = page.getByRole("dialog");
  await expect(dialog.getByRole("button", { name: "변경 저장" })).toBeEnabled();
  session.status = "completed";
  reviewer.session_id = "s2";
  state.sessions.push({ ...session, id: "s2", status: "running", review_part: { ...plan, number: 2 } });
  invalidate();
  await expect(dialog.getByRole("button", { name: "변경 저장" })).toBeDisabled();
  await expect(dialog).toContainText("다음 세션");
  await dialog.getByRole("button", { name: "닫기", exact: true }).last().click();
  await expect(page.getByRole("button", { name: "모델 변경" })).toHaveCount(0);
  await expect(page.getByRole("heading", { level: 1 })).toContainText("부분 리뷰 1/3");
  await expect(page.locator(".chat-hint")).toBeVisible();
  await page.goto("/#/sessions");
  await expect(page.locator(".data-table a[href='#/sessions/s1']")).toContainText("부분 리뷰 1/3");
  await expect(page.locator(".data-table a[href='#/sessions/s2']")).toContainText("부분 리뷰 2/3");
  await page.getByLabel("작업, 모델, ID 검색").fill("부분 리뷰 2/3");
  await expect(page.locator(".data-table tbody tr")).toHaveCount(1);
  expect(seen).toEqual([]);
  expect(errors).toEqual([]);
});

test("the hub-wide cap is distinct from worker slots and clears on release", async ({ page }) => {
  const { state, invalidate, seen, errors } = await simulator(page);
  const task = state.tasks[2];
  task.dependencies = [];
  task.reason = "";
  state.workers[0].slots = 8;
  state.workers[0].active = 2;
  state.active_attempts = state.settings.max_agents = 2;
  await openTask(page, task.id, task.title);
  const status = page.locator(".panel").first();
  await expect(status).toContainText("허브 전체 실행 한도");
  await expect(status).toContainText("2/2");
  await expect(status.getByRole("link", { name: "설정" })).toHaveAttribute("href", "#/settings");
  state.active_attempts = 1;
  invalidate();
  await expect(status).not.toContainText("허브 전체 실행 한도");
  await page.goto("/#/workers");
  await expect(page.locator("main a[href='#/settings']")).toContainText("1/2");
  await page.locator("main a[href='#/settings']").click();
  await expect(page.getByLabel("최대 에이전트 수")).toHaveValue("2");
  expect(seen).toEqual([]);
  expect(errors).toEqual([]);
});
