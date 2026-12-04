---
name: lever-topics
description: Split ideas, proposals, or parallel discussion points into separate ready-to-discuss Lever Topics in the current Chat via the `lever topic` CLI, without auto-running them. Use when the user asks to create or split items into separate topics.
---

# Create Lever Topics

Use the `lever` CLI (already on `PATH` and authenticated for this turn via environment variables) to create standalone Topics in the current Chat. Created Topics stay idle with an opening brief until the user opens one and replies.

## Create one Topic

```bash
lever topic create \
  --title "Short single-line title (<= 120 chars)" \
  --request-key "idea-1" \
  --brief - <<'EOF'
Background, proposal summary, and open questions to align on.
EOF
```

## Create multiple Topics in one call

Prefer a single batch call when splitting several ideas:

```bash
lever topic create --json - <<'EOF'
[
  {
    "requestKey": "idea-1",
    "title": "Option 1: ...",
    "brief": "Background, proposal, and key questions to align on."
  },
  {
    "requestKey": "idea-2",
    "title": "Option 2: ...",
    "brief": "Background, proposal, and key questions to align on."
  }
]
EOF
```

## Guidelines

- Pass a stable `requestKey` per Topic (for example `idea-1`, `idea-2`) and reuse the exact same key and content when retrying.
- Do not pass `--chat`; execution credentials automatically scope Topics to the current Chat.
- Omit `carryContext` unless the new Topic genuinely needs the full prior transcript; a focused `brief` keeps follow-up context small.
- Up to 10 Topics may be created per turn. Each `brief` must be self-contained Markdown (<= 32 KiB).
- Run `lever topic list` to inspect recent Topics in the current Chat.
