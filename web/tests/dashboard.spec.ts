import { expect, test } from "@playwright/test";
import { AxeBuilder } from "@axe-core/playwright";
import type { Page } from "@playwright/test";
import { pages } from "../src/domain.ts";
import type { User } from "../src/types.ts";
import { simulator } from "./simulator.ts";

async function open(page: Page, path = "overview", role: User["role"] = "admin") {
  const model = await simulator(page, role);
  await page.goto("/#/" + path);
  await expect(page.locator(".connection")).toHaveText("실시간");
  await page.getByRole("button", { name: "Switch to English" }).click();
  const button = (name: string) => page.getByRole("button", { name, exact: true });
  const dialog = page.getByRole("dialog");
  const submit = (name: string) => dialog.getByRole("button", { name, exact: true }).click();
  return { ...model, button, dialog, submit };
}
async function capture(page: Page, name: string) {
  if (!process.env.CATDORI_UI_CAPTURES) return;
  await page.evaluate(() => document.fonts.ready);
  await page.screenshot({ path: process.env.CATDORI_UI_CAPTURES + "/" + name + ".png", fullPage: true, animations: "disabled" });
}

test("navigation, project filters, WS invalidation and search keyboard shortcuts", async ({ page }) => {
  const { state, errors, invalidate, button } = await open(page);
  await expect(page.locator("nav a")).toHaveCount(15);
  await expect(page.locator(".stat").first().locator("strong")).toHaveText("1");
  await expect(page.locator(".plot-body .bar-group")).toHaveCount(24);
  await button("7d").click();
  await expect(page.locator(".plot-body .bar-group")).toHaveCount(7);
  await capture(page, "activity");
  state.tasks[0].status = "completed";
  invalidate();
  await expect(page.locator(".stat").first().locator("strong")).toHaveText("0");
  await page.getByLabel("Project filter").selectOption("p2");
  await expect(page.locator(".compact-list")).not.toContainText("Build API");
  await page.keyboard.press("Control+k");
  await page.getByRole("searchbox").fill("Build API");
  await page.keyboard.press("Enter");
  await expect(page.locator("h1")).toHaveText("Build API");
  await expect(page.getByLabel("Project filter")).toHaveValue("p1");
  await expect(page.locator(".dependency-graph")).toContainText("Review types");
  await expect(page.locator(".dependency-graph")).toContainText("Generate docs");
  expect(errors).toEqual([]);
});

test("task lifecycle, dependent tasks and idempotent request", async ({ page }) => {
  const { button, submit, seen, dialog, errors } = await open(page, "tasks/t1");
  await button("Pause").click();
  await button("Resume").click();
  await expect(button("Pause")).toBeVisible();
  await page.locator("nav a[href='#/tasks']").click();
  await button("New task").click();
  await dialog.getByRole("combobox", { name: "Project", exact: true }).selectOption("p1");
  await dialog.getByLabel("Instructions", { exact: true }).fill("Write a review");
  await dialog.getByLabel("Task type").selectOption("review");
  await dialog.getByLabel("Thinking level").selectOption("high");
  await dialog.getByLabel("Workflow").selectOption("ultrathink");
  await dialog.getByLabel("Priority").fill("0");
  await dialog.locator("summary").click();
  await dialog.getByLabel(/Review types/).check();
  await capture(page, "task-editor");
  await submit("Enqueue task");
  await expect(dialog).toHaveCount(0);
  expect(seen.map(x => x.path)).toEqual(["tasks/t1/pause", "tasks/t1/resume", "tasks"]);
  expect(seen[2].key).toBeTruthy();
  expect(seen[2].body).toMatchObject({ priority: 0, project_id: "p1", kind: "review", workflow: "ultrathink", thinking: "high", dependencies: ["t2"] });
  expect(errors).toEqual([]);
});

test("model updates, messages, approval options and decline", async ({ page }) => {
  const { button, submit, seen, errors, state, invalidate } = await open(page, "sessions/s1");
  await expect(page.locator(".messages")).toContainText("<strong>Literal text</strong>");
  await expect(page.locator(".messages pre strong")).toHaveCount(0);
  await page.getByLabel("Message", { exact: true }).fill("Continue");
  await button("Send").click();
  await page.getByLabel("Message", { exact: true }).waitFor();
  await expect(page.getByLabel("Message", { exact: true })).toHaveValue("");
  await button("Change model").click();
  await page.getByLabel("Thinking level").selectOption("max");
  await submit("Save changes");
  await page.locator("nav a[href='#/approvals']").click();
  await expect(button("Approve")).toBeDisabled();
  await page.getByLabel("Select answer").selectOption("Run");
  await button("Approve").click();
  await submit("Approve");
  await expect(button("Approve")).toHaveCount(0);
  state.approvals[0].status = "pending";
  invalidate();
  await button("Reject").click();
  await submit("Reject");
  await expect(button("Reject")).toHaveCount(0);
  expect(seen.map(x => x.path)).toEqual(["sessions/s1/message", "sessions/s1", "approvals/r1/approve", "approvals/r1/reject"]);
  expect(seen[1].body.thinking).toBe("max");
  expect(seen[2].body.answer).toBe("Run");
  expect(errors).toEqual([]);
});

