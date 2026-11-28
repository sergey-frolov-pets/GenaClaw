# ONBOARDING — picoclaw

Агент-платформа на Go: CLI + долгоживущий gateway, несколько каналов (Telegram, VK, Discord,
Matrix, WhatsApp, pico/WebSocket…), провайдеры моделей, инструменты, сессии и память.

_Объём: 907 Go-файлов, ~381 тыс. строк (`pkg` 243k, `web` 73k, `docs` 47k, `cmd` 11k)._

## Read this first

- **Всё начинается в cobra:** `main()` (`cmd/picoclaw/main.go:172`) → `NewPicoclawCommand()` (`cmd/picoclaw/main.go:101`). Точка входа тонкая, логики в ней нет.
- **Долгоживущий процесс — субкоманда `gateway`:** `NewGatewayCommand()` (`cmd/picoclaw/internal/gateway/command.go:28`) → `gateway.Run(...)` (`pkg/gateway/gateway.go:122`). Дальше только он и живёт.
- **Внутри `Run` один фиксированный порядок:** `preCheckConfig` (`pkg/gateway/gateway.go:307`) → `LoadConfig` (`pkg/config/config.go:1353`) → слушатели `openGatewayListeners` (`pkg/gateway/listen.go:9`) → `setupAndStartServices` (`pkg/gateway/gateway.go:408`) → ожидание → `stopAndCleanupServices` (`pkg/gateway/gateway.go:539`).
- **Мозг — `AgentLoop`:** `Run` (`pkg/agent/agent.go:151`), сам цикл `runAgentLoop` (`pkg/agent/agent.go:563`). Модели — `pkg/providers/*`, OAuth/PKCE — `pkg/auth/oauth.go:42` и `pkg/auth/pkce.go`.
- **Инструменты регистрируются в `ToolRegistry`** (`pkg/tools/registry.go:35`); вся защита shell — `defaultDenyPatterns` (`pkg/tools/shell.go:60`) плюс классы политик (`pkg/tools/shell.go:204`). Правишь поведение `exec` — правишь эти два места.
- **Каналы живут под `channels.Manager`:** `NewManager` (`pkg/channels/manager.go:607`), запуск `StartAll` (`pkg/channels/manager.go:1294`). Модель канала — интерфейс в `pkg/channels/interfaces.go`.
- **Конфиг перезагружается на лету, без рестарта процесса:** `handleConfigReload` (`pkg/gateway/gateway.go:591`) → `executeReload` (`pkg/gateway/gateway.go:362`) → `restartServices` (`pkg/gateway/gateway.go:660`).

## System overview

`cmd/picoclaw` — тонкий CLI на cobra: каждая субкоманда (`gateway`, `agent`, `config`, `skills`, `cron`, `mcp`, `auth`, `checkpoint`, `migrate`, `model`, `onboard`, `status`, `version`) — отдельный пакет в `cmd/picoclaw/internal/` (`cmd/picoclaw/internal/`, 13 каталогов).

`pkg/gateway` — оболочка процесса: чтение конфига, открытие слушателей через `netbind.Plan` (`pkg/gateway/listen.go:9`), старт сервисов (`setupAndStartServices`, `pkg/gateway/gateway.go:408`), слежение за файлом конфига (`setupConfigWatcherPolling`, `pkg/gateway/gateway.go:760`), graceful shutdown (`shutdownGateway`, `pkg/gateway/gateway.go:566`).

`pkg/agent` — цикл общения: принять сообщение из шины, собрать промпт (система, скиллы, память, история сессии), вызвать провайдера, выполнить tool-вызовы, вернуть ответ в канал (`pkg/agent/agent.go:563`). Смена модели/конфига без перезапуска — `ReloadProviderAndConfig` (`pkg/agent/agent.go:407`).

Остальное — по доменам: `pkg/providers` (адаптеры LLM), `pkg/tools` (shell, файлы, MCP, планировщик), `pkg/channels` (транспорты), `pkg/session` (JSONL-история), `pkg/memory` (долгая память), `pkg/config` (схема + валидация), `pkg/approvals` (подтверждение опасных команд), `pkg/cron`, `pkg/mcp`, `pkg/skills`, `pkg/checkpoint`.

`web/` — отдельная подсистема: backend на Go и frontend на TypeScript/Vue, 73 тыс. строк; собирается и живёт независимо от CLI-бинарника.

## Startup flow

1. `main()` (`cmd/picoclaw/main.go:172`) вызывает `NewPicoclawCommand()` (`cmd/picoclaw/main.go:101`) — корень дерева команд.
2. `picoclaw gateway` → `NewGatewayCommand()` (`cmd/picoclaw/internal/gateway/command.go:28`); хост можно переопределить, ошибки собирает `resolveGatewayHostOverride` (`cmd/picoclaw/internal/gateway/command.go:17`).
3. `gateway.Run(debug, homePath, configPath, allowEmptyStartup)` (`pkg/gateway/gateway.go:122`).
4. `preCheckConfig` (`pkg/gateway/gateway.go:307`) → `LoadConfig` (`pkg/config/config.go:1353`) → валидация моделей `ValidateModelList` (`pkg/config/config.go:1812`).
5. `openGatewayListeners(host, port)` (`pkg/gateway/listen.go:9`) — план и результат открытия адресов (`netbind`).
6. `setupAndStartServices` (`pkg/gateway/gateway.go:408`) — каналы (`StartAll`, `pkg/channels/manager.go:1294`), шина, планировщик, агент, MCP.
7. Ожидание сигналов и правок конфига: watcher `setupConfigWatcherPolling` (`pkg/gateway/gateway.go:760`), reload `handleConfigReload` (`pkg/gateway/gateway.go:591`).
8. Выход: `stopAndCleanupServices` (`pkg/gateway/gateway.go:539`) → `shutdownGateway` (`pkg/gateway/gateway.go:566`) с таймаутом остановки.

