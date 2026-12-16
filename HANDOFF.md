# Handoff

The original remote was empty. The first main commit was `c255107`.
Development started on `development/catdori`. Review the ledger in
[PROGRESS.md](PROGRESS.md) and reconcile it with the working copy and GitHub.

```sh
git status -sb
git log -8 --oneline --decorate
git ls-remote --heads --tags origin
gh pr list --state all
gh run list --limit 10
```

Milestones include source analysis at `62df5be`, first runtime, worker, routing
and Git support at `2053b80`, coordination and storage at `37cf801` and
embedded CLI/dashboard integration at `8f02e4d`. Later commits refine
recovery, operator controls, release packaging and tests.

Use a private temporary home and the pinned dependency manifests to test.
Run `make check`, the browser and compiled integration tests and package
verification before publication. The local provider is a simulator and cannot
certify a user's provider pricing, credentials or quotas. Treat an unknown
worker outcome as unresolved until the original worker reconciles it.

Verify the exact reviewed PR SHA and all required checks again before merging.
After a merge fast-forward the clean local default branch, retest its exact
commit and package only from a clean checkout. Never publish a tag to reserve
a name, bypass a failed check, or delete an unmerged branch. Use a separate
release record for final merge and artifact hashes, which cannot be embedded
in their own source commit.
