import { expect, test } from "@playwright/test";
import { simulator } from "./simulator.ts";

test("Korean project form shows the missing test and CI checks and jumps to each on mobile", async ({ page }) => {
  const { seen, errors } = await simulator(page);
  await page.setViewportSize({ width: 360, height: 740 });
  await page.goto("/#/projects");
  await page.locator(".page-title").getByRole("button", { name: "프로젝트 추가" }).click();
  const dialog = page.getByRole("dialog");
  const save = dialog.getByRole("button", { name: "프로젝트 추가", exact: true });
  await dialog.getByLabel("프로젝트 이름").fill("stratus-monitor");
  await dialog.getByLabel("허브의 프로젝트 경로").fill("/srv/stratus-monitor");
  await dialog.getByLabel("GitHub 저장소").fill("https://github.com/Example/stratus-monitor.git");
  await dialog.getByLabel("PR 자동 생성").check();
  await dialog.getByLabel("병합 권한 (Auto-merge)").check();
  await expect(dialog.getByLabel("GitHub 저장소")).toHaveValue("Example/stratus-monitor");
  await expect(save).toBeDisabled();
  await dialog.locator(".form-body").evaluate(el => el.scrollTop = 0);
  const guidance = dialog.getByRole("status");
  const command = guidance.getByRole("button", { name: /테스트 명령/ });
  const checks = guidance.getByRole("button", { name: /필수 CI 검사/ });
  await expect(command).toBeInViewport();
  await expect(checks).toBeInViewport();
  await command.click();
  const add = dialog.getByRole("button", { name: "명령 추가", exact: true });
  await expect(add).toBeFocused();
  await add.click();
  await dialog.getByLabel("실행 파일").fill("  ");
  await checks.click();
  const ci = dialog.getByLabel("필수 CI 검사");
  await expect(ci).toBeFocused();
  await ci.fill("build\ncheck\nbuild");
  await expect(save).toBeDisabled();
  await guidance.getByRole("button", { name: /실행 파일/ }).click();
  const executable = dialog.getByLabel("실행 파일");
  await expect(executable).toBeFocused();
  await executable.fill("make");
  await dialog.getByRole("button", { name: "인수 추가" }).click();
  await dialog.getByLabel("인수 1").fill("check");
  await expect(save).toBeEnabled();
  await save.click();
  await expect(dialog).toHaveCount(0);
  expect(seen).toHaveLength(1);
  expect(seen[0].body).toMatchObject({ repo: "Example/stratus-monitor", base: "main", test: ["make", "check"],
    auto_pr: true, auto_merge: true, required_checks: ["build", "check"] });
  expect(errors).toEqual([]);
});

test("GitHub URL normalization rejects ambiguous inputs and leaves publication opt-in", async ({ page }) => {
  const { seen, errors } = await simulator(page);
  await page.goto("/#/projects");
  await page.getByRole("button", { name: "Switch to English" }).click();
  await page.locator(".page-title").getByRole("button", { name: "Add project" }).click();
  const dialog = page.getByRole("dialog");
  const save = dialog.getByRole("button", { name: "Add project", exact: true });
  const repo = dialog.getByLabel("GitHub repository");
  await dialog.getByLabel("Project name").fill("Delta");
  await dialog.getByLabel("Project path").fill("/srv/delta");
  await expect(save).toBeEnabled();
  for (const bad of ["https://github.com.evil/example/delta", "https://token@github.com/example/delta",
    "https://github.com/example/delta?secret=value", "https://github.com/example/delta#readme",
    "https://github.com/example/other/../delta", "https://github.com/example/delta/tree/main",
    "example-/delta", "example/.", "example/..", "example/delta.git.git"]) {
    await repo.fill(bad);
    await expect(save).toBeDisabled();
    await expect(repo).toHaveAttribute("aria-invalid", "true");
  }
  await repo.press("Enter");
  expect(seen).toHaveLength(0);
  await repo.fill("git@github.com:Example/Delta.git");
  await dialog.getByLabel("Create pull requests automatically").check();
  await expect(repo).toHaveValue("Example/Delta");
  await dialog.getByRole("textbox", { name: /^Base branch/ }).fill("origin/main");
  await expect(dialog.getByRole("status")).toContainText("branch");
  await dialog.getByLabel("Create pull requests automatically").uncheck();
  await expect(save).toBeEnabled();
  await repo.fill("https://github.com/Example/Delta/");
  await repo.press("Enter");
  await expect(dialog).toHaveCount(0);
  expect(seen).toHaveLength(1);
  expect(seen[0].body).toMatchObject({ repo: "Example/Delta", auto_pr: false, auto_merge: false });
  expect(errors).toEqual([]);
});

test("editing a local worktree preserves its empty base unless publishing is requested", async ({ page }) => {
  const { state, seen, errors } = await simulator(page);
  Object.assign(state.projects[0], { repo: "", base: "", auto_pr: false, required_checks: [] });
  await page.goto("/#/projects/p1");
  await page.getByRole("button", { name: "Switch to English" }).click();
  await page.getByRole("button", { name: "Edit", exact: true }).click();
  const dialog = page.getByRole("dialog");
  const save = dialog.getByRole("button", { name: "Save changes" });
  const publish = dialog.getByLabel("Create pull requests automatically");
  await dialog.getByLabel("Project name").fill("Local worktree");
  await expect(save).toBeEnabled();
  await publish.check();
  await expect(save).toBeDisabled();
  const guidance = dialog.getByRole("status");
  await guidance.getByRole("button", { name: /repository/ }).click();
  await expect(dialog.getByLabel("GitHub repository")).toBeFocused();
  await guidance.getByRole("button", { name: /branch/ }).click();
  await expect(dialog.getByRole("textbox", { name: /^Base branch/ })).toBeFocused();
  await publish.uncheck();
  await save.click();
  await expect(dialog).toHaveCount(0);
  expect(seen[0].body).toEqual({ name: "Local worktree" });
  expect(errors).toEqual([]);
});

test("task guidance identifies missing or oversized instructions using UTF-8 bytes", async ({ page }) => {
  const { seen, errors } = await simulator(page);
  await page.goto("/#/tasks");
  await page.getByRole("button", { name: "Switch to English" }).click();
  await page.getByRole("button", { name: "New task" }).click();
  const dialog = page.getByRole("dialog");
  const reasons = dialog.getByRole("status");
  const save = dialog.getByRole("button", { name: "Enqueue task" });
  await reasons.getByRole("button", { name: /project/i }).click();
  const project = dialog.getByRole("combobox", { name: "Project", exact: true });
  await expect(project).toBeFocused();
  await project.selectOption("p1");
  await reasons.getByRole("button", { name: /instructions/i }).click();
  const instructions = dialog.getByRole("textbox", { name: "Instructions", exact: true });
  await expect(instructions).toBeFocused();
  await instructions.fill("가".repeat(21_334));
  await expect(save).toBeDisabled();
  await expect(reasons).toContainText("64,000");
  await instructions.fill("가".repeat(21_333) + "a");
  await expect(save).toBeEnabled();
  expect(seen).toHaveLength(0);
  expect(errors).toEqual([]);
});
