# Mauve Orbit API v1

Mauve Orbit is the single backend for the server-side features of Mauve. This
document is the v1 contract between the Orbit server and the Mauve client: the
server (`go.mauve.xchunk.org/orbit`) and Mauve 1.0 are both implemented against
it, and nothing outside it may be assumed by either side.

Status: draft, under review by the owner.

## Overview

| Item | Value |
|------|-------|
| Base URL | `https://orbit.mauve.xchunk.org` |
| API prefix | `/v1` for every endpoint except `/healthz` |
| Telegram bot | `@MauveOrbitBot`; its Main Mini App signs `initData` for login |
| Server env prefix | `ORBIT_` |
| Client build config prefix | `MAUVE_ORBIT_` (`MAUVE_ORBIT_URL`, `MAUVE_ORBIT_BOT`) |

Orbit is a modular monolith. The core owns HTTP, login, rate limits, the public
config and the admin API. Each feature is a module with its own routes, tables
and settings. Modules in v1:

| Module | Purpose |
|--------|---------|
| `badges` | Custom emoji badges next to user names, granted by the admin |
| `clients` | The client mark: "this user runs Mauve", opt-in |
| `backup` | Cloud backup of Mauve settings |

### No compatibility with 0.x

v1 replaces the extraBadges API that Mauve 0.x used at
`badges.mauve.xchunk.org`. Clients before 1.0 are not supported: their paths
and request formats are gone, and this document does not describe them. The
old cloud backup through the `exteralesscloudbot` Mini App storage is not
migrated; Mauve 1.0 uploads its current local settings to Orbit instead.

## Versioning

- The major version is in the path. v1 changes only additively: new endpoints,
  new optional request fields, new response fields, new modules, new feature
  IDs and new error codes. Anything else needs `/v2`.
- Clients ignore unknown response fields, unknown modules in `/v1/config`,
  unknown feature IDs and unknown error codes (they fall back to the HTTP
  status). This is what lets the server grow inside v1.
- The server rejects unknown request fields with `400 invalid_request`. The
  server is always deployed before the clients that use a new field.
- The admin API (`/v1/admin`) and the `orbit admin` CLI ship together from the
  same repository. They follow the server release, not this compatibility
  promise.

## Conventions

- HTTPS only. Request and response bodies are UTF-8 JSON with
  `Content-Type: application/json`. A body with another content type gets
  `415 unsupported_media_type`.
- Telegram user IDs and custom emoji IDs are JSON integers in the signed 64-bit
  range. Custom emoji IDs exceed 2^53, so clients must parse them as `long`,
  never as `double`. When IDs are object keys, they are decimal strings.
- Times are RFC 3339 strings in UTC, for example `"2026-12-21T10:00:00Z"`.
- Durations are integers in seconds and their field names end in `_seconds`.
- Byte sizes are integers and their field names end in `_bytes`.
- Client versions are compared by `version_code` (`MAUVE_VERSION_CODE` in
  Mauve, which grows by one with every release). `version_name` (for example
  `1.0.0`) is for display only.
- Every response carries `X-Request-Id`. Clients log it with failures, so a
  user report can be matched with server logs.
- Clients send `User-Agent: Mauve/<version_name> (<version_code>; Android <sdk>)`.
  The server uses it only for logs and statistics, never to change behavior.

### Authorization

Each endpoint lists one of three kinds:

