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

## Login and tokens

A client proves that it controls a Telegram account with Mini App `initData`
signed by `@MauveOrbitBot` and gets an Orbit token for that account in return.
Every `user` endpoint takes the token, and modules receive the verified user ID
from the core. No module checks `initData` itself.

### Getting `initData`

The Mini App is never opened. For each logged-in account the client:

1. resolves `MAUVE_ORBIT_BOT` (`MauveOrbitBot`) to a bot user;
2. calls `messages.requestMainWebView` with `platform = "android"`;
3. takes `tgWebAppData` from the fragment of the returned URL and URL-decodes
   it once. The result is the `init_data` string.

### Tokens

- A token is an opaque string: `orb_` followed by 43 base64url characters
  (32 random bytes). Clients store it as is and never parse it.
- The server stores only the SHA-256 hash of each token.
- A token lives 30 days (`ORBIT_TOKEN_TTL`, default `720h`). It is not extended
  by use; a client renews it by logging in again.
- A token belongs to one Telegram account. A client with several accounts holds
  one token per account and uses the token of the account the action is for.
- A user has at most 20 live tokens. A new login beyond that revokes the oldest.
- There are no JWTs and no refresh tokens.

### `POST /v1/auth/login`

| Auth | Rate limit | Body cap |
|------|------------|----------|
| `none`, or `user` when renewing | `auth` | 64 KiB |

Request:

| Field | Type | Notes |
|-------|------|-------|
| `init_data` | string, required | Signed by `@MauveOrbitBot`, `auth_date` no older than `ORBIT_INITDATA_MAX_AGE` (default `24h`) and at most 1 minute in the future |

When the request also carries `Authorization: Bearer <old token>` and that
token is live and belongs to the same user, the server revokes it in the same
transaction that issues the new one. An old token that is unknown, expired or
belongs to another user is ignored, not an error.

Response `200`:

| Field | Type | Notes |
|-------|------|-------|
| `token` | string | The new token |
| `user_id` | integer | The Telegram user ID from `init_data` |
| `expires_at` | time | When the token stops working |

Logging in has no side effects in modules: it does not set the client mark and
does not touch the backup.

```http
POST /v1/auth/login
Content-Type: application/json

{"init_data": "query_id=AAH...&user=%7B%22id%22%3A123456789%7D&auth_date=1766311200&hash=9f2c..."}

200 OK
{
  "token": "orb_q3Nf0x6r2CwYb8sT1kZpVhLmEaDgJuIoQyRzXc4tW5e",
  "user_id": 123456789,
  "expires_at": "2027-01-20T10:00:00Z"
}
```

```http
POST /v1/auth/login
Content-Type: application/json

{"init_data": "user=%7B%22id%22%3A123456789%7D&auth_date=1766000000&hash=00"}

401 Unauthorized
{"error": {"code": "invalid_init_data", "message": "init data has a bad signature or is too old"}}
```

Errors: `400 invalid_request` (no `init_data`), `401 invalid_init_data`,
`413 payload_too_large`, `429 rate_limited`.

### `DELETE /v1/auth/session`

| Auth | Rate limit |
|------|------------|
| `user` | `user` |

Revokes the token used for this request. Mauve calls it when the user logs out
of a Telegram account, then forgets the token. No body.

```http
DELETE /v1/auth/session
Authorization: Bearer orb_q3Nf0x6r2CwYb8sT1kZpVhLmEaDgJuIoQyRzXc4tW5e

204 No Content
```

Errors: `401 unauthorized` when the token is already dead. Clients treat it as
success.

### Client token lifecycle

- Log in for an account the first time an Orbit feature needs a token for it,
  not at app start for every account.
- Renew when less than 7 days are left, sending the old token as described
  above, and after any `401 unauthorized`.
- Keep tokens in app-private storage, never in the settings backup.
- On logout from an account, call `DELETE /v1/auth/session` and delete the
  token, even if the call fails.

## Config

### `GET /v1/config`

| Auth | Rate limit |
|------|------------|
| `none` | `public` |

The client's view of the server: which modules are on and their settings,
which client features are switched off, and which client versions are still
supported. The response is the same for every caller.

Response `200`:

| Field | Type | Notes |
|-------|------|-------|
| `modules` | object | One entry per enabled module, keyed by module ID. A module that is absent is off |
| `modules.<id>.version` | integer | Version of the module's API. Starts at 1 and grows only with additive changes |
| `features` | object | Overrides of client features, keyed by [feature ID](#feature-ids). A feature that is absent is on |
| `features.<id>.enabled` | boolean | `false` switches the feature off |
| `features.<id>.min_version_code` | integer, optional | The override applies only to clients with `version_code` at or above this |
| `features.<id>.max_version_code` | integer, optional | The override applies only to clients with `version_code` at or below this |
| `client_versions.recommended` | version, optional | Older clients are asked to update |
| `client_versions.minimum` | version, optional | Older clients lose Orbit features until they update |
| `client_versions.release_url` | string | Where the update prompt sends the user |
| `refresh_interval_seconds` | integer | How often a running client fetches the config again |
| `lookup.max_ids` | integer | Most IDs per lookup |
| `lookup.cache_ttl_seconds` | integer | How long a client may reuse a lookup result |

A version is `{"version_code": 10200, "version_name": "1.0.0"}`.

Module settings in v1:

| Field | Type | Notes |
|-------|------|-------|
| `modules.clients.mark.emoji_id` | integer, optional | Custom emoji shown as the client mark |
| `modules.clients.mark.text` | string | Text of the client mark sheet |
| `modules.backup.max_data_bytes` | integer | Cap on decoded backup `data` |

The response has `ETag` and `Cache-Control: public, max-age=300`. Clients send
`If-None-Match` and get `304 Not Modified` with no body when nothing changed.

```http
GET /v1/config
If-None-Match: "c-41"

200 OK
ETag: "c-42"
Cache-Control: public, max-age=300
{
  "modules": {
    "badges": {"version": 1},
    "clients": {
      "version": 1,
      "mark": {"emoji_id": 5368324170671202286, "text": "Mauve user"}
    },
    "backup": {
      "version": 1,
      "max_data_bytes": 524288
    }
  },
  "features": {
    "feed": {"enabled": false},
    "player.online_lyrics": {"enabled": false, "max_version_code": 10201}
  },
  "client_versions": {
    "recommended": {"version_code": 10205, "version_name": "1.0.2"},
    "minimum": {"version_code": 10200, "version_name": "1.0.0"},
    "release_url": "https://github.com/x-mauve/mauve4A/releases/latest"
  },
  "refresh_interval_seconds": 3600,
  "lookup": {"max_ids": 100, "cache_ttl_seconds": 600}
}
```

Errors: `429 rate_limited`, `500 internal`, `503 unavailable`.

### Feature switches

- A feature is off for a client when its entry has `enabled: false` and the
  client's `version_code` is inside the optional `min_version_code` and
  `max_version_code` bounds.
- IDs are hierarchical. Switching off `player` switches off `player.online_lyrics` and every
  other ID that starts with `player.`. A child entry cannot switch a feature back on
  while its parent is off.
- Switching a feature off hides it at its entry point: its settings, buttons
  and background work. The user's settings for it are kept, so it comes back as
  it was when the switch is lifted.
- In 1.0 the client just hides the feature. A screen that explains why comes
  later with an additive `reason` field.
- Unknown IDs are ignored, so the server can list features of newer clients.

### Client versions

| Client `version_code` | Behavior |
|-----------------------|----------|
| below `minimum` | Every Orbit feature is off: no lookup, no client mark, no backup, no login. A banner that cannot be closed asks the user to update and links to `release_url`. Messaging and the rest of the app keep working |
| below `recommended`, at or above `minimum` | A dialog asks the user to update and links to `release_url`. It can be closed and is shown again only when `recommended` changes |
| at or above `recommended` | Nothing |

`minimum` is never above `recommended`; the admin API rejects such a pair.

### When Orbit cannot be reached

- The client keeps the last config it received, with the time it got it.
- Without a fresh response it uses that cached config, however old.
- With no cached config at all it treats every feature as on, enforces no
  version threshold and treats every module as off until Orbit answers.
- The client fetches the config at app start and then every
  `refresh_interval_seconds` while running. Failures follow the retry rules in
  [Rate limits](#rate-limits).

## Feature IDs

Every Mauve feature that the server can switch off has a stable ID. The client
checks the switch at the feature's entry point, see
[Feature switches](#feature-switches).

Rules:

- An ID matches `^[a-z][a-z0-9_]*(\.[a-z][a-z0-9_]*)*$`. A dot separates a
  parent from a child.
- IDs never change meaning and are never reused. A feature removed from Mauve
  keeps its row here, marked retired.
- `orbit.*` is reserved for features that talk to Orbit.
- New IDs are additive: a Mauve release adds its rows to this table in the same
  change that adds the switch check. Mauve 1.0 may add IDs while wiring entry
  points.
- A feature without an ID cannot be switched off.

Paths are relative to `TMessagesProj/src/main/java/app/exteraless/` (Java) or
`TMessagesProj/src/main/kotlin/app/exteraless/` (Kotlin) in `x-mauve/mauve4A`,
as of `034af7bc`.

### Orbit features

| ID | Feature | Where |
|----|---------|-------|
| `orbit.badges` | Showing badges next to names | `badges/ExtraBadgesController` |
| `orbit.client_mark` | Showing and sending the client mark | `badges/ExtraBadgesRegistration`, `badges/ClientMarkBottomSheet` |
| `orbit.backup` | Cloud backup of settings | `settings/OpenExteraCloudActivity`, `tw/nekomimi/nekogram/helpers/CloudSettingsHelper` (from `java/`), and their replacement |

### Features that use other services

| ID | Feature | Where |
|----|---------|-------|
| `ai` | AI assistant with the user's own providers | `ai/` |
| `ai.telegram_replacement` | AI in place of Telegram's editor and summaries | `ai/TelegramAiReplacement` |
| `links.cleaner` | Tracking parameter removal with downloaded filter lists | `links/` (Kotlin) |
| `math.currency` | Currency conversion in inline math | `math/CalcmulaCurrency` |
| `pillstack.exchange_rates` | Exchange rates in Pill Stack | `pillstack/ExchangeRates` |
| `player.online_lyrics` | Lyrics from online providers | `player/OnlineLyrics` |
| `plugins` | Plugins and their runtime | `plugins/` |
| `proxy.ping` | Proxy latency checks | `proxy/ProxyPingController` |
| `speech.vosk` | Offline speech recognition with downloadable Vosk models | `speech/Vosk*` |
| `updater` | Update checks and downloads | `updater/` |

### Local features

| ID | Feature | Where |
|----|---------|-------|
| `app_icons` | Alternative app icons | `appicons/` |
| `backup.ayu_import` | Import from an AyuGram database | `backup/AyuDatabaseImport` |
| `backup.local` | Local settings export and import, including `.extera` files | `backup/EtgBackup`; `tw/nekomimi/nekogram/helpers/SettingsBackupHelper` (from `java/`) |
| `camera.camerax` | CameraX engine for round video messages | `camera/` |
| `chats.cross_account_forward` | Forwarding between own accounts | `chats/CrossAccountForwardHelper` (Kotlin) |
| `chats.translate_before_send` | Translating a message before sending | `components/TranslateBeforeSendWrapper` |
| `chats.user_lookup` | Finding the owner of a sticker or emoji pack | `chats/UserLookup` |
| `crash.reports` | Crash report dialog | `crash/` |
| `feed` | Channel feed | `feed/` |
| `ghost.own_last_seen` | Control over own last seen | `ghost/OwnLastSeen` |
| `glyph` | Nothing Glyph effects | `glyph/` |
| `holidays` | Holiday greeting sheets | `general/HolidaySheet` |
| `icon_packs` | Icon packs | `icons/` |
| `math.inline` | Inline math results | `math/InlineMathController` |
| `nowplaying` | Now playing integration | `nowplaying/` |
| `pillstack` | Pill Stack in search | `pillstack/` |
| `player` | Material 3 music player | `player/` |
| `privacy.bot_accounts` | Routing of bot starts between accounts | `privacy/` |
| `speech.system_stt` | System speech recognition | `speech/SystemSttTranscriber` |

## Lookup

### `POST /v1/lookup`

| Auth | Rate limit | Body cap |
|------|------------|----------|
| `none` | `public` | 64 KiB |

One batched request for everything Orbit knows about the users a client is
showing: chat lists, profiles, messages, members. Each module adds its own
field to a user, so a new module adds data without a new request.

There is no token on purpose: a lookup must not tie a viewer to the profiles
they view. The server does not log, count or store the IDs (see
[Logging and privacy](#logging-and-privacy)).

Request:

| Field | Type | Notes |
|-------|------|-------|
| `ids` | array of integers, required | Telegram user IDs, at most `lookup.max_ids` (100). Duplicates and non-positive IDs are dropped |

Response `200`:

| Field | Type | Notes |
|-------|------|-------|
| `users` | object | Keyed by user ID. A user with nothing to show is left out |
| `users.<id>.<field>` | object | One field per module that has data for the user, see [Badges](#badges) and [Client mark](#client-mark) |

Clients ignore fields they do not know. A module that is off in `/v1/config`
adds no field.

```http
POST /v1/lookup
Content-Type: application/json

{"ids": [123456789, 222, 333]}

200 OK
{
  "users": {
    "123456789": {
      "badge": {"emoji_id": 5368324170671202286, "description": "Mauve developer"},
      "client": {}
    },
    "222": {
      "client": {}
    }
  }
}
```

A request with 101 IDs:

```http
POST /v1/lookup
Content-Type: application/json

{"ids": [1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16, 17, 18, 19, 20, 21, 22, 23, 24, 25, 26, 27, 28, 29, 30, 31, 32, 33, 34, 35, 36, 37, 38, 39, 40, 41, 42, 43, 44, 45, 46, 47, 48, 49, 50, 51, 52, 53, 54, 55, 56, 57, 58, 59, 60, 61, 62, 63, 64, 65, 66, 67, 68, 69, 70, 71, 72, 73, 74, 75, 76, 77, 78, 79, 80, 81, 82, 83, 84, 85, 86, 87, 88, 89, 90, 91, 92, 93, 94, 95, 96, 97, 98, 99, 100, 101]}

400 Bad Request
{"error": {"code": "invalid_request", "message": "ids: too many ids, max 100"}}
```

Errors: `400 invalid_request`, `413 payload_too_large`, `429 rate_limited`,
`500 internal`, `503 unavailable`.

### Client rules

- Batch IDs: collect the users that appear on screen and send them together,
  up to `lookup.max_ids` per request.
- Cache each result, including "nothing to show", for
  `lookup.cache_ttl_seconds`. Do not ask about the same user again sooner.
- After the user changes their own client mark, drop the cached entry for
  their own ID.
- When `orbit.badges` or `orbit.client_mark` is switched off, ignore that
  field. When both are off, do not call lookup at all.

## Badges

Module `badges`. A badge is a custom emoji shown to the right of a user's name,
with an optional description shown when it is tapped. Badges are granted only
by the admin, see [Admin API](#admin-api). The module has no `user`
endpoints.

### Lookup field `badge`

| Field | Type | Notes |
|-------|------|-------|
| `emoji_id` | integer | Custom emoji document ID |
| `description` | string | May be empty: then the client shows no description |

```json
{"badge": {"emoji_id": 5368324170671202286, "description": "Mauve developer"}}
```

## Client mark

Module `clients`. The client mark tells other Mauve users that a person runs
Mauve. It is opt-in per user: Mauve sends it only while the "show client mark"
setting is on, separately for each account.

The mark's emoji and text are the same for everyone and come from
`modules.clients.mark` in `/v1/config`
(`ORBIT_CLIENTS_MARK_EMOJI_ID`, `ORBIT_CLIENTS_MARK_TEXT`).

A mark is visible while it is not hidden and was renewed within
`ORBIT_CLIENTS_TTL` (default `720h`). An account that stops renewing, for
example because Mauve was uninstalled, loses the mark by itself.

### Lookup field `client`

An empty object. Its presence means the user shows the client mark. Future
fields are additive.

```json
{"client": {}}
```

### `PUT /v1/clients/me`

| Auth | Rate limit |
|------|------------|
| `user` | `user` |

Shows the mark for the token's user and renews it. No body. Idempotent.

```http
PUT /v1/clients/me
Authorization: Bearer orb_q3Nf0x6r2CwYb8sT1kZpVhLmEaDgJuIoQyRzXc4tW5e

204 No Content
```

### `DELETE /v1/clients/me`

| Auth | Rate limit |
|------|------------|
| `user` | `user` |

Hides the mark for the token's user until the next `PUT`. No body.
Idempotent: hiding a user who never had a mark also returns `204`.

```http
DELETE /v1/clients/me
Authorization: Bearer orb_q3Nf0x6r2CwYb8sT1kZpVhLmEaDgJuIoQyRzXc4tW5e

204 No Content
```

Errors for both: `401 unauthorized`, `429 rate_limited`,
`503 module_disabled`.

### Client rules

- While the setting is on, `PUT` once per 24 hours per account, and right
  away when the user turns the setting on.
- When the user turns the setting off, `DELETE` right away for every account
  that had the mark, and retry until it succeeds.
- When `orbit.client_mark` is switched off, send nothing and show no marks.
