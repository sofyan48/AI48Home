# Quota projection maintenance — 2026-12-25 WIB

## Scope and reconciliation

Fresh fork baseline: `20c061e5d898bc4e4253bd7899746b9c21c95494`.
Original clean main fetched origin and successfully ran
`git -c pull.rebase=false pull origin main --no-ff`; local-only merge is
`c0bc26bcb3b94f400a3284aa74eb8bb6f9edc210`, with origin/main ancestry verified.
PR #6 is actually merged (2026-12-24); no open maintenance PR was present.

Reviewed upstream range `711f006..17e3d836`; this change selectively adapts
`c7c04188bb65f31e1610f9d5a8026bb4789b15f9` only. Full tip coverage is NOT claimed.
Ancestry and `git cherry` patch equivalence were checked. The stale-election
fix `00fa317` is semantically present already: coordinator and database-time
sources match upstream despite the adapted commit having a different patch ID.

## Combined resolution and preserved features

Upstream uses the newer `Auth.AntigravityCredential()` interface, absent from the
fork's pinned SDK architecture. Construct a read-only SDK auth view from the
existing attributes/metadata instead; reuse the already pinned v8.1.23 quota
resolver without upgrading dependencies or replacing fork credential code.
Preserve normalized quota project in the secret-free runtime projection, and raw
project fields so control characters cannot become valid fallback IDs by trimming.
No textual merge conflicts; this is an explicit semantic conflict adaptation.

Keep Copilot expiry/fingerprints, request-scoped errors, weights/retries,
Antigravity capability hints, full credential persistence barriers, leadership
fencing, organization extensions, billing, branding, mTLS, and database ownership.
No public API shape or UI/Rust-worker changes. Tests verify override precedence,
legacy aliases, invalid values, route fingerprint parity, override removal,
secret-free projections and unchanged authoritative metadata. Existing Home/worker
execution lifecycle contract remains compatible.

## Database

Actual fork `currentDatabaseVersion=31`, upstream `22`; effective **31 -> 31**.
No schema, migration contents/order or version edits; no unnecessary daily bump.
Migration tests run only against isolated SQLite fixtures. No production DB writes.
PostgreSQL migration acceptance was not run.

## Real verification: exact origin baseline / integration

- `go build -o test-output ./cmd/home && rm test-output`: PASS / PASS.
- `go vet ./internal/cluster`: PASS / PASS.
- `go test ./internal/cluster -run 'Test.*(Projection|Refresh|Demoted|Migration|DatabaseVersion)' -count=1 -timeout=120s`: PASS / PASS.
- `go test ./internal/cluster/management -run TestConfigV8ExecutionLifecycleAllProviders -count=1 -timeout=90s`: PASS / PASS.
- Identical new fixture, temporarily copied into baseline then removed:
  `go test ./internal/cluster -run 'TestAntigravityQuotaProjection' -count=1 -timeout=90s`:
  baseline FAIL (lost quota/fingerprint/removal behavior), integration PASS.
- `go test ./internal/userapi -run 'TestUser(RequestLogsOwnershipAndSafeSummary|BillingBalanceRoutesAuthenticationAndValidation|AnalyticsDateRange)$' -count=1 -timeout=90s`:
  FAIL / FAIL with the same pre-existing failures. PR remains DRAFT.
- Current UI baseline `fd8238e`: `bun run test` PASS, 1644 passed/0 failed;
  no production build.
- Current worker baseline `311fd2211`: `cargo test --locked --all-targets` PASS;
  `cargo fmt --all --check` PASS; strict `cargo clippy --locked --all-targets -- -D warnings`
  FAIL with six existing diagnostics. No worker integration change to compare.

Disk checked before builds (9.9 GiB available); no ENOSPC. Browser, live-provider
and PostgreSQL validation not performed. Home SDK/grant/schema integration backlog,
UI billing/diagnostic/session adapters and worker provider parity are not covered.
No deployment/restart, main push, force push or auto-merge. External exact logs:
`.maintenance/checks-20261224.json` and `*-20261224.log`.