test("CI evidence, external issue text and worker samples", async ({ page }) => {
  const { button, dialog, errors } = await open(page, "github/gh1");
  await expect(page.locator("main")).toContainText("Revalidation is required");
  await expect(page.locator("main")).toContainText("Verified");
  await page.locator("nav a[href='#/github']").click();
  await button("Issues").click();
  await expect(page.locator("main")).toContainText("External content");
  await button("New task").click();
  await expect(dialog.getByLabel("Title (optional)")).toHaveValue("Update branch");
  await expect(dialog.getByLabel("Instructions", { exact: true })).toHaveValue("");
  await page.keyboard.press("Escape");
  await page.locator("nav a[href='#/workers']").click();
  await page.getByRole("link", { name: "Build worker" }).click();
  await expect(page.locator(".history svg")).toBeVisible();
  await button("RAM").click();
  await expect(page.locator(".history svg")).toHaveAttribute("aria-label", /^RAM /);
  await expect(page.locator(".history")).toContainText("75%");
  await capture(page, "worker");
  expect(errors).toEqual([]);
});

test("viewers cannot mutate; usage distinguishes unknown entries and retry totals", async ({ page }) => {
  const { button, seen, errors } = await open(page, "approvals", "viewer");
  await expect(button("Approve")).toHaveCount(0);
  await expect(button("Reject")).toHaveCount(0);
  await page.locator("nav a[href='#/tasks']").click();
  await expect(button("New task")).toHaveCount(0);
  await page.locator("nav a[href='#/settings']").click();
  await expect(page.getByRole("region", { name: "Hub users" })).toHaveCount(0);
  await expect(button("Save policies")).toHaveCount(0);
  await expect(page.getByLabel("Daily budget (USD)")).toBeDisabled();
  await page.locator("nav a[href='#/usage']").click();
  await expect(page.locator(".billing")).toContainText("$0.25");
  await expect(page.locator(".billing")).toContainText("1 unpriced");
  await page.getByLabel("Group by").selectOption("attempt_id");
  await expect(page.locator("tbody tr")).toHaveCount(2);
  await expect(page.locator("tbody tr").last()).toContainText("Unknown");
  expect(seen).toHaveLength(0);
  expect(errors).toEqual([]);
});

test("responsive navigation visits every page, preserves theme and language with no page overflow", async ({ page }) => {
  const { button, errors } = await open(page);
  await page.setViewportSize({ width: 360, height: 760 });
  await button("Dark mode").click();
  await capture(page, "mobile-overview");
  for (const pageName of pages) {
    await button("Toggle navigation").click();
    await page.locator(`dialog nav a[href="#/${pageName}"]`).click();
    await expect(page.locator("dialog")).toHaveCount(0);
    await expect(page).toHaveURL(new RegExp(`#/${pageName}$`));
    await expect(page.locator("h1")).toBeVisible();
    expect(await page.evaluate(() => document.documentElement.scrollWidth), pageName).toBeLessThanOrEqual(360);
  }
  await page.reload();
  await expect(page.locator("html")).toHaveAttribute("data-theme", "dark");
  await expect(page.locator("html")).toHaveAttribute("lang", "en");
  expect(errors).toEqual([]);
});

test("WCAG A and AA automated checks on overview and editor", async ({ page }) => {
  const { button } = await open(page);
  const scan = async () => {
    const result = await new AxeBuilder({ page }).withTags(["wcag2a", "wcag2aa", "wcag21a", "wcag21aa"]).analyze();
    return result.violations.map(issue => ({ rule: issue.id, nodes: issue.nodes.slice(0, 3).map(n => [n.target, n.failureSummary]) }));
  };
  expect.soft(await scan()).toEqual([]);
  await button("New task").click();
  expect(await scan()).toEqual([]);
});

