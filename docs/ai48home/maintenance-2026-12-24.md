# Upstream refresh fallback maintenance — 2026-12-24 WIB

## Scope

Reviewed upstream `711f006..17e3d836`; this PR selectively adapts only
`a4c8da3ab9f5f4c01d8e82ac4ea1e50d98a172ca` (remove unreachable refresh fallback).
The other SDK credential/scheduling/grant migrations are NOT covered.
Baseline: `ac511158acf9c1b7479bd71315e20c08505000dc`.

## Combined resolution

The fork already added `errRefreshMasterUnavailable` and process-incarnation/
leadership fencing. Upstream deletes the duplicate missing-master branch; retain
the fork's final sentinel instead of replacing it with an upstream generic error.
Missing-master and demoted-master paths therefore share the stable sentinel and
never perform an OAuth exchange. No textual merge conflict; semantic adaptation
was reviewed against fork refresh history. Keep forwarded structured errors,
fail-closed synchronization, refresh serialization and Home-owned credential state.
No changes to branding, organization/quota extensions, billing, mTLS, DB-backed
runtime, public API payloads, UI architecture or Rust worker ownership.

## Database

Actual fork `currentDatabaseVersion=31`, upstream `22`. Effective version remains
**31 -> 31**; no schema changes or migration edits, renumbering, or new migration.
Focused migration tests cover isolated SQLite bootstrap/upgrade and version gates.
PostgreSQL and production databases were not used.

## Actual checks (same environment, exact origin baseline vs integration)

- `go build -o test-output ./cmd/home && rm test-output`: PASS / PASS.
- `go test ./internal/cluster -run 'Test.*(Refresh|Demoted|Migration|DatabaseVersion)' -count=1 -timeout=120s`: PASS / PASS.
- `go vet ./internal/cluster`: baseline FAIL (`refresh.go:177:2: unreachable code`), integration PASS.
- Identical new regression temporarily applied to baseline:
  `go test ./internal/cluster -run '^TestRefreshControllerMissingMasterReturnsSentinel$' -count=1 -timeout=60s`:
  baseline FAIL (generic error, zero token calls), integration PASS.
  Temporary baseline fixture was removed afterward.
- `go test ./internal/cluster/management -run TestConfigV8ExecutionLifecycleAllProviders -count=1 -timeout=90s`: PASS / PASS.
- `go test ./internal/userapi -run 'TestUser(RequestLogsOwnershipAndSafeSummary|BillingBalanceRoutesAuthenticationAndValidation|AnalyticsDateRange)$' -count=1 -timeout=90s`:
  FAIL / FAIL on the same three pre-existing tests. Keep this PR DRAFT, not ready.
- Fresh UI baseline `fd8238e`: `bun install --frozen-lockfile && bun run test`
  PASS, 1644 tests, zero failures; no slow production build.
- Fresh Rust worker baseline `311fd2211`: `cargo test --locked --all-targets`
  PASS (508 library plus 36 other tests, one ignored); `cargo fmt --all --check`
  PASS; strict Clippy FAIL with six existing diagnostics. No worker edits here.

Disk checked before builds; no ENOSPC. No deployment, restart, production writes,
main push, force push or automatic merge. Local-main pull merges are separate from
this exact-origin maintenance branch. Full-provider/browser/live acceptance is not
claimed. Detailed external command logs: `.maintenance/*-20261223.log`.
