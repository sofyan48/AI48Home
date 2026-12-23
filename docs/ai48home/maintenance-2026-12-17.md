# Upstream maintenance — 2026-12-17

Origin baseline: f565b6bc53f46101157eab1391e5cf4a9c708dc1. Existing maintenance PR retained; origin/main and its remote maintenance branch reconciled by ordinary merge before edits (already current).

Inspected upstream range: 711f006..17e3d83. Selectively combined 825fb1b, d2090da and 00fa317: bounded elections, exact-process leadership leases, stale election fencing, negotiated subscription heartbeats and demoted refresh rejection. Clean three-way application; no conflict markers or blanket ours/theirs. Existing fork credential refresh, quota guard, organizations, billing ownership, retirement filtering, branding, database runtime and mTLS remain. English/Chinese fork API docs describe additive response fields and legacy worker compatibility. Current Rust worker does not negotiate the new heartbeat; legacy mode remains available.

Not a full merge of the new tip: shared CPA SDK credential/scheduler/refresh refactors require adaptation of fork quota guards, weighted reservations and organization accounting. They are not claimed covered. Upstream schema 22 includes a Codex grant-claim migration; it is not imported by these lifecycle-only changes. Actual fork schema remains 31 -> 31, with migration content/order untouched. Any future combined schema adoption must use 32 rather than reuse 22 or downgrade 31.

Identical environment on fresh detached origin baseline and integration:

- `go build -o test-output ./cmd/home && rm test-output`: PASS/PASS.
- `go test ./internal/registry ./internal/home ./internal/config ./internal/auth/antigravity ./internal/respserver/get -count=1 -timeout=120s`: PASS/PASS.
- `go test ./internal/cluster -run 'Test.*(Migration|DatabaseVersion)' -count=1 -timeout=90s`: PASS/PASS, isolated SQLite fixtures only.
- `go test ./internal/cluster ./internal/cluster/management ./internal/respserver ./internal/respserver/subscribe -run 'Test.*(Coordinator|Master|Lease|Election|Rebalance|Subscription|Heartbeat|Demoted)' -count=1 -timeout=120s`: PASS/PASS; subscribe has no matching names, so its complete package was additionally run and passed.
- `go test ./internal/cluster -run 'Test.*(Organization|Billing.*Owner|QuotaGuard|RefreshController)' -count=1 -timeout=90s`: integration PASS.
- Focused userapi request-log ownership, billing date-range validation and analytics tests: same three failures on baseline and integration. Not fixed or weakened.

PR remains draft because existing userapi/CI failures remain. PostgreSQL live integration and live provider acceptance were not established. No production database, deployment or restart was touched.