test("worker controls, syntax-independent test argv and role-policy updates", async ({ page }) => {
  const { button, dialog, submit, seen, errors } = await open(page, "workers/local");
  await button("Settings").click();
  await dialog.getByLabel("Concurrent sessions").fill("7");
  await dialog.getByLabel(/Alpha/).check();
  await submit("Save changes");
  await expect(dialog).toHaveCount(0);
  expect(seen[0]).toMatchObject({ path: "workers/local", method: "PATCH", body: { slots: 7, projects: ["p1"] } });
  await page.locator("nav a[href='#/projects']").click();
  await button("Add project").click();
  await dialog.getByLabel("Project name").fill("Delta");
  await dialog.getByLabel("Project path").fill("/tmp/delta");
  await button("Add command").click();
  await dialog.getByLabel("Executable").fill("make");
  await button("Add argument").click();
  await dialog.getByLabel("Argument 1").fill("suite=compile and test");
  await submit("Add project");
  await expect(dialog).toHaveCount(0);
  expect(seen[1].body.test).toEqual(["make", "suite=compile and test"]);
  await page.locator("nav a[href='#/settings']").click();
  await button("Lead edit model").click();
  await dialog.getByRole("combobox", { name: /^Model/ }).fill("fixture/alternate");
  await dialog.getByLabel(/Failover models/).fill("fixture/first\nfixture/second");
  await submit("Save changes");
  await expect(dialog).toHaveCount(0);
  expect(seen[2].body.roles).toMatchObject({
    lead: { model: "fixture/alternate", failover: ["fixture/first", "fixture/second"] },
    worker: { model: "fixture/example" },
  });
  expect(errors).toEqual([]);
});

test("socket disconnection recovers and an expired session clears privileged state", async ({ page }) => {
  const { sockets, invalidate, errors } = await open(page, "overview");
  await expect.poll(() => sockets.size).toBe(1);
  const first = [...sockets][0];
  await first.close();
  await expect(page.locator(".connection")).toHaveText("Polling");
  await expect(page.locator(".connection")).toHaveText("Live");
  expect([...sockets].some(socket => socket !== first)).toBe(true);
  await page.route("**/api/v1/snapshot", async route => route.fulfill({ status: 401, json: { error: "expired" } }));
  invalidate();
  await expect(page.locator("#access")).toBeVisible();
  await expect(page.locator("body")).not.toContainText("Build API");
  expect(errors).toEqual([]);
});

test("restore review is read-only and shows the admin recovery sequence", async ({ page }) => {
  const { state, invalidate, button, errors } = await open(page);
  state.restore_pending = true;
  invalidate();
  await expect(page.getByRole("alert")).toContainText("Restore review required");
  await expect(page.getByRole("alert")).toContainText("catdori restore --activate --yes");
  await expect(button("New task")).toHaveCount(0);
  await page.locator("nav a[href='#/settings']").click();
  await expect(page.getByRole("region", { name: "Hub users" })).toContainText("operations-team");
  await expect(button("Save policies")).toHaveCount(0);
  await expect(page.getByLabel("Daily budget (USD)")).toBeDisabled();
  expect(errors).toEqual([]);
});

test("log stream can pause updates and resume with intervening events", async ({ page }) => {
  const { state, invalidate, button, errors } = await open(page, "logs");
  await button("Pause stream").click();
  state.logs.unshift({ ...state.logs[0], event: "task.paused", message: "Paused externally", id: "l2" });
  state.approvals[0].status = "approved";
  invalidate();
  await expect(page.locator("nav a[href='#/approvals'] .count")).toHaveCount(0);
  await expect(page.locator(".log-list")).not.toContainText("Paused externally");
  await button("Resume stream").click();
  await expect(page.locator(".log-list")).toContainText("Paused externally");
  await page.getByRole("searchbox").fill("externally");
  await expect(page.locator(".log-line")).toHaveCount(1);
  expect(errors).toEqual([]);
});

test("64 KiB approval is fully readable and scrollable before confirmation on mobile", async ({ page }) => {
  const { state, invalidate, dialog, button, errors } = await open(page, "approvals");
  await page.setViewportSize({ width: 320, height: 620 });
  const tail = "[end]";
  const question = "x".repeat(65536 - tail.length) + tail;
  state.approvals[0].question = question;
  invalidate();
  const check = async (selector: string) => {
    const region = page.locator(selector);
    await expect(region).toContainText(tail);
    expect((await region.textContent())?.includes(question)).toBe(true);
    await region.focus();
    await page.keyboard.press("End");
    await expect.poll(() => region.evaluate(e => e.scrollHeight - e.scrollTop - e.clientHeight)).toBeLessThan(2);
    expect(await region.evaluate(e => e.scrollTop > 0 && e.scrollWidth <= e.clientWidth)).toBe(true);
  };
  await check(".request-text");
  await page.getByLabel("Select answer").selectOption("Run");
  await button("Approve").click();
  await check("dialog .form-body");
  await expect(dialog.getByRole("button", { name: "Approve" })).toBeInViewport();
  expect(errors).toEqual([]);
});

