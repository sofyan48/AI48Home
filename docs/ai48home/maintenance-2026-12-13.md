# Maintenance verification: 2026-12-13 UTC

## Baseline and coverage

- Fresh `origin/main`: `f565b6bc53f46101157eab1391e5cf4a9c708dc1`; integration before this documentation commit: `8e684d625b1a233c39c04a0a8232269d28519f8b`.
- Original clean main: merge-mode pull succeeded (already up to date); `origin/main` is an ancestor of local `3f7563d8ff7b5a9d19a5e36235c9e4172ec304b8`. No new local merge. The exact detached origin baseline, not local main, was tested.
- Open draft #5 reconciled with freshly fetched origin/main using normal merge (already up to date). Upstream tip `711f006c3b3c208a08216bc946f46ee2467694fe` unchanged and is an ancestor of this integration, not of origin/main. The three upstream non-merge patches are still unapplied to main; fetching is not merging.
- Existing combined resolutions retained: retired-model filtering plus epoch-fenced plugin registration; provider-specific user limits plus new thinking-mode assertions. Branding, DB runtime, auth/mTLS, billing and API behavior unchanged today.

## Repeated checks, identical baseline/integration environment

Go 1.26.10, temporary SQLite databases, no production database access:

- `go build -o test-output ./cmd/home && rm test-output`: PASS / PASS.
- `go test ./internal/registry ./internal/home ./internal/config ./internal/auth/antigravity ./internal/respserver/get -count=1 -timeout=120s`: PASS / PASS.
- `go test ./internal/cluster -run 'Test.*(Migration|DatabaseVersion)' -count=1 -timeout=90s`: PASS / PASS (8.668s / 6.288s).
- `go test ./internal/userapi -run 'TestUser(RequestLogsOwnershipAndSafeSummary|BillingBalanceRoutesAuthenticationAndValidation|AnalyticsDateRange)$' -count=1 -timeout=90s`: FAIL / FAIL, same three pre-existing failures. Tests were not weakened.
- Read back GitHub build failure: `TestBillingOverviewPostgresQueries` (user_ID, deleted_user, user_and_text) and `TestUsageObservabilityOverviewClientGroupsPostgresTopN`.
- Reproduced both CI failures on BOTH revisions with `go test ./internal/cluster -run '^Test(BillingOverviewPostgresQueries|UsageObservabilityOverviewClientGroupsPostgresTopN)$' -count=1 -timeout=90s`, against a dedicated ephemeral postgres:16 container bound only to localhost with tmpfs storage. FAIL / FAIL (1.094s / 1.100s); not an upstream integration regression. No production credentials used.
- UI fresh origin `743766b`: frozen Bun install and `bun run test`: 1640 pass, 0 fail. No production build.
- `git diff --check` passes. Disk available about 11 GiB, no ENOSPC.

## Database and readiness

Actual schema constant: fork 31, upstream 21. Effective **31 -> 31**; migration ordering/content unchanged, no new schema update or daily bump. SQLite migration tests pass; focused PostgreSQL query tests above fail equally on baseline. This is not full PostgreSQL acceptance.

Keep PR DRAFT: pre-existing user API and PostgreSQL verification failures; broad quota suite not rerun today. No deploy/restart, force push, direct main push or auto-merge. Logs and exact comparison JSON are stored outside the repository under `.maintenance/`.
