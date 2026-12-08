import type { Run } from "@/api/types.gen";

const MIN_TURN_HEIGHT = 120;
const MAX_TURN_HEIGHT = 3200;

function estimateMarkdownHeight(text: string): number {
  if (!text) return 0;
  let height = 16;
  let inCodeFence = false;
  let codeLines = 0;
  let inTable = false;
  let lineStart = 0;
  const len = text.length;

  for (let i = 0; i <= len; i++) {
    if (i < len && text.charCodeAt(i) !== 10) continue;
    let start = lineStart;
    let end = i;
    lineStart = i + 1;
    while (start < end && (text.charCodeAt(start) === 32 || text.charCodeAt(start) === 9)) {
      start++;
    }
    const lineLen = end - start;
    if (
      lineLen >= 3 &&
      text.charCodeAt(start) === 96 &&
      text.charCodeAt(start + 1) === 96 &&
      text.charCodeAt(start + 2) === 96
    ) {
      if (!inCodeFence) {
        inCodeFence = true;
        codeLines = 0;
        height += 52; // code block header + vertical padding
      } else {
        inCodeFence = false;
        // CodeBlockContent caps height via max-h-80 (320px).
        height += Math.min(320, codeLines * 20);
      }
      inTable = false;
      continue;
    }
    if (inCodeFence) {
      codeLines++;
      continue;
    }
    if (lineLen === 0) {
      height += 12;
      inTable = false;
      continue;
    }
    const first = text.charCodeAt(start);
    if (first === 124 /* '|' */) {
      if (!inTable) {
        inTable = true;
        height += 28; // table frame + border chrome
      }
      height += 36;
      continue;
    }
    inTable = false;
    if (first === 35 /* '#' */) {
      height += 38;
      continue;
    }
    // ~80 chars per wrapped line in the conversation column, 24px line-height.
    height += Math.max(1, Math.ceil(lineLen / 80)) * 24;
  }

  if (inCodeFence) {
    height += Math.min(320, codeLines * 20);
  }
  return height;
}

export function estimateRunHeight(run: Run | undefined): number {
  if (!run) return 260;
  // User prompt bubble + metadata + vertical spacing.
  const inputLen = run.input?.length ?? 0;
  let height = 72 + Math.min(220, Math.max(1, Math.ceil(inputLen / 75)) * 22);
  if (run.attachments?.length) {
    height += 48;
  }
  for (const item of run.items) {
    if (item.kind === "text") {
      height += estimateMarkdownHeight(item.text);
    } else if (item.kind === "reasoning") {
      height += 36;
    } else {
      height += 42;
    }
  }
  return Math.max(MIN_TURN_HEIGHT, Math.min(MAX_TURN_HEIGHT, Math.round(height)));
}

export function estimateTopicCardHeight(previewRunCount: number): number {
  return previewRunCount > 0 ? 184 + Math.min(previewRunCount, 3) * 44 : 156;
}