test("model capabilities and rates are scoped to worker, retry totals keep uncertainty", async ({ page }) => {
  const { errors } = await open(page, "models");
  const cards = page.locator(".model-card");
  await expect(cards).toHaveCount(2);
  await expect(cards.last()).toContainText("Unknown / Unknown");
  await page.getByLabel("Defaults only").check();
  await expect(cards).toHaveCount(1);
  await expect(cards).toContainText("$1.25 / $9.50");
  await expect(cards).toContainText("120,000 tokens");
  await expect(cards).toContainText("low · medium · high");
  await page.getByLabel("Defaults only").uncheck();
  await page.getByRole("combobox", { name: "Role" }).selectOption("backend");
  await expect(cards).toHaveCount(1);
  await expect(cards).toContainText("Build worker");
  await page.locator("nav a[href='#/usage']").click();
  await expect(page.locator(".billing")).toContainText("3,474 tokens");
  await expect(page.locator(".notice.warn")).toContainText("1 incomplete token");
  await expect(page.locator(".token-grid")).toContainText("192");
  await page.getByLabel("Group by").selectOption("attempt_id");
  await expect(page.locator("tbody")).toContainText("First attempt");
  await page.getByRole("checkbox", { name: "Retries only" }).check();
  await expect(page.locator("tbody tr")).toHaveCount(1);
  await expect(page.locator("tbody")).toContainText("Retry 1");
  await expect(page.locator(".billing")).toContainText("1,730 tokens");
  await expect(page.locator(".billing")).toContainText("Unknown");
  expect(errors).toEqual([]);
});

test("operators can resolve an incident once with a byte-limited note", async ({ page }) => {
  const { seen, errors, button } = await open(page, "projects/p1", "operator");
  await page.setViewportSize({ width: 320, height: 720 });
  const lesson = page.locator(".lesson");
  await expect(lesson).toContainText("Occurrence 2");
  await lesson.locator("summary").click();
  await expect(lesson).toContainText("Missing <script> import");
  await expect(lesson.locator("script")).toHaveCount(0);
  const note = lesson.getByRole("textbox", { name: /Resolution note/ });
  await note.fill("한".repeat(1366));
  await expect(button("Mark resolved")).toBeDisabled();
  await expect(lesson).toContainText("4,098 / 4,096 bytes");
  await note.fill("  Fixed import and tested  ");
  await expect(button("Mark resolved")).toBeEnabled();
  expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(320);
  await capture(page, "lesson-small");
  await button("Mark resolved").click();
  await expect(lesson).toContainText("dashboard-user · Fixed import and tested");
  expect(seen).toEqual([{ method: "POST", path: "projects/p1/lessons", body: { id: "L1", note: "Fixed import and tested" }, key: undefined }]);
  await expect(note).toHaveCount(0);
  await page.getByLabel("Resolution status").selectOption("open");
  await expect(lesson).toHaveCount(0);
  await page.getByLabel("Resolution status").selectOption("resolved");
  await expect(lesson).toHaveCount(1);
  expect(errors).toEqual([]);
});

test("lesson history stays read-only for viewers, missing history leaves project usable", async ({ page }) => {
  const { seen, errors } = await open(page, "projects/p1", "viewer");
  await page.locator(".lesson summary").click();
  await expect(page.locator(".lesson")).toContainText("Missing <script> import");
  await expect(page.locator(".lesson textarea")).toHaveCount(0);
  await page.goto("/#/projects/p2");
  await expect(page.getByText("This hub does not provide project lessons.")).toBeVisible();
  await expect(page.locator("h1")).toHaveText("Beta");
  await expect(page.locator("main")).toContainText("Prepare environment");
  expect(seen).toHaveLength(0);
  expect(errors).toEqual([]);
});

