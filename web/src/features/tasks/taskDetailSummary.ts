export type TaskDetailInput = {
  record: string;
  title: string;
  project?: string;
  noteTitle?: string;
  kind?: string;
  remote?: string;
  reference?: string;
  meta?: string[];
  summary?: string;
  body?: string;
};

export type TaskDetailDisplay = {
  chips: string[];
  summary: string;
  tooltip: string;
};

const bareUrlPattern = /^https?:\/\/\S+$/i;
const urlSchemeKeyPattern = /^(?:https?|mailto|ftp|file|tel)$/i;
const kvLinePattern = /^([^:：]{1,16})([:：])\s*(.+)$/;
const tableSeparatorPattern = /^\|?[\s:-]+\|[\s|:-]*$/;
const horizontalRulePattern = /^[-*_]{3,}$/;
const emptyValuePattern = /^(?:-|—|--|n\/a|none|null|无|暂无)$/i;
const genericHeadingPattern =
  /^(?:基本信息|基础信息|详细信息|详情|描述|说明|背景|概述|摘要|概要|属性|字段|summary|details|description|overview|background|metadata|info|context|notes?)\s*[:：]?$/i;
const genericTableHeaderPattern =
  /^(?:字段|属性|项目|名称|键|field|property|key|name|attribute)$/i;

function normalizeKey(value: string): string {
  return value.trim().replace(/\s+/g, " ").toLocaleLowerCase();
}

function cleanInlineMarkdown(raw: string): string {
  return raw
    .replace(/<!--[\s\S]*?-->/g, " ")
    .replace(/!\[[^\]]*\]\([^)]*\)/g, " ")
    .replace(/\[([^\]]+)\]\([^)]*\)/g, "$1")
    .replace(/^\s*(?:>\s*)+/, "")
    .replace(/^\s*#{1,6}\s+/, "")
    .replace(/^\s*(?:[-*+•]|\d+[.)])\s+/, "")
    .replace(/^\s*\[[ xX]\]\s+/, "")
    .replace(/`([^`]+)`/g, "$1")
    .replace(/\*\*([^*]+)\*\*/g, "$1")
    .replace(/__([^_]+)__/g, "$1")
    .replace(/(^|[\s(（])\*([^*\n]+)\*(?=[\s)），。,.;；:：]|$)/g, "$1$2")
    .replace(/~~([^~]+)~~/g, "$1")
    .replace(/\s+/g, " ")
    .trim();
}

function parseKvSegment(segment: string): string | undefined {
  const cleaned = cleanInlineMarkdown(segment);
  if (!cleaned || cleaned.length > 36) return undefined;
  const match = kvLinePattern.exec(cleaned);
  if (!match) return undefined;
  const key = match[1].trim();
  const value = match[3].trim();
  if (!key || !value) return undefined;
  if (urlSchemeKeyPattern.test(key) && value.startsWith("//")) return undefined;
  if (bareUrlPattern.test(value) || emptyValuePattern.test(value)) {
    return undefined;
  }
  return `${key}: ${value}`;
}

function isUrlOnlyKv(segment: string): boolean {
  const cleaned = cleanInlineMarkdown(segment);
  const match = kvLinePattern.exec(cleaned);
  if (!match) return false;
  const value = match[3].trim();
  return bareUrlPattern.test(value) || emptyValuePattern.test(value);
}

function parseBodyText(raw: string): { kvChips: string[]; prose: string } {
  const text = raw.replace(/<!--[\s\S]*?-->/g, "").trim();
  if (!text) return { kvChips: [], prose: "" };

  const kvChips: string[] = [];
  const proseParts: string[] = [];
  let inFence = false;

  for (const rawLine of text.split(/\r?\n/)) {
    const trimmed = rawLine.trim();
    if (!trimmed) continue;
    if (trimmed.startsWith("```") || trimmed.startsWith("~~~")) {
      inFence = !inFence;
      continue;
    }
    if (inFence) continue;
    if (horizontalRulePattern.test(trimmed) || tableSeparatorPattern.test(trimmed)) {
      continue;
    }

    // Two-column markdown table row: | Key | Value |
    if (trimmed.startsWith("|") && trimmed.endsWith("|")) {
      const cells = trimmed
        .slice(1, -1)
        .split("|")
        .map((cell) => cleanInlineMarkdown(cell));
      if (cells.length === 2 && cells[0] && cells[1]) {
        if (genericTableHeaderPattern.test(cells[0])) continue;
        const kv = parseKvSegment(`${cells[0]}: ${cells[1]}`);
        if (kv) {
          kvChips.push(kv);
          continue;
        }
        if (isUrlOnlyKv(`${cells[0]}: ${cells[1]}`)) continue;
      }
      const joined = cells.filter(Boolean).join(" · ");
      if (joined && !bareUrlPattern.test(joined)) proseParts.push(joined);
      continue;
    }

    const isHeading = /^#{1,6}\s+/.test(trimmed);
    const cleaned = cleanInlineMarkdown(trimmed);
    if (!cleaned) continue;

    // Pipe / middle-dot separated metadata line, e.g. "阶段: 开发中 | 优先级: P0 | 负责人: 张三"
    if (/[|·•]/.test(cleaned)) {
      const segments = cleaned
        .split(/\s*[|·•]\s*/)
        .map((part) => part.trim())
        .filter(Boolean);
      if (segments.length >= 2 && segments.length <= 6) {
        const parsedSegments: string[] = [];
        let kvCount = 0;
        let allShort = true;
        for (const seg of segments) {
          const kv = parseKvSegment(seg);
          if (kv) {
            parsedSegments.push(kv);
            kvCount += 1;
          } else if (isUrlOnlyKv(seg) || bareUrlPattern.test(seg)) {
            kvCount += 1;
          } else if (seg.length <= 24) {
            parsedSegments.push(seg);
          } else {
            allShort = false;
            break;
          }
        }
        if (allShort && kvCount >= Math.ceil(segments.length / 2)) {
          kvChips.push(...parsedSegments);
          continue;
        }
      }
    }

    // Single-line key-value metadata, e.g. "- 阶段：开发中" or "**当前节点**: 研发中"
    const kv = parseKvSegment(cleaned);
    if (kv) {
      kvChips.push(kv);
      continue;
    }
    if (isUrlOnlyKv(cleaned)) continue;

    // Skip generic section headers ("## 基本信息", "描述：") and bare URL lines.
    if (
      (isHeading || /[:：]$/.test(cleaned)) &&
      genericHeadingPattern.test(cleaned)
    ) {
      continue;
    }
    if (bareUrlPattern.test(cleaned)) continue;

    proseParts.push(cleaned);
    if (proseParts.join(" ").length >= 180) break;
  }

  let prose = proseParts.join(" ").trim();
  if (prose.length > 180) {
    prose = prose.slice(0, 179).trimEnd() + "…";
  }
  return { kvChips, prose };
}

