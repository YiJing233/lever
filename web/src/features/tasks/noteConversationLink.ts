import type { JSONContent } from "@tiptap/core";
import type { Conversation, TaskNoteSummary } from "@/api/types.gen";
import { formatTopicPreviewText } from "../chat/topicPreview.ts";
import type { ConversationLinkAttrs } from "./ConversationLinkView";

const recentStorageKey = "lever:recent-conversations";
const legacyClearedKey = "lever:dismissed-agent-activity";

export type LocalRecentSnapshot = {
  cleared: Record<string, number>;
  pinnedIds: ReadonlySet<string>;
  pinOrder: ReadonlyMap<string, number>;
};

export function readLocalRecentSnapshot(): LocalRecentSnapshot {
  const cleared: Record<string, number> = {};
  const pinnedIds = new Set<string>();
  const pinOrder = new Map<string, number>();
  if (typeof localStorage === "undefined") {
    return { cleared, pinnedIds, pinOrder };
  }
  try {
    const legacy = JSON.parse(
      localStorage.getItem(legacyClearedKey) ?? "null",
    ) as Record<string, unknown> | null;
    if (legacy && typeof legacy === "object") {
      for (const [id, seq] of Object.entries(legacy)) {
        if (typeof seq === "number" && Number.isSafeInteger(seq) && seq >= 0) {
          cleared[id] = Math.max(cleared[id] ?? 0, seq);
        }
      }
    }
  } catch {
    // Ignore malformed local storage.
  }
  try {
    const saved = JSON.parse(
      localStorage.getItem(recentStorageKey) ?? "null",
    ) as { pins?: unknown[]; cleared?: Record<string, unknown> } | null;
    if (saved?.cleared && typeof saved.cleared === "object") {
      for (const [id, seq] of Object.entries(saved.cleared)) {
        if (typeof seq === "number" && Number.isSafeInteger(seq) && seq >= 0) {
          cleared[id] = Math.max(cleared[id] ?? 0, seq);
        }
      }
    }
    if (Array.isArray(saved?.pins)) {
      saved.pins.forEach((pin, index) => {
        if (typeof pin === "string" && pin) {
          pinnedIds.add(pin);
          if (!pinOrder.has(pin)) pinOrder.set(pin, index);
        }
      });
    }
  } catch {
    // Ignore malformed local storage.
  }
  return { cleared, pinnedIds, pinOrder };
}

export function isConversationPinned(
  session: Pick<Conversation, "id" | "pinnedAt">,
  local?: Pick<LocalRecentSnapshot, "pinnedIds">,
): boolean {
  return (session.pinnedAt ?? 0) > 0 || Boolean(local?.pinnedIds.has(session.id));
}

export function isConversationCleared(
  session: Pick<
    Conversation,
    "id" | "unreadSequence" | "clearedSequence" | "pinnedAt"
  >,
  options: {
    local?: Pick<LocalRecentSnapshot, "cleared" | "pinnedIds">;
    active?: boolean;
  } = {},
): boolean {
  if (options.active || isConversationPinned(session, options.local)) {
    return false;
  }
  const serverSeq = session.clearedSequence ?? 0;
  const localMap = options.local?.cleared;
  const hasLocal = Boolean(localMap && Object.hasOwn(localMap, session.id));
  const localSeq = hasLocal ? localMap![session.id] : -1;
  const effectiveCleared = Math.max(serverSeq > 0 ? serverSeq : -1, localSeq);
  return effectiveCleared >= 0 && session.unreadSequence <= effectiveCleared;
}

export type SortableMentionConversation = {
  pinned: boolean;
  pinnedOrder: number;
  pinnedAt: number;
  cleared: boolean;
  backgroundOnly: boolean;
  archivedAgent: boolean;
  lastActivityMs: number;
};

function mentionConversationTier(item: SortableMentionConversation): number {
  if (item.archivedAgent) return 2;
  if (item.cleared || item.backgroundOnly) return 1;
  return 0;
}

export function compareMentionConversations(
  a: SortableMentionConversation,
  b: SortableMentionConversation,
): number {
  const tierDiff = mentionConversationTier(a) - mentionConversationTier(b);
  if (tierDiff !== 0) return tierDiff;
  if (a.pinned !== b.pinned) return a.pinned ? -1 : 1;
  if (a.pinned && b.pinned) {
    if (a.pinnedOrder !== b.pinnedOrder) return a.pinnedOrder - b.pinnedOrder;
    if (a.pinnedAt !== b.pinnedAt) return b.pinnedAt - a.pinnedAt;
  }
  return b.lastActivityMs - a.lastActivityMs;
}