test("task history polls only an open task and shows retries, stages, diagnostics and SHA-bound test receipts", async ({ page }) => {
  const { attemptReads, attempts, errors } = await open(page, "tasks");
  expect(attemptReads()).toBe(0);
  await page.locator("main").getByRole("link", { name: "Build API" }).click();
  const history = page.locator(".attempt-history");
  const rows = history.locator(".attempt");
  await expect(rows).toHaveCount(6);
  const active = rows.first();
  await expect(active.locator("summary").first()).toContainText("Running");
  await expect(active).toContainText("Retry 1");
  await expect(active).toContainText("Build worker");
  await expect(active).toContainText("Heartbeat");
  await expect(active).toContainText("Approval");
  await active.locator("summary").first().click();
  await expect(active).toContainText("Validation failed");
  await expect(active).toContainText("Last progress");
  await expect(active.locator("a[href='#/sessions/s1']")).toBeVisible();
  attempts[5].stage = "verify";
  await expect(active.locator("summary").first()).toContainText("Verification");
  await expect(active.locator("a[href='#/sessions/s1']")).toBeVisible();
  expect(attemptReads()).toBeGreaterThan(1);
  await history.getByLabel("Attempt filter").selectOption("stopped");
  await expect(rows).toHaveCount(3);
  await expect(history).toContainText("Canceled");
  await expect(history).toContainText("Lost");
  await history.getByRole("searchbox").fill("Validation");
  await expect(rows).toHaveCount(1);
  await rows.locator("summary").first().click();
  await rows.locator(".evidence-details summary").click();
  await expect(rows).toContainText("Test receipt · Failed");
  await expect(rows).toContainText("3,500 ms");
  await expect(rows).toContainText("b".repeat(64));
  await expect(rows).toContainText("c".repeat(64));
  await page.setViewportSize({ width: 320, height: 720 });
  expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(320);
  await capture(page, "attempt-receipt");
  const scan = await new AxeBuilder({ page }).include(".attempt-history")
    .withTags(["wcag2a", "wcag2aa", "wcag21a", "wcag21aa"]).analyze();
  expect(scan.violations.map(v => [v.id, v.nodes.map(node => node.target)])).toEqual([]);
  await history.getByRole("searchbox").clear();
  await history.getByLabel("Attempt filter").selectOption("");
  await expect(history).toContainText("Tests passed");
  await expect(history).toContainText("Succeeded");
  await history.getByLabel("Attempt filter").selectOption("retry");
  await expect(rows).toHaveCount(1);
  await expect(rows).toContainText("Retry 1");
  expect(errors).toEqual([]);
});

test("stale and misrouted attempt reports cannot overwrite live results or appear on a different task", async ({ page }) => {
  const { attempts, button, errors } = await open(page, "tasks/t1");
  const panel = page.locator(".attempt-history");
  await expect(panel.locator(".attempt")).toHaveCount(6);
  let release!: () => void;
  const delayed = new Promise<void>(resolve => { release = resolve; });
  const requestRead = page.waitForRequest("**/api/v1/tasks/t1/attempts");
  await page.route("**/api/v1/tasks/t1/attempts", async route => {
    await delayed;
    await route.fulfill({ json: [{ ...attempts[0], error: "Stale worker error" }] });
  }, { times: 1 });
  await button("Refresh execution history").click();
  await requestRead;
  await button("Pause").click();
  await expect(button("Resume")).toBeVisible();
  await expect(panel.locator(".attempt")).toHaveCount(6);
  release();
  await page.route("**/api/v1/tasks/t3/attempts", route => route.fulfill({ json: attempts }));
  await page.goto("/#/tasks/t3");
  await expect(panel.getByRole("alert")).toContainText("Unexpected response");
  await expect(panel).not.toContainText("Stale worker error");
  await expect(panel.locator(".attempt")).toHaveCount(0);
  await page.unroute("**/api/v1/tasks/t3/attempts");
  await panel.getByRole("button", { name: "Retry" }).click();
  await expect(panel).toContainText("No attempts recorded yet");
  expect(errors).toEqual([]);
});

test("masked task instructions are stable under edits and require an explicit complete replacement", async ({ page }) => {
  const { state, invalidate, button, dialog, submit, seen, errors } = await open(page, "tasks/t3");
  state.tasks[2].prompt = " Review [redacted] carefully.  ";
  invalidate();
  await expect(page.locator(".prose")).toContainText("[redacted]");
  await button("Edit").click();
  const instructions = dialog.getByRole("textbox", { name: "Instructions", exact: true });
  await expect(instructions).toHaveJSProperty("readOnly", true);
  await dialog.getByLabel("Priority").fill("10");
  await submit("Save changes");
  await expect(dialog).toHaveCount(0);
  expect(seen[0].body).toEqual({ priority: 10 });
  await button("Edit").click();
  await dialog.getByLabel(/Replace masked instructions/).check();
  await expect(instructions).toHaveValue("");
  await instructions.fill("Review [redacted] again.");
  await expect(button("Save changes")).toBeDisabled();
  await instructions.fill("Review the public guide.");
  await submit("Save changes");
  await expect(dialog).toHaveCount(0);
  expect(seen[1].body).toEqual({ prompt: "Review the public guide." });
  expect(errors).toEqual([]);
});

