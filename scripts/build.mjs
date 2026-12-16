// Run after a fresh web build. Go embeds the legal notices and dashboard.
import assert from "node:assert/strict";
import { execFileSync } from "node:child_process";
import {
  lstatSync, mkdirSync, mkdtempSync, readFileSync, readdirSync,
  renameSync, rmSync, writeFileSync,
} from "node:fs";
import { join, resolve } from "node:path";
import { assets, binary, checksum, sums, targets, verify } from "./artifacts.mjs";

const mode = process.argv[2];
assert(["build", "package"].includes(mode), "Expected build or package");
const bundle = mode === "package";
const version = process.argv[3] || process.env.VERSION || "dev";
assert(/^(?:dev|\d+\.\d+\.\d+(?:-[a-zA-Z0-9][a-zA-Z0-9.-]*)?)$/.test(version), "Use dev or a version without v");

const modulePath = "github.com/happyaspic-byte/CatDori";
const goEnv = { ...process.env, GOWORK: "off", CGO_ENABLED: "0", GOAMD64: "v1", GOARM64: "v8.0" };
const run = (name, args, env = goEnv) => execFileSync(name, args, {
  env, encoding: "utf8", stdio: ["ignore", "pipe", "inherit"], maxBuffer: 8 * 1024 * 1024,
}).trim();
const go = (...args) => run("go", args);
const native = `${go("env", "GOHOSTOS")}-${go("env", "GOHOSTARCH")}`;
const platforms = bundle ? targets : [native];
const targetEnv = target => {
  const [GOOS, GOARCH] = target.split("-");
  return { ...goEnv, GOOS, GOARCH };
};

function source() {
  const git = (...args) => run("git", args);
  return { commit: git("rev-parse", "--verify", "HEAD"), dirty: git("status", "--porcelain") !== "" };
}

// Enumerate the actual build dependency graph for every requested target,
// including platform-specific libraries that the host itself never imports.
function thirdParty() {
  const modules = new Map();
  for (const target of platforms) {
    const list = run("go", [
      "list", "-mod=readonly", "-deps", "-f",
      "{{with .Module}}{{if not .Main}}{{.Path}}\t{{.Version}}\t{{.Dir}}{{end}}{{end}}",
      "./cmd/catdori",
    ], targetEnv(target));
    for (const row of list.split(/\r?\n/)) {
      if (!row) continue;
      const [path, tag, dir] = row.split("\t");
      assert(path && tag && dir, `Missing module metadata for ${path}`);
      modules.set(`${path}@${tag}`, dir);
    }
  }

  const read = path => readFileSync(path, "utf8").trim();
  const text = [read("THIRD_PARTY_NOTICES.md"), "Go standard library and runtime", read(join(go("env", "GOROOT"), "LICENSE"))];
  for (const key of [...modules.keys()].sort()) {
    const dir = modules.get(key);
    const files = readdirSync(dir).filter(file =>
      /^(?:LICEN[CS]E|COPYING|NOTICE|PATENTS)(?:[.-].*)?$/i.test(file) &&
      lstatSync(join(dir, file)).isFile());
    assert(files.some(file => /^(?:LICEN[CS]E|COPYING)(?:[.-]|$)/i.test(file)), `Missing license for ${key}`);
    for (const file of files.sort()) text.push(`${key} / ${file}\n\n${read(join(dir, file))}`);
  }
  text.push("Embedded dashboard", read("web/dist/licenses.txt"));
  const notices = text.join("\n\n----------------------------------------\n\n") + "\n";
  writeFileSync("web/dist/THIRD_PARTY_NOTICES.txt", notices);
  return { notices, modules };
}

function compile(target, path, modules) {
  console.log(`Building CatDori ${version} for ${target}`);
  run("go", [
    "build", "-mod=readonly", "-trimpath", "-buildvcs=false",
    "-ldflags", `-s -w -buildid= -X ${modulePath}/internal/instance.Version=${version}`,
    "-o", path, "./cmd/catdori",
  ], targetEnv(target));
  const info = JSON.parse(go("version", "-m", "-json", path));
  assert.equal(info.Path, `${modulePath}/cmd/catdori`);
  const settings = Object.fromEntries(info.Settings.map(({ Key, Value }) => [Key, Value]));
  assert.equal(`${settings.GOOS}-${settings.GOARCH}`, target);
  assert.equal(settings.CGO_ENABLED, "0");
  for (const dep of info.Deps) {
    assert(!dep.Replace && modules.has(`${dep.Path}@${dep.Version}`), `Unaccounted module ${dep.Path}`);
  }
}

assert(lstatSync("web/dist/index.html").isFile(), "Build the dashboard before compiling");
const initial = bundle ? source() : null;
if (bundle && /^\d+\.\d+\.\d+$/.test(version)) {
  assert(!initial.dirty, "Build a stable release from a clean checkout");
}
const { notices, modules } = thirdParty();
go("mod", "verify");
if (!bundle) {
  mkdirSync("bin", { recursive: true });
  compile(native, `bin/catdori${native.startsWith("windows-") ? ".exe" : ""}`, modules);
} else {
  const out = resolve(process.env.CATDORI_DIST || "dist");
  mkdirSync(out, { recursive: true });
  assert(lstatSync(out).isDirectory(), "Use a real artifact directory");
  const stage = mkdtempSync(join(out, ".staging-"));
  try {
    for (const target of targets) compile(target, join(stage, binary(target)), modules);
    assert.deepEqual(source(), initial, "Checkout changed while building");
    const metadata = {
      version, ...initial, targets, go: go("env", "GOVERSION"), node: process.version,
      go_sum_sha256: checksum("go.sum"), web_lock_sha256: checksum("web/package-lock.json"),
    };
    writeFileSync(join(stage, "BUILD.json"), JSON.stringify(metadata, null, 2) + "\n");
    writeFileSync(join(stage, "THIRD_PARTY_NOTICES.txt"), notices);
    writeFileSync(join(stage, "install.sh"), readFileSync("install.sh"), { mode: 0o755 });
    writeFileSync(join(stage, "SHA256SUMS"), sums(stage));
    verify(stage);
    for (const name of [...assets, "SHA256SUMS"]) renameSync(join(stage, name), join(out, name));
    console.log(`Verified six builds at ${verify(out).commit} in ${out}`);
  } finally {
    rmSync(stage, { recursive: true, force: true });
  }
}
