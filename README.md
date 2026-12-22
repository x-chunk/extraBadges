# Mauve Orbit

HTTP-сервис для клиента Mauve. Хранит и отдаёт две вещи:

1. **Метку клиента** — «пользуется Mauve». Ставится, когда клиент
   подтверждает аккаунт подписанным Telegram `initData`.
2. **Бейдж справа от ника** — custom emoji с описанием, выдаётся вручную через админку.

Контракт будущего API Mauve Orbit v1 — в [docs/api-v1.md](docs/api-v1.md).

## Запуск

```bash
ORBIT_ADMIN_TOKEN=... ORBIT_BOT_TOKEN=... go run ./cmd/orbit serve
```

| Переменная                     | По умолчанию      | Описание                                             |
|--------------------------------|-------------------|------------------------------------------------------|
| `ORBIT_ADMIN_TOKEN`      | — (обязательно)   | токен админских ручек                                |
| `ORBIT_BOT_TOKEN`        | — (обязательно)   | токен бота для проверки `initData`                   |
| `ORBIT_ADDR`             | `:8080`           | адрес HTTP-сервера                                   |
| `ORBIT_DB`               | `orbit.db`  | путь к файлу SQLite (создаётся сам)                  |
| `ORBIT_CLIENTS_TTL`       | `720h`            | срок жизни метки клиента без продления               |
| `ORBIT_TOKEN_TTL` | `720h` | срок жизни токена Orbit |
| `ORBIT_INITDATA_MAX_AGE` | `24h`             | максимальный возраст `auth_date` в `initData`        |
| `ORBIT_CLIENTS_MARK_EMOJI_ID`    | —                 | значок метки клиента                                 |
| `ORBIT_CLIENTS_MARK_TEXT`        | `Mauve user` | текст метки клиента                                  |
| `ORBIT_DISABLED_MODULES` | — | id выключенных модулей через запятую, например `badges,clients` |
| `ORBIT_TRUSTED_PROXIES`  | —                 | CIDR прокси через запятую, чьему `X-Real-IP` верить  |

Схема SQLite мигрирует сама при старте, у каждого модуля своя версия схемы.

### Docker Compose

```bash
cp .env.example .env   # заполнить токены
docker compose up --build
```

База лежит в volume `data`. Порт на хосте меняется через `ORBIT_PORT`.

За nginx на хосте: `ORBIT_PORT=127.0.0.1:8080`, чтобы порт не торчал
наружу, `ORBIT_TRUSTED_PROXIES=172.16.0.0/12` и
`proxy_set_header X-Real-IP $remote_addr;` в nginx — иначе rate limit видит
всех клиентов под одним адресом.

### Тест с реальным клиентом

1. Создать тестового бота в @BotFather и положить его токен в
   `ORBIT_BOT_TOKEN`: клиент получает `initData`, подписанный этим ботом.
2. Дать клиенту доступ к серверу:
   - в одной Wi-Fi сети — `http://<IP машины>:8080`;
   - через туннель — `docker compose --profile tunnel up --build`, публичный
     https-адрес `*.trycloudflare.com` появится в логах сервиса `tunnel`.
3. Указать этот адрес в клиенте.

Адрес туннеля меняется при каждом перезапуске, и он доступен всем, кто его знает.

## Публичный API

Все ответы — JSON, ошибки — `{"error": {"code": "…", "message": "…"}}`,
коды — в [контракте](docs/api-v1.md#errors).

| Метод  | Путь                    | Тело                       | Ответ |
|--------|-------------------------|----------------------------|-------|
| GET    | `/healthz`              | —                          | `{"status":"ok"}` |
| GET    | `/v1/config`            | —                          | модули, выключатели фич, версии клиента; `ETag` |
| POST   | `/v1/lookup`            | `{"ids":[1,2,3]}`, ≤ 100   | `{"users":{"1":{"client":{},"badge":{"emoji_id":5,"description":"…"}}}}` |
| POST   | `/v1/auth/login`        | `{"init_data":"…"}`        | токен Orbit |
| DELETE | `/v1/auth/session`      | —                          | `204`, токен отозван |
| PUT    | `/v1/clients/me`        | —                          | `204`, метка показана и продлена |
| DELETE | `/v1/clients/me`        | —                          | `204`, метка скрыта |
| DELETE | `/v1/me`                | —                          | `204`, удалено всё о пользователе |

`lookup`: пользователи без метки и без бейджа в ответ не попадают; `client`
есть, только если метка не скрыта и моложе `ORBIT_CLIENTS_TTL`; больше
100 id → `400`. Тела `lookup` не логируются.

Публичные ручки ограничены по IP (`429` при превышении): `register` и `me`
делят общий лимит, `lookup` и `config` — свой. За reverse proxy IP — это
адрес прокси, поэтому лимиты нужно ставить и на нём.

## Админский API

Все ручки требуют `Authorization: Bearer $ORBIT_ADMIN_TOKEN`, иначе `401`.

| Метод  | Путь                        | Описание                                      |
|--------|-----------------------------|-----------------------------------------------|
| GET    | `/v1/admin/badges`          | список всех бейджей                           |
| GET    | `/v1/admin/badges/{userID}` | бейдж пользователя                            |
| POST   | `/v1/admin/badges`          | создать (`409`, если уже есть)                |
| PUT    | `/v1/admin/badges/{userID}` | создать или заменить                          |
| PATCH  | `/v1/admin/badges/{userID}` | частично изменить (`emoji_id`, `description`) |
| DELETE | `/v1/admin/badges/{userID}` | удалить                                       |

Тело: `{"user_id": 1, "emoji_id": 2, "description": "..."}`. Пустое
`description` — клиент не показывает подсказку.

## Структура

```
cmd/orbit              точка входа, graceful shutdown
internal/httpapi             ядро: роутинг, доступ, лимиты, lookup
internal/httpx               формат ошибок, разбор JSON, журнал запросов
internal/module              интерфейс модуля
internal/modules/badges      модуль бейджей
internal/modules/clients     модуль метки клиента
internal/db                  SQLite (modernc.org/sqlite, без cgo) и миграции по модулям
internal/ratelimit           лимиты запросов
internal/auth                токены Orbit
internal/settings            выключатели фич и версии клиента
internal/telegram            проверка Telegram initData
internal/orbittest           сервер для тестов
internal/config              конфигурация из env
```

## Тесты

```bash
go test -race -cover ./...
```
