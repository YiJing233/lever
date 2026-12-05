---
name: lever-evidence
description: Pin or update compact verification statuses, CI check results, preview URLs, PR links, or key artifact paths on the current Lever Topic card via `lever evidence`. Use after creating/updating a PR, deploying a preview/PPE environment, running notable CI/E2E checks, or producing reviewable artifacts.
---

# Pin Session Evidences

Use the `lever` CLI (already on `PATH` and authenticated for this turn via environment variables) to attach compact status pills and links directly to the current Topic card. Items are upserted by `--key`, so re-running with the same key updates the existing pill in place.

## Upsert a status or link

```bash
lever evidence set \
  --key "ci/e2e" \
  --kind "check" \
  --status "failed" \
  --label "E2E · 2 failed" \
  --summary "drag-sort.spec.ts:48 pointer release timeout" \
  --url "https://github.com/org/repo/actions/runs/12345"
```

```bash
lever evidence set \
  --key "ppe" \
  --kind "preview" \
  --status "passed" \
  --label "PPE ready" \
  --url "https://ppe-feature.example.com"
```

## List or remove

```bash
lever evidence list
lever evidence remove --key "ci/e2e"
```

## Guidelines

- `--kind`: `check`, `preview`, `link`, or `artifact` (optional; defaults from `--url`).
- `--status`: `pending`, `running`, `passed`, `failed`, or `info` (default `info`).
- Keep `--label` short and scannable (for example `PR #412`, `CI 5/5`, `E2E 2 failed`, `PPE ready`).
- Use stable `--key` values (`pr`, `ci/build`, `ci/e2e`, `ppe`, `preview`, `mockup`) and update them in place when status changes instead of adding duplicates.
- Pin only high-signal external links, checks, previews, or final reviewable artifacts; do not pin routine intermediate commands.
- Do not pass `--session`; execution credentials automatically scope updates to the current session.
