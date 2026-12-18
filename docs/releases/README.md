# Release runbook

A version in [VERSION](../../VERSION) selects a package candidate. Only a
verified tag on the integrated default branch and a published GitHub Release
constitute a distribution. See the release notes for [1.2.0](v1.2.0.md), [1.1.0](v1.1.0.md) and [1.0.0](v1.0.0.md).
[Verification](../testing/README.md) lists what each test actually exercises.

The [1.0.0 source report](../../CatDori-v1.0.0-summary.ko.toon) records development
measurements and independent review findings. The corresponding release
asset has the same name and adds the final review, merge, CI, platform and
checksum evidence. Its digest is recorded separately so that the source
and its own release metadata never need to reference their own hash.

## Review the proposed commit

1. Reconcile the branch, status, diff and open PRs with [PROGRESS.md](../../PROGRESS.md).
   Preserve unrelated work. Make changes on a development branch.
2. Run the clean build, vet, race, browser, installation, real OMP, SSH and
   endurance checks locally. Record outputs outside the source tree. Inspect
   all skips and use the Linux process suite for the optional integrations.
3. Open a PR. Review the exact tip independently, including failure modes,
   migration compatibility, licensing, tests and scope. Resolve material
   findings. Any new commit invalidates earlier approval of the full change.
4. Confirm the head SHA, expected base branch, mergeability, required reviews,
   CI conclusions and open discussions on GitHub. Observe protection policies.
   Recheck the head immediately before merging and bind the merge to that SHA.
   Never override a failing or absent required check.

[CI](../../.github/workflows/ci.yml) checks the actual PR head. The
[path selector](../../scripts/ci-scope.sh) keeps documentation checks
on small updates, rechecks the dashboard for client changes and runs full
integration checks on core changes. A newer run supersedes an older run on
the same PR. Dependencies are keyed by the Go sums and npm locks.

## Verify the integrated artifact

After merging, fast-forward a clean checkout of `main`. Verify the merged
commit and repeat the gates. Inspect the main CI run. A change to VERSION
also starts [release verification](../../.github/workflows/release.yml).
A maintainer can run that workflow on the intended main revision if needed.
It builds packages and uploads a short-lived Actions artifact for native
smoke tests. The workflow has read-only repository permissions.

```bash
test -z "$(git status --porcelain)"
git rev-parse HEAD
make package VERSION="$(cat VERSION)"
node scripts/smoke.mjs
(cd dist && sha256sum --strict --check SHA256SUMS)
CATDORI_E2E_BIN="$PWD/dist/catdori-linux-amd64" npm --prefix web run test:hub
./scripts/verify-integrations.sh
```

These commands assume the Linux amd64 release host and a provisioned browser.
Run the native smoke script on each OS and architecture with a complete copy of
the same bundle. On Windows use Node.js on the target architecture. Check all
hashes and metadata against the main SHA. Record hardware, toolchain, exercise
duration and limitations. Confirm the candidate actually starts and stops
with a temporary home, rejects anonymous API access and serves the dashboard
and notices. A failed native job requires diagnosis before publication.

| Asset | Use |
| --- | --- |
| `catdori-linux-amd64`, `catdori-linux-arm64` | Primary deployment executables |
| `catdori-darwin-amd64`, `catdori-darwin-arm64` | macOS executables |
| `catdori-windows-amd64.exe`, `catdori-windows-arm64.exe` | Windows executables |
| `install.sh` | Non-root Ubuntu and macOS installation |
| `BUILD.json` | Version, source SHA, clean status, targets, Go and Node versions and lock hashes |
| `THIRD_PARTY_NOTICES.txt` | Included notices and license texts |
| `SHA256SUMS` | Exact GNU SHA-256 list for the previous nine files |

## Publish and verify

Create an annotated tag for the verified main commit only after checking for
existing tags and releases. Push the tag without rewriting history. Create a
release draft using that existing tag. Attach the checked distribution, Korean
TOON report and verification record. Keep post-merge report digests separate
from the fixed distribution manifest. Check uploaded names, lengths and
SHA-256 digests, then publish. Download the public files into a separate
directory, verify the manifest and try the pinned installer and updater with
a temporary home. Confirm the tag resolves to the tested commit.

If blocked, keep local packages and evidence with the exact SHA and identify
the missing permission or check. Leave unmerged branches intact. Retire only
the project-owned development branch after confirming its head is an ancestor
of main. If a published version is defective, document the incident, use
[rollback](../operations/update.md) and prepare a separately verified patch
release. Never move an existing release tag.
