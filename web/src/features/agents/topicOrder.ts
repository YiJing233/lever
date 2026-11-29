import type { Chat, Conversation } from "../../api/types.gen.ts";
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
): string {
  const activity = latestIsoTimestamp(
    conversation.messageAt,
    conversation.finishedAt,
  );
  if (activity) return activity;
  return (
    conversation.createdAt ||
    chat?.updatedAt ||
    chat?.createdAt ||
    ""
  );
}

export type SortableSidebarConversation = {
  conversation: Pick<
    Conversation,
    "id" | "createdAt" | "messageAt" | "finishedAt"
  >;
  chat?: Pick<Chat, "createdAt" | "updatedAt">;
  pinIndex?: number;
};

/**
 * Orders an Agent's sidebar conversation sub-list:
 * 1. Pinned topics stay at the top in their explicit pin order.
 * 2. Unpinned items are ordered newest-created first by default ("created"),
 *    or most-recently-active first ("recent") based on user preference.
 */
export function compareSidebarConversations(
  a: SortableSidebarConversation,
  b: SortableSidebarConversation,
  sort: AgentTopicSort,
  unpinnedIndex: number,
): number {
  const pinOrder =
    (a.pinIndex ?? unpinnedIndex) - (b.pinIndex ?? unpinnedIndex);
  if (pinOrder !== 0) return pinOrder;

  const aCreated = conversationCreatedAt(a.conversation, a.chat);
  const bCreated = conversationCreatedAt(b.conversation, b.chat);
  const aActivity = conversationActivityAt(a.conversation, a.chat);
  const bActivity = conversationActivityAt(b.conversation, b.chat);

  if (sort === "recent") {
    const activityOrder = compareIsoTimestamps(bActivity, aActivity);
    if (activityOrder !== 0) return activityOrder;
    const createdOrder = compareIsoTimestamps(bCreated, aCreated);
    if (createdOrder !== 0) return createdOrder;
  } else {
    const createdOrder = compareIsoTimestamps(bCreated, aCreated);
    if (createdOrder !== 0) return createdOrder;
    const activityOrder = compareIsoTimestamps(bActivity, aActivity);
    if (activityOrder !== 0) return activityOrder;
  }

  return a.conversation.id.localeCompare(b.conversation.id);
}
