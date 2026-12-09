import {
  combineTransactionSteps,
  findChildrenInRange,
  getChangedRanges,
  getMarksBetween,
  markPasteRule,
  type Mark,
} from "@tiptap/core";
import type { MarkdownManager } from "@tiptap/markdown";
import { isHistoryTransaction } from "@tiptap/pm/history";
import type { MarkType } from "@tiptap/pm/model";
import { Plugin, PluginKey } from "@tiptap/pm/state";

export type AutoLinkMatch = {
  start: number;
  end: number;
  value: string;
  href: string;
};

// Characters that never appear inside an auto-linked URL path/query/fragment:
// whitespace, control chars, ASCII delimiters (<, >, ", `), object replacement,
// em-dash, ellipsis, curly quotes, and CJK/fullwidth punctuation.
const DISALLOWED_PATH_CHARS =
  "\\s\\x00-\\x1f\\x7f<>\"`\\ufffc" +
  "\\u2014\\u2018-\\u201f\\u2026" +
  "\\u3000-\\u303f\\uff01-\\uff0f\\uff1a-\\uff20\\uff3b-\\uff40\\uff5b-\\uff65";

const AUTO_LINK_REGEX = new RegExp(
  "(https?:\\/\\/(?:[A-Za-z0-9._~:%+-]+(?::[A-Za-z0-9._~:%+-]*)?@)?(\\[[0-9A-Fa-f:.]+\\]|[A-Za-z0-9](?:[A-Za-z0-9-]*[A-Za-z0-9])?(?:\\.[A-Za-z0-9](?:[A-Za-z0-9-]*[A-Za-z0-9])?)*)(?::(\\d{1,5}))?)([/?#][^" +
    DISALLOWED_PATH_CHARS +
    "]*)?",
  "gi",
);

