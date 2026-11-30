# AGENTS.md — picoclaw-src

Лимит 80 строк. Глобальные правила (RAM, guard, память, скиллы) — `~/.picoclaw/workspace/AGENT.md`.
Карточка проекта — `projects/picoclaw/CONTEXT.md`. Здесь только то, что нужно в этом дереве.

## Сборка и тесты

```bash
free -m                                            # нужно available >= 800 МБ
GOGC=50 GOMAXPROCS=2 go build -o /root/build/picoclaw-new ./cmd/picoclaw
GOGC=30 GOMAXPROCS=2 go test ./pkg/<пакет>/ -count=1
```

Долгая сборка — в фоне (`background=true` + `poll`). RSS к 2.5 ГБ — остановить: cgroup общая с gateway.

## Выкладка

```bash
mv /root/build/picoclaw-new <путь к рабочему бинарнику>
systemd-run --on-active=60 systemctl restart picoclaw   # отложенный рестарт
```

`/reload` в чате пересобирает реестр агентов и MCP без рестарта процесса; чаще раза в минуту не звать.

## Границы

- `pkg/tools/shell.go` + `pkg/tools/shell_classes.go` (safety guard): после правки —
  `python3 ~/.picoclaw/workspace/scripts/guard_probe.py --self-test`.
- `context_window` живёт только в `~/.picoclaw/config.json` (`agents.defaults`); профили —
  `scripts/coding_ctx.py`, бэкапы конфига обязательны.
- Не менять формат сессий и `memory/` из репозитория: это состояние workspace, не код.

## Ветки и коммиты

- Одна тема = одна ветка = одно дерево: `bash scripts/session_branch.sh check picoclaw-src` →
  `start picoclaw-src <тема>` (worktree `/root/work/picoclaw-src-<тема>`).
- Коммит по путям (`git add <пути>`), без `-A`, `-a`, `stash -u`.
- Правки >3 в файле или файл >200 строк — через `scripts/patch_review.py diff|apply`.

## Проверка перед отчётом

```bash
python3 ~/.picoclaw/workspace/skills/code-review-hook/scripts/check_code.py <файлы>
python3 ~/.picoclaw/workspace/scripts/check_exec_scripts.py --git
```