export function conversationActivityMs(
  session: Pick<Conversation, "messageAt" | "finishedAt">,
  chatUpdatedAt?: string,
): number {
  const parse = (ts?: string) => {
    if (!ts) return 0;
    const ms = Date.parse(ts);
    return Number.isFinite(ms) ? ms : 0;
  };
  return Math.max(
    parse(session.finishedAt),
    parse(session.messageAt),
    parse(chatUpdatedAt),
  );
}

export function isConversationUnread(
  session: Pick<Conversation, "unreadSequence" | "readSequence">,
): boolean {
  return (
    session.unreadSequence > 0 &&
    session.unreadSequence > (session.readSequence ?? 0)
  );
}

/**
 * Reuse topic preview formatting (Markdown, citation, and visualize markers)
 * plus cleanup for single-line whitespace-collapsed and 160-rune truncated
 * Conversation.preview strings.
 */
export function plainConversationPreview(text: string | undefined): string {
  if (!text || !text.trim()) return "";

  const normalized = text
    .replace(/```[a-zA-Z0-9_+#.-]*\s*/g, " ")
    .replace(/(?:^|\s)\|(?:\s*:?-{2,}:?\s*\|)+(?=\s|$)/g, " ")
    .replace(/(^|\s)\|(?=\s|$)/g, "$1 ")
    .replace(/([ \t])#{2,6}[ \t]+/g, "$1")
    .replace(/\[([^\]]+)\]\([^\s)]*…$/g, "$1…")
    .replace(/\[([^\]]+)\]\[[^\]]*\]/g, "$1");

  return formatTopicPreviewText(normalized)
    .replace(/(^|[\s(（[【])`([^`]+)…$/g, "$1$2…")
    .replace(/(^|[\s(（[【])(?:\*\*|~~)([^\s].*…)$/g, "$1$2")
    .replace(/\s+/g, " ")
    .trim();
}

export function formatConversationPreviewTime(
  timestampMs: number,
  locale: string,
  nowMs = Date.now(),
): { text: string; full: string; iso: string } | undefined {
  if (!Number.isFinite(timestampMs) || timestampMs <= 0) return undefined;
  const date = new Date(timestampMs);
  if (Number.isNaN(date.getTime())) return undefined;
  const now = new Date(nowMs);
  const text =
    date.toDateString() === now.toDateString()
      ? date.toLocaleTimeString(locale, { hour: "numeric", minute: "2-digit" })
      : date.toLocaleDateString(locale, {
          month: "short",
          day: "numeric",
          year:
            date.getFullYear() !== now.getFullYear() ? "numeric" : undefined,
        });
  const full = date.toLocaleString(locale, {
    dateStyle: "medium",
    timeStyle: "short",
  });
  return { text, full, iso: date.toISOString() };
}

export type AppendConversationOptions = {
  remark?: string;
  taskId?: string;
};

export function conversationLinkParagraph(
  target: ConversationLinkAttrs,
  options: AppendConversationOptions = {},
): JSONContent {
  const remark = options.remark?.trim() ?? "";
  const content: JSONContent[] = [
    {
      type: "conversationLink",
      attrs: {
        id: target.id,
        chatId: target.chatId,
        kind: target.kind,
        label: target.label,
        agentId: target.agentId,
      },
    },
    ...(remark ? [{ type: "text", text: " " + remark }] : []),
  ];
  return {
    type: "paragraph",
    ...(options.taskId ? { attrs: { taskId: options.taskId, done: false } } : {}),
    content,
  };
}

export function appendConversationBlock(
  doc: unknown,
  target: ConversationLinkAttrs,
  options: AppendConversationOptions = {},
): JSONContent {
  const paragraph = conversationLinkParagraph(target, options);
  const existing =
    typeof doc === "object" &&
    doc !== null &&
    Array.isArray((doc as JSONContent).content)
      ? ((doc as JSONContent).content as JSONContent[])
      : [];
  const last = existing.at(-1);
  const trailingEmpty =
    last?.type === "paragraph" &&
    !last.attrs?.taskId &&
    (!last.content || last.content.length === 0);
  return {
    type: "doc",
    content: trailingEmpty
      ? [...existing.slice(0, -1), paragraph]
      : [...existing, paragraph],
  };
}

export function withSessionLink(
  summary: TaskNoteSummary,
  sessionId: string,
): TaskNoteSummary {
  const previous = summary.sessionLinks ?? [];
  if (previous.includes(sessionId)) return summary;
  return { ...summary, sessionLinks: [...previous, sessionId] };
}

export function notesLinkingSession(
  notes: readonly TaskNoteSummary[] | undefined,
  sessionId: string | undefined,
): TaskNoteSummary[] {
  if (!notes?.length || !sessionId) return [];
  return notes.filter(
    (note) =>
      note.state !== "deleted" && note.sessionLinks?.includes(sessionId),
  );
}