test("masked test argv survives project edits and requires deliberate replacement or removal", async ({ page }) => {
  const { state, invalidate, button, dialog, submit, seen, errors } = await open(page, "projects/p1");
  state.projects[0].test = ["go", "test", "masked=[redacted]"];
  invalidate();
  await expect(page.locator("main")).toContainText("[redacted]");
  await button("Edit").click();
  await expect(dialog.getByLabel("Executable")).toHaveCount(0);
  await dialog.getByLabel("Project name").fill("Changed name");
  await submit("Save changes");
  await expect(dialog).toHaveCount(0);
  expect(seen[0].body).toEqual({ name: "Changed name" });
  await button("Edit").click();
  await dialog.getByLabel(/Isolate tasks/).uncheck();
  await expect(button("Save changes")).toBeDisabled();
  await dialog.getByLabel(/Remove masked test command/).check();
  await expect(button("Save changes")).toBeEnabled();
  await dialog.getByLabel(/Isolate tasks/).check();
  await dialog.getByLabel(/Replace masked test command/).check();
  await button("Add command").click();
  await dialog.getByLabel("Executable").fill("make");
  await button("Add argument").click();
  await dialog.getByLabel("Argument 1").fill("[redacted]");
  await expect(button("Save changes")).toBeDisabled();
  await dialog.getByLabel("Argument 1").fill("test");
  await submit("Save changes");
  await expect(dialog).toHaveCount(0);
  expect(seen[1].body).toEqual({ test: ["make", "test"] });
  expect(errors).toEqual([]);
});

test("standalone reviews accept follow-ups while independent verdicts stay isolated", async ({ page }) => {
  const { button, seen, errors, state, invalidate } = await open(page, "sessions/s1");
  const input = page.getByLabel("Message", { exact: true });
  await expect(input).toBeVisible();
  state.sessions[0].role = "reviewer";
  state.agents[0].role = "reviewer";
  state.agents[0].read_only = true;
  invalidate();
  await expect(page.locator(".chat-hint")).toBeVisible();
  await expect(input).toHaveCount(0);
  state.tasks[0].kind = "review";
  state.tasks[0].agent_count = 1;
  invalidate();
  await expect(input).toBeVisible();
  state.tasks[0].status = "completed";
  state.sessions[0].status = "completed";
  state.agents[0].status = "completed";
  invalidate();
  await expect(button("Request state")).toHaveCount(0);
  await expect(page.locator(".chat-hint")).toHaveCount(0);
  await input.fill("Which tests cover the change?");
  await button("Send").click();
  await expect(input).toHaveValue("");
  expect(seen.map(x => x.path)).toEqual(["sessions/s1/message"]);
  expect(errors).toEqual([]);
});

test("a project can restrict automatic selection, manual tasks and live switches", async ({ page }) => {
  const { state, invalidate, button, dialog, submit, seen, errors } = await open(page, "projects/p1");
  state.models.push(
    { ...state.models[0], name: "Second", id: "fixture/second" },
    { ...state.models[0], name: "Extra", id: "fixture/other" },
  );
  invalidate();
  await button("Edit").click();
  const limit = dialog.getByRole("checkbox", { name: /Use only selected models/ });
  await limit.check();
  await expect(button("Save changes")).toBeDisabled();
  await expect(dialog.getByRole("checkbox", { name: /fixture\/example/ })).toHaveCount(1);
  await dialog.getByRole("checkbox", { name: /fixture\/example/ }).check();
  const search = dialog.getByRole("searchbox");
  await search.fill("second");
  await search.press("Enter");
  await expect(dialog).toBeVisible();
  await dialog.getByRole("checkbox", { name: /fixture\/second/ }).check();
  await expect(dialog.locator(".selected-models button")).toHaveCount(2);
  await button("Remove fixture/second").click();
  await expect(dialog.getByRole("checkbox", { name: /fixture\/second/ })).not.toBeChecked();
  await dialog.getByRole("checkbox", { name: /fixture\/second/ }).check();
  await submit("Save changes");
  await expect(dialog).toHaveCount(0);
  const pool = ["fixture/example", "fixture/second"];
  expect(seen[0]).toMatchObject({ path: "projects/p1", method: "PATCH", body: { allowed_models: pool } });
  state.projects[0].allowed_models = pool;
  invalidate();
  await expect(page.locator(".meta").first()).toContainText("fixture/second");
  await button("New task").click();
  const model = dialog.getByRole("combobox", { name: /^Model/ });
  await expect(model).toHaveValue("");
  await expect(model.locator("option")).toHaveCount(3);
  await expect(model.locator("option[value='fixture/other']")).toHaveCount(0);
  const project = dialog.getByRole("combobox", { name: "Project", exact: true });
  await project.selectOption("p2");
  await model.fill("fixture/other");
  await project.selectOption("p1");
  await expect(model).toHaveValue("");
  await dialog.getByLabel("Instructions", { exact: true }).fill("Map the project");
  await submit("Enqueue task");
  await expect(dialog).toHaveCount(0);
  expect(seen[1].body).toMatchObject({ project_id: "p1", model: "" });
  await page.goto("/#/sessions/s1");
  await button("Change model").click();
  await expect(model.locator("option")).toHaveCount(2);
  await model.selectOption(pool[1]);
  await submit("Save changes");
  await expect(dialog).toHaveCount(0);
  expect(seen[2].body.model).toBe(pool[1]);
  state.models = [];
  await page.goto("/#/projects/p1");
  invalidate();
  await button("Edit").click();
  await expect(dialog.locator(".selected-models")).toContainText("Not detected");
  await limit.uncheck();
  await submit("Save changes");
  await expect(dialog).toHaveCount(0);
  expect(seen[3].body).toEqual({ allowed_models: [] });
  expect(errors).toEqual([]);
});

