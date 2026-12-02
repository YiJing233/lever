const FIND_TEXT_ROOT_SELECTOR =
  ".user-message-text, .chat-response, .topic-preview-text";

const EXCLUDED_ANCESTOR_SELECTOR =
  '.run-work, .run-activity, [hidden], [aria-hidden="true"]';

const SKIPPED_DESCENDANT_SELECTOR = [
  "button",
  ".chat-citation",
  '[data-slot="code-block-header"]',
  '[data-slot="code-block-actions"]',
  '[aria-hidden="true"]',
  "[hidden]",
  ".sr-only",
  "script",
  "style",
  "noscript",
  "svg",
  "iframe",
].join(", ");

const BLOCK_TAGS = new Set([
  "ADDRESS",
  "ARTICLE",
  "ASIDE",
  "BLOCKQUOTE",
  "BR",
  "DD",
  "DETAILS",
  "DIALOG",
  "DIV",
  "DL",
  "DT",
  "FIELDSET",
  "FIGCAPTION",
  "FIGURE",
  "FOOTER",
  "FORM",
  "H1",
  "H2",
  "H3",
  "H4",
  "H5",
  "H6",
  "HEADER",
  "HR",
  "LI",
  "MAIN",
  "NAV",
  "OL",
  "P",
  "PRE",
  "SECTION",
  "SUMMARY",
  "TABLE",
  "TBODY",
  "TD",
  "TFOOT",
  "TH",
  "THEAD",
  "TR",
  "UL",
]);

export type TextRun = {
  text: string;
  preserveWhitespace: boolean;
};

export type InlineRunMatch = {
  startRun: number;
  startOffset: number;
  endRun: number;
  endOffset: number;
};

/**
 * Finds all non-overlapping case-insensitive occurrences of `query` in `text`,
 * returning UTF-16 [start, end) ranges in `text`.
 */
export function findTextOffsets(
  text: string,
  query: string,
): Array<{ start: number; end: number }> {
  if (!text || !query) return [];
  const needle = query.toLowerCase();
  if (!needle) return [];

  const lower = text.toLowerCase();
  if (lower.length === text.length) {
    const out: Array<{ start: number; end: number }> = [];
    let from = 0;
    while (from <= lower.length - needle.length) {
      const idx = lower.indexOf(needle, from);
      if (idx < 0) break;
      out.push({ start: idx, end: idx + needle.length });
      from = idx + needle.length;
    }
    return out;
  }

  // Fallback when lowercase expansion changes UTF-16 length (e.g. U+0130).
  const normChars: string[] = [];
  const origStart: number[] = [];
  const origEnd: number[] = [];
  for (let i = 0; i < text.length; i++) {
    const ch = text[i].toLowerCase();
    for (let j = 0; j < ch.length; j++) {
      normChars.push(ch[j]);
      origStart.push(i);
      origEnd.push(i + 1);
    }
  }
  const normalized = normChars.join("");
  const out: Array<{ start: number; end: number }> = [];
  let from = 0;
  while (from <= normalized.length - needle.length) {
    const idx = normalized.indexOf(needle, from);
    if (idx < 0) break;
    out.push({
      start: origStart[idx],
      end: origEnd[idx + needle.length - 1],
    });
    from = idx + needle.length;
  }
  return out;
}

/**
 * Matches `query` across a contiguous sequence of inline text runs, collapsing
 * HTML whitespace outside preserved runs while maintaining exact run offsets.
 */
export function matchInlineRuns(
  runs: readonly TextRun[],
  query: string,
): InlineRunMatch[] {
  const trimmed = query.trim();
  if (!runs.length || !trimmed) return [];

  const allPreserved = runs.every((run) => run.preserveWhitespace);
  const chars: string[] = [];
  const mapRun: number[] = [];
  const mapStart: number[] = [];
  const mapEnd: number[] = [];

  let pendingSpace = false;
  let pendingSpaceRun = -1;
  let pendingSpaceStart = 0;
  let pendingSpaceEnd = 0;

  for (let runIndex = 0; runIndex < runs.length; runIndex++) {
    const { text, preserveWhitespace } = runs[runIndex];
    for (let i = 0; i < text.length; i++) {
      const ch = text[i];
      if (!preserveWhitespace && /\s/.test(ch)) {
        if (chars.length === 0) continue;
        if (!pendingSpace) {
          pendingSpace = true;
          pendingSpaceRun = runIndex;
          pendingSpaceStart = i;
          pendingSpaceEnd = i + 1;
        } else if (pendingSpaceRun === runIndex) {
          pendingSpaceEnd = i + 1;
        }
        continue;
      }
      if (pendingSpace) {
        chars.push(" ");
        mapRun.push(pendingSpaceRun);
        mapStart.push(pendingSpaceStart);
        mapEnd.push(pendingSpaceEnd);
        pendingSpace = false;
      }
      chars.push(ch);
      mapRun.push(runIndex);
      mapStart.push(i);
      mapEnd.push(i + 1);
    }
  }

  const haystack = chars.join("");
  const needle = allPreserved ? trimmed : trimmed.replace(/\s+/g, " ");
  const hits = findTextOffsets(haystack, needle);
  if (!hits.length) return [];

  return hits.map(({ start, end }) => ({
    startRun: mapRun[start],
    startOffset: mapStart[start],
    endRun: mapRun[end - 1],
    endOffset: mapEnd[end - 1],
  }));
}

