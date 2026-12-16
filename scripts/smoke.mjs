// Exercise a real release artifact on a native host. It must be possible to
// initialize and operate the hub before a user installs OMP or configures bots.
import assert from "node:assert/strict";
import { execFileSync } from "node:child_process";
import { once } from "node:events";
import { chmodSync, mkdtempSync, readFileSync, rmSync } from "node:fs";
import { createServer } from "node:net";
import { tmpdir } from "node:os";
import { join, resolve } from "node:path";
import { binary, targets, verify } from "./artifacts.mjs";

const os = process.platform === "win32" ? "windows" : process.platform;
const arch = process.arch === "x64" ? "amd64" : process.arch;
const native = `${os}-${arch}`;
const target = process.env.TARGET || native;
assert(targets.includes(target), `Unknown platform ${target}`);
assert.equal(target, native, "Use a native runner for each binary");
const packaged = process.argv[2] !== "--local";
const dist = resolve(process.env.CATDORI_DIST || "dist");
const version = packaged ? verify(dist).version : process.env.VERSION || "dev";
const path = packaged ? join(dist, binary(target)) : resolve(`bin/catdori${os === "windows" ? ".exe" : ""}`);

// GitHub's zipped artifacts do not retain executable permission bits.
if (packaged && os !== "windows") chmodSync(path, 0o755);
const listener = createServer();
listener.listen(0, "127.0.0.1");
await once(listener, "listening");
const listen = `127.0.0.1:${listener.address().port}`;
await new Promise(resolve => listener.close(resolve));

const home = mkdtempSync(join(tmpdir(), "catdori-release-"));
const cli = (...args) => JSON.parse(execFileSync(path, ["--home", home, "--json", ...args], {
  timeout: 45_000, encoding: "utf8", windowsHide: true, cwd: home,
}));
const get = route => fetch(`http://${listen}${route}`, { signal: AbortSignal.timeout(10_000) });

let initialized = false;
try {
  assert.equal(cli("version").version, version);
  assert.equal(cli("init", "--listen", listen).listen, listen);
  initialized = true;
  assert.equal(cli("start").status, "ok");
  const health = cli("health");
  assert.equal(health.status, "ok");
  assert.equal(health.version, version);
  assert.equal((await get("/api/v1/health")).status, 401);
  const html = await (await get("/")).text();
  assert.match(html, /<title>CatDori<\/title>/i);
  const asset = html.match(/src="(\/assets\/[^"]+\.js)"/)?.[1];
  assert(asset, "Missing embedded dashboard entry");
  assert((await (await get(asset)).arrayBuffer()).byteLength > 1024, "Missing bundled code");
  const notices = await (await get("/THIRD_PARTY_NOTICES.txt")).text();
  assert.match(notices, /oh-my-pi\/sdk\/go\/omp-rpc@/);
  if (packaged) assert.equal(notices, readFileSync(join(dist, "THIRD_PARTY_NOTICES.txt"), "utf8"));
  assert.equal(cli("restart").status, "ok");
  assert.equal(cli("status").version, version);
} finally {
  if (initialized) assert.equal(cli("stop").stopped, true);
  rmSync(home, { recursive: true, force: true, maxRetries: 5 });
}
console.log(`Verified CatDori ${version} on ${target}`);
