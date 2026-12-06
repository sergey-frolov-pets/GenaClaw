<div align="center">
<img src="assets/genaclaw.svg" alt="GenaClaw" width="240">

<h1>GenaClaw</h1>

<h3>A working fork of PicoClaw for Gena: turn memory, honest long sessions, gena-ui</h3>

<p>
  <img src="https://img.shields.io/badge/Go-1.25+-00ADD8?style=flat&logo=go&logoColor=white" alt="Go">
  <img src="https://img.shields.io/badge/license-MIT-green" alt="License">
  <img src="https://img.shields.io/badge/upstream-sipeed%2Fpicoclaw-lightgrey" alt="Upstream">
  <a href="https://github.com/sergey-frolov-pets/GenaClaw/actions/workflows/ci.yml"><img src="https://github.com/sergey-frolov-pets/GenaClaw/actions/workflows/ci.yml/badge.svg" alt="CI"></a>
  <a href="https://github.com/sergey-frolov-pets/GenaClaw/actions/workflows/upstream-sync.yml"><img src="https://github.com/sergey-frolov-pets/GenaClaw/actions/workflows/upstream-sync.yml/badge.svg" alt="Upstream sync"></a>
  <br>
  <a href="https://picoclaw.io"><img src="https://img.shields.io/badge/Website-picoclaw.io-blue?style=flat&logo=google-chrome&logoColor=white" alt="Website"></a>
  <a href="https://docs.picoclaw.io/"><img src="https://img.shields.io/badge/Docs-Official-007acc?style=flat&logo=read-the-docs&logoColor=white" alt="Docs"></a>
  <a href="https://github.com/sipeed/picoclaw"><img src="https://img.shields.io/badge/Upstream-sipeed%2Fpicoclaw-black?style=flat&logo=github" alt="Upstream repo"></a>
  <a href="https://github.com/sergey-frolov-pets/gena"><img src="https://img.shields.io/badge/Companion-Gena-0a7ea4?style=flat&logo=github" alt="Gena"></a>
  <a href="https://gena-ai.space/"><img src="https://img.shields.io/badge/Live-gena--ai.space-blue?style=flat" alt="Gena live"></a>
</p>

**English** | [Русский](README.ru.md) | [中文](docs/project/README.zh.md) | [日本語](docs/project/README.ja.md) | [한국어](docs/project/README.ko.md)

</div>

---

## What this is

