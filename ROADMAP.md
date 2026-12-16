# Roadmap

[PROGRESS.md](PROGRESS.md) tracks the requested phases and evidence. The
initial release targets a single Linux hub with multiple independently
recoverable local or SSH workers. Its gates cover actual OMP RPC, worker
recovery, independent Git verification, dashboard controls, backups and
updates. A tag requires an integrated, tested default branch.

Future work should follow operating evidence.

- Measure long-lived installations before choosing an archive and retention
  policy for task history, tokens and transcripts. Preserve accounting totals.
- Expand native regression coverage for additional OMP and Superkit releases
  before widening compatibility ranges.
- Exercise deployments with enterprise identities, dedicated bot accounts and
  provider-specific quota reporting when those environments are available.
- Evaluate separately sandboxed workers for untrusted repositories and
  stronger artifact provenance for organizations with a signing identity.
