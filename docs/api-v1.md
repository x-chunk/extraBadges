# Mauve Orbit API v1

Mauve Orbit is the single backend for the server-side features of Mauve. This
document is the v1 contract between the Orbit server and the Mauve client: the
server (`go.mauve.xchunk.org/orbit`) and Mauve 1.0 are both implemented against
it, and nothing outside it may be assumed by either side.

Status: accepted on December 22, 2026.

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
| `clients` | The client mark: "this user runs Mauve", on unless the user turns it off |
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
  Mauve, which grows by one with every change that reaches the APK, so a
  release may skip numbers). `version_name` (for example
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
| `auth` | client IP | 1 per 10 seconds, burst 5 | `POST /v1/auth/login`, `DELETE /v1/me`, failed admin authorization |
| `user` | user ID | 2 per second, burst 20 | every `user` endpoint except backup writes |
| `backup_write` | user ID | 30 per hour, burst 5 | `PUT /v1/backup` |

- A limited request gets `429 rate_limited` with `Retry-After` set to the
  whole number of seconds until a token is free.
- An IPv6 client is counted by its /64 network, not by its single address.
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
| Backup `written_by.version_name` | 64 characters | `400 invalid_request` |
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

- Log in for an account when its user connects it to Orbit, never before that
  and never for the other accounts on the device.
- "Connected" is a fact the client stores per account, apart from the token. An
  account that is not connected sends no authorized request.
- Renew when less than 7 days are left, sending the old token as described
  above, and after any `401 unauthorized`.
- Keep tokens in app-private storage, never in the settings backup.
- To disconnect, hide the client mark, then call `DELETE /v1/auth/session`. The
  account stays connected if either fails. The backup stays in Orbit.
- On logout from an account, call `DELETE /v1/auth/session`, delete the token
  and end the connection, even if the call fails.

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
    "clients": {"version": 1},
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
as of `034af7bc`, except for the `orbit.*` rows, which name the Mauve 1.0 code.

### Orbit features

| ID | Feature | Where |
|----|---------|-------|
| `orbit.badges` | Showing badges next to names | `badges/ExtraBadgesController` |
| `orbit.client_mark` | Showing and sending the client mark | `badges/ClientMarkSync`, `badges/ClientMarkBottomSheet` |
| `orbit.backup` | Cloud backup of settings | `backup/CloudBackup`, `settings/OpenExteraCloudActivity` |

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
Mauve. The "show client mark" setting is on by default and the user can turn it
off. Mauve sends the mark only while it is on, separately for each account, and
only for accounts connected to Orbit.

The server only knows that a user runs Mauve. How the mark looks, its icon and its
text, is up to the client.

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

## Backup

Module `backup`. One cloud copy of Mauve settings per Telegram account. The
server stores an envelope with an opaque `data` blob and never reads the
settings inside. It replaces the backup through the `exteralesscloudbot` Mini
App storage, which is not migrated.

### Which account holds the backup

- A device backs up to one "backup account" and uses that account's token for
  every backup call.
- By default it is the first account connected to Orbit on the device. The user
  can pick another connected one in the backup screen.
- If the backup account logs out, the device switches to the first remaining
  account and shows the change in the backup screen.
- The same Telegram account on several devices shares one backup.

### Envelope

The body of `PUT /v1/backup` and the `envelope` in `GET /v1/backup`:

| Field | Type | Notes |
|-------|------|-------|
| `envelope_version` | integer, required | `1`. A new layout of this object needs a new value |
| `written_by` | version, required | The Mauve version that wrote this copy, for example `{"version_code": 10200, "version_name": "1.0.0"}` |
| `encryption` | object, required | How `data` is protected, at most 2 KiB as sent |
| `encryption.scheme` | string, required | `none` in 1.0. Matches `^[a-z0-9][a-z0-9-]*$` |
| `data` | string, required | Standard base64 with padding. At most `modules.backup.max_data_bytes` once decoded |

The server checks the shape above and stores `encryption` exactly as sent,
with all its other fields. Any scheme name is accepted. That way encrypted
backups in Mauve 1.1 need no server change.

Reserved for 1.1, the shape of an encrypted envelope. The exact scheme name,
algorithms and parameters are decided in 1.1; this example only shows that the
KDF parameters, the salt and the nonce travel in the clear in `encryption`:

```json
{
  "envelope_version": 1,
  "written_by": {"version_code": 10300, "version_name": "1.1.0"},
  "encryption": {
    "scheme": "argon2id-xchacha20poly1305",
    "kdf": {"salt": "3q2+7w8mQk2l1n2b3V4x5A==", "memory_kib": 65536, "iterations": 3, "parallelism": 1},
    "nonce": "AAECAwQFBgcICQoLDA0ODxAREhMUFRYX"
  },
  "data": "..."
}
```

A client that meets a scheme it does not know neither restores nor
overwrites that backup. It tells the user that the backup was made by a newer
Mauve and asks them to update.

### Settings inside `data`

With scheme `none`, `data` is gzip-compressed UTF-8 JSON. With another scheme
it is that same gzip-compressed JSON, encrypted.

```json
{
  "schema_version": 1,
  "device": {"name": "Pixel 8"},
  "settings": {
    "OEShowClientMark": true,
    "OEShowExtraBadges": true
  }
}
```

| Field | Notes |
|-------|-------|
| `schema_version` | Version of the settings schema. Grows when a client migration is needed |
| `device` | Optional. `name` tells which device wrote the copy, at most 64 characters: the name from its system settings, or the brand and model without one. It may hold a real name, so it is shown only to the account's owner. Clients must accept a copy without it |
| `settings` | Flat map from a stable setting key to a JSON value |

So that new settings never break older clients or other devices:

1. **Unknown keys are ignored on restore.** Known keys that are missing take
   their default value.
2. **Unknown keys are not lost.** Before uploading, a client keeps every key of
   the cloud copy that it does not know. Mauve 1.1 must not erase settings
   written by Mauve 1.3 on another device.
3. **Keys are never renamed and never change type.** A change means a new key
   and a client migration keyed on `schema_version`.

Mauve's own settings use their preference key as is. Telegram's settings are
prefixed with the name of their preference file: `mainconfig.fontSize`. JSON has
one number type and Android has several, so a 64-bit integer has the suffix
`_long` and a float has `_float`; the suffix is part of the key.

Never put these into a backup: Orbit tokens, Telegram session data, passwords,
and API keys of AI and other providers. From Mauve 1.1, API keys may be
included only when the backup is encrypted. The same goes for personal data:
local names, bookmarks, per-chat filters and exceptions, and locations stay on
the device until backups are encrypted.

### Backup metadata

| Field | Type | Notes |
|-------|------|-------|
| `revision` | integer | 64-bit. Grows by one with every `PUT` that replaces a backup. Also sent as `ETag: "<revision>"` |
| `updated_at` | time | Time of the last `PUT` |
| `data_bytes` | integer | Size of decoded `data` |
| `envelope_version` | integer | From the envelope |
| `encryption_scheme` | string | `encryption.scheme` from the envelope |
| `written_by` | version | From the envelope |

A new backup does not start at revision 1. Its first revision is above every
revision the user's deleted backups had, so a device that remembers an old
revision gets `412` instead of overwriting the new backup. Clients treat the
number as opaque.

### `GET /v1/backup/meta`

| Auth | Rate limit |
|------|------------|
| `user` | `user` |

Metadata only, for the backup screen and to decide whether to restore.

```http
GET /v1/backup/meta
Authorization: Bearer orb_q3Nf0x6r2CwYb8sT1kZpVhLmEaDgJuIoQyRzXc4tW5e

200 OK
ETag: "7"
{
  "revision": 7,
  "updated_at": "2026-12-21T09:41:05Z",
  "data_bytes": 18234,
  "envelope_version": 1,
  "encryption_scheme": "none",
  "written_by": {"version_code": 10200, "version_name": "1.0.0"}
}
```

Errors: `401 unauthorized`, `404 not_found` when there is no backup,
`429 rate_limited`, `503 module_disabled`.

### `GET /v1/backup`

| Auth | Rate limit |
|------|------------|
| `user` | `user` |

The metadata and the envelope. With `If-None-Match: "<revision>"` matching the
current revision the answer is `304 Not Modified` with no body.

```http
GET /v1/backup
Authorization: Bearer orb_q3Nf0x6r2CwYb8sT1kZpVhLmEaDgJuIoQyRzXc4tW5e

200 OK
ETag: "7"
{
  "revision": 7,
  "updated_at": "2026-12-21T09:41:05Z",
  "data_bytes": 92,
  "envelope_version": 1,
  "encryption_scheme": "none",
  "written_by": {"version_code": 10200, "version_name": "1.0.0"},
  "envelope": {
    "envelope_version": 1,
    "written_by": {"version_code": 10200, "version_name": "1.0.0"},
    "encryption": {"scheme": "none"},
    "data": "H4sIAAAAAAAC/6tWKk7OSM1NjC9LLSrOzM9TsjLUUSpOLSnJzEsvVrKqVvJ3Dc7IL3fOyUzNK/FNLMpWsiopKk3VgYq7VpQUJTolpqSnFkMkamsBkuk4clIAAAA="
  }
}
```

Errors: `401 unauthorized`, `404 not_found`, `429 rate_limited`,
`503 module_disabled`.

### `PUT /v1/backup`

| Auth | Rate limit | Body cap |
|------|------------|----------|
| `user` | `backup_write` | 1 MiB |

Replaces the backup with the envelope in the body. Every write is conditional,
so two devices cannot silently overwrite each other:

| Header | Meaning |
|--------|---------|
| `If-Match: "<revision>"` | Replace only if the current revision is this one |
| `If-None-Match: *` | Create only if there is no backup yet |

`If-Match` takes a single revision; `*` and lists are not supported. Sending
both headers is an error too.

A write without either header gets `428 precondition_required`. A write whose
condition fails gets `412 revision_mismatch`. On success the answer is `200`
with the new metadata.

```http
PUT /v1/backup
Authorization: Bearer orb_q3Nf0x6r2CwYb8sT1kZpVhLmEaDgJuIoQyRzXc4tW5e
If-Match: "7"
Content-Type: application/json

{
  "envelope_version": 1,
  "written_by": {"version_code": 10200, "version_name": "1.0.0"},
  "encryption": {"scheme": "none"},
  "data": "H4sIAAAAAAAC/6tWKk7OSM1NjC9LLSrOzM9TsjLUUSpOLSnJzEsvVrKqVvJ3Dc7IL3fOyUzNK/FNLMpWsiopKk3VgYq7VpQUJTolpqSnFkMkamsBkuk4clIAAAA="
}

200 OK
ETag: "8"
{
  "revision": 8,
  "updated_at": "2026-12-21T10:02:13Z",
  "data_bytes": 92,
  "envelope_version": 1,
  "encryption_scheme": "none",
  "written_by": {"version_code": 10200, "version_name": "1.0.0"}
}
```

```http
PUT /v1/backup
Authorization: Bearer orb_q3Nf0x6r2CwYb8sT1kZpVhLmEaDgJuIoQyRzXc4tW5e
If-Match: "6"
Content-Type: application/json

{"envelope_version": 1, "written_by": {"version_code": 10200, "version_name": "1.0.0"}, "encryption": {"scheme": "none"}, "data": "..."}

412 Precondition Failed
ETag: "7"
{"error": {"code": "revision_mismatch", "message": "backup revision is 7"}}
```

Errors: `400 invalid_request` (bad shape, `envelope_version` other than 1, bad
scheme name, bad base64, malformed conditional header), `401 unauthorized`, `412 revision_mismatch`,
`413 payload_too_large`, `415 unsupported_media_type`,
`428 precondition_required`, `429 rate_limited`, `503 module_disabled`.

### `DELETE /v1/backup`

| Auth | Rate limit |
|------|------------|
| `user` | `user` |

Deletes the user's backup. Idempotent: `204` also when there was none.

```http
DELETE /v1/backup
Authorization: Bearer orb_q3Nf0x6r2CwYb8sT1kZpVhLmEaDgJuIoQyRzXc4tW5e

204 No Content
```

Errors: `401 unauthorized`, `429 rate_limited`, `503 module_disabled`.

### Client sync rules

- **Turning backup on.** Read the backup. If there is none, upload the local
  settings with `If-None-Match: *`. If it comes from another device, ask which
  settings to keep: restore it, or replace it as described in the next point.
- **Uploading.** Wait until settings have been unchanged for 60 seconds. Then
  fetch the current backup, merge (keys from the cloud copy that this client
  does not know, plus every key this client knows from local settings) and
  `PUT` with `If-Match: "<revision>"`. Write over a copy only if this device
  wrote or restored it last, the user chose to replace it, or the merge changes
  none of its settings. On `412` read the copy again under the same rule, at
  most 3 times in a row.
- **One device at a time.** When automatic saving meets a copy from another
  device, it turns off on this client until the user turns it on again.
- **Restoring.** Apply known keys, keep defaults for missing ones, and keep the
  cloud copy's revision as the base of the next upload. A client that saves
  automatically writes the copy once after restoring it, so the device that
  saved before notices.
- **Switched off.** When `orbit.backup` is switched off or the module is
  absent from the config, stop syncing and hide the backup screen; local
  settings stay as they are.

## Deleting user data

Every module implements "delete everything about this user" as part of the
module interface. One endpoint runs it across all modules, and a button in
Mauve calls it.

### `DELETE /v1/me`

| Auth | Rate limit |
|------|------------|
| `user` | `auth` |

Deletes everything Orbit holds about the token's user, in one transaction:

| Module | What goes |
|--------|-----------|
| core | Every token of the user, on every device, including the one used for this request |
| `badges` | The user's badge |
| `clients` | The user's client mark record |
| `backup` | The user's backup |

Modules added later join this list through the same interface, without a
contract change. Rate limit state and request logs, which hold no data beyond
the user ID and expire on their own, are not part of it.

No body. Idempotent in effect: after a success the token is dead, so a repeat
gets `401 unauthorized`.

```http
DELETE /v1/me
Authorization: Bearer orb_q3Nf0x6r2CwYb8sT1kZpVhLmEaDgJuIoQyRzXc4tW5e

204 No Content
```

Errors: `401 unauthorized`, `429 rate_limited`, `500 internal` (nothing is
deleted).

### Client rules

- The button acts on one account; the screen says which. A user with several
  accounts deletes each one separately.
- Ask for confirmation first and say that the badge, the client mark and the
  cloud backup are gone for good.
- After `204`, forget the account's token, end its connection, and turn off
  backup if it was the backup account. Otherwise the next sync would create the
  data again right away. The "show client mark" setting stays as it is.
- The admin can do the same for a user on request, see
  [Admin API](#admin-api).

## Admin API

For the Orbit operator. Every endpoint is under `/v1/admin` and needs
`Authorization: Bearer <ORBIT_ADMIN_TOKEN>`; anything else gets
`401 unauthorized`. The token is compared in constant time. Failed attempts
count against the `auth` rate limit group; authorized requests are not
limited.

The admin API ships with the server and the CLI, see [Versioning](#versioning).
The reverse proxy may restrict `/v1/admin` to trusted addresses; the CLI talks
to the local port by default.

Changes to feature switches and client versions show up in `/v1/config` right
away, with a new `ETag`.

### Badges

| Method | Path | Body | Success |
|--------|------|------|---------|
| GET | `/v1/admin/badges` | — | `200`, array of badges |
| GET | `/v1/admin/badges/{user_id}` | — | `200`, badge |
| POST | `/v1/admin/badges` | badge | `201`, badge, `Location` header. `409 conflict` if the user has one |
| PUT | `/v1/admin/badges/{user_id}` | badge | `200`, badge. Creates or replaces |
| PATCH | `/v1/admin/badges/{user_id}` | `emoji_id` and/or `description` | `200`, badge |
| DELETE | `/v1/admin/badges/{user_id}` | — | `204` |

A badge is `{"user_id": 123456789, "emoji_id": 5368324170671202286, "description": "Mauve developer"}`.
`user_id` and `emoji_id` are positive. `description` is trimmed, may be
empty and is at most 200 characters. In `PUT`, a `user_id` in the body must
match the path. Unknown users get `404 not_found` from `GET`, `PATCH` and
`DELETE`.

```http
PUT /v1/admin/badges/123456789
Authorization: Bearer <ORBIT_ADMIN_TOKEN>
Content-Type: application/json

{"emoji_id": 5368324170671202286, "description": "Mauve developer"}

200 OK
{"user_id": 123456789, "emoji_id": 5368324170671202286, "description": "Mauve developer"}
```

### Feature switches

| Method | Path | Body | Success |
|--------|------|------|---------|
| GET | `/v1/admin/features` | — | `200`, `{"features": {...}}` |
| PUT | `/v1/admin/features/{feature_id}` | switch | `200`, switch |
| DELETE | `/v1/admin/features/{feature_id}` | — | `204`. The feature is on again for everyone |

A switch is the entry from `/v1/config` plus an admin-only `note`:

| Field | Type | Notes |
|-------|------|-------|
| `enabled` | boolean, required | |
| `min_version_code` | integer, optional | |
| `max_version_code` | integer, optional | Not below `min_version_code` |
| `note` | string, optional | Why it was switched, at most 500 characters. Never sent to clients |

`feature_id` must match the ID rule in [Feature IDs](#feature-ids). The server
does not check it against the registry; the CLI warns about IDs that are not
in it.

```http
PUT /v1/admin/features/player.online_lyrics
Authorization: Bearer <ORBIT_ADMIN_TOKEN>
Content-Type: application/json

{"enabled": false, "max_version_code": 10201, "note": "lrclib changed its API"}

200 OK
{"enabled": false, "max_version_code": 10201, "note": "lrclib changed its API"}
```

### Client versions

| Method | Path | Body | Success |
|--------|------|------|---------|
| GET | `/v1/admin/client-versions` | — | `200`, `client_versions` as in `/v1/config` |
| PUT | `/v1/admin/client-versions` | `client_versions` | `200`, the saved value |

`PUT` replaces the whole object: an omitted or `null` `recommended` or
`minimum` removes that threshold. `release_url` is required and must be an
`https` URL. A `minimum` above `recommended` gets `400 invalid_request`.

```http
PUT /v1/admin/client-versions
Authorization: Bearer <ORBIT_ADMIN_TOKEN>
Content-Type: application/json

{
  "recommended": {"version_code": 10205, "version_name": "1.0.2"},
  "minimum": {"version_code": 10200, "version_name": "1.0.0"},
  "release_url": "https://github.com/x-mauve/mauve4A/releases/latest"
}

200 OK
{
  "recommended": {"version_code": 10205, "version_name": "1.0.2"},
  "minimum": {"version_code": 10200, "version_name": "1.0.0"},
  "release_url": "https://github.com/x-mauve/mauve4A/releases/latest"
}
```

### Users

| Method | Path | Success |
|--------|------|---------|
| GET | `/v1/admin/users/{user_id}` | `200`, what each module holds about the user |
| DELETE | `/v1/admin/users/{user_id}` | `204`. The same as [`DELETE /v1/me`](#delete-v1me) for that user |

```http
GET /v1/admin/users/123456789
Authorization: Bearer <ORBIT_ADMIN_TOKEN>

200 OK
{
  "user_id": 123456789,
  "tokens": {"live": 2},
  "badge": {"emoji_id": 5368324170671202286, "description": "Mauve developer"},
  "client": {"last_seen": "2026-12-21T08:00:00Z", "hidden": false, "visible": true},
  "backup": {"revision": 7, "updated_at": "2026-12-21T09:41:05Z", "data_bytes": 18234, "encryption_scheme": "none"}
}
```

Modules with nothing about the user give `null`. A user Orbit knows nothing
about still gets `200` with all `null` and `"live": 0`.

### Stats

`GET /v1/admin/stats` gives totals, with no per-user data:

```http
GET /v1/admin/stats
Authorization: Bearer <ORBIT_ADMIN_TOKEN>

200 OK
{
  "users_with_live_tokens": 1834,
  "visible_client_marks": 1210,
  "badges": 37,
  "backups": 902,
  "backup_data_bytes": 17321554
}
```

## Admin CLI

The `orbit` binary runs the server (`orbit serve`) and the admin client
(`orbit admin`). Each admin command is one call to the admin API above.

| Setting | Flag | Env | Default |
|---------|------|-----|---------|
| Server URL | `--url` | `ORBIT_ADMIN_URL` | `http://127.0.0.1:8080` |
| Admin token | — | `ORBIT_ADMIN_TOKEN` | required |
| Raw JSON output | `--json` | — | off: tables |

The token is read only from the environment, so it does not end up in shell
history or in the process list.

| Command | Endpoint |
|---------|----------|
| `orbit admin badges list` | `GET /v1/admin/badges` |
| `orbit admin badges get <user_id>` | `GET /v1/admin/badges/{user_id}` |
| `orbit admin badges set <user_id> --emoji <emoji_id> [--description <text>]` | `PUT /v1/admin/badges/{user_id}` |
| `orbit admin badges delete <user_id>` | `DELETE /v1/admin/badges/{user_id}` |
| `orbit admin features list` | `GET /v1/admin/features` |
| `orbit admin features disable <feature_id> [--min-version-code N] [--max-version-code N] [--note <text>]` | `PUT /v1/admin/features/{feature_id}` with `enabled: false` |
| `orbit admin features enable <feature_id>` | `DELETE /v1/admin/features/{feature_id}` |
| `orbit admin versions show` | `GET /v1/admin/client-versions` |
| `orbit admin versions set [--recommended <code>:<name>] [--minimum <code>:<name>] --release-url <url>` | `PUT /v1/admin/client-versions` |
| `orbit admin users show <user_id>` | `GET /v1/admin/users/{user_id}` |
| `orbit admin users delete <user_id> [--yes]` | `DELETE /v1/admin/users/{user_id}`, asks first unless `--yes` |
| `orbit admin stats` | `GET /v1/admin/stats` |

`badges set` without `--description` keeps the current description.

Exit codes: `0` success, `1` the server returned an error (its `code` and
`message` go to stderr), `2` bad usage, `3` the server could not be reached.

```console
$ orbit admin features disable player.online_lyrics --max-version-code 10201 --note "lrclib changed its API"
player.online_lyrics  off  versions ≤ 10201  lrclib changed its API

$ orbit admin versions set --recommended 10205:1.0.2 --minimum 10200:1.0.0 \
    --release-url https://github.com/x-mauve/mauve4A/releases/latest
recommended  1.0.2 (10205)
minimum      1.0.0 (10200)
release_url  https://github.com/x-mauve/mauve4A/releases/latest
```

Admin commands in the Telegram bot are an idea for later, and a web panel may
follow 1.0 if needed. Both would use this same admin API.
