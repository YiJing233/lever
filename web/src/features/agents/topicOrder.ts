import type { Chat, Conversation } from "../../api/types.gen.ts";
import { draftUpdatedAtIso } from "../chat/composerDraft.ts";
import type { AgentTopicSort } from "../settings/Preferences.tsx";

function subMillisecondNanos(iso: string): number {
  const dot = iso.indexOf(".");
  if (dot < 0) return 0;
  let end = dot + 1;
  while (end < iso.length && iso.charCodeAt(end) >= 48 && iso.charCodeAt(end) <= 57) {
    end++;
  }
  const fraction = iso.slice(dot + 1, end);
  if (fraction.length <= 3) return 0;
  return Number(fraction.slice(3, 9).padEnd(6, "0"));
}

/**
 * Compares two ISO-8601 / RFC3339Nano timestamps chronologically (ascending).
 * Handles nanosecond tie-breaking when millisecond values are equal.
 */
export function compareIsoTimestamps(a?: string, b?: string): number {
  const aMs = a ? Date.parse(a) : Number.NaN;
  const bMs = b ? Date.parse(b) : Number.NaN;
  const aValid = Number.isFinite(aMs);
  const bValid = Number.isFinite(bMs);
  if (!aValid && !bValid) return 0;
  if (!aValid) return -1;
  if (!bValid) return 1;
  if (aMs !== bMs) return aMs - bMs;
  return subMillisecondNanos(a!) - subMillisecondNanos(b!);
}

export function latestIsoTimestamp(...values: (string | undefined)[]): string {
  let latest = "";
  for (const value of values) {
    if (!value) continue;
    if (!latest || compareIsoTimestamps(value, latest) > 0) {
      latest = value;
    }
  }
  return latest;
}

export function conversationCreatedAt(
  conversation: Pick<Conversation, "createdAt" | "messageAt">,
  chat?: Pick<Chat, "createdAt" | "updatedAt">,
): string {
  return (
    conversation.createdAt ||
    chat?.createdAt ||
    conversation.messageAt ||
    chat?.updatedAt ||
    ""
  );
}

export function conversationActivityAt(
  conversation: Pick<Conversation, "createdAt" | "messageAt" | "finishedAt">,
  chat?: Pick<Chat, "createdAt" | "updatedAt">,
  draftUpdatedAt?: number,
): string {
  const activity = latestIsoTimestamp(
    conversation.messageAt,
    conversation.finishedAt,
    draftUpdatedAtIso(draftUpdatedAt),
  );
  if (activity) return activity;
  return (
    conversation.createdAt ||
    chat?.updatedAt ||
    chat?.createdAt ||
    ""
  );
}

export type SortableSidebarEntry = {
  id: string;
  pinIndex?: number;
  createdAt?: string;
  activityAt?: string;
  fallbackNewest?: boolean;
};

export function sidebarConversationTimestamps(
  conversation: Pick<
    Conversation,
    "createdAt" | "messageAt" | "finishedAt"
  > & { kind?: string },
  chat?: Pick<Chat, "createdAt" | "updatedAt">,
  draftUpdatedAt?: number,
): Pick<SortableSidebarEntry, "createdAt" | "activityAt"> {
  const draftIso = draftUpdatedAtIso(draftUpdatedAt);
  const baseCreated = conversationCreatedAt(conversation, chat);
  // A new unsent draft in a Chat composer is composing a fresh message/topic,
  // matching standalone Chat draft rows consistently across all sort modes.
  const createdAt =
    conversation.kind === "main" && draftIso
      ? latestIsoTimestamp(baseCreated, draftIso)
      : baseCreated;
  const activityAt = conversationActivityAt(conversation, chat, draftUpdatedAt);
  return { createdAt, activityAt };
}

export function sidebarDraftTimestamps(
  chat?: Pick<Chat, "createdAt" | "updatedAt">,
  draftUpdatedAt?: number,
): Pick<SortableSidebarEntry, "createdAt" | "activityAt" | "fallbackNewest"> {
  const draftIso = draftUpdatedAtIso(draftUpdatedAt);
  return {
    createdAt: latestIsoTimestamp(draftIso, chat?.createdAt),
    activityAt: latestIsoTimestamp(draftIso, chat?.updatedAt, chat?.createdAt),
    fallbackNewest: !draftIso && !chat,
  };
}

/**
 * Orders an Agent's unified sidebar child list (conversations + standalone draft rows):
 * 1. Pinned topics stay at the top in their explicit pin order.
 * 2. Unpinned items grow downward in creation order by default ("created-asc"),
 *    or place newest-created ("created-desc") or most-recently-active ("recent") first.
 */
export function compareSidebarEntries(
  a: SortableSidebarEntry,
  b: SortableSidebarEntry,
  sort: AgentTopicSort,
  unpinnedIndex: number,
): number {
  const pinOrder =
    (a.pinIndex ?? unpinnedIndex) - (b.pinIndex ?? unpinnedIndex);
  if (pinOrder !== 0) return pinOrder;

  if (Boolean(a.fallbackNewest) !== Boolean(b.fallbackNewest)) {
    const newestFirst = sort !== "created-asc";
    return a.fallbackNewest ? (newestFirst ? -1 : 1) : newestFirst ? 1 : -1;
  }

  if (sort === "recent") {
    const activityOrder = compareIsoTimestamps(b.activityAt, a.activityAt);
    if (activityOrder !== 0) return activityOrder;
    const createdOrder = compareIsoTimestamps(b.createdAt, a.createdAt);
    if (createdOrder !== 0) return createdOrder;
  } else if (sort === "created-desc") {
    const createdOrder = compareIsoTimestamps(b.createdAt, a.createdAt);
    if (createdOrder !== 0) return createdOrder;
    const activityOrder = compareIsoTimestamps(b.activityAt, a.activityAt);
    if (activityOrder !== 0) return activityOrder;
  } else {
    const createdOrder = compareIsoTimestamps(a.createdAt, b.createdAt);
    if (createdOrder !== 0) return createdOrder;
    const activityOrder = compareIsoTimestamps(a.activityAt, b.activityAt);
    if (activityOrder !== 0) return activityOrder;
  }

  return a.id.localeCompare(b.id);
}

export type SortableSidebarConversation = {
  conversation: Pick<
    Conversation,
    "id" | "createdAt" | "messageAt" | "finishedAt"
  > & { kind?: string };
  chat?: Pick<Chat, "createdAt" | "updatedAt">;
  pinIndex?: number;
  draftUpdatedAt?: number;
};

export function compareSidebarConversations(
  a: SortableSidebarConversation,
  b: SortableSidebarConversation,
  sort: AgentTopicSort,
  unpinnedIndex: number,
): number {
  return compareSidebarEntries(
    {
      id: a.conversation.id,
      pinIndex: a.pinIndex,
      ...sidebarConversationTimestamps(
        a.conversation,
        a.chat,
        a.draftUpdatedAt,
      ),
    },
    {
      id: b.conversation.id,
      pinIndex: b.pinIndex,
      ...sidebarConversationTimestamps(
        b.conversation,
        b.chat,
        b.draftUpdatedAt,
      ),
    },
    sort,
    unpinnedIndex,
  );
}