const TRAILING_PUNCTUATION = /[.,;:!?'"*~_]$/;
const CLOSING_BRACKET_OPENERS: Record<string, string> = {
  ")": "(",
  "]": "[",
  "}": "{",
};

// Characters that terminate an auto-linked URL while typing without cutting off
// ASCII punctuation that may continue the URL (such as `.`, `:`, `?`, `,`, `)`).
// Non-ASCII characters inside a URL path stay part of the match (match.end === editTo)
// so typing CJK paths is not interrupted, while CJK punctuation or CJK text right
// after an ASCII hostname terminates the URL cleanly.
const AUTO_LINK_TERMINATOR = /[\s\ufffc]|[^\x00-\x7f]/;
const TRAILING_DELIMITERS = /^[.,;:!?'"*~_)\]}>`]*$/;

const DOUBLE_TILDE_DEL_REGEX =
  /^(~~)(?=[^\s~])((?:\\[\s\S]|[^\\])*?(?:\\[\s\S]|[^\s~\\]))\1(?=[^~]|$)/;

const configuredMarkedInstances = new WeakSet<object>();

function countChar(text: string, target: string) {
  let count = 0;
  for (let i = 0; i < text.length; i += 1) {
    if (text[i] === target) count += 1;
  }
  return count;
}

function trimTrailingUrlPunctuation(raw: string) {
  let value = raw;
  while (value.length > 0) {
    if (TRAILING_PUNCTUATION.test(value)) {
      value = value.slice(0, -1);
      continue;
    }
    const last = value[value.length - 1];
    const opener = CLOSING_BRACKET_OPENERS[last];
    if (opener && countChar(value, last) > countChar(value, opener)) {
      value = value.slice(0, -1);
      continue;
    }
    break;
  }
  return value;
}

function canParseHttpUrl(value: string) {
  try {
    const parsed = new URL(value);
    return parsed.protocol === "http:" || parsed.protocol === "https:";
  } catch {
    return false;
  }
}

export function findAutoLinks(text: string): AutoLinkMatch[] {
  const matches: AutoLinkMatch[] = [];
  AUTO_LINK_REGEX.lastIndex = 0;
  let match: RegExpExecArray | null;
  while ((match = AUTO_LINK_REGEX.exec(text)) !== null) {
    const start = match.index;
    if (start > 0 && /[A-Za-z0-9_]/.test(text[start - 1])) continue;
    const [raw, authority, host, port, suffix] = match;
    const value = trimTrailingUrlPunctuation(raw);
    const hasPath =
      !!suffix && suffix.startsWith("/") && value.length > authority.length;
    const validHost =
      host.includes(".") ||
      host.startsWith("[") ||
      host.toLowerCase() === "localhost" ||
      !!port ||
      hasPath;
    if (!validHost || !canParseHttpUrl(value)) continue;
    matches.push({
      start,
      end: start + value.length,
      value,
      href: value,
    });
  }
  return matches;
}

export function matchAutoLinkAtStart(text: string): AutoLinkMatch | null {
  if (!/^https?:\/\//i.test(text)) return null;
  const first = findAutoLinks(text)[0];
  return first && first.start === 0 ? first : null;
}

export function isAutoLinkUrl(url: string): boolean {
  const match = matchAutoLinkAtStart(url);
  return match !== null && match.end === url.length;
}

export function configureAutoLinkMarkdown(markdown: MarkdownManager) {
  const instance = markdown.instance;
  if (configuredMarkedInstances.has(instance)) return;
  configuredMarkedInstances.add(instance);
  instance.use({
    tokenizer: {
      del(src) {
        const match = DOUBLE_TILDE_DEL_REGEX.exec(src);
        if (!match) return undefined;
        return {
          type: "del",
          raw: match[0],
          text: match[2],
          tokens: this.lexer.inlineTokens(match[2]),
        };
      },
      url(src) {
        const match = matchAutoLinkAtStart(src);
        if (!match) return undefined;
        return {
          type: "link",
          raw: match.value,
          text: match.value,
          href: match.href,
          tokens: [{ type: "text", raw: match.value, text: match.value }],
        };
      },
    },
  });
}

type AutoLinkPluginOptions = {
  type: MarkType;
  validate: (url: string) => boolean;
  shouldAutoLink: (url: string) => boolean;
};

export function createAutoLinkPlugin(options: AutoLinkPluginOptions) {
  return new Plugin({
    key: new PluginKey("autolink"),
    appendTransaction: (transactions, oldState, newState) => {
      const docChanges =
        transactions.some((transaction) => transaction.docChanged) &&
        !oldState.doc.eq(newState.doc);
      const preventAutolink = transactions.some(
        (transaction) =>
          transaction.getMeta("preventAutolink") ||
          transaction.getMeta("preventUpdate") ||
          isHistoryTransaction(transaction),
      );
      if (!docChanges || preventAutolink) return;

      const { tr } = newState;
      const codeMark = newState.schema.marks.code;
      const transform = combineTransactionSteps(oldState.doc, [
        ...transactions,
      ]);

      const applyLink = (blockStart: number, match: AutoLinkMatch) => {
        const from = blockStart + match.start;
        const to = blockStart + match.end;
        if (codeMark && newState.doc.rangeHasMark(from, to, codeMark)) return;
        if (!options.validate(match.value)) return;
        if (!options.shouldAutoLink(match.value)) return;
        if (
          getMarksBetween(from, to, newState.doc).some(
            (item) => item.mark.type === options.type,
          )
        )
          return;
        tr.addMark(from, to, options.type.create({ href: match.href }));
      };

      getChangedRanges(transform).forEach(({ newRange }) => {
        const nodesInChangedRanges = findChildrenInRange(
          newState.doc,
          newRange,
          (node) => node.isTextblock,
        );
        if (!nodesInChangedRanges.length) return;

        const textBlock = nodesInChangedRanges[0];
        if (textBlock.node.type.spec.code) return;
        const blockStart = textBlock.pos + 1;
        const blockEnd = textBlock.pos + textBlock.node.nodeSize - 1;

        if (nodesInChangedRanges.length > 1) {
          const text = newState.doc.textBetween(
            blockStart,
            blockEnd,
            undefined,
            "\ufffc",
          );
          for (const match of findAutoLinks(text)) {
            if (TRAILING_DELIMITERS.test(text.slice(match.end))) {
              applyLink(blockStart, match);
            }
          }
          return;
        }

        const sliceEnd = Math.min(newRange.to, blockEnd);
        if (sliceEnd <= blockStart) return;
        const editFrom = Math.max(
          0,
          Math.min(newRange.from, sliceEnd) - blockStart,
        );
        const editTo = sliceEnd - blockStart;
        if (editTo <= editFrom) return;

        const text = newState.doc.textBetween(
          blockStart,
          sliceEnd,
          undefined,
          "\ufffc",
        );
        for (const match of findAutoLinks(text)) {
          if (match.end >= editTo) continue;
          if (
            match.end < editFrom &&
            !TRAILING_DELIMITERS.test(text.slice(match.end, editFrom))
          )
            continue;
          const afterMatch = text.slice(
            Math.max(match.end, editFrom),
            editTo,
          );
          if (!AUTO_LINK_TERMINATOR.test(afterMatch)) continue;
          applyLink(blockStart, match);
        }
      });

      if (!tr.steps.length) return;
      return tr;
    },
  });
}

export function extendPromptLink(extension: Mark) {
  return extension.extend({
    // Keep typing immediately before or after a link outside the link mark.
    inclusive: false,
    addPasteRules() {
      const { protocols, defaultProtocol, isAllowedUri, shouldAutoLink } =
        this.options;
      const isAllowed = (url: string) =>
        isAllowedUri(url, {
          defaultValidate: () => true,
          protocols,
          defaultProtocol,
        });
      return [
        markPasteRule({
          find: (text) =>
            findAutoLinks(text)
              .filter(
                (link) =>
                  isAllowed(link.value) && shouldAutoLink(link.value),
              )
              .map((link) => ({
                text: link.value,
                data: { href: link.href },
                index: link.start,
              })),
          type: this.type,
          getAttributes: (match) => ({
            href: (match.data as { href?: string } | undefined)?.href,
          }),
        }),
      ];
    },
    addProseMirrorPlugins() {
      const parentPlugins = (this.parent?.() ?? []).filter(
        (plugin) => !(plugin as { key?: string }).key?.startsWith("autolink"),
      );
      if (!this.options.autolink) return parentPlugins;
      const { protocols, defaultProtocol, isAllowedUri, shouldAutoLink } =
        this.options;
      return [
        createAutoLinkPlugin({
          type: this.type,
          validate: (url) =>
            isAllowedUri(url, {
              defaultValidate: () => true,
              protocols,
              defaultProtocol,
            }),
          shouldAutoLink,
        }),
        ...parentPlugins,
      ];
    },
  });
}