test("Korean model picker handles long IDs and a narrow viewport", async ({ page }) => {
  const { state, seen, errors } = await simulator(page);
  const ids = ["demo/gemini", "demo/neon", "demo/astra6.3", "demo/deepseek", "router/" + "long-name".repeat(15)];
  state.models = ids.map(id => ({ ...state.models[0], id, provider: id.split("/")[0], name: id.split("/")[1] }));
  await page.setViewportSize({ width: 1400, height: 1080 });
  await page.goto("/#/projects");
  await page.getByRole("button", { name: "다크 모드", exact: true }).click();
  await page.locator(".page-title").getByRole("button", { name: "프로젝트 추가" }).click();
  const dialog = page.getByRole("dialog");
  await dialog.getByLabel("프로젝트 이름").fill("stratus-monitor");
  await dialog.getByLabel(/허브의 프로젝트 경로/).fill("/srv/projects/stratus-monitor");
  await dialog.getByLabel(/Persistent 모드/).check();
  await dialog.getByLabel(/도구 실행 자동 승인/).check();
  await dialog.getByLabel(/선택한 모델만 사용/).check();
  for (const id of ids.slice(0, 4)) await dialog.getByRole("checkbox", { name: new RegExp(id) }).check();
  await dialog.locator(".form-body").evaluate(node => node.scrollTop = 0);
  await capture(page, "project-models");
  await page.setViewportSize({ width: 375, height: 800 });
  await dialog.getByRole("checkbox", { name: /router/ }).check();
  await expect(dialog.locator(".selected-models button")).toHaveCount(5);
  expect(await dialog.locator(".form-body").evaluate(node => node.scrollWidth <= node.clientWidth)).toBe(true);
  await dialog.getByRole("button", { name: "프로젝트 추가", exact: true }).click();
  await expect(dialog).toHaveCount(0);
  expect(seen[0].body).toMatchObject({ allowed_models: ids, persistent: true, auto_approve: true });
  expect(errors).toEqual([]);
});

test("Persistent defaults and project tool approval are independent", async ({ page }) => {
  const { state, invalidate, button, dialog, submit, seen, errors } = await open(page, "projects/p1");
  await button("Edit").click();
  const mode = dialog.getByLabel(/Persistent mode/);
  const grant = dialog.getByLabel(/Auto-approve tools/);
  await expect(mode).not.toBeChecked();
  await mode.check();
  await expect(grant).not.toBeChecked();
  await grant.check();
  await expect(dialog.getByText(/Includes tasks started by operators/)).toBeVisible();
  await submit("Save changes");
  await expect(dialog).toHaveCount(0);
  expect(seen[0].body).toEqual({ persistent: true, auto_approve: true });
  Object.assign(state.projects[0], seen[0].body);
  invalidate();
  await expect(page.locator(".meta").first()).toContainText("Automatic");
  await button("New task").click();
  const thinking = dialog.getByLabel(/Thinking level/);
  await expect(thinking.locator("option:checked")).toHaveText("Persistent (project default)");
  await expect(dialog.getByText(/auto-approves file changes/)).toBeVisible();
  await dialog.getByRole("combobox", { name: "Project", exact: true }).selectOption("p2");
  await expect(thinking.locator("option:checked")).not.toContainText("Persistent");
  await expect(dialog.getByText(/auto-approves file changes/)).toHaveCount(0);
  await thinking.selectOption("persistent");
  await dialog.getByLabel("Instructions", { exact: true }).fill("Verify the fix");
  await submit("Enqueue task");
  await expect(dialog).toHaveCount(0);
  expect(seen[1].body).toMatchObject({ project_id: "p2", thinking: "persistent" });
  expect(seen[1].body).not.toHaveProperty("auto_approve");
  await page.goto("/#/projects/p1");
  await button("Edit").click();
  await grant.uncheck();
  await mode.uncheck();
  await submit("Save changes");
  await expect(dialog).toHaveCount(0);
  expect(seen[2].body).toEqual({ persistent: false, auto_approve: false });
  expect(errors).toEqual([]);
});

