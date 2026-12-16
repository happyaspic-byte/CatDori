// Shared naming and verification for build hosts and native CI runners.
import assert from "node:assert/strict";
import { createHash } from "node:crypto";
import { lstatSync, readFileSync } from "node:fs";
import { join } from "node:path";

export const targets = ["linux", "darwin", "windows"].flatMap(os =>
  ["amd64", "arm64"].map(arch => `${os}-${arch}`));
export const binary = target => `catdori-${target}${target.startsWith("windows-") ? ".exe" : ""}`;
export const assets = [...targets.map(binary), "BUILD.json", "install.sh", "THIRD_PARTY_NOTICES.txt"].sort();
export const checksum = file => createHash("sha256").update(readFileSync(file)).digest("hex");

export function sums(dir) {
  return assets.map(name => {
    const file = join(dir, name);
    assert(lstatSync(file).isFile(), `Missing regular file ${name}`);
    return `${checksum(file)}  ${name}\n`;
  }).join("");
}

export function verify(dir) {
  assert.equal(sums(dir), readFileSync(join(dir, "SHA256SUMS"), "utf8"), "Artifact checksum mismatch");
  const metadata = JSON.parse(readFileSync(join(dir, "BUILD.json"), "utf8"));
  assert.deepEqual(metadata.targets, targets);
  if (process.env.GITHUB_SHA) assert.equal(metadata.commit, process.env.GITHUB_SHA);
  return metadata;
}
