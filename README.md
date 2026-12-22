# Mauve Orbit

Единый бэкенд серверных фич клиента Mauve. Модульный монолит на Go: ядро
отвечает за вход, лимиты, конфиг и админку, каждая фича — отдельный модуль.

| Модуль    | Что делает |
|-----------|------------|
| `badges`  | бейдж справа от ника: custom emoji с описанием, выдаётся через админку |
| `clients` | метка клиента «пользуется Mauve», пользователь включает её сам |
| `backup`  | облачная копия настроек Mauve, одна на аккаунт |

API описан в контракте [docs/api-v1.md](docs/api-v1.md).

## Запуск

```bash
ORBIT_ADMIN_TOKEN=... ORBIT_BOT_TOKEN=... go run ./cmd/orbit serve
```

| Переменная                    | По умолчанию    | Описание                                            |
|-------------------------------|-----------------|-----------------------------------------------------|
| `ORBIT_ADMIN_TOKEN`           | — (обязательно) | токен админских ручек                               |
| `ORBIT_BOT_TOKEN`             | — (обязательно) | токен бота для проверки `initData`                  |
| `ORBIT_ADDR`                  | `:8080`         | адрес HTTP-сервера                                  |
| `ORBIT_DB`                    | `orbit.db`      | путь к файлу SQLite (создаётся сам)                 |
| `ORBIT_INITDATA_MAX_AGE`      | `24h`           | максимальный возраст `auth_date` в `initData`       |
| `ORBIT_TOKEN_TTL`             | `720h`          | срок жизни токена Orbit                             |
| `ORBIT_CLIENTS_TTL`           | `720h`          | срок жизни метки клиента без продления              |
| `ORBIT_CLIENTS_MARK_EMOJI_ID` | —               | значок метки клиента                                |
| `ORBIT_CLIENTS_MARK_TEXT`     | `Mauve user`    | текст метки клиента                                 |
| `ORBIT_BACKUP_MAX_BYTES`      | `524288`        | потолок данных одного бэкапа в байтах, не больше `783360` |
| `ORBIT_DISABLED_MODULES`      | —               | id выключенных модулей через запятую                |
| `ORBIT_TRUSTED_PROXIES`       | —               | CIDR прокси через запятую, чьему `X-Real-IP` верить |

Схема SQLite мигрирует сама при старте, у каждого модуля своя версия.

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

### Переход с extraBadges

Бейджи и метки сохраняются, но вручную нужно:

1. Сделать копию базы.
2. Переименовать переменные в `.env`: `EXTRABADGES_…` → `ORBIT_…`,
   `EXTRABADGES_CLIENT_TTL` → `ORBIT_CLIENTS_TTL`, `EXTRABADGES_MARK_…` →
   `ORBIT_CLIENTS_MARK_…`. `EXTRABADGES_CACHE_TTL` больше нет.
3. Указать старый файл базы: в Docker — `ORBIT_DB=/data/extrabadges.db`. Без
   этого сервер молча начнёт с пустой `orbit.db`.

После первого старта старый сервер с этой базой уже не заработает. Клиенты
Mauve 0.x с Orbit не работают.

### Тест с реальным клиентом

1. Создать тестового бота в @BotFather и положить его токен в
   `ORBIT_BOT_TOKEN`: клиент получает `initData`, подписанный этим ботом.
2. Дать клиенту доступ к серверу:
   - в одной Wi-Fi сети — `http://<IP машины>:8080`;
   - через туннель — `docker compose --profile tunnel up --build`, публичный
     https-адрес `*.trycloudflare.com` появится в логах сервиса `tunnel`.
3. Указать этот адрес в клиенте.

Адрес туннеля меняется при каждом перезапуске, и он доступен всем, кто его знает.

## Админка

`orbit admin` вызывает админский API работающего сервера. Токен берётся из
`ORBIT_ADMIN_TOKEN`, адрес — из `ORBIT_ADMIN_URL` или `--url`, по умолчанию
`http://127.0.0.1:8080`. В Docker:

```bash
docker compose exec orbit /orbit admin stats
```

```bash
orbit admin badges set 123456789 --emoji 5368324170671202286 --description "Mauve developer"
orbit admin features disable player.online_lyrics --max-version-code 10201 --note "lrclib changed its API"
orbit admin versions set --recommended 10205:1.0.2 --release-url https://github.com/x-mauve/mauve4A/releases/latest
orbit admin users delete 123456789
```

Все команды — `orbit admin --help`, `--json` печатает ответ сервера как есть.

## Структура

```
cmd/orbit                 точка входа: serve и admin
internal/httpapi          ядро: роутинг, доступ, вход, lookup, конфиг, админка
internal/module           интерфейс модуля
internal/modules/badges   модуль бейджей
internal/modules/clients  модуль метки клиента
internal/modules/backup   модуль бэкапа настроек
internal/auth             токены Orbit
internal/settings         выключатели фич и версии клиента
internal/admincli         orbit admin
internal/httpx            формат ошибок, разбор JSON, журнал запросов
internal/ratelimit        лимиты запросов
internal/telegram         проверка Telegram initData
internal/db               SQLite (modernc.org/sqlite, без cgo) и миграции
internal/config           конфигурация из env
internal/orbittest        сервер для тестов
```

Новая фича — пакет в `internal/modules`, который реализует `module.Module`, и
строка в `cmd/orbit/main.go`.

## Тесты

```bash
go test -race -cover ./...
```
