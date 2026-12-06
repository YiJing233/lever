---
name: lever-cli
description: Quick reference for scoped `lever` CLI commands available to this Agent: read chat context or `@` references, manage `MEMORY.md`, propose Board work items, mark the current task complete, create a new Agent, or transfer files with paired devices. Use when a task involves any of those Lever workspace actions.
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
- Mark the assigned Lever task complete after delivering it:
  `lever task complete`
- Create a persistent Lever Agent inheriting this conversation's directories and runtime (when asked by the user):
  `lever agent create --name "<name>" --request-key "<key>" [--instructions "<text>"]`

## Paired device file transfer
- List paired devices: `lever transfer list`
- Send or fetch workspace files/directories (SHA-256 verified, confined to workspace roots):
  `lever transfer send --node <id|name> --src <path> [--dest <path>] [--overwrite]`
  `lever transfer fetch --node <id|name> --src <path> [--dest <path>] [--overwrite]`