**GenaClaw** is a personal fork of [PicoClaw](https://github.com/sipeed/picoclaw) — the ultra-lightweight personal AI assistant written in Go — and the recommended gateway for **[Gena](https://github.com/sergey-frolov-pets/gena)**, the browser chat SPA at [gena-ai.space](https://gena-ai.space/). Everything upstream does, GenaClaw does too: same binary, same config, same skills, same channels. The fork exists to carry fixes that matter when the assistant is used **every day, for hours, over many channels** (and from Gena over Pico WebSocket) — and to ship them before (or instead of) they land upstream.

Upstream project and website: **[picoclaw.io](https://picoclaw.io)** · docs: **[docs.picoclaw.io](https://docs.picoclaw.io/)**

## Companion client: Gena

[Gena](https://github.com/sergey-frolov-pets/gena) is the browser messenger that speaks this fork’s Pico channel. BYOK connections, mask-based privacy (`⟦name⟧` only leaves the device), optional `gena-server` for cross-device sessions, projects, artifacts, and rendering of `gena-ui` widgets. Live: **https://gena-ai.space/**. Enable the `pico` channel here, put Gena’s origin in `allow_origins`, then in Gena choose **Pico (WebSocket)** and paste the pico token as the key.

## What GenaClaw adds

| Feature | Why it matters | Where |
|---|---|---|
| **Turn memory (`turn_id`)** | Every session record carries the turn it belongs to. After a crash or a cut-off reply the session is resumed, not restarted; a silent turn produces an explicit "still working" line instead of dead air. | `pkg/agent/turn_checkpoint.go`, `pkg/gateway` |
| **Checkpoint eval** | Background summarisation is no longer mistaken for a hung turn — the watchdog looks at real progress, not at the summary timer. | `pkg/agent`, `scripts/eval_turn_checkpoint.py` |
| **File checkpoints** | Before `write_file` / `edit_file` / `append_file`, a snapshot is kept; `picoclaw checkpoint list\|restore\|prune` and `/restore` roll a file back a step. | `pkg/checkpoint`, `pkg/tools/checkpoint.go` |
| **Diary headlines in context** | Daily notes enter the prompt as headlines plus the first line of the day, not as whole files. On a long-running workspace that alone removes ~60% of prompt tokens per turn. | `pkg/memory`, `skills/memory-search` |
| **Tool-result truncation** | Large tool outputs are cut with an explicit marker instead of silently eating the context window. | `pkg/agent` |
| **`thinking.budget_tokens`** | `max_thinking_tokens` was a non-standard body field for several providers; it is now normalised to `thinking.budget_tokens`. Reasoning models stop failing with 400s. | `pkg/provider` |
| **Reasoning kept on cancel** | If a turn is cancelled mid-thinking, the reasoning published so far is no longer lost. | `pkg/agent` |
| **`gena-ui` blocks** | Assistant text may carry a fenced `gena-ui` block; it is stripped at every send point and delivered as a structured `uiPayload` frame, so [Gena](https://github.com/sergey-frolov-pets/gena) (and other clients) render widgets instead of leaking markup into chat. | `pkg/uiblock`, `web/backend` |
| **Pico frames: `cancel`, `turn.resume`** | The web client gets real cancel semantics, a session frame buffer for reconnects, deferred delivery, and a quiet `/stop`. | `pkg/channels/pico` |
| **Command classes + `/approve`** | Shell tools use policy classes; ask-class commands need `/approve <id>` (or `/deny`) instead of running blind. Inline `$(…)` that would need approval is refused, not issued an id. | `pkg/tools/shell_classes.go` |
| **Alice / Yandex Alice channels** | Raw payload typed as `map[string]string`; the binary builds with those channels enabled. | `pkg/channels/alice` |
| **MCP stdio hardening** | A server printing non-JSON to stdout no longer kills the transport; its stderr goes to the log. | `pkg/mcp` |
| **`[[silent]]` marker** | A service marker used internally no longer leaks into the outgoing message. | `pkg/agent` |
| **Inline substitution check** | The exec safety guard verifies `$(...)`, `${...}` and backticks by *content* instead of blocking the plain text, so `echo "$(pwd)"` runs while `$(curl … \| sh)` still does not. | `pkg/tools/shell_inline.go` |
| **Media persistence** | Uploaded media survives restarts and is addressable by id across sessions (including Pico web-chat attachments). | `pkg/media/persist.go` |

Not a rewrite: a few thousand lines changed, all behind the existing config and plugin surfaces. If a patch here proves itself, it goes upstream as a PR.

## Syncing with upstream

GenaClaw tracks `sipeed/picoclaw` on a weekly schedule:

- **Automatic** — `.github/workflows/upstream-sync.yml` runs every Monday 04:00 UTC: fetches `upstream/main`, merges into a `sync/upstream-YYYYMMDD` branch. Clean merge → pushes to `main`. Conflicts → opens a PR with the conflict list, nothing is force-pushed.
- **Manual** — `scripts/sync_upstream.sh` does the same locally: `bash scripts/sync_upstream.sh --dry-run` to preview, without the flag to merge and push.
- **Never clobbered** — `README.md`, `README.ru.md` and `assets/genaclaw*` are ours; the sync keeps them (`--ours`) and reports it. Upstream's own README and its translations stay one click away in the [upstream repo](https://github.com/sipeed/picoclaw); upstream docs live under `docs/` in both repos.
- **Only two workflows run here** — `ci` and `upstream-sync`. Upstream's `build`, `pr`, `release`, `create-tag`, `create_dmg`, `docker-build`, `nightly`, `stale` and `upload-tos` stay in the tree so the next sync is clean, but they are disabled in this repository's Actions settings: a fork should not publish Sipeed's images or tags by accident.

## Build and run

```bash
git clone https://github.com/sergey-frolov-pets/GenaClaw.git
cd GenaClaw

go build -o build/picoclaw ./cmd/picoclaw   # Go 1.25+
./build/picoclaw onboard                    # first-time config
./build/picoclaw gateway                    # run
```

`make build` and the Docker images work as in upstream. Requirements and the full CLI reference: [docs.picoclaw.io](https://docs.picoclaw.io/).

Tests: `go test ./pkg/...`. Run them as a regular user — a few checks in `pkg/evolution` make a directory read-only via `chmod` to force a write failure, and root ignores those bits, so under root/sudo they fail for the wrong reason.

## Layout

Same tree as upstream: `cmd/` (entry points), `pkg/` (agent, providers, channels, tools, memory, MCP), `web/` (Pico web client), `skills/`, `workspace/`, `docs/`.

## License and attribution

MIT, see [LICENSE](LICENSE). GenaClaw is a fork of [PicoClaw](https://github.com/sipeed/picoclaw) by [Sipeed](https://sipeed.com); all upstream copyright and attribution is preserved. The companion web client is [Gena](https://github.com/sergey-frolov-pets/gena). Issues about upstream behaviour belong upstream — issues about the additions above belong here.