function isBlockBoundary(el: Element): boolean {
  return (
    BLOCK_TAGS.has(el.tagName) ||
    el.getAttribute("data-slot") === "code-block-line"
  );
}

/**
 * Scans a rendered timeline entry (`[data-message-id="..."]`) and returns exact
 * DOM Ranges for all visible occurrences of `query` in document order.
 */
export function findEntryRanges(entryElement: Element, query: string): Range[] {
  const trimmed = query.trim();
  if (!trimmed) return [];

  const roots = entryElement.querySelectorAll(FIND_TEXT_ROOT_SELECTOR);
  const ranges: Range[] = [];
  const doc = entryElement.ownerDocument;

  for (const root of roots) {
    if (root.closest(EXCLUDED_ANCESTOR_SELECTOR)) continue;
    if (root.getClientRects().length === 0) continue;

    const isUserText = root.classList.contains("user-message-text");
    let segmentNodes: Array<{ node: Text; baseOffset: number }> = [];
    let segmentRuns: TextRun[] = [];

    const flush = () => {
      if (!segmentNodes.length) return;
      const matches = matchInlineRuns(segmentRuns, trimmed);
      for (const hit of matches) {
        const startEntry = segmentNodes[hit.startRun];
        const endEntry = segmentNodes[hit.endRun];
        const startOffset = Math.max(
          0,
          Math.min(
            startEntry.baseOffset + hit.startOffset,
            startEntry.node.data.length,
          ),
        );
        const endOffset = Math.max(
          0,
          Math.min(
            endEntry.baseOffset + hit.endOffset,
            endEntry.node.data.length,
          ),
        );
        const range = doc.createRange();
        range.setStart(startEntry.node, startOffset);
        range.setEnd(endEntry.node, endOffset);
        ranges.push(range);
      }
      segmentNodes = [];
      segmentRuns = [];
    };

    const walk = (node: Node, preserveWhitespace: boolean) => {
      if (node.nodeType === Node.TEXT_NODE) {
        const textNode = node as Text;
        const data = textNode.data;
        if (!data) return;
        if (preserveWhitespace && data.includes("\n")) {
          const lines = data.split("\n");
          let offset = 0;
          for (let i = 0; i < lines.length; i++) {
            if (i > 0) flush();
            const line = lines[i];
            if (line.length > 0) {
              segmentNodes.push({ node: textNode, baseOffset: offset });
              segmentRuns.push({ text: line, preserveWhitespace: true });
            }
            offset += line.length + 1;
          }
          return;
        }
        segmentNodes.push({ node: textNode, baseOffset: 0 });
        segmentRuns.push({ text: data, preserveWhitespace });
        return;
      }

      if (node.nodeType !== Node.ELEMENT_NODE) return;
      const el = node as Element;
      if (el !== root && el.matches(SKIPPED_DESCENDANT_SELECTOR)) return;

      const block = el !== root && isBlockBoundary(el);
      if (block) flush();

      const nextPreserve =
        preserveWhitespace ||
        el.tagName === "PRE" ||
        (isUserText && el.tagName === "P");
      for (let child = el.firstChild; child; child = child.nextSibling) {
        walk(child, nextPreserve);
      }

      if (block) flush();
    };

    walk(root, false);
    flush();
  }

  return ranges;
}

const FIND_HIGHLIGHT_NAME = "conversation-find";
const FIND_CURRENT_HIGHLIGHT_NAME = "conversation-find-current";

const panelHighlights = new Map<
  string,
  { all: Range[]; current: Range | null }
>();

function syncGlobalHighlights() {
  if (
    typeof CSS === "undefined" ||
    !("highlights" in CSS) ||
    typeof Highlight === "undefined"
  )
    return;

  const allRanges: Range[] = [];
  const currentRanges: Range[] = [];

  for (const entry of panelHighlights.values()) {
    for (const range of entry.all) {
      if (range.startContainer.isConnected && range.endContainer.isConnected) {
        allRanges.push(range);
      }
    }
    if (
      entry.current &&
      entry.current.startContainer.isConnected &&
      entry.current.endContainer.isConnected
    ) {
      currentRanges.push(entry.current);
    }
  }

  if (allRanges.length > 0) {
    const allHighlight = new Highlight(...allRanges);
    allHighlight.priority = 1;
    CSS.highlights.set(FIND_HIGHLIGHT_NAME, allHighlight);
  } else {
    CSS.highlights.delete(FIND_HIGHLIGHT_NAME);
  }

  if (currentRanges.length > 0) {
    const currentHighlight = new Highlight(...currentRanges);
    currentHighlight.priority = 2;
    CSS.highlights.set(FIND_CURRENT_HIGHLIGHT_NAME, currentHighlight);
  } else {
    CSS.highlights.delete(FIND_CURRENT_HIGHLIGHT_NAME);
  }
}

export function setPanelFindHighlights(
  panelId: string,
  all: Range[],
  current: Range | null,
) {
  panelHighlights.set(panelId, { all, current });
  syncGlobalHighlights();
}

export function clearPanelFindHighlights(panelId: string) {
  if (!panelHighlights.delete(panelId)) return;
  syncGlobalHighlights();
}
