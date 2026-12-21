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