test("a session keeps its requested Persistent level and original worker on follow-up", async ({ page }) => {
  const { state, invalidate, button, dialog, submit, seen } = await open(page, "sessions/s1");
  state.projects[0].allowed_models = ["fixture/example", "fixture/astra", "fixture/elsewhere"];
  state.models.push({ ...state.models[0], id: "fixture/astra", thinking_levels: ["persistent"] },
    { ...state.models[1], id: "fixture/elsewhere" });
  state.agents[0].thinking = "persistent";
  invalidate();
  await expect(page.getByText("Requested thinking")).toBeVisible();
  await expect(button("Compact context")).toHaveCount(0);
  await button("Change model").click();
  await dialog.getByLabel(/Thinking level/).selectOption("low");
  await submit("Save changes");
  await expect(dialog).toHaveCount(0);
  expect(seen[0].body).toEqual({ thinking: "low" });
  state.sessions[0].status = "completed";
  invalidate();
  await expect(button("Request state")).toHaveCount(0);
  await button("Change model").click();
  await expect(dialog.getByLabel(/Thinking level/)).toHaveValue("persistent");
  const model = dialog.getByRole("combobox", { name: /^Model/ });
  await expect(model.locator("option[value='fixture/elsewhere']")).toBeDisabled();
  await model.selectOption("fixture/astra");
  await submit("Save changes");
  await expect(dialog).toHaveCount(0);
  expect(seen[1].body).toEqual({ model: "fixture/astra" });
});

test("kanban archive hides archived work by default, bulk archives finished tasks and restores from detail", async ({ page }) => {
  const { button, seen, errors } = await open(page, "tasks");
  const main = page.locator("main");
  const archiveFilter = page.getByRole("combobox", { name: "Archive", exact: true });
  await expect(main).not.toContainText("Old archived task");
  await expect(main).toContainText("Review types");
  await archiveFilter.selectOption("only");
  await expect(main).toContainText("Old archived task");
  await expect(main).toContainText("Archived");
  await expect(main).not.toContainText("Review types");
  await archiveFilter.selectOption("all");
  await expect(main).toContainText("Old archived task");
  await expect(main).toContainText("Review types");
  await archiveFilter.selectOption("hide");
  await expect(main).not.toContainText("Old archived task");

  await page.locator("nav a[href='#/kanban']").click();
  const board = page.locator(".board");
  await expect(board).toContainText("Review types");
  await expect(board).not.toContainText("Old archived task");
  await expect(page.getByRole("checkbox", { name: "Select all" })).toBeVisible();
  await page.getByRole("checkbox", { name: "Select Review types" }).check();
  await expect(page.getByRole("button", { name: "Archive (1)" })).toBeEnabled();
  await page.getByRole("checkbox", { name: "Select Review types" }).uncheck();
  await expect(page.getByRole("button", { name: "Archive (0)" })).toBeDisabled();
  await page.getByRole("checkbox", { name: "Select all" }).check();
  await expect(page.getByRole("button", { name: "Archive (1)" })).toBeEnabled();
  await page.getByRole("button", { name: "Archive (1)" }).click();
  await expect.poll(() => seen.map(item => item.path)).toContain("tasks/t2/archive");
  await expect(board).not.toContainText("Review types");
  await expect(page.locator(".toast")).toContainText("1 task archived.");
  await page.getByRole("combobox", { name: "Archive", exact: true }).selectOption("all");
  await expect(board).toContainText("Old archived task");
  await expect(board.getByRole("checkbox", { name: "Select Old archived task" })).toHaveCount(0);

  await page.goto("/#/tasks/t5");
  await expect(page.locator("h1")).toHaveText("Old archived task");
  await button("Unarchive").click();
  await expect.poll(() => seen.map(item => item.path)).toContain("tasks/t5/unarchive");
  await expect(button("Archive")).toBeVisible();
  await expect(button("Unarchive")).toHaveCount(0);
  expect(errors).toEqual([]);
});