| Kind | Header | Who |
|------|--------|-----|
| `none` | — | Anyone. Protected by per-IP rate limits only |
| `user` | `Authorization: Bearer <token>` | A Telegram account logged in to Orbit, see [Login and tokens](#login-and-tokens) |
| `admin` | `Authorization: Bearer <ORBIT_ADMIN_TOKEN>` | The Orbit operator, see [Admin API](#admin-api) |

### Endpoint descriptions

Each endpoint below gives its method and path, authorization, rate limit group,
request body, responses and errors, with examples. Examples show only the
headers that matter.

## Health

### `GET /healthz`

| Auth | Rate limit |
|------|------------|
| `none` | none |

For load balancers and uptime checks. Not part of the client contract.

```http
GET /healthz

200 OK
{"status": "ok"}
```

## Errors

Every error response has the same body:

```json
{
  "error": {
    "code": "invalid_request",
    "message": "ids: too many ids, max 100"
  }
}
```

- `code` is stable and meant for code. Clients branch on it.
- `message` is English text for logs and developers. It is never shown to
  users as is and may change at any time.

| HTTP | `code` | Meaning |
|------|--------|---------|
| 400 | `invalid_request` | Malformed JSON, unknown field, wrong type or a value out of range |
| 401 | `invalid_init_data` | `init_data` has a bad signature, is too old or has no user |
| 401 | `unauthorized` | The token is missing, unknown, revoked or expired |
| 404 | `not_found` | No such resource, for example no backup yet |
| 404 | `unknown_endpoint` | No such path or method |
| 409 | `conflict` | The resource already exists |
| 412 | `revision_mismatch` | A conditional write lost a race, see [Backup](#backup) |
| 413 | `payload_too_large` | The body or a field is over its cap |
| 415 | `unsupported_media_type` | The body is not `application/json` |
| 428 | `precondition_required` | A conditional header is required and missing |
| 429 | `rate_limited` | Too many requests, see `Retry-After` |
| 500 | `internal` | A server bug. The client may retry later |
| 503 | `module_disabled` | The module is turned off on this server |
| 503 | `unavailable` | Maintenance or overload. The client may retry later |

On `401 unauthorized` a client logs in again once with fresh `initData` and
repeats the request. If that fails too, it stops calling Orbit for that account
until the next app start.

### Example

```http
POST /v1/lookup
Content-Type: application/json

{"ids": [1, 2], "extra": true}

400 Bad Request
X-Request-Id: 01JFQ3V6M7S8T9AB
{"error": {"code": "invalid_request", "message": "unknown field \"extra\""}}
```

## Rate limits

Limits are token buckets. Each endpoint belongs to one group, and endpoints in
the same group share a bucket.

| Group | Keyed by | Default | Used by |
|-------|----------|---------|---------|
| `public` | client IP | 5 per second, burst 30 | `GET /v1/config`, `POST /v1/lookup` |
| `auth` | client IP | 1 per 10 seconds, burst 5 | `POST /v1/auth/login`, failed admin authorization |
| `user` | user ID | 2 per second, burst 20 | every `user` endpoint except backup writes |
| `backup_write` | user ID | 30 per hour, burst 5 | `PUT /v1/backup` |

- A limited request gets `429 rate_limited` with `Retry-After` set to the
  whole number of seconds until a token is free.
- Behind a reverse proxy the client IP comes from `X-Real-IP`, but only when
  the connection comes from a network listed in `ORBIT_TRUSTED_PROXIES`.
- Defaults are server settings and may change without a contract change.
  Clients never hard-code them: they honor `Retry-After`.

### Client retry rules

- `429`: wait for `Retry-After`, then retry once.
- `500`, `503` and network errors: retry with exponential backoff from 1 second
  up to 5 minutes with ±20% jitter, at most 5 attempts, and only for requests
  that are safe to repeat (`GET`, `PUT`, `DELETE`, and `POST /v1/lookup`).
- Other `4xx`: do not retry the same request.

## Size caps

| What | Cap | Error |
|------|-----|-------|
| Any request body, unless stated otherwise | 64 KiB | `413 payload_too_large` |
| `PUT /v1/backup` body | 1 MiB | `413 payload_too_large` |
| Backup `data`, decoded | 512 KiB (`ORBIT_BACKUP_MAX_BYTES`) | `413 payload_too_large` |
| Backup `encryption` object, as sent | 2 KiB | `413 payload_too_large` |
| `ids` in one lookup | 100 | `400 invalid_request` |
| Badge `description` | 200 characters | `400 invalid_request` |

The backup cap is also published in `/v1/config` as
`modules.backup.max_data_bytes`, so clients can check before they upload.

## Logging and privacy

- The server never logs request or response bodies, tokens, `initData` or
  backup data.
- Lookup requests are not logged, counted or stored per ID: they reveal whose
  profiles the caller is viewing.
- Per-request logs hold the method, the path pattern (not the raw path), the
  status, the duration, the request ID and, for `user` endpoints, the user ID.
