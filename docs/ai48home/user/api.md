# AI48Home User API

This document describes the current DB-backed User API exposed by AI48Home. The User API is separate from the Management API and does not use the Management API secret key.

The v8 upgrade changes the [Management API](../management/api.md) to `/v8/management`; the User API remains under `/user` with the same authentication and resource paths. `/user/api-keys` manages the signed-in user's client access keys. Upstream provider-key groups belong to Management API `/config/api-keys`, and administrator access-key operations use `/access/api-keys` relative to the management base.

Base URL:

```text
http://<host>:<port>/user
```

The browser user workspace is at `/app`, with sign-in at `/app/login`. These UI routes are separate from the `/user` API base.

Home examples usually use port `8327`. An explicit `-addr` takes precedence; otherwise Home uses `node.port` from `cluster.yaml`. The v8 runtime config `server.port` is distributed to CPA nodes and does not configure the Home listener.

## Organization Member Reset Allowance

`GET /user/capabilities` advertises `capabilities.organization_member_reset_allowance: true`.

| Method | Full path | Permission |
| --- | --- | --- |
| `PUT` | `/user/organizations/:org_id/members/:user_id/reset-allowance` | Organization owner only. |
| `POST` | `/user/organizations/:org_id/members/:user_id/period-limits/reset` | Organization owner or the target member themself. |

Both require a normal user session and current membership. Non-members see 404 (including for existing organizations); members attempting another member's reset or any policy configuration get 403 `organization_owner_required`. Owners can configure/reset any current member. `:user_id` is the personal user ID, not the membership row ID.

Configure body: `{"mode":"one_time","amount":3,"expires_at":"2027-01-01T00:00:00Z"}` or `{"mode":"monthly","amount":2}`. `amount` is a required non-negative integer (zero disables consumption). One-time expiry is optional/null and consumption at or after expiry fails. Monthly policies reject non-null expiry; they refill to `amount`, without accumulation, at the next calendar month in the **organization's timezone**, not the personal user's. Reconfiguration replaces the policy and refills it immediately. Reads show effective lazy renewal; consumption persists renewal.

Reset accepts **no body and no query parameters** (even `{}` is invalid). It consumes one allowance and atomically clears first-use starts/advances usage epochs for all and only enabled member windows, including zero-credit limits. Personal reset allowances/windows, other members/organizations, organization-wide windows, balances and historical charges remain unchanged.

Both routes return HTTP 200 `{"member": <user member response>}`. The member includes `user_id`, `role`, existing limit/access fields and `created_at`, plus `reset_allowance: {mode, amount, available, expires_at, renews_at}` and `spend_windows` (four entries with `id`, `limit`, `used`, `remaining`, `mode`, `active`, `reset_at`). Dates are nullable RFC3339 timestamps. Unconfigured allowance: empty mode, zero amounts, null dates. Existing member responses also include `reset_allowance`. `GET /user/organizations/:org_id` now includes `organization.member` with the caller's member response/allowance (existing `organization.spend_limits` remains unchanged), allowing ordinary members to read their policy without owner-only member-list access.