## Auth flow

Здесь два независимых механизма, их легко перепутать:

**1. Доступ к внешним провайдерам моделей — OAuth + PKCE.**
`OpenAIOAuthConfig` (`pkg/auth/oauth.go:42`) и `GoogleAntigravityOAuthConfig` (`pkg/auth/oauth.go:54`) описывают провайдеров; PKCE-обмен — `pkg/auth/pkce.go`; хранение и выдача токенов — `pkg/auth/store.go`, `pkg/auth/token.go`. Расход квоты Anthropic считается отдельно (`FetchAnthropicUsage`, `pkg/auth/anthropic_usage.go:27`).

**2. HTTP API gateway — собственного слоя аутентификации нет.**
Проверено: по `pkg/gateway` поиск `Authorization`, `Bearer`, `apiToken` не дал совпадений. Защита сетевая: адрес и порт задаются при старте (`pkg/gateway/listen.go:9`, `pkg/gateway/gateway.go:122`) — на этой машине gateway слушает loopback.
Отдельно от аутентификации стоит **защита от действий модели**: подтверждения опасных команд (`pkg/approvals`) и классы политик в `pkg/tools/shell.go:204`. Это не авторизация пользователя — это тормоз для агента.

`pkg/devices` — не про доступ: это события устройств и push-уведомления (`NewService`, `pkg/devices/service.go:33`; `handleEvents`, `pkg/devices/service.go:99`).

## Dependency map

| Зависимость | Что делает здесь | Точка вызова |
|---|---|---|
| `spf13/cobra` | дерево CLI-команд и флагов | `cmd/picoclaw/main.go:101` |
| `gorilla/websocket` | WebSocket-транспорт pico-канала (и discord/whatsapp/onebot) | `pkg/channels/pico/pico.go:20`, `pkg/channels/pico/pico.go:101` |
| `anthropics/anthropic-sdk-go` | провайдер Anthropic | `pkg/providers/anthropic/provider.go:10` |
| `SevereCloud/vksdk/v3` | канал VK | `pkg/channels/vk/vk.go` |
| `bwmarrin/discordgo` | канал Discord | `pkg/channels/discord/discord.go:16` |
| `adhocore/gronx` | разбор cron-выражений планировщика | `pkg/cron/service.go:13` |
| `gomarkdown/markdown` | markdown → HTML в Matrix-канале | `pkg/channels/matrix/matrix.go:18` |
| `fyne.io/systray` | иконка в трее десктоп-сборки | `web/backend/systray.go:8` |
| `aws-sdk-go-v2/service/bedrockruntime` | провайдер Bedrock | объявлен в `go.mod`; call site в этом проходе не трассирован |

## Important files

- `cmd/picoclaw/main.go` — корень CLI: `NewPicoclawCommand` (`:101`), `main` (`:172`).
- `cmd/picoclaw/internal/gateway/command.go` — субкоманда `gateway` (`:28`) и разбор хоста (`:17`).
- `pkg/gateway/gateway.go` — жизненный цикл процесса; почти любая правка «что стартует и в каком порядке» идёт сюда (`:122`, `:408`, `:539`, `:591`).
- `pkg/gateway/listen.go` — как открываются адреса (`:9`); сюда смотреть при «connection refused».
- `pkg/agent/agent.go` — цикл агента (`:151`, `:563`) и перезагрузка провайдера (`:407`).
- `pkg/tools/shell.go` — safety guard: чёрный список (`:60`) и классы политик (`:204`). Самая чувствительная точка проекта.
- `pkg/tools/registry.go` — регистрация инструментов, включая скрытые (`:35`, `:63`, `:92`).
- `pkg/channels/manager.go` — запуск и маршрутизация каналов (`:607`, `:1294`); `pkg/channels/interfaces.go` — контракт канала.
- `pkg/config/config.go` — схема конфига, `LoadConfig` (`:1353`), `ValidateModelList` (`:1812`).
- `pkg/auth/oauth.go` / `pkg/auth/pkce.go` — вход в провайдеры моделей (`:42`, `:54`).
- `pkg/cron/service.go` — планировщик на `gronx` (`:13`).
- `web/` — отдельная сборка (Go backend + Vue frontend); не трогать при правках CLI.

## Glossary

- **gateway** — долгоживущий процесс: слушатели + сервисы + reload. Не путать с веб-интерфейсом в `web/`.
- **канал (channel)** — транспорт до пользователя: Telegram, VK, Discord, pico/WebSocket и др.; реализует интерфейс из `pkg/channels/interfaces.go`.
- **провайдер (provider)** — адаптер LLM: `pkg/providers/<name>`.
- **шина (bus)** — внутренняя доставка входящих/исходящих сообщений между каналами и агентом (`pkg/bus`).
- **reload** — пересборка сервисов и реестра агентов без перезапуска процесса; может на пару секунд уронить активный WebSocket-канал.
- **класс команды** (`fs-delete`, `git-destructive`, `process-kill`) — политика `allow | ask | block` для shell-команд (`pkg/tools/shell.go:204`).

---

_Generated by `/codebase-explainer`. Re-run to refresh._
_Проход по этому документу: `cmd/picoclaw`, `pkg/gateway`, `pkg/agent`, `pkg/tools`, `pkg/channels`, `pkg/config`, `pkg/auth`, `pkg/cron`, `pkg/devices`, `go.mod`._