function dedupePush(target: string[], seen: Set<string>, value?: string) {
  const cleaned = value?.replace(/\s+/g, " ").trim();
  if (!cleaned) return;
  const key = normalizeKey(cleaned);
  if (!key || seen.has(key)) return;
  seen.add(key);
  target.push(cleaned);
}

function baseSeenSet(task: TaskDetailInput, contextTag?: string) {
  const seen = new Set<string>();
  for (const skip of [task.title, task.reference, contextTag]) {
    if (skip) seen.add(normalizeKey(skip));
  }
  return seen;
}

export function extractTaskCardTags(
  task: TaskDetailInput,
  {
    contextTag,
    maxChips = 2,
  }: {
    contextTag?: string;
    maxChips?: number;
  } = {},
): string[] {
  const seen = baseSeenSet(task, contextTag);
  const chips: string[] = [];

  for (const item of task.meta ?? []) {
    dedupePush(chips, seen, cleanInlineMarkdown(item));
  }
  if (chips.length < maxChips) {
    const { kvChips } = parseBodyText(task.summary || task.body || "");
    for (const item of kvChips) {
      dedupePush(chips, seen, item);
    }
  }

  return chips.slice(0, maxChips);
}

export function extractTaskDetails(
  task: TaskDetailInput,
  {
    contextTag,
    kindLabel,
    remoteLabel,
    maxChips = 3,
  }: {
    contextTag?: string;
    kindLabel?: string;
    remoteLabel?: string;
    maxChips?: number;
  } = {},
): TaskDetailDisplay {
  const seen = baseSeenSet(task, contextTag);
  const allChips: string[] = [];

  for (const item of task.meta ?? []) {
    dedupePush(allChips, seen, cleanInlineMarkdown(item));
  }

  const { kvChips, prose } = parseBodyText(task.summary || task.body || "");
  for (const item of kvChips) {
    dedupePush(allChips, seen, item);
  }

  if (task.record === "external") {
    if (task.remote && task.remote !== "open" && remoteLabel) {
      dedupePush(allChips, seen, remoteLabel);
    }
    const skipGenericTodo =
      task.kind === "todo" && (allChips.length > 0 || prose.length > 0);
    if (kindLabel && !skipGenericTodo) {
      const kindNorm = normalizeKey(kindLabel);
      const alreadyMentioned = allChips.some((chip) =>
        normalizeKey(chip).includes(kindNorm),
      );
      if (!alreadyMentioned) {
        dedupePush(allChips, seen, kindLabel);
      }
    }
  } else if (task.record === "note" && task.noteTitle) {
    dedupePush(allChips, seen, task.noteTitle);
  }

  const chipLimit = prose ? maxChips : maxChips + 1;
  const chips = allChips.slice(0, chipLimit);

  const tooltipParts: string[] = [];
  if (allChips.length) tooltipParts.push(allChips.join(" · "));
  if (prose) tooltipParts.push(prose);
  const tooltip = tooltipParts.join(" — ");

  return { chips, summary: prose, tooltip };
}