Errors: 400 invalid body/policy (`invalid_reset_allowance_mode`, `invalid_reset_allowance_amount`, `invalid_reset_allowance_expiry` for policy validation); 404 missing organization/member; 409 `reset_allowance_no_enabled_windows` or `reset_allowance_unavailable` (unconfigured, exhausted or expired). Failures do not spend an allowance. Management equivalents are documented in the [Management API](../management/api.md#organization-member-reset-allowance).

## Runtime Model

User records, optional email state, one-time security tokens, mail jobs, API keys, TOTP settings, and passkey entries are stored in the database-backed cluster repository. The `/user/*` route group is registered only when Home is running with the database-backed runtime route set.

API key changes made through the User API update the same `api_key` table used by Home dispatch and publish a config refresh event.

## User Email Configuration

Verified email and password recovery are optional and disabled by default. A usable configuration enables all three capability flags returned by `GET /capabilities`.

```yaml
user-email:
  enabled: true
  public-user-url: "https://home.example.com/app"
  from-address: "no-reply@example.com"
  from-name: "AI48Home"
  sender:
    type: "smtp"
    smtp:
      host: "smtp.example.com"
      port: 587
      username: "smtp-user"
      password-env: "HOME_USER_EMAIL_SMTP_PASSWORD"
      starttls: true
  verification-token-ttl: "24h"
  reset-token-ttl: "30m"
```

Configuration rules:

- `public-user-url` must be an absolute HTTPS URL. Plain HTTP is accepted only for `localhost` or a loopback IP.
- `from-address` must be one mailbox without a display name.
- The first sender implementation is SMTP. Every non-loopback SMTP host must use `starttls: true`; Home requires TLS 1.2 or newer and does not support implicit TLS on port 465. If `username` is configured, `password-env` must name a non-empty environment variable; the password is not stored in `config.yaml`.
- `verification-token-ttl` and `reset-token-ttl` must be positive Go duration strings.
- Missing or invalid settings keep the email capability disabled without preventing Home from starting.
- `user-email` is Home-only configuration and is not forwarded to downstream CPA nodes.
- Home ignores forwarded client-IP headers by default. When an explicit reverse proxy fronts Home, list only that proxy's exact IP addresses or CIDRs in v8 `server.trusted-proxies` (legacy `trusted-proxies`); trust-all networks are rejected, and changes require a restart. This keeps IP-based registration and recovery limits correct without allowing direct clients to spoof their address.
- Disabling the feature keeps existing email state in the database but stops new email changes, verification requests, and recovery requests. Previously issued verify/reset tokens can still be consumed until they expire or are invalidated.

## Authentication

Public routes:

| Method | Path | Description |
| --- | --- | --- |
| `GET` | `/capabilities` | Reports optional User API capabilities. |
| `GET` | `/models` | Returns the public model catalog. |
| `POST` | `/register` | Creates a pending user; returns HTTP 202 without a bearer token. |
| `POST` | `/login` | Password login for users without passkey and without TOTP. |
| `POST` | `/login/totp` | Password plus TOTP login for users with TOTP enabled. |
| `POST` | `/login/passkey` | WebAuthn passkey login, with or without a username. |
| `POST` | `/email/verify` | Consumes an email-verification token. |
| `POST` | `/password/forgot` | Accepts a generic password-recovery request. |
| `POST` | `/password/reset` | Consumes a reset token and sets a new password. |

Passkey login begin/options are also public. Protected `/user/*` routes require a bearer token returned by a successful login response.

Publicly registered users must be approved by an administrator through `POST /v8/management/users/:id/approve`. Until then, password/TOTP login, passkey login begin/finish, and bearer-session authentication (including `/me`) return HTTP 403 with `{"error":"approval_pending","message":"Your account is awaiting administrator approval."}`. Email verification and password reset neither clear approval status nor issue a session. Existing users and administrator-created users remain active.
The bearer token is an RS256 JWT signed with the cluster root CA private key and verified with the cluster root CA public key. Replacing the cluster root CA invalidates previously issued User API tokens.
Bearer tokens also carry the user's current session version. A successful password change, password reset, or Management API password update increments that version and invalidates older bearer tokens. Authenticated password changes return a replacement bearer session for the current client; password reset does not log the user in.
Password values are hashed and verified exactly as provided; leading and trailing whitespace is not trimmed. New bcrypt passwords are limited to 72 UTF-8 bytes.
User API JSON request bodies are limited to 1 MiB.

Supported request headers:

| Header | Value |
| --- | --- |
| `Authorization` | `Bearer <USER_TOKEN>` |

Login priority:

| State | Behavior |
| --- | --- |
| Passkey enabled with TOTP enabled | Plain password login returns `401 passkey_required`; `/login/passkey` and `/login/totp` are both accepted. |
| Passkey enabled without TOTP | Plain password login returns `401 passkey_required`; use `/login/passkey`. |
| TOTP enabled without passkey | Plain password login returns `401 totp_required`; use `/login/totp`. |
| No passkey and no TOTP | Plain password login returns a bearer token. |

Home also adds these response headers on User API routes:

| Header | Description |
| --- | --- |
| `x-cpa-home-version` | Home build version. |
| `x-cpa-home-commit` | Home build commit. |
| `x-cpa-home-build-date` | Home build date. |

## Response Conventions

Most successful delete or simple write operations return:

```json
{ "status": "ok" }
```

Successful login responses return:

```json
{
  "token": "eyJhbGciOiJSUzI1NiIsInR5cCI6IkpXVCJ9...",
  "expires_at": "2026-06-02T10:00:00Z",
  "user": {
    "id": 1,
    "username": "alice",
    "credits": 0,
    "totp_enabled": false,
    "passkey_count": 0,
    "email_status": {
      "configured": true,
      "verified": false,
      "masked": "a***@example.com",
      "recovery_ready": false
    },
    "created_at": "2026-06-02T10:00:00Z",
    "updated_at": "2026-06-02T10:00:00Z"
  }
}
```

User API handlers usually return both a machine-readable `error` code and a human-readable `message`:

```json
{ "error": "invalid_credentials", "message": "invalid credentials" }
```

Validation and authentication failures keep specific safe messages. Server-side `5xx` failures retain their machine-readable code but use the generic message `internal server error` so database and implementation details are not exposed publicly.

Common errors:

```json
{ "error": "bearer_token_required", "message": "bearer token is required" }
{ "error": "invalid_token", "message": "invalid token" }
{ "error": "passkey_required", "message": "passkey is required" }
{ "error": "totp_required", "message": "totp code is required" }
{ "error": "invalid_body", "message": "username is required" }
```

## Registered Routes

The table below is extracted from the User API route group registered by `internal/userapi/handler.go`.

| Method | Path |
| --- | --- |
| `GET` | `/capabilities` |
| `GET` | `/models` |
| `GET` | `/models/accessible` |
| `POST` | `/register` |
| `POST` | `/login` |
| `POST` | `/login/passkey/begin` |
| `POST` | `/login/passkey/options` |
| `POST` | `/login/totp` |
| `POST` | `/login/passkey` |
| `GET` | `/me` |
| `PATCH` | `/me` |
| `PATCH` | `/password` |
| `POST` | `/password` |
| `POST` | `/password/forgot` |
| `POST` | `/password/reset` |
| `PUT` | `/email` |
| `DELETE` | `/email` |
| `POST` | `/email/verification` |
| `POST` | `/email/verify` |
| `GET` | `/totp` |
| `POST` | `/totp` |
| `POST` | `/totp/show` |
| `POST` | `/totp/bind` |
| `DELETE` | `/totp` |
| `GET` | `/billing/overview` |
| `GET` | `/billing/charges` |
| `GET` | `/billing/balance-records` |
| `POST` | `/billing/recharge` |
| `GET` | `/chat/conversations` |
| `DELETE` | `/chat/conversations` |
| `GET` | `/chat/conversations/:id` |
| `PUT` | `/chat/conversations/:id` |
| `DELETE` | `/chat/conversations/:id` |
| `GET` | `/api-keys` |
| `POST` | `/api-keys` |
| `POST` | `/api-key` |
| `PATCH` | `/api-keys` |
| `PATCH` | `/api-key` |
| `PATCH` | `/api-keys/:id` |
| `PATCH` | `/api-key/:id` |
| `DELETE` | `/api-keys` |
| `DELETE` | `/api-key` |
| `DELETE` | `/api-keys/:id` |
| `DELETE` | `/api-key/:id` |
| `GET` | `/organizations` |
| `GET` | `/organizations/:org_id` |
| `PATCH` | `/organizations/:org_id` |
| `GET` | `/organizations/:org_id/members` |
| `POST` | `/organizations/:org_id/members` |
| `PATCH` | `/organizations/:org_id/members/:user_id` |
| `DELETE` | `/organizations/:org_id/members/:user_id` |
| `GET` | `/organizations/:org_id/api-keys` |
| `POST` | `/organizations/:org_id/api-keys` |
| `PATCH` | `/organizations/:org_id/api-keys/:key_id` |
| `DELETE` | `/organizations/:org_id/api-keys/:key_id` |
| `GET` | `/organizations/:org_id/billing/charges` |
| `GET` | `/organizations/:org_id/billing/balance-records` |
| `POST` | `/organizations/:org_id/billing/recharge` |
| `GET` | `/organizations/:org_id/billing/recharge-request` |
| `GET` | `/organizations/:org_id/analytics` |
| `GET` | `/organizations/:org_id/request-logs` |
| `POST` | `/passkeys/begin` |
| `POST` | `/passkey/begin` |
| `POST` | `/passkeys/options` |
| `POST` | `/passkey/options` |
| `POST` | `/passkeys` |
| `POST` | `/passkey` |
| `DELETE` | `/passkeys` |
| `DELETE` | `/passkey` |
| `DELETE` | `/passkeys/:id` |
| `DELETE` | `/passkey/:id` |

## Account

### GET `/capabilities`

Reports whether the current Home configuration supports optional email registration, email verification, and password recovery. This route does not expose SMTP settings or user data.

Example response:

```json
{
  "capabilities": {
    "email_registration": true,
    "email_verification": true,
    "password_recovery": true,
    "profile_edit": true,
    "model_catalog": true,
    "request_logs": true,
    "chat_history": true
  },
  "server_info": {
    "home_version": "v1.2.3",
    "home_commit": "abcdef0",
    "home_build_date": "2026-07-20",
    "cpa_public_url": "https://cpa.example.com/v1"
  }
}
```

`server_info.cpa_public_url` is an optional string, omitted when `user-panel.cpa-public-url` is empty or unset. Configure it in DB config (for example, `PUT /v8/management/config/user-panel/cpa-public-url` with a JSON string). The `user-panel` root is unchanged in legacy and v8 layouts:

```yaml
user-panel:
  cpa-public-url: "https://cpa.example.com/v1"
```

Nonempty values must be absolute HTTP/HTTPS URLs without credentials; surrounding whitespace is trimmed for display. This is display-only public metadata, not a listener address, cluster setting, or downstream CPA runtime configuration, and is not forwarded to CPA nodes. Empty string clears the displayed URL. `config.yaml` is an import/export exchange format, not the runtime source of truth.

The three email flags are `false` when `user-email.enabled` is false or the mail configuration is incomplete or invalid. Older Home versions may return `404` because this route does not exist.

`model_catalog` is always `true` on a Home build that serves `/user/models`; it is absent on older builds. Clients should read it instead of calling the catalog route and treating a `404` as an outage.

### POST `/register`

Creates a user account, stores a bcrypt password hash, and returns a bearer token.

Example request:

```json
{
  "username": "alice",
  "password": "secret",
  "email": "alice@example.com"
}
```

Fields:

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `username` | string | yes | Username. Aliases: `user_name`, `user-name`. |
| `password` | string | yes | Plaintext password used to create the stored password hash. |
| `email` | string | no | Optional email. Accepted only when `email_registration` is true. It is normalized and starts unverified; it does not reserve ownership until verification succeeds. |

Response: HTTP **202 Accepted**, with no bearer token or session:

```json
{"approval_pending":true,"message":"Your account is awaiting administrator approval."}
```

The account is persisted with `approval_pending: true`; this flag cannot be overridden by registration input. The client should show the message rather than enter the authenticated workspace. After administrator approval, the user can log in normally.

When an email is supplied, Home applies verification-delivery limits and attempts to queue a message asynchronously; an already-owned address or a limited request is accepted without sending. Registration success does not mean the email is verified or ready for recovery.

All registration attempts are limited per source IP and globally, including username-only registration. Verification delivery has its own target-email limits. A limited response is `429 registration_rate_limited` with `Retry-After`.

Common errors:

```json
{ "error": "user_exists", "message": "user already exists" }
{ "error": "email_feature_unavailable", "message": "email feature is unavailable" }
{ "error": "invalid_email", "message": "email is invalid" }
{ "error": "invalid_body", "message": "password is required" }
{ "error": "invalid_password", "message": "password exceeds the 72-byte bcrypt limit" }
{ "error": "request_too_large", "message": "request body exceeds 1048576 bytes" }
{ "error": "registration_rate_limited", "message": "registration rate limit exceeded" }
```

### POST `/login`

Logs in with username and password when the user has no passkey and no TOTP.

Example request:

```json
{
  "username": "alice",
  "password": "secret"
}
```

Response: login response shape.

Common errors:

```json
{ "error": "invalid_credentials", "message": "invalid credentials" }
{ "error": "passkey_required", "message": "passkey is required" }
{ "error": "totp_required", "message": "totp code is required" }
```

### POST `/login/totp`

Logs in with username, password, and TOTP code. This route is accepted when TOTP is enabled, even if the user also has passkeys. For passkey-only users, this route returns `401 passkey_required`.

Example request:

```json
{
  "username": "alice",
  "password": "secret",
  "totp_code": "123456"
}
```

Fields:

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `username` | string | yes | Username. Aliases: `user_name`, `user-name`. |
| `password` | string | yes | User password. |
| `totp_code` | string | yes | TOTP code. Aliases: `totp-code`, `totp`, `code`. |

Response: login response shape.

Common errors:

```json
{ "error": "passkey_required", "message": "passkey is required" }
{ "error": "totp_not_enabled", "message": "totp is not enabled" }
{ "error": "invalid_totp", "message": "invalid totp code" }
```

### POST `/login/passkey`

Passkey login is a two-step WebAuthn ceremony: `POST /login/passkey/begin` (alias `/login/passkey/options`) returns assertion options, then `POST /login/passkey` verifies the browser assertion.

Two modes are supported:

- **Usernameless (discoverable)**: omit `username`. `begin` returns options without `allowCredentials`, the browser lets the user choose a passkey, and Home resolves the account from the credential `userHandle`. This only works for discoverable (resident) credentials. New registrations require a resident key; older non-discoverable passkeys must use the username mode.
- **Username**: send `username` to both requests. `begin` returns `allowCredentials` for that user.

`begin` request (both fields optional):

```json
{ "username": "alice" }
```

`begin` response:

```json
{
  "challenge_id": "opaque-challenge-id",
  "options": { "publicKey": { "...": "..." } },
  "publicKey": { "challenge": "base64url", "rpId": "example.com", "userVerification": "required" }
}
```

Finish request:

```json
{
  "challenge_id": "opaque-challenge-id",
  "credential": { "id": "...", "rawId": "...", "type": "public-key", "response": { "...": "..." } }
}
```

Fields:

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `username` | string | no | Username. Aliases: `user_name`, `user-name`. Omit for usernameless login; when present it must match the `begin` request. |
| `challenge_id` | string | yes | Challenge ID returned by `begin`. Aliases: `challenge-id`, `session_id`, `session-id`, `state`. |
| `credential` | object | yes | `PublicKeyCredential` JSON from `navigator.credentials.get()`. |

Response: login response shape. Pending-approval users receive `403 approval_pending` in both modes.

Common errors:

```json
{ "error": "invalid_passkey", "message": "invalid passkey" }
{ "error": "invalid_body", "message": "challenge_id and credential are required" }
```

### PATCH `/me`

Edits only the bearer-authenticated user's `username` and/or `timezone`. `GET /user/capabilities` advertises `capabilities.profile_edit: true`; clients should hide editing when the flag is absent or false.

```http
PATCH /user/me
Authorization: Bearer user.jwt.token
Content-Type: application/json
```

```json
{ "username": "alice-new", "timezone": "America/New_York" }
```

At least one exact, case-sensitive field is required. Values must be non-empty strings after trimming surrounding whitespace. Username follows existing user validation and active-username uniqueness rules; timezone uses the repository's Go `time.LoadLocation` validation. Omitted fields remain unchanged; empty timezone does not reset to the default.

Unknown fields, aliases, nulls, wrong types, empty/non-object/malformed bodies, and trailing JSON are rejected with HTTP 400 `invalid_body`. This includes ownership selectors (`id`, `user_id`), credits, password, email, approval/session state, MFA/passkeys, billing multipliers, and period-limit settings. Invalid timezone returns `400 invalid_timezone`; a duplicate username returns `409 user_exists`. Failed requests do not mutate the user, including when combined with valid edits. The usual 1 MiB body limit applies (`413 request_too_large`).

Success returns HTTP 200 with the same `{ "status": "ok", "user": ... }` profile shape as `GET /me`, including `timezone`. Only the current token owner's record is updated. No token or cookie is issued, session version is unchanged, and existing bearer sessions remain valid after a username change. Password, email/security state, credits, and limit configuration are preserved. Timezone changes affect timezone-dependent period-window evaluation, not the configured limits. Missing/invalid/expired/revoked sessions return 401; pending users return `403 approval_pending`.

### GET `/me`

Returns the authenticated user's profile from the bearer token.

Headers:

```http
Authorization: Bearer user.jwt.token
```

Example response:

```json
{
  "status": "ok",
  "user": {
    "id": 1,
    "username": "alice",
    "credits": 0,
    "totp_enabled": false,
    "passkey_count": 1,
    "email_status": {
      "configured": true,
      "verified": true,
      "masked": "a***@example.com",
      "recovery_ready": true
    },
    "passkeys": [
      {
        "id": "passkey-1",
        "name": "MacBook Touch ID",
        "created_at": "2026-06-02T10:05:00Z",
        "updated_at": "2026-06-02T10:05:00Z"
      }
    ],
    "created_at": "2026-06-02T10:00:00Z",
    "updated_at": "2026-06-02T10:10:00Z"
  }
}
```

Common errors:

```json
{ "error": "bearer_token_required", "message": "bearer token is required" }
{ "error": "invalid_token", "message": "invalid token" }
```

### POST/PATCH `/password`

Changes the authenticated user's password.

Headers:

```http
Authorization: Bearer user.jwt.token
```

Example request:

```json
{
  "new_password": "new-secret"
}
```

Fields:

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `new_password` | string | yes | New plaintext password. Alias: `new-password`. |

Response: login response shape with a new `token` and `expires_at`. The password update increments the user session version, so the bearer token used for this request and all other older bearer tokens become invalid. The client must replace its current session atomically with the returned session.

TOTP and passkey data are not changed.

## Email Verification and Password Recovery

Email addresses are optional. Home stores a normalized lowercase address, but User API responses expose only `email_status`:

Only a verified email is a unique ownership claim. Multiple active accounts may temporarily hold the same unverified address, so an unauthenticated registration cannot permanently squat somebody else's email and registration/update responses do not reveal whether another account already owns it. Home returns the normal accepted result but suppresses verification mail when another active account already owns the address. The first account that verifies an unclaimed address owns it atomically; later conflicting verification links receive the same generic invalid-or-expired response.

| Field | Type | Description |
| --- | --- | --- |
| `configured` | boolean | An email is currently stored. |
| `verified` | boolean | Ownership of the current email version has been verified. |
| `masked` | string | Privacy-safe display value such as `a***@example.com`; empty when no email is configured. |
| `recovery_ready` | boolean | The email is verified and the current mail configuration is usable. |

Changing the email immediately clears verification, increments the email version, invalidates outstanding verify/reset tokens, and supersedes pending mail jobs. Submitting the exact same normalized address is idempotent and preserves verification.

### PUT `/email`

Adds or replaces the authenticated user's email. Requires a bearer token and an enabled email capability.

```json
{ "email": "new@example.com" }
```

Success returns `200` with `{ "status": "ok", "user": ... }`. The returned user contains the new unverified `email_status`. This route stores the address but does not itself queue a message; call `/email/verification` next.

Common errors:

```json
{ "error": "invalid_email", "message": "email is invalid" }
{ "error": "email_feature_unavailable", "message": "email feature is unavailable" }
{ "error": "email_update_rate_limited", "message": "email update rate limit exceeded" }
```

### DELETE `/email`

Removes the authenticated user's stored email. This route remains available when the email capability is disabled so a user can always remove optional personal data. Removing an email increments the email version, invalidates outstanding verify/reset tokens, supersedes pending mail jobs, and releases the address for another active user.

Success returns `200 { "status": "ok", "user": ... }`. Repeating the request when no email is configured is idempotent.

### POST `/email/verification`

Queues a verification message for the authenticated user's current unverified email. No request body is required.

Success:

```http
HTTP/1.1 202 Accepted
```

```json
{ "status": "accepted" }
```

An already verified address returns an idempotent `200 { "status": "ok" }`. Registration's initial verification message and manual resends share the same limiter. Requests have a true 60-second cooldown and are additionally limited per user, target email, source IP, and globally. A limited manual resend returns `429 verification_rate_limited` with an exact `Retry-After` value.

```json
{ "error": "email_not_configured", "message": "email is not configured" }
{ "error": "verification_rate_limited", "message": "verification request rate limit exceeded" }
```

### POST `/email/verify`

Consumes a short-lived, single-use email-verification token. The emailed UI link should first show an explicit confirmation screen and only call this POST after the user confirms, so link scanners do not consume the token.

```json
{ "token": "base64url-token" }
```

Success: `200 { "status": "ok" }`.

Expired, used, unknown, superseded, wrong-email-version, or already-owned-address tokens all use the same response:

```json
{ "error": "invalid_or_expired_token", "message": "verification link is invalid or expired" }
```

### POST `/password/forgot`

Accepts an email address and, when an eligible verified account matches, queues a reset message. Once email capability is enabled, every parseable request receives the same status and body whether the address is missing, invalid, unknown, unverified, rate-limited, or temporarily unable to enqueue mail.

```json
{ "email": "alice@example.com" }
```

```http
HTTP/1.1 202 Accepted
```

```json
{
  "status": "accepted",
  "message": "If an eligible account matches, password reset instructions will be sent."
}
```

Home applies a five-minute target-email cooldown plus per-IP, per-email-hourly, and global limits before enqueueing recovery mail. It also pads accepted responses to a minimum processing duration to reduce timing differences between eligible and ineligible accounts. Clients must still show the same confirmation UI for every accepted response. When the global email capability is disabled, this route returns `404 email_feature_unavailable`.

### POST `/password/reset`

Consumes a short-lived, single-use reset token and sets a new password.

```json
{
  "token": "base64url-token",
  "new_password": "new-secret"
}
```

`new-password` is accepted as an alias. Success returns `200 { "status": "ok" }`, increments the session version, and invalidates all older User API bearer tokens, outstanding reset tokens, and queued reset-mail jobs. Any authenticated or Management API password update performs the same reset-token and queued-job revocation. Password reset does not return a login session. TOTP and passkeys remain unchanged and continue to apply on the next login.

Invalid, expired, used, superseded, or wrong-email-version tokens all return:

```json
{ "error": "invalid_or_expired_token", "message": "password reset link is invalid or expired" }
```

## TOTP

### GET `/totp`

Returns TOTP setup data for the authenticated user. If TOTP is already enabled and `regenerate` is not true, the existing secret is returned.

Headers:

```http
Authorization: Bearer user.jwt.token
```

Query parameters:

| Query | Type | Description |
| --- | --- | --- |
| `issuer` | string | Optional issuer for the otpauth URL. |
| `regenerate` | boolean | Generate a new setup secret instead of returning the current secret. |

Example response:

```json
{
  "secret": "BASE32SECRET",
  "otp_auth_url": "otpauth://totp/AI48Home:alice?...",
  "issuer": "AI48Home",
  "period": 30,
  "digits": 6,
  "algorithm": "SHA1",
  "enabled": false
}
```

### POST `/totp/show`

POST alias of `GET /totp`. Accepts the same bearer token and optional JSON fields.

Example request:

```json
{
  "issuer": "AI48Home",
  "regenerate": true
}
```

Response: same shape as `GET /totp`.

### POST `/totp`

Verifies and stores a TOTP secret for the authenticated user.

Headers:

```http
Authorization: Bearer user.jwt.token
```

Example request:

```json
{
  "secret": "BASE32SECRET",
  "code": "123456"
}
```

Fields:

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `secret` | string | yes | Base32 TOTP secret from `/totp`. |
| `code` | string | yes | Current TOTP code. Aliases: `totp_code`, `totp-code`, `totp`. |
| `issuer` | string | no | Issuer stored in TOTP metadata. Defaults to `AI48Home`. |

Response: same shape as `POST/PATCH /password`.

Common errors:

```json
{ "error": "invalid_totp", "message": "invalid totp code" }
{ "error": "invalid_body", "message": "secret and code are required" }
```

### POST `/totp/bind`

Alias of `POST /totp`.

### DELETE `/totp`

Deletes the authenticated user's TOTP configuration.

Headers:

```http
Authorization: Bearer user.jwt.token
```

Request body: none.

Response: same shape as `POST/PATCH /password`; `user.totp_enabled` is `false` after a successful delete.

Common errors:

```json
{ "error": "bearer_token_required", "message": "bearer token is required" }
{ "error": "invalid_token", "message": "invalid token" }
```

## Model Catalog

Model catalog routes are under the `/user` base path, so the full paths are `/user/models` and `/user/models/accessible`. `/user/models` is unauthenticated; `/user/models/accessible` requires the bearer token returned by `/user/register` or `/user/login`. Neither route accepts or requires a Management Key.

The two routes answer different questions. `/user/models` answers "what can this cluster serve", which a visitor may ask before holding an account. `/user/models/accessible` answers "what can I call, at what price, and how has it been behaving", which is specific to the caller's API keys and commercial terms.

Neither response includes Management API data, credential identities, node identities, routing details, price rule identifiers, price rule sources, price rule notes, or any other user's data.

In v8, model metadata can also come from configured upstream group/key models: `display-name`, positive `max-context-length`, and explicit `thinking` are carried into the runtime catalog. OpenAI-compatible models can additionally specify `image`, `input-modalities`, and `output-modalities`; OAuth aliases can override `display-name`. These settings affect the existing User API response fields rather than adding a new `/v8/user` route. Credential options such as `weight` and `is-compat` are not exposed as user model fields.

### Three-state reporting

Model metadata is reported as an explicit state rather than an empty value, because a model nobody described must not be presented as a model that lacks the capability:

| State | Meaning |
| --- | --- |
| `known` / `supported` | The upstream provider or cluster configuration stated this. |
| `unsupported` | The model published its parameter list and this capability was not in it. |
| `unknown` | Nothing has described this model. Render it as "not published", not as absence of the capability. |

The same rule governs price and availability:

- A model with no enabled price rule is `unpublished`. It is not free, and it is not priced at zero.
- A model with fewer observations than the window's minimum is `insufficient_data`. It is not 100% available.

### GET `/models`

Returns the public catalog: every model the cluster can currently serve.

No headers are required.

Example response:

```json
{
  "models": [
    {
      "id": "gpt-4.1-mini",
      "display_name": "GPT-4.1 mini",
      "description": "Fast general purpose model.",
      "type": "chat",
      "providers": ["openai"],
      "provider_limits": [
        { "provider": "openai", "context_length": 128000, "max_output_tokens": 16384 }
      ],
      "context_length": 128000,
      "max_output_tokens": 16384,
      "modalities": {
        "status": "known",
        "input": ["text", "image"],
        "output": ["text"]
      },
      "capabilities": {
        "reasoning": { "status": "supported", "levels": ["low", "medium", "high"] },
        "tool_calling": { "status": "supported" },
        "structured_output": { "status": "supported" },
        "parameters": ["tools", "temperature", "reasoning_effort", "response_format"]
      }
    }
  ],
  "total": 1
}
```

Model fields:

| Field | Type | Description |
| --- | --- | --- |
| `id` | string | The literal model identifier to send in an API request. Never translated or reformatted. |
| `display_name` | string | Optional human-readable name from the runtime catalog, including configured `display-name` overrides. Omitted when the catalog has no name. |
| `description` | string | Optional short description supplied by the upstream. |
| `version` | string | Optional upstream version string. |
| `owned_by` | string | Optional upstream owner. |
| `type` | string | Optional model type, for example `chat`. |
| `providers[]` | array | Provider identifiers that can serve this model. These are the same identifiers used on usage records and price rules. |
| `provider_limits[]` | array | Provider-specific token limits. Each entry contains `provider` and, when known, `context_length` and `max_output_tokens`. Positive configured `max-context-length` values are included; otherwise catalog `context_length` and `inputTokenLimit` spellings are normalized. |
| `context_length` | number | Common maximum input tokens across all listed providers. Omitted when unknown or when providers publish different limits; inspect `provider_limits` in that case. When no provider-specific limits are available, includes positive configured `max-context-length` or normalized catalog `context_length` and `inputTokenLimit`. |
| `max_output_tokens` | number | Common maximum output tokens across all listed providers. Omitted when unknown or when providers publish different limits; inspect `provider_limits` in that case. When no provider-specific limits are available, normalizes `max_completion_tokens` and `outputTokenLimit`. |
| `modalities` | object | See below. |
| `capabilities` | object | See below. |

`modalities`:

| Field | Type | Description |
| --- | --- | --- |
| `status` | string | `known` or `unknown`. |
| `input[]` | array | Accepted modalities, for example `text`, `image`, `audio`. Present only when `status` is `known`. |
| `output[]` | array | Produced modalities. Present only when `status` is `known`. |

The published vocabulary is `text`, `image`, `audio` and `video`. Document formats are not modalities and are not reported here: several providers list PDF as an accepted input type and the rest do not describe their inputs that way, so publishing it would compare providers on a distinction only some of them make.

Modalities come from the runtime model registry. Built-in entries use the curated model catalog (`models.json`) and provider manifests such as `codex_client_models.json`; v8 OpenAI-compatible model definitions can publish explicit `input-modalities` and `output-modalities`. A model with no published modality metadata reports `status: "unknown"`. Values are lower-cased and de-duplicated before they are returned; clients must not infer "text only" from missing metadata.

Leaving a model undescribed is a normal outcome, not a gap to be filled in later with a guess. A handful of models whose vendor documents context length and speed but never input types are expected to report `unknown` indefinitely; that is the catalog working as intended, not a backlog item.

`capabilities`:

| Field | Type | Description |
| --- | --- | --- |
| `reasoning.status` | string | `supported`, `unsupported`, or `unknown`. |
| `reasoning.levels[]` | array | Optional reasoning effort levels the model accepts. |
| `reasoning.modes[]` | array | Optional declared client work modes, such as `ultra` and `persistent`; not effort levels or a guarantee of worker support. |
| `reasoning.budget` | object | Optional thinking budget with `min`, `max`, `can_disable`, `dynamic`. Individual keys are omitted when the model did not state them. |
| `tool_calling.status` | string | `supported`, `unsupported`, or `unknown`. |
| `structured_output.status` | string | `supported`, `unsupported`, or `unknown`. Whether the model can be constrained to a caller-supplied schema. Resolved server-side from the parameter list; clients must not re-derive it. |
| `parameters[]` | array | Optional request parameters the model accepts. |
| `generation_methods[]` | array | Optional upstream generation methods. |

Configured thinking levels are trimmed, lowercased, and deduplicated before reaching the registry. `none` enables zero-budget support and `auto` enables dynamic-budget support. The response keeps the existing `capabilities.reasoning` shape; config keys such as `zero-allowed` / `dynamic-allowed` are not response field names.

This route never includes `pricing` or `availability`. Their absence is the contract, not a missing value: an anonymous visitor is not entitled to the operator's commercial terms.

### GET `/models/accessible`

Returns the subset of the catalog the authenticated user's own API keys are allowed to call, with price and observed availability attached.

Headers:

```http
Authorization: Bearer user.jwt.token
```

Example response:

```json
{
  "models": [
    {
      "id": "gpt-4.1-mini",
      "display_name": "GPT-4.1 mini",
      "providers": ["openai"],
      "provider_limits": [
        { "provider": "openai", "context_length": 128000, "max_output_tokens": 16384 }
      ],
      "context_length": 128000,
      "max_output_tokens": 16384,
      "modalities": { "status": "known", "input": ["text", "image"], "output": ["text"] },
      "capabilities": { "reasoning": { "status": "supported" }, "tool_calling": { "status": "supported" } },
      "pricing": {
        "status": "published",
        "providers": [
          {
            "provider": "openai",
            "tiers": [
              {
                "service_tier": "*",
                "is_default": true,
                "rungs": [
                  {
                    "min_input_tokens": 0,
                    "input_price_per_million": 0.4,
                    "output_price_per_million": 1.6,
                    "cache_read_price_per_million": 0.1,
                    "cache_write_price_per_million": 0.5,
                    "request_price": 0
                  },
                  {
                    "min_input_tokens": 128000,
                    "input_price_per_million": 0.8,
                    "output_price_per_million": 3.2,
                    "cache_read_price_per_million": 0.2,
                    "cache_write_price_per_million": 1,
                    "request_price": 0
                  }
                ]
              }
            ]
          }
        ]
      },
      "availability": {
        "status": "observed",
        "window": {
          "from": "2026-07-25T00:00:00Z",
          "to": "2026-08-01T00:00:00Z",
          "hours": 168,
          "min_samples": 10
        },
        "sample_count": 240,
        "success_count": 236,
        "failed_count": 4,
        "availability_rate": 0.9833,
        "avg_latency_ms": 2140.5,
        "avg_ttft_ms": 318.2,
        "output_tokens_per_second": 42.17,
        "first_observed_at": "2026-07-25T04:11:02Z",
        "last_observed_at": "2026-08-01T09:52:44Z"
      }
    }
  ],
  "total": 1,
  "access": {
    "restricted": false,
    "api_key_count": 2,
    "reason": "unrestricted"
  }
}
```

`access`:

| Field | Type | Description |
| --- | --- | --- |
| `restricted` | boolean | `true` when every one of the user's API keys is scoped to model groups. |
| `api_key_count` | number | How many API keys the user holds. |
| `reason` | string | `unrestricted`, `model_groups`, or `no_api_keys`. Lets a client explain an empty list instead of showing a bare zero state. |

Access is a union across the user's keys, not an intersection: holding one unscoped key makes the whole catalog accessible. Holding no key makes nothing accessible, because an account without a credential cannot call the cluster.

`pricing` is a ladder, not a scalar, because a charge resolves by service tier and then by input size:

| Field | Type | Description |
| --- | --- | --- |
| `status` | string | `published` or `unpublished`. |
| `providers[]` | array | One entry per provider that can both serve the model and has an enabled price rule for it. Rules naming a provider that cannot serve the model are excluded, because they are not offers. |
| `providers[].provider` | string | Provider identifier. |
| `providers[].tiers[]` | array | One entry per service tier. |
| `providers[].tiers[].service_tier` | string | Tier name, or `*` for the wildcard tier. |
| `providers[].tiers[].is_default` | boolean | Present and `true` on the `*` tier, which prices requests that name no tier or a tier nobody priced. |
| `providers[].tiers[].rungs[]` | array | Ascending by `min_input_tokens`. A request is priced by the last rung whose threshold it clears. |
| `rungs[].min_input_tokens` | number | Input token count at which this rung takes effect. |
| `rungs[].input_price_per_million` | number | Price per million input tokens. |
| `rungs[].output_price_per_million` | number | Price per million output tokens. |
| `rungs[].cache_read_price_per_million` | number | Price per million cache-read tokens. |
| `rungs[].cache_write_price_per_million` | number | Price per million cache-write tokens. |
| `rungs[].request_price` | number | Flat per-request price. |

A zero price component is emitted rather than omitted: a provider that does not bill for cache reads has stated that, and dropping the field would make it indistinguishable from a component nobody priced. A whole model with no enabled rule reports `"status": "unpublished"` and no `providers`.

Discount metadata is not returned in this version. Clients must not derive, infer, or display a discount from these fields.

`availability` summarizes observed behaviour over a rolling window:

| Field | Type | Description |
| --- | --- | --- |
| `status` | string | `observed` or `insufficient_data`. |
| `window.from` / `window.to` | string | RFC3339 bounds of the observation window, half-open `[from,to)`. |
| `window.hours` | number | Window length in hours. Currently `168`. |
| `window.min_samples` | number | Observations required before a rate is published. Currently `10`. |
| `sample_count` | number | Observations found in the window. Always present, including when it is `0`. |
| `success_count` / `failed_count` | number | Present only when `status` is `observed`. |
| `availability_rate` | number | Successes over samples, rounded to four decimals. **Present only when `status` is `observed`.** |
| `avg_latency_ms` | number | Mean end-to-end latency of measured successful requests. Absent when nothing was measurable. |
| `avg_ttft_ms` | number | Mean time to first token. Only streamed responses report it, so it can be absent while `avg_latency_ms` is present. |
| `output_tokens_per_second` | number | Total output tokens over total generation time, which weights long generations the way a caller experiences them. |
| `first_observed_at` / `last_observed_at` | string | RFC3339 bounds of the observations actually found, which can be much narrower than the window. `last_observed_at` may also appear on an `insufficient_data` model. |

When `status` is `insufficient_data`, no rate, latency, or throughput is published. Clients must render this as "not enough data", never as full availability. The summary is cluster-wide model health and is cached briefly in-process; it contains no per-user request data.

## Period Limits

### POST `/period-limits/reset`

Full endpoint: `POST /user/period-limits/reset`. Requires the current user bearer session. Send **no body and no query parameters** (even `{}` is rejected). No user/window/mode selectors are accepted.

One successful request consumes exactly one allowance and resets ALL enabled `5h`/`1d`/`7d`/`30d` windows, including limits of zero. Disabled (null-limit) windows are untouched. It clears enabled window starts and advances usage epochs using the existing counter-reset semantics. Limits, credits, billing charges, balance records and request history are unchanged; a zero limit remains zero.

HTTP 200 response: `{"status":"ok","limits": <complete period-limit status including reset_allowance>}`. Status is rebuilt inside the same transaction as row locking, renewal, guarded decrement and window reset. Any failure rolls back all changes.

HTTP 400 (`error: "invalid body"`) rejects bodies/selectors. HTTP 409 returns `error: "reset_allowance_no_enabled_windows"` when no window is enabled, or `error: "reset_allowance_unavailable"` for unconfigured, expired or exhausted allowance. Error responses contain `error` and `message`. Existing session rules apply: 401 for invalid/missing sessions; 403 `approval_pending` for pending users. Unexpected database failures return 500 `period_limits_reset_failed`.

Both capability manifests advertise `capabilities.user_reset_allowance: true`. `GET /user/period-limits` includes the object:

```json
{"mode":"one_time","amount":2,"available":1,"expires_at":null,"renews_at":null}
```

`mode` is `one_time`, `monthly`, or empty when unconfigured; amount/available are non-negative integers. Unconfigured status has empty mode, zero amount/available and null timestamps. One-time expiry is RFC3339/null and makes available zero at or after expiry; renews_at is null. Monthly expires_at is null; renews_at is the next first-of-month midnight in the user timezone (default `Asia/Shanghai`), serialized as RFC3339. Each month replenishes to amount without carry, even after skipped months. Read-only status reflects lazy renewal; successful consumption persists renewal. Administrators configure the policy through `PUT /v8/management/users/:id/reset-allowance`.

### GET `/period-limits`

Returns the authenticated user's configured period-limit windows and current usage. This route is read-only and never exposes another user's limits.

```http
Authorization: Bearer user.jwt.token
```

Only windows with `enabled: true` are enforced. `used`, `limit`, and `remaining` are credit values; `reset_at` is the next known reset timestamp when applicable.

```json
{
  "user_id": 42,
  "timezone": "Asia/Shanghai",
  "credits": 25,
  "credits_unlimited": false,
  "windows": [
    {
      "id": "7d",
      "enabled": true,
      "limit": 10,
      "used": 3.5,
      "remaining": 6.5,
      "mode": "calendar",
      "active": true,
      "window_start": "2026-09-21T00:00:00Z",
      "window_end": "2026-09-28T00:00:00Z",
      "reset_at": "2026-09-28T00:00:00Z"
    }
  ]
}
```

## User-Owned Request Log Summaries

### GET `/request-logs`

Full endpoint: `GET /user/request-logs`. Requires the current user's bearer session; missing, invalid, expired, revoked, or deleted-user sessions return `401`. Pending users return `403 approval_pending`. `GET /user/capabilities` advertises `request_logs: true`; older builds may omit this flag.

Only these query parameters are supported:

| Parameter | Meaning |
| --- | --- |
| `from` | Optional RFC3339 timestamp (fractional seconds and timezone offsets accepted), inclusive. |
| `to` | Optional RFC3339 timestamp, exclusive. |
| `request_id` | Optional exact request ID; no substring, suffix, wildcard, or broad search. |
| `limit` | Positive integer; default 50, clamped to 200. |
| `offset` | Non-negative integer; default 0. |

Invalid dates (including explicit empty values, date-only strings, and Unix seconds), reversed time ranges, malformed/overflowing integers, non-positive limits, and negative offsets return `400`. Equal time boundaries produce an empty range. Unknown parameters are ignored: `user_id`, `user`, `api_key`, key IDs, `key`, `search`, and administrative filters cannot change ownership, matching, or counts.

```json
{
  "items": [
    {
      "timestamp": "2026-06-10T01:02:03Z",
      "event_type": "completion",
      "status": "success",
      "model": "gpt-4.1-mini",

      "tokens": 1500,
      "latency_ms": 123,
      "request_id": "req-first"
    }
  ],
  "total": 1,
  "limit": 50,
  "offset": 0,
  "summary": {
    "by_model": [{"model": "gpt-4.1-mini", "requests": 1}],
    "average_latency_ms": 123,
    "status": {"success": 1, "failed": 0}
  }
}
```

The response envelope contains `items`, `total`, `limit`, `offset`, and the additive `summary`. SQL aggregates cover **all matching rows before pagination**, using exactly the same ownership, `from`, `to`, and exact `request_id` scope as the items and `total`. `summary` contains:

- `by_model`: `{model: string, requests: number}` entries for every matching model, ordered by `requests` descending, then `model` ascending, without truncation.
- `average_latency_ms`: the numeric average of positive `latency_ms` measurements only; values `<= 0` are unmeasured and excluded. Returns `null` when no matching row has a positive measurement.
- `status`: `{success: number, failed: number}`, counted from the same stored failed flag used by item status. Counts sum to `total`; failed rows are included only when they have trustworthy historical attribution.

No matches return `summary: {"by_model": [], "average_latency_ms": null, "status": {"success": 0, "failed": 0}}`. An empty page beyond the last matching row still returns the full filtered summary and `total`.

Every item contains exactly these seven keys: Time (`timestamp`, UTC RFC3339), Event (`event_type`), Status (`status`), Model (`model`), Tokens (`tokens`, accounting total), Latency (`latency_ms`), and Request ID (`request_id`). Event categories are `completion`, `embedding`, `response`, `message`, `stream`, or `unknown`; arbitrary event metadata is not returned. Status is `success` or `failed`, never an error detail or HTTP status code. Items are ordered by timestamp descending, then internal usage ID descending; that ID is not exposed. `total` is the ownership- and filter-scoped count before pagination. Empty results use `items: []`.

Ownership is established only by the historical `billing_charge.user_id` snapshot linked to the usage record, captured when usage is ingested and billing attribution is recorded. The list, count, and every summary aggregate require this snapshot to match the authenticated user ID. There is **no fallback to the API key's current owner**, no payload-supplied user attribution, and no backfill from current bindings. Reassigning or deleting keys does not transfer historical logs; deleting a user invalidates access and does not transfer their logs to another user. Records with missing/null/unknown attribution are excluded, including legacy, failed, or non-billable records without a snapshot. This endpoint is therefore a fail-closed summary of attributed usage, not a complete raw request-log archive.

Provider, HTTP status codes, client/key identifiers, secrets, routing, billing data, raw payloads, error details, and download URLs are never returned. This endpoint grants no access to administrative list/detail/file-download APIs.

## Playground Chat History

The user panel's chat playground stores conversations per user under `/user/chat/conversations`. All routes require the current user's bearer session (`401` without it, `403 approval_pending` for pending users). Ownership comes only from that session: conversations of other users are reported as `404 not_found`, and no route accepts a `user_id`. `GET /user/capabilities` advertises `chat_history: true`; older builds omit the flag, and clients should fall back to browser-local storage.

Home stores only the transcript the client sends. It never calls models for these routes, and the Management API has no route that reads conversations. Deleting a user deletes their conversations.

Conversation IDs are generated by the client: 1-64 characters from `A-Z a-z 0-9 - _`. Other IDs return `400 invalid_chat_id`.

Limits:

- A user keeps at most 100 conversations. Saving prunes the least recently updated beyond that limit.
- One conversation holds at most 500 messages, and a save request body may be at most 4 MiB (`413 request_too_large`).
- `title` is trimmed to 200 characters. When empty, it is derived from the first user message (60 characters).

### GET `/chat/conversations`

Lists conversations, most recently updated first, without messages.

```json
{
  "items": [
    {
      "id": "chat-m3k2a1-0",
      "title": "Summarize a long article",
      "model": "gpt-5",
      "message_count": 4,
      "created_at": "2026-11-16T10:00:00Z",
      "updated_at": "2026-11-16T10:05:00Z"
    }
  ],
  "limit": 100
}
```

### GET `/chat/conversations/:id`

Returns one conversation with `messages` in `{"conversation": {...}}`. Unknown IDs return `404 not_found`.

### PUT `/chat/conversations/:id`

Creates the conversation or replaces its title, model, and messages. `created_at` is kept on replacement and `updated_at` is set to the server time.

```json
{
  "title": "Summarize a long article",
  "model": "gpt-5",
  "messages": [
    { "id": "msg-1", "role": "user", "content": "Summarize this…" },
    {
      "id": "msg-2",
      "role": "assistant",
      "content": "Key points: …",
      "reasoning": "",
      "model": "gpt-5",
      "stopped": false,
      "error": "",
      "usage": { "prompt_tokens": 120, "completion_tokens": 80, "total_tokens": 200 },
      "latency_ms": 1840
    }
  ]
}
```

`messages` must be non-empty, and every `role` must be `user` or `assistant`. Otherwise the route returns `400 invalid_chat`. Unknown message fields are ignored. The response is the saved conversation in `{"conversation": {...}}`.

### DELETE `/chat/conversations/:id`

Deletes one conversation and returns `{"status": "ok"}`. Unknown IDs return `404 not_found`.

### DELETE `/chat/conversations`

Deletes every conversation of the current user and returns `{"status": "ok"}`.

## Billing

User billing routes are under the `/user` base path: `/user/billing/overview`, `/user/billing/charges`, `/user/billing/balance-records`, and `/user/billing/recharge`. All require the existing bearer session. Identity comes strictly from that session; supplied `user_id` values in query parameters or JSON are ignored.

User billing responses do not include admin notes, global totals, model price management data, proxy-pool data, raw API keys, masked API keys, price snapshots, matched price rules, endpoint, or other users' data. Charge items omit `balance_before`; balance ledger items include it but omit stored notes and operator metadata.

User billing `from` and `to` query parameters accept `YYYY-MM-DD`, RFC3339, or Unix seconds and use the half-open interval `[from,to)`. Unix-second values must be between `2000-01-01T00:00:00Z` and `9999-12-31T23:59:59Z`; millisecond timestamps are rejected. A date-only `to` becomes the next UTC midnight so the whole ending UTC day is included. Explicit timestamp `to` values are exact exclusive boundaries and are not expanded. Clients that need a full natural day outside UTC should send RFC3339 boundaries from local midnight to the next local midnight, for example `2026-06-10T00:00:00+08:00` through `2026-06-11T00:00:00+08:00`.

### GET `/billing/overview`

Returns the authenticated user's billing overview.

Headers:

```http
Authorization: Bearer user.jwt.token
```

Query parameters:

| Parameter | Type | Description |
| --- | --- | --- |
| `from` | string | Optional start time: `YYYY-MM-DD`, RFC3339, or Unix seconds. |
| `to` | string | Optional exclusive end time. Date-only values include the full UTC day by using the next UTC midnight; explicit timestamps are preserved exactly. |

Example response:

```json
{
  "overview": {
    "current_balance": 18.75,
    "today_spend": 1.25,
    "month_spend": 1.25,
    "top_models": [
      {
        "id": "openai/gpt-4.1-mini",
        "label": "gpt-4.1-mini",
        "amount": 1.25,
        "request_count": 1
      }
    ]
  }
}
```

Overview fields:

| Field | Type | Description |
| --- | --- | --- |
| `current_balance` | number | Current authenticated user balance. |
| `today_spend` | number | Spend value returned by the current billing overview query. |
| `month_spend` | number | Spend value returned by the current billing overview query. |
| `top_models[]` | array | Model spend entries with `id`, `label`, `amount`, and `request_count`. |
| `total_charge_amount` | number | User charge total in the selected range. |
| `total_recharge_amount` | number | User recharge ledger total in the selected range. |
| `total_deduct_amount` | number | User manual deduction ledger total in the selected range (not request charges). |
| `request_count` | integer | User billed request count in the selected range. |
| `input_tokens`, `output_tokens`, `cache_tokens` | integer | User billed token totals in the selected range. |

Without date filters, totals cover all available records. `current_balance` is always the current balance, not a historical balance. Existing `today_spend` and `month_spend` retain their behavior: both report the selected range's charge total.

### GET `/billing/balance-records`

Returns only the session user's recharge and manual deduction ledger records, newest first. Supports the same `from`/`to` boundaries as charges and `limit` (default `50`, maximum `200`) / `offset` (default `0`). Non-positive/non-integer limits and negative/non-integer offsets return `400`. Supplied user filters are ignored.

Response: `200 { "items": BalanceRecord[], "total": integer, "limit": integer, "offset": integer }`. `total` counts the user's matching records before pagination; empty pages return `items: []`.

`BalanceRecord` fields: `id` (string), `type` (`recharge` or `deduct`), `amount` (number), `balance_before` (number), `balance_after` (number), and `created_at` (RFC3339 string). Notes, operator metadata, and user IDs are not exposed.

### POST `/billing/recharge`

Submits a self-topup request for **administrator approval**. Submission does not change the balance or create a ledger record. This is not a payment integration. Only one pending request is allowed per user; a second submission returns `409 topup_pending`.

Request: `{ "amount": 12.5, "note": "optional audit note" }`. `amount` is required and must be a positive finite JSON number. Missing/null/zero/negative amounts return `400 invalid_amount`; malformed JSON, wrong field types, NaN, Infinity, and numeric overflow return `400 invalid_body`. A finite amount that would overflow the balance or is too small to increase its float64 representation returns `400 invalid_amount`. Optional `note` is trimmed and stored in the request, then copied into the approved ledger. Supplied `user_id`, `operator`, or `type` fields cannot change the target or operation.

Response: HTTP **202**, with the unchanged balance:

```json
{
  "request": {
    "id": 123, "user_id": 1, "amount": 12.5, "note": "optional audit note",
    "status": "pending", "created_at": "2026-10-07T10:00:00Z",
    "updated_at": "2026-10-07T10:00:00Z", "approved_at": null, "ledger_id": null
  },
  "current_balance": 10
}
```

Request IDs are numeric; ledger IDs are strings. Approval is performed through `POST /v8/management/users/:id/topup/approve` with the exact `request_id`. Approval credits the immutable database amount exactly once and stores the ledger reference and approval timestamp in the same transaction. Existing `credits_unlimited` behavior is preserved: approval creates a ledger record without changing the numeric balance. Authentication failures return `401`; accounts awaiting account approval return `403 approval_pending`. Database failures return `500 billing_recharge_failed` without a partial mutation.

### GET `/billing/recharge-request`

Authenticated user only. Returns `200 { "request": RechargeRequest | null }`, using the request fields above. It returns only the session user's pending request and ignores supplied user IDs. After approval it returns `null` unless a new pending request exists. Authentication failures return `401` (or `403 approval_pending` for an unapproved account); database errors return `500 billing_recharge_request_load_failed`.

Both `GET /user/capabilities` and `GET /v8/management/capabilities` advertise `capabilities.topup_approval: true`. Clients should gate the approval flow on this flag; missing/false means an older deployment does not advertise this contract. Requests are persistent in `billing_recharge_request`; schema/snapshot version 9 includes pending and approved requests. Older snapshot formats remain importable and restore without recharge requests.

### GET `/billing/charges`

Charge queries normalize `input_tokens` and `output_tokens` at read time. When the associated usage has v2 token accounting with `complete` quality, input includes uncached input, cache reads, and cache writes; output includes non-reasoning and reasoning tokens. Pending backfills, non-complete accounting, and missing usage retain the original charge snapshot counters. This presentation conversion does not rewrite stored records or change amounts, price snapshots, balances, or price-band selection.

Lists the authenticated user's billing charges.

Headers:

```http
Authorization: Bearer user.jwt.token
```

Query parameters:

| Parameter | Type | Description |
| --- | --- | --- |
| `from` | string | Optional start time: `YYYY-MM-DD`, RFC3339, or Unix seconds. |
| `to` | string | Optional exclusive end time. Date-only values include the full UTC day by using the next UTC midnight; explicit timestamps are preserved exactly. |
| `limit` | integer | Optional page size. Default `50`, max `200`. Invalid non-positive or non-integer values return `400`. |
| `offset` | integer | Optional page offset. Default `0`. Negative or non-integer values return `400`. |

Response shape:

```json
{
  "items": [
    {
      "id": "charge_xxx",
      "created_at": "2026-06-10T10:00:00Z",
      "provider": "openai",
      "model": "gpt-4.1-mini",
      "input_tokens": 1000,
      "output_tokens": 500,
      "amount": 1.25,
      "balance_after": 18.75,
      "request_id": "req_xxx"
    }
  ],
  "total": 1,
  "limit": 50,
  "offset": 0
}
```

Charge item fields:

| Field | Type | Description |
| --- | --- | --- |
| `id` | string | Charge record ID. |
| `created_at` | string | Charge creation time. |
| `provider` | string | Provider name. |
| `model` | string | Model name. |
| `input_tokens` | integer | Input tokens. |
| `output_tokens` | integer | Output tokens. |
| `amount` | number | Charged amount. |
| `balance_after` | number | Authenticated user's balance after the charge. |
| `request_id` | string | Request ID associated with the charge. |

Common errors:

```json
{ "error": "bearer_token_required", "message": "bearer token is required" }
{ "error": "invalid_token", "message": "invalid token" }
{ "error": "invalid_from", "message": "from must be YYYY-MM-DD, RFC3339, or unix seconds" }
{ "error": "invalid_to", "message": "to must be YYYY-MM-DD, RFC3339, or unix seconds" }
{ "error": "invalid_time_range", "message": "from must not be after to" }
{ "error": "invalid_limit", "message": "limit must be a positive integer" }
{ "error": "invalid_offset", "message": "offset must be a non-negative integer" }
```

## Organizations

Routes under `/organizations` are additive: personal routes such as `/api-keys`, `/billing/*`, `/analytics` and `/request-logs` keep returning only the caller's personal data, and a user without memberships simply gets an empty list. Organizations are created by administrators. Non-members receive HTTP 404 for every `/organizations/:org_id` route. `GET /capabilities` reports `organizations: true`.

Roles: `owner` sees organization-wide data and manages members, member limits, all keys and top-ups; `member` sees only their own keys, charges, analytics and request logs. Owner-only routes return HTTP 403 `organization_owner_required` to members.

| Route | Owner | Member |
| --- | --- | --- |
| `GET /organizations` | yes | yes |
| `GET /organizations/:org_id` | balance + own limits | own limits only |
| `PATCH /organizations/:org_id` | yes | no |
| `GET/POST /organizations/:org_id/members`, `PATCH .../members/:user_id` | yes | no |
| `DELETE /organizations/:org_id/members/:user_id` | any member | self (leave) only |
| `GET/POST/PATCH/DELETE /organizations/:org_id/api-keys...` | all keys | own keys |
| `GET /organizations/:org_id/billing/charges` | all charges | own charges, no `balance_after` |
| `GET /organizations/:org_id/billing/balance-records`, `POST .../billing/recharge`, `GET .../billing/recharge-request` | yes | no |
| `GET /organizations/:org_id/analytics`, `GET .../request-logs` | whole organization | own usage |

### GET `/organizations`

Returns `{"organizations": [{id, name, role}]}`.

### GET `/organizations/:org_id`

Returns `{"organization": {id, name, role, spend_limits, allow_member_keys, can_create_keys}}`; owners also get `credits`, `credits_unlimited`, `organization_limits` (`limit_5h_credits`, `limit_1d_credits`, `limit_7d_credits`, `limit_30d_credits` of the organization) and `model_group_options` (`[{id, name}]`, the groups an owner may assign to members). `spend_limits` lists the caller's windows `5h`, `1d`, `7d`, `30d` as `{id, limit, used, remaining, mode, active, reset_at}` (`limit`/`remaining` are `null` when unlimited; `reset_at` is `null` for `sliding` windows and inactive `first_use` windows). `can_create_keys` is `false` for members when the organization disables member keys.

### PATCH `/organizations/:org_id`

Owner only. `{"allow_member_keys": false}` stops regular members from creating their own organization keys; owners can still create keys for themselves and for members with `member_user_id`. Existing keys are kept. Returns `{"organization": {id, name, allow_member_keys}}`. Personal keys (`/api-keys`) are never affected.

### Members (owner)

- `GET /organizations/:org_id/members` returns `{"members": [{user_id, username, role, limit_5h_credits, window_mode_5h, limit_1d_credits, window_mode_1d, limit_7d_credits, window_mode_7d, limit_30d_credits, window_mode_30d, model_groups, max_api_keys, key_count, spend_30d, requests_30d, created_at}]}`.
- `POST /organizations/:org_id/members` with `{"username": "bob", "role": "member", "limit_5h_credits": 2, "window_mode_5h": "first_use", "limit_30d_credits": 50, "window_mode_30d": "calendar"}` adds an existing approved personal user. Window modes are `sliding` (default), `first_use` or `calendar` (not for `5h`); calendar windows use the organization timezone. A member limit above the organization limit for the same window returns HTTP 400 `exceeds_organization_limit`; other invalid limits or modes return 400 `invalid_limit`. `model_groups` restricts the member's organization keys to a subset of `model_group_options` (`[]` inherits the organization scope; others return 400 `invalid_model_groups`) and rewrites their existing keys. `max_api_keys` caps the member's organization keys (non-negative integer or `null`; invalid values return 400 `invalid_key_limit`).
- `PATCH /organizations/:org_id/members/:user_id` updates `role`, limit fields (`null` clears), `window_mode_*`, `model_groups` and `max_api_keys`.
- `DELETE /organizations/:org_id/members/:user_id` removes a member (or the caller leaves). Their organization keys are deleted. The last owner cannot leave (409 `last_owner`).

### Organization API keys

- `GET /organizations/:org_id/api-keys` returns the API key shape of `GET /api-keys` plus `created_by_user_id`.
- `POST /organizations/:org_id/api-keys` with optional `display_name` and `api_key` creates a key billed to the organization and owned by the caller. Owners may pass `member_user_id` to create a key for another member. When the organization disables member keys, members receive HTTP 403 `organization_member_keys_disabled`. Keys use the owning member's `model_groups` subset when set. A member at `max_api_keys` gets HTTP 409 `member_key_limit`, also when an owner creates the key for them. Keys inherit the organization model groups; channel/model-group bindings are administrator-managed.
- `PATCH /organizations/:org_id/api-keys/:key_id` updates `display_name` or rotates `api_key`.
- `DELETE /organizations/:org_id/api-keys/:key_id` deletes a key.

Requests made with a member key are rejected with HTTP 429 when the member exceeds a spend limit, and with HTTP 403 once the member has left.

### Organization billing and usage

`GET /organizations/:org_id/billing/charges`, `/billing/balance-records`, `/analytics` and `/request-logs` accept the same query parameters and return the same shapes as the personal routes. Charges also include `actor_user_id` and `api_key_label`. `POST /organizations/:org_id/billing/recharge` and `GET /organizations/:org_id/billing/recharge-request` mirror the personal top-up routes for the organization balance.

## API Keys

API key routes operate only on API keys bound to the authenticated `user.id`.

### GET `/api-keys`

Lists API keys owned by the authenticated user. Each item includes `display_name` (null when unset); create and update return the same item shape.

Headers:

```http
Authorization: Bearer user.jwt.token
```

Example response:

```json
{
  "api_keys": [
    {
      "id": 1,
      "api-key": "client-key",
      "api_key": "client-key",
      "display_name": "Production key",
      "channels": [1],
      "model_groups": [2],
      "created_at": "2026-06-02T10:00:00Z",
      "updated_at": "2026-06-02T10:00:00Z"
    }
  ],
  "items": [
    {
      "id": 1,
      "api-key": "client-key",
      "api_key": "client-key",
      "display_name": "Production key",
      "channels": [1],
      "model_groups": [2],
      "created_at": "2026-06-02T10:00:00Z",
      "updated_at": "2026-06-02T10:00:00Z"
    }
  ]
}
```

### POST `/api-keys`

Creates an API key owned by the authenticated user. If `api_key` is omitted, Home generates one.

Headers:

```http
Authorization: Bearer user.jwt.token
```

Example request:

```json
{
  "api_key": "client-key",
  "display_name": "Production key",
  "channels": [1],
  "model_groups": [2]
}
```

Fields:

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `api_key` | string | no | Client API key. Aliases: `api-key`, `key`, `value`. |
| `display_name` | string or null | no | Optional label; trimmed, at most 128 Unicode characters, and cannot contain control characters. Empty/whitespace or `null` clears it. |
| `channels` | array of integer | no | Channel group IDs. Empty or omitted means non-restrictive. |
| `model_groups` | array of integer | no | Model group IDs. Alias: `model-groups`. When omitted, Home inherits the union of model groups from the user's active API keys; if none are scoped, the new key is non-restrictive. Send an empty array explicitly to create a non-restrictive key. |

Example response:

```json
{
  "api_key": {
    "id": 1,
    "api-key": "client-key",
    "api_key": "client-key",
    "display_name": "Production key",
    "channels": [1],
    "model_groups": [2],
    "created_at": "2026-06-02T10:00:00Z",
    "updated_at": "2026-06-02T10:00:00Z"
  }
}
```

### POST `/api-key`

Alias of `POST /api-keys`.

### PATCH `/api-keys`

Updates an API key owned by the authenticated user. The target can be selected by `id` or by API key value.

Example request:

```json
{
  "id": 1,
  "api_key": "new-client-key",
  "display_name": "Renamed key",
  "channels": [],
  "model_groups": []
}
```

Fields:

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `id` | integer | conditionally | API key record ID. |
| `api_key` | string | conditionally | New API key when `id` is provided; target API key when no `id` is provided. Aliases: `api-key`, `key`, `value`. |
| `old` | string | conditionally | Target API key value. |
| `new` | string | no | New API key value. |
| `new_api_key` | string | no | New API key value. Alias: `new-api-key`. |
| `display_name` | string or null | no | Optional label; omitted preserves the current value, while empty/whitespace or `null` clears it. Same validation as create. |
| `channels` | array of integer | no | Replacement channel group IDs. |
| `model_groups` | array of integer | no | Replacement model group IDs. Alias: `model-groups`. |

Response: same shape as `POST /api-keys`.

Common errors:

```json
{ "error": "not_found", "message": "record not found" }
{ "error": "invalid_body", "message": "api key id or value is required" }
{ "error": "api_key_exists", "message": "api key already exists" }
{ "error": "invalid_display_name", "message": "API key display_name is invalid: control characters are not allowed" }
```

### PATCH `/api-key`

Alias of `PATCH /api-keys`.

### PATCH `/api-keys/:id`

Updates an API key owned by the authenticated user by numeric record ID.

Path parameters:

| Parameter | Type | Required | Description |
| --- | --- | --- | --- |
| `id` | integer | yes | `api_key.id`; must be greater than `0`. |

Response: same shape as `POST /api-keys`.

### PATCH `/api-key/:id`

Alias of `PATCH /api-keys/:id`.

### DELETE `/api-keys`

Deletes an API key owned by the authenticated user. The target can be selected by `id` or by API key value.

Query parameters:

| Query | Type | Description |
| --- | --- | --- |
| `id` | integer | API key record ID. |
| `api_key` | string | API key value. |
| `api-key` | string | Alias of `api_key`. |
| `key` | string | Alias of `api_key`. |
| `value` | string | Alias of `api_key`. |

Example response:

```json
{ "status": "ok" }
```

### DELETE `/api-key`

Alias of `DELETE /api-keys`.

### DELETE `/api-keys/:id`

Deletes an API key owned by the authenticated user by numeric record ID.

Path parameters:

| Parameter | Type | Required | Description |
| --- | --- | --- | --- |
| `id` | integer | yes | `api_key.id`; must be greater than `0`. |

Response:

```json
{ "status": "ok" }
```

### DELETE `/api-key/:id`

Alias of `DELETE /api-keys/:id`.

## Passkeys

Passkey routes operate on entries stored in `user.passkey`.

### POST `/passkeys`

Creates a passkey entry for the authenticated user. If no `id` is provided, Home generates one. If no `secret` or `credential` is provided, Home generates a one-time secret and returns it only in this response.

Headers:

```http
Authorization: Bearer user.jwt.token
```

Example request:

```json
{
  "name": "Laptop"
}
```

Fields:

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `id` | string | no | Passkey ID. Aliases: `passkey_id`, `passkey-id`. |
| `name` | string | no | Display name. |
| `secret` | string | no | Secret to hash and store for passkey login. Alias: `passkey_secret`. |
| `credential` | object | no | Opaque credential JSON to store and compare during passkey login. |

Example response:

```json
{
  "passkey": {
    "id": "pk_xxx",
    "name": "Laptop",
    "created_at": "2026-06-02T10:00:00Z"
  },
  "secret": "one-time-returned-secret"
}
```

Common errors:

```json
{ "error": "passkey_exists", "message": "passkey already exists" }
```

### POST `/passkey`

Alias of `POST /passkeys`.

### DELETE `/passkeys`

Deletes a passkey entry for the authenticated user.

Query parameters:

| Query | Type | Description |
| --- | --- | --- |
| `id` | string | Passkey ID. |

Example response:

```json
{ "status": "ok" }
```

Common errors:

```json
{ "error": "not_found", "message": "passkey not found" }
{ "error": "invalid_body", "message": "passkey id is required" }
```

### DELETE `/passkey`

Alias of `DELETE /passkeys`.

### DELETE `/passkeys/:id`

Deletes a passkey entry for the authenticated user by ID.

Path parameters:

| Parameter | Type | Required | Description |
| --- | --- | --- | --- |
| `id` | string | yes | Passkey ID. |

Response:

```json
{ "status": "ok" }
```

### DELETE `/passkey/:id`

Alias of `DELETE /passkeys/:id`.
