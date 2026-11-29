import { createMathPlugin } from "@streamdown/math";
import type { MathPlugin } from "streamdown";

const baseMath = createMathPlugin({
  singleDollarTextMath: false,
  errorColor: "var(--muted-foreground)",
});

const rehypePlugin: MathPlugin["rehypePlugin"] = Array.isArray(
  baseMath.rehypePlugin,
)
  ? [
      baseMath.rehypePlugin[0],
      {
        ...(baseMath.rehypePlugin[1] as Record<string, unknown>),
        strict: "ignore",
      },
    ]
  : baseMath.rehypePlugin;

export const markdownMath: MathPlugin = {
  ...baseMath,
  rehypePlugin,
};

const ASCII_ALNUM = /[A-Za-z0-9]/;
const CITATION_TAIL = /^[ \t]*((?:\uE210\d+\uE211[ \t]*)*)$/;
const LATEX_COMMAND = /\\(?:[A-Za-z]+|[{}\[\]|,;! ])/;
const MATH_SIGNAL = /[=^_+<>|{}×÷±≤≥≠≈∞∑∫√∂∇∈∉⊂⊆∪∩→←↔⇒⇔∀∃α-ωΑ-Ω]/;
const MATH_WORDS = new Set([
  "sin",
  "cos",
  "tan",
  "cot",
  "sec",
  "csc",
  "arcsin",
  "arccos",
  "arctan",
  "sinh",
  "cosh",
  "tanh",
  "log",
  "ln",
  "exp",
  "lim",
  "min",
  "max",
  "mod",
  "det",
  "gcd",
  "lcm",
  "dim",
  "arg",
  "sup",
  "inf",
  "deg",
  "ker",
]);
const PURE_NUMBER = /^\d+(?:\.\d+)?$/;
const SIMPLE_EXPR_CHARS = /^[A-Za-z0-9\s()[\],'.*!/-]+$/;
const HAS_MATH_OPERATOR =
  /[*/!']|\s-\s|^[-(]|[A-Za-z0-9)]-[A-Za-z0-9(]|\d[A-Za-z]|[A-Za-z]\(/;
const HAS_DISPLAY_OPERATOR = /[*/!']|\s-\s|\d[A-Za-z]|[A-Za-z]\(/;

function isEscaped(text: string, index: number): boolean {
  let backslashes = 0;
  for (let i = index - 1; i >= 0 && text[i] === "\\"; i--) backslashes++;
  return backslashes % 2 === 1;
}

function isWhitespace(ch: string | undefined): boolean {
  return ch === " " || ch === "\t" || ch === "\r" || ch === "\n";
}

function hasOnlyMathIdentifiers(s: string): boolean {
  for (const match of s.matchAll(/[A-Za-z]+/g)) {
    const word = match[0];
    if (word.length > 1 && !MATH_WORDS.has(word)) return false;
  }
  return true;
}

function looksLikeLatexMath(raw: string, mode: "inline" | "display"): boolean {
  const s = raw.trim();
  if (!s) return false;
  if (LATEX_COMMAND.test(s) || MATH_SIGNAL.test(s)) return true;
  if (PURE_NUMBER.test(s) || !SIMPLE_EXPR_CHARS.test(s)) return false;
  if (!hasOnlyMathIdentifiers(s)) return false;
  if (mode === "inline") {
    return /^[A-Za-z]$/.test(s) || HAS_MATH_OPERATOR.test(s);
  }
  return HAS_DISPLAY_OPERATOR.test(s);
}

function wrapInlineMath(inner: string): string {
  const pad = inner.startsWith("$") || inner.endsWith("$") ? " " : "";
  return `$$${pad}${inner}${pad}$$`;
}

type LinePrefix = {
  prefix: string;
  continuation: string;
  quoteDepth: number;
  leadingSpaces: number;
  hasListMarker: boolean;
  listContentIndent: number;
  rest: string;
};

function parseLinePrefix(line: string, listBaseIndent: number): LinePrefix {
  let i = 0;
  let quoteDepth = 0;
  let quotePrefix = "";

  while (i < line.length) {
    let spaces = 0;
    while (spaces < 3 && i + spaces < line.length && line[i + spaces] === " ") {
      spaces++;
    }
    if (line[i + spaces] === ">") {
      quoteDepth++;
      i += spaces + 1;
      if (line[i] === " ") i++;
      quotePrefix = line.slice(0, i);
      continue;
    }
    break;
  }

  let leadingSpaces = 0;
  while (i + leadingSpaces < line.length && line[i + leadingSpaces] === " ") {
    leadingSpaces++;
  }
  const afterSpaces = i + leadingSpaces;
  const remaining = line.slice(afterSpaces);

  const maxListIndent = quoteDepth === 0 ? listBaseIndent + 3 : 3;
  if (leadingSpaces <= maxListIndent) {
    const listMatch = /^(?:[-*+]|\d{1,9}[.)])[ \t]+/.exec(remaining);
    if (listMatch) {
      const markerWidth = listMatch[0].length;
      const prefix = line.slice(0, afterSpaces + markerWidth);
      const continuation =
        quotePrefix + " ".repeat(leadingSpaces + markerWidth);
      return {
        prefix,
        continuation,
        quoteDepth,
        leadingSpaces,
        hasListMarker: true,
        listContentIndent: leadingSpaces + markerWidth,
        rest: remaining.slice(markerWidth),
      };
    }
  }

  const prefix = line.slice(0, afterSpaces);
  return {
    prefix,
    continuation: prefix,
    quoteDepth,
    leadingSpaces,
    hasListMarker: false,
    listContentIndent: 0,
    rest: remaining,
  };
}

function stripQuotePrefix(
  line: string,
  quoteDepth: number,
): {
  prefix: string;
  rest: string;
} {
  let i = 0;
  for (let d = 0; d < quoteDepth; d++) {
    let spaces = 0;
    while (spaces < 3 && i + spaces < line.length && line[i + spaces] === " ") {
      spaces++;
    }
    if (line[i + spaces] !== ">") {
      return { prefix: line.slice(0, i), rest: line.slice(i) };
    }
    i += spaces + 1;
    if (line[i] === " ") i++;
  }
  return { prefix: line.slice(0, i), rest: line.slice(i) };
}

function parseFenceOpen(rest: string): { char: string; count: number } | null {
  const ch = rest[0];
  if (ch !== "`" && ch !== "~") return null;
  let count = 0;
  while (count < rest.length && rest[count] === ch) count++;
  if (count < 3) return null;
  const info = rest.slice(count);
  if (ch === "`" && info.includes("`")) return null;
  return { char: ch, count };
}

function isFenceClose(
  line: string,
  fence: { char: string; count: number; quoteDepth: number },
): boolean {
  const { rest } = stripQuotePrefix(line, fence.quoteDepth);
  let spaces = 0;
  while (spaces < 3 && spaces < rest.length && rest[spaces] === " ") spaces++;
  let count = 0;
  while (spaces + count < rest.length && rest[spaces + count] === fence.char) {
    count++;
  }
  if (count < fence.count) return false;
  return /^[ \t]*$/.test(rest.slice(spaces + count));
}

function findUnescapedDelimiter(
  text: string,
  from: number,
  delimiter: string,
  stopAtBacktick = true,
): number {
  for (let i = from; i <= text.length - delimiter.length; i++) {
    const ch = text[i];
    if (stopAtBacktick && ch === "`" && !isEscaped(text, i)) return -1;
    if (text.startsWith(delimiter, i) && !isEscaped(text, i)) {
      return i;
    }
  }
  return -1;
}

function splitClosingDisplayLine(
  line: string,
  delimiter: "$$" | "\\]",
  quoteDepth: number,
): {
  prefix: string;
  before: string;
  sentinels: string;
} | null {
  const { prefix, rest } = stripQuotePrefix(line, quoteDepth);
  const trimmedStart = rest.length - rest.trimStart().length;
  const fullPrefix = prefix + rest.slice(0, trimmedStart);
  const content = rest.slice(trimmedStart);
  const closeIdx = findUnescapedDelimiter(content, 0, delimiter, false);
  if (closeIdx < 0) return null;
  const tail = content.slice(closeIdx + delimiter.length);
  const match = CITATION_TAIL.exec(tail);
  if (!match) return null;
  return {
    prefix: fullPrefix,
    before: content.slice(0, closeIdx).trimEnd(),
    sentinels: match[1].trim(),
  };
}

function hasClosingDisplayLine(
  lines: string[],
  startIndex: number,
  delimiter: "$$" | "\\]",
  quoteDepth: number,
): boolean {
  for (let i = startIndex; i < lines.length; i++) {
    const { rest } = stripQuotePrefix(lines[i], quoteDepth);
    // Display math blocks never span across fenced code blocks.
    if (parseFenceOpen(rest.trimStart())) return false;
    if (splitClosingDisplayLine(lines[i], delimiter, quoteDepth) !== null) {
      return true;
    }
  }
  return false;
}

function hasClosingBackticksInParagraph(
  lines: string[],
  lineIndex: number,
  fromCol: number,
  runLen: number,
): boolean {
  for (let l = lineIndex; l < lines.length; l++) {
    const line = lines[l];
    if (l > lineIndex && line.trim() === "") return false;
    let i = l === lineIndex ? fromCol : 0;
    while (i < line.length) {
      if (line[i] !== "`") {
        i++;
        continue;
      }
      let end = i;
      while (end < line.length && line[end] === "`") end++;
      if (end - i === runLen) return true;
      i = end;
    }
  }
  return false;
}

function hasClosingHtmlTagAhead(
  lines: string[],
  lineIndex: number,
  fromCol: number,
  tag: string,
): boolean {
  const closePattern = new RegExp(`</${tag}\\s*>`, "i");
  for (let l = lineIndex; l < lines.length; l++) {
    const slice = l === lineIndex ? lines[l].slice(fromCol) : lines[l];
    if (closePattern.test(slice)) return true;
  }
  return false;
}

function formatDisplayBlock(
  openPrefix: string,
  continuation: string,
  body: string,
  sentinels = "",
): string {
  const block = `${openPrefix}$$\n${continuation}${body}\n${continuation}$$`;
  return sentinels ? `${block}\n${continuation}${sentinels}` : block;
}

function isTableRow(line: string): boolean {
  const trimmed = line.trim();
  if (!trimmed.includes("|")) return false;
  if (trimmed.startsWith("|")) return true;
  for (let i = 0; i < trimmed.length; i++) {
    if (trimmed[i] === "|" && !isEscaped(trimmed, i)) return true;
  }
  return false;
}

function processInlineLine(
  lines: string[],
  lineIndex: number,
  continuation: string,
  state: { inlineCodeLen: number; rawHtmlTag: string | null },
): string {
  const line = lines[lineIndex];
  const tableRow = isTableRow(line);
  let out = "";

  for (let i = 0; i < line.length; ) {
    if (state.rawHtmlTag !== null) {
      const closeRe = new RegExp(`</${state.rawHtmlTag}\\s*>`, "i");
      const match = closeRe.exec(line.slice(i));
      if (!match) {
        out += line.slice(i);
        break;
      }
      const end = i + match.index + match[0].length;
      out += line.slice(i, end);
      state.rawHtmlTag = null;
      i = end;
      continue;
    }

    if (state.inlineCodeLen > 0) {
      if (line[i] === "`") {
        let end = i;
        while (end < line.length && line[end] === "`") end++;
        if (end - i === state.inlineCodeLen) {
          state.inlineCodeLen = 0;
        }
        out += line.slice(i, end);
        i = end;
        continue;
      }
      out += line[i++];
      continue;
    }

    const ch = line[i];

    // Inline code spans.
    if (ch === "`" && !isEscaped(line, i)) {
      let end = i;
      while (end < line.length && line[end] === "`") end++;
      const runLen = end - i;
      if (hasClosingBackticksInParagraph(lines, lineIndex, end, runLen)) {
        state.inlineCodeLen = runLen;
      }
      out += line.slice(i, end);
      i = end;
      continue;
    }

    // Raw HTML <pre> / <code> regions.
    if (ch === "<") {
      const openTag = /^<(pre|code)(?=[\s/>])[^>]*>/i.exec(line.slice(i));
      if (openTag) {
        const tag = openTag[1].toLowerCase();
        const tagEnd = i + openTag[0].length;
        const selfClosing = openTag[0].endsWith("/>");
        out += openTag[0];
        if (
          !selfClosing &&
          hasClosingHtmlTagAhead(lines, lineIndex, tagEnd, tag)
        ) {
          state.rawHtmlTag = tag;
        }
        i = tagEnd;
        continue;
      }
    }

    // Existing inline $$...$$ (2+ dollars): preserve verbatim.
    if (ch === "$" && line[i + 1] === "$" && !isEscaped(line, i)) {
      let openEnd = i;
      while (openEnd < line.length && line[openEnd] === "$") openEnd++;
      const runLen = openEnd - i;
      const delim = "$".repeat(runLen);
      let closeIdx = -1;
      for (let j = openEnd; j <= line.length - runLen; j++) {
        if (line[j] === "`" && !isEscaped(line, j)) break;
        if (line[j] === "$" && !isEscaped(line, j)) {
          let closeEnd = j;
          while (closeEnd < line.length && line[closeEnd] === "$") closeEnd++;
          if (closeEnd - j === runLen) {
            closeIdx = j;
            break;
          }
          j = closeEnd - 1;
        }
      }
      if (closeIdx >= 0) {
        out += line.slice(i, closeIdx + delim.length);
        i = closeIdx + delim.length;
        continue;
      }
      out += delim;
      i = openEnd;
      continue;
    }

    // LaTeX \[...\] inside a prose line or table row.
    if (ch === "\\" && line[i + 1] === "[" && !isEscaped(line, i)) {
      const closeIdx = findUnescapedDelimiter(line, i + 2, "\\]");
      if (closeIdx > i + 2 && line[closeIdx + 2] !== "(") {
        const inner = line.slice(i + 2, closeIdx);
        if (looksLikeLatexMath(inner, "display")) {
          if (tableRow) {
            out += wrapInlineMath(inner.trim());
          } else {
            out += `\n${continuation}$$\n${continuation}${inner.trim()}\n${continuation}$$\n`;
          }
          i = closeIdx + 2;
          continue;
        }
      }
    }

    // LaTeX \(...\) inline math.
    if (
      ch === "\\" &&
      line[i + 1] === "(" &&
      !isEscaped(line, i) &&
      !ASCII_ALNUM.test(line[i - 1] ?? "")
    ) {
      const closeIdx = findUnescapedDelimiter(line, i + 2, "\\)");
      if (closeIdx > i + 2) {
        const inner = line.slice(i + 2, closeIdx);
        if (looksLikeLatexMath(inner, "inline")) {
          out += wrapInlineMath(inner.trim());
          i = closeIdx + 2;
          continue;
        }
      }
    }

    // Single-dollar $...$ inline math with Pandoc/currency/shell-variable guards.
    if (
      ch === "$" &&
      !isEscaped(line, i) &&
      !ASCII_ALNUM.test(line[i - 1] ?? "") &&
      line[i + 1] !== undefined &&
      !isWhitespace(line[i + 1]) &&
      line[i + 1] !== "$"
    ) {
      let closeIdx = -1;
      for (let j = i + 1; j < line.length; j++) {
        if (line[j] === "\\") {
          j++;
          continue;
        }
        if (line[j] === "`") break;
        if (line[j] === "$") {
          if (line[j + 1] === "$") break;
          const beforeClose = line[j - 1];
          const afterClose = line[j + 1];
          const startsLatexCmd =
            afterClose === "\\" && /[A-Za-z]/.test(line[j + 2] ?? "");
          const isShellSub = line[i + 1] === "(" && afterClose === "(";
          if (
            j > i + 1 &&
            !isWhitespace(beforeClose) &&
            !ASCII_ALNUM.test(afterClose ?? "") &&
            afterClose !== "{" &&
            !startsLatexCmd &&
            !isShellSub
          ) {
            closeIdx = j;
          }
          break;
        }
      }
      if (closeIdx > i + 1) {
        out += wrapInlineMath(line.slice(i + 1, closeIdx));
        i = closeIdx + 1;
        continue;
      }
    }

    out += ch;
    i++;
  }

  return out;
}

/**
 * Normalizes LaTeX math syntax in Markdown for Streamdown + remark-math:
 * - Standalone single-line `$$...$$` and multi-line `$$...$$` with inline content
 *   become fenced display math blocks (`$$\n...\n$$`).
 * - `\[...\]` and `\(...\)` convert to display / inline math without breaking
 *   CommonMark escaped punctuation (`\[TODO\]`, `\(optional\)`, `\[link\](url)`).
 * - Single-dollar `$...$` converts to inline `$$...$$` while keeping currency
 *   (`$5 and $10`, `$5-$10`) and shell variables (`$HOME/$USER`, `${A}/${B}`)
 *   untouched.
 */
export function normalizeMarkdownMath(source: string): string {
  if (
    !source ||
    (!source.includes("$") &&
      !source.includes("\\(") &&
      !source.includes("\\["))
  ) {
    return source;
  }

  const normalized = source.includes("\r")
    ? source.replace(/\r\n?/g, "\n")
    : source;
  const lines = normalized.split("\n");
  const out: string[] = [];

  let fence: { char: string; count: number; quoteDepth: number } | null = null;
  let displayMath: {
    delimiter: "$$" | "\\]";
    quoteDepth: number;
    continuation: string;
  } | null = null;
  let listContentIndent: number | null = null;
  const inlineState = { inlineCodeLen: 0, rawHtmlTag: null as string | null };

  for (let idx = 0; idx < lines.length; idx++) {
    const line = lines[idx];

    if (line.trim() === "") {
      inlineState.inlineCodeLen = 0;
    }

    // Active fenced code block.
    if (fence !== null) {
      if (isFenceClose(line, fence)) fence = null;
      out.push(line);
      continue;
    }

    // Active multi-line display math block.
    if (displayMath !== null) {
      const closing = splitClosingDisplayLine(
        line,
        displayMath.delimiter,
        displayMath.quoteDepth,
      );
      if (closing !== null) {
        const cont = displayMath.continuation;
        if (closing.before) {
          out.push(`${closing.prefix}${closing.before}`);
        }
        out.push(`${cont}$$`);
        if (closing.sentinels) {
          out.push(`${cont}${closing.sentinels}`);
        }
        displayMath = null;
      } else {
        out.push(line);
      }
      continue;
    }

    const parsed = parseLinePrefix(line, listContentIndent ?? 0);
    if (parsed.hasListMarker && parsed.quoteDepth === 0) {
      listContentIndent = parsed.listContentIndent;
    } else if (
      line.trim() !== "" &&
      parsed.quoteDepth === 0 &&
      listContentIndent !== null &&
      parsed.leadingSpaces < listContentIndent
    ) {
      listContentIndent = null;
    }

    const isIndentedCode =
      parsed.quoteDepth === 0 &&
      !parsed.hasListMarker &&
      line.trim() !== "" &&
      parsed.leadingSpaces >= (listContentIndent ?? 0) + 4;

    if (
      inlineState.inlineCodeLen === 0 &&
      inlineState.rawHtmlTag === null &&
      !isIndentedCode
    ) {
      const openedFence = parseFenceOpen(parsed.rest);
      if (openedFence) {
        fence = { ...openedFence, quoteDepth: parsed.quoteDepth };
        out.push(line);
        continue;
      }

      // Block display math starting with `$$`.
      if (parsed.rest.startsWith("$$") && !parsed.rest.startsWith("$$$")) {
        const afterOpen = parsed.rest.slice(2);
        if (afterOpen.trim() === "") {
          displayMath = {
            delimiter: "$$",
            quoteDepth: parsed.quoteDepth,
            continuation: parsed.continuation,
          };
          out.push(line);
          continue;
        }
        const closeIdx = findUnescapedDelimiter(afterOpen, 0, "$$");
        if (closeIdx >= 0) {
          const inner = afterOpen.slice(0, closeIdx).trim();
          const tailMatch = CITATION_TAIL.exec(afterOpen.slice(closeIdx + 2));
          if (inner && tailMatch) {
            out.push(
              formatDisplayBlock(
                parsed.prefix,
                parsed.continuation,
                inner,
                tailMatch[1].trim(),
              ),
            );
            continue;
          }
        } else if (
          hasClosingDisplayLine(lines, idx + 1, "$$", parsed.quoteDepth)
        ) {
          displayMath = {
            delimiter: "$$",
            quoteDepth: parsed.quoteDepth,
            continuation: parsed.continuation,
          };
          out.push(`${parsed.prefix}$$`);
          out.push(`${parsed.continuation}${afterOpen.trim()}`);
          continue;
        }
      }

      // Block display math starting with `\[`.
      if (parsed.rest.startsWith("\\[")) {
        const afterOpen = parsed.rest.slice(2);
        if (afterOpen.trim() === "") {
          if (hasClosingDisplayLine(lines, idx + 1, "\\]", parsed.quoteDepth)) {
            displayMath = {
              delimiter: "\\]",
              quoteDepth: parsed.quoteDepth,
              continuation: parsed.continuation,
            };
            out.push(`${parsed.prefix}$$`);
            continue;
          }
        } else {
          const closeIdx = findUnescapedDelimiter(afterOpen, 0, "\\]");
          if (closeIdx >= 0) {
            const inner = afterOpen.slice(0, closeIdx).trim();
            const tail = afterOpen.slice(closeIdx + 2);
            const tailMatch = !tail.startsWith("(")
              ? CITATION_TAIL.exec(tail)
              : null;
            if (inner && tailMatch && looksLikeLatexMath(inner, "display")) {
              out.push(
                formatDisplayBlock(
                  parsed.prefix,
                  parsed.continuation,
                  inner,
                  tailMatch[1].trim(),
                ),
              );
              continue;
            }
          } else if (
            hasClosingDisplayLine(lines, idx + 1, "\\]", parsed.quoteDepth)
          ) {
            displayMath = {
              delimiter: "\\]",
              quoteDepth: parsed.quoteDepth,
              continuation: parsed.continuation,
            };
            out.push(`${parsed.prefix}$$`);
            out.push(`${parsed.continuation}${afterOpen.trim()}`);
            continue;
          }
        }
      }
    }

    if (isIndentedCode) {
      out.push(line);
      continue;
    }

    out.push(processInlineLine(lines, idx, parsed.continuation, inlineState));
  }

  return out.join("\n");
}
