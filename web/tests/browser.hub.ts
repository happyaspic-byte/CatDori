// A real, disposable embedded Go hub. No bot, model, GitHub or SSH credentials.
import { expect, test } from "@playwright/test";
import { execFileSync, spawn } from "node:child_process";
import { once } from "node:events";
import { mkdtemp, readFile, rm } from "node:fs/promises";
import { createServer } from "node:net";
import { tmpdir } from "node:os";
import { join, resolve } from "node:path";

async function freeLoopback() {
  const listener = createServer().listen(0, "127.0.0.1");
  await once(listener, "listening");
  const address = listener.address();
  listener.close();
  await once(listener, "close");
  if (!address || typeof address === "string") throw new Error("Could not reserve a local port");
  return `127.0.0.1:${address.port}`;
}

test("embedded hub login, WebSocket invalidations, queue mutation, policy, schedules and logout", async ({ page, context }) => {
  const home = await mkdtemp(join(tmpdir(), "catdori-e2e-"));
  const env = { HOME: home, USERPROFILE: home, CATDORI_HOME: join(home, "state"), PATH: home };
  const bin = resolve(process.env.CATDORI_E2E_BIN ?? "../bin/catdori");
  const listen = await freeLoopback();
  const base = "http://" + listen;
  const opts = { env, cwd: home, stdio: "ignore" as const };
  execFileSync(bin, ["init", "--listen", listen], opts);
  execFileSync(bin, ["user", "add", "audit-reader", "--role", "viewer"], opts);
  const server = spawn(bin, ["serve"], opts);
  const done = once(server, "exit");
  const errors: string[] = [];
  page.on("pageerror", err => errors.push(err.name));
  try {
    await expect.poll(async () => {
      if (server.exitCode !== null) throw new Error("Hub exited unexpectedly");
      return fetch(base + "/healthz").then(r => r.ok, () => false);
    }).toBeTruthy();
    await page.goto(base);
    await expect(page.locator("html")).toHaveAttribute("lang", "ko");
    await page.getByRole("button", { name: "Switch to English" }).click();
    await page.locator("#access").fill((await readFile(join(env.CATDORI_HOME, "admin.token"), "utf8")).trim());
    await page.getByRole("button", { name: "Sign in", exact: true }).click();
    await expect(page.locator(".connection")).toHaveText("Live");
    expect((await context.cookies()).some(c => c.httpOnly && c.sameSite === "Strict")).toBe(true);
    const button = (name: string) => page.getByRole("button", { name, exact: true });
    const submit = (name: string) => page.getByRole("dialog").getByRole("button", { name, exact: true }).click();
    const navigate = (name: string) => page.getByRole("navigation").getByRole("link", { name, exact: true }).click();

    // Observe authenticated changes in a second page without an explicit refresh.
    const other = await context.newPage();
    await other.goto(base + "/#/projects");
    await expect(other.locator(".connection")).toHaveText("Live");
    await page.locator(".page-title").getByRole("button", { name: "Add project" }).click();
    await page.getByLabel("Project name").fill("Local e2e");
    // Relative paths are SSH-only. No worker will claim any submitted task.
    await page.getByLabel("Project path on hub").fill("e2e-remote");
    await page.getByLabel(/Persistent mode/).check();
    await page.getByLabel(/Auto-approve tools/).check();
    await submit("Add project");
    await expect(page.getByRole("heading", { name: "Local e2e" })).toBeVisible();
    await expect(other.getByRole("link", { name: "Local e2e" })).toBeVisible();
    await expect(page.getByText("No failures recorded yet.")).toBeVisible();
    await button("New task").click();
    await expect(page.getByLabel(/Thinking level/).locator("option:checked")).toHaveText("Persistent (project default)");
    await expect(page.getByText(/auto-approves file changes/)).toBeVisible();
    await page.getByLabel("Title (optional)").fill("Prepare docs");
    await page.getByLabel("Instructions", { exact: true }).fill("Write a release guide.");
    await page.getByLabel("Priority").fill("62");
    await page.getByLabel("Task type").selectOption("question");
    await submit("Enqueue task");
    await expect(page.getByRole("heading", { name: "Prepare docs" })).toBeVisible();
    await expect(page.locator(".panel-title .badge").first()).toHaveText("Blocked");
    await expect(page.locator(".meta").first()).toContainText("persistent");
    await button("Edit").click();
    await page.getByLabel("Priority").fill("85");
    await page.getByLabel("Title (optional)").fill("Review docs");
    await submit("Save changes");
    await expect(page.getByRole("heading", { name: "Review docs" })).toBeVisible();
    await expect(page.locator(".meta")).toContainText(["85"]);
    await button("Cancel task").click();
    await submit("Cancel task");
    await expect(button("Retry")).toBeVisible();
    await button("Retry").click();
    await expect(button("Cancel task")).toBeVisible();

    await navigate("Settings");
    await expect(page.getByRole("region", { name: "Hub users" })).toContainText("audit-reader");
    await page.getByLabel("Daily budget (USD)").fill("3.25");
    await button("Save policies").click();
    await expect(page.locator(".toast")).toContainText("Hub policies saved.");
    await navigate("Usage & Costs");
    await expect(page.locator(".panel-body")).toContainText(["$3.25"]);
    await navigate("Schedules");
    await button("New schedule").click();
    await page.getByLabel("Schedule name").fill("Daily report");
    await page.getByLabel("Cron expression").fill("0 9 * * 1-5");
    await page.getByLabel("Instructions").fill("Summarize activity.");
    await submit("Save schedule");
    await expect(page.getByRole("heading", { name: "Daily report" })).toBeVisible();
    await button("Delete schedule").click();
    await submit("Delete");
    await expect(page.getByText("No schedules to display")).toBeVisible();
    await button("Sign out").click();
    await submit("Sign out");
    await expect(page.locator("#access")).toBeVisible();
    await expect(other.locator("#access")).toBeVisible();
    await expect(page.evaluate(() => Object.keys(localStorage).sort())).resolves.toEqual(["catdori.lang", "catdori.theme"]);
    expect(errors).toEqual([]);
    await other.close();
  } finally {
    if (server.exitCode === null) server.kill();
    await done;
    await rm(home, { recursive: true });
  }
});
