---
name: lever-cli
description: Quick reference for scoped `lever` CLI commands available to this Agent: read chat context or `@` references, manage `MEMORY.md`, propose Board work items, create a new Agent, or transfer files with paired devices. Use when a task involves any of those Lever workspace actions.
---

# Lever Agent CLI

`lever` is already on `PATH` and authenticated for the current turn via environment variables (`LEVER_AGENT_URL` and `LEVER_EXECUTION_TOKEN`). Run `lever <subcommand> --help` for full flags.

## Chat context & references
- List recent Topics or search messages in this Chat:
  `lever context find [--query "<keyword>"]`
- Read dialogue from `main`, a Topic/delegated `sessionId`, or a referenced conversation:
  `lever context read --target <main|sessionId> [--run <runId>] [--direction older|newer] [--cursor '<json>']`
- Read an explicitly referenced Note, Board item, or external resource:
  `lever context ref --kind <kind> --id <id> [--offset <bytes>]`

## Persistent MEMORY.md (8 KB cap)
- Read live `MEMORY.md` before updating or consolidating:
  `lever memory read`
- Only write when the user explicitly asks to remember, forget, update, or consolidate memory (or during an authorized auto-write memory review):
  `lever memory append --text "- concise durable rule"`
  `lever memory replace --old "<exact unique substring>" --new "<replacement or empty to delete>"`
  (Pass `-` for `--text`, `--old`, or `--new` to read from stdin.)
- During a memory review run:
  `lever memory utterances [--cursor <seq>] [--limit <n>]`
  `lever memory suggest --action add|replace --text "<single sentence>" [--old "<exact>"] [--reason "<why>"] [--session <id>] [--run <id>]`

## Board tasks & Agents
- Propose a follow-up task for the user to confirm in Lever's Board (reuse `--request-key` on retry):
  `lever work-items create --title "<title>" --request-key "<key>" [--body "<details>"]`
- Mark an assigned Lever task complete **only when this turn includes a `<turn-task>` instruction** (never run in ordinary chats/topics or external tasks):
  `lever task complete`
- Create a persistent Lever Agent inheriting this conversation's directories and runtime (when asked by the user):
  `lever agent create --name "<name>" --request-key "<key>" [--instructions "<text>"]`

## Session watches & notifications (long-running polling)
Prefer a session watch over `sleep` loops whenever monitoring pipelines, deployments, approvals, or alerts across >10 minutes (works consistently across all runtimes, survives restarts, auto-pauses at `--ttl`, defaults to `actionable` silent-unless-notified mode, and reuses this exact session/tab):
- Start a watch bound to this session (default: every 3 min after previous finish, 4h TTL):
  `lever watch create --name "<label>" --interval 3 --ttl 4h --prompt "<what to check & when to notify/stop>" [--check "<zero-token shell command>" | --browser-watch [--browser-url "<url>"] [--browser-selector "<css>"] [--browser-ignore "<re2-regex>"] [--browser-reload] [--browser-wait-ms <ms>]] [--notify actionable|always|silent]`
  - `--check`: optional shell gate for CLI/API pipelines (`exit 0` = wake & pass stdout, `exit 2` = skip silently with zero tokens, other exit/timeout = fail & alert). Adding/changing `--check` shows an approval card once.
  - `--browser-watch`: built-in zero-token DOM `innerText` hash gate for pure-browser pipelines without a CLI/API (no approval card required; requires Shared Host Browser enabled). Automatically seeds the baseline from this session's open tab on create, skips unchanged ticks (and ticks while a human owns the tab) with zero tokens, wakes on URL/title/text change or missing selector (e.g. SSO redirect) with a compact line diff, and accepts `--browser-ignore` RE2 regex to strip ticking timers/clocks.
- List, update, pause, resume, or stop watches owned by this session:
  `lever watch list`
  `lever watch update --id <id> [--interval <min>] [--ttl <dur>] [--prompt "<text>"] [--check "<cmd>" | --browser-watch [--browser-selector "<css>"] [--browser-ignore "<regex>"] [--browser-reload] | --clear-check]`
  `lever watch pause --id <id>` / `lever watch resume --id <id>` / `lever watch stop --id <id>`
  Always run `lever watch stop --id <id>` once the pipeline/observation window finishes.
- Control whether the current run notifies the user (fail-safe: errors always notify):
  - Promote an `actionable` watch run so completion alerts the user (or emit an immediate deduplicated mid-run alert across desktop/mobile when `--title`/`--body` is passed):
    `lever run notify [--title "<short alert>"] [--body "<details>"] [--key "<dedupe-key>"] [--error]`
  - Explicitly silence a normal no-change scheduled run (only applies when the run completes cleanly without `notify`):
    `lever run silence`

## Paired device file transfer
- List paired devices: `lever transfer list`
- Send or fetch workspace files/directories (SHA-256 verified, confined to workspace roots):
  `lever transfer send --node <id|name> --src <path> [--dest <path>] [--overwrite]`
  `lever transfer fetch --node <id|name> --src <path> [--dest <path>] [--overwrite]`
