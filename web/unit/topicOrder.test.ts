import assert from "node:assert/strict";
import test from "node:test";
import {
  compareIsoTimestamps,
  compareSidebarConversations,
  compareSidebarEntries,
  sidebarConversationTimestamps,
  sidebarDraftTimestamps,
  type SortableSidebarConversation,
  type SortableSidebarEntry,
} from "../src/features/agents/topicOrder.ts";

function makeItem(
  id: string,
  {
    kind,
    createdAt,
    messageAt,
    finishedAt,
    chatCreatedAt,
    chatUpdatedAt,
    pinIndex,
    draftUpdatedAt,
  }: {
    kind?: string;
    createdAt?: string;
    messageAt?: string;
    finishedAt?: string;
    chatCreatedAt?: string;
    chatUpdatedAt?: string;
    pinIndex?: number;
    draftUpdatedAt?: number;
  },
): SortableSidebarConversation {
  return {
    conversation: {
      id,
      kind,
      createdAt,
      messageAt: messageAt ?? "",
      finishedAt,
    },
    chat:
      chatCreatedAt || chatUpdatedAt
        ? {
            createdAt: chatCreatedAt ?? "",
            updatedAt: chatUpdatedAt ?? "",
          }
        : undefined,
    pinIndex,
    draftUpdatedAt,
  };
}

test("compareIsoTimestamps compares millisecond and sub-millisecond RFC3339Nano values accurately", () => {
  assert.ok(
    compareIsoTimestamps("2026-11-29T10:00:00Z", "2026-11-29T10:00:01Z") < 0,
  );
  assert.ok(
    compareIsoTimestamps(
      "2026-11-29T10:00:00.1Z",
      "2026-11-29T10:00:00.12Z",
    ) < 0,
  );
  assert.ok(
    compareIsoTimestamps(
      "2026-11-29T10:00:00.100000100Z",
      "2026-11-29T10:00:00.100000900Z",
    ) < 0,
  );
  assert.equal(
    compareIsoTimestamps(
      "2026-11-29T10:00:00.100Z",
      "2026-11-29T10:00:00.1Z",
    ),
    0,
  );
  assert.ok(compareIsoTimestamps("", "2026-11-29T10:00:00Z") < 0);
});

test("default 'created-asc' sort grows downward in creation order even when older topics have newer activity", () => {
  const oldestActive = makeItem("topic-1", {
    createdAt: "2026-11-29T09:00:00Z",
    messageAt: "2026-11-29T12:00:00Z",
    finishedAt: "2026-11-29T12:05:00Z",
  });
  const middle = makeItem("topic-2", {
    createdAt: "2026-11-29T10:00:00Z",
    messageAt: "2026-11-29T10:01:00Z",
  });
  const newest = makeItem("topic-3", {
    createdAt: "2026-11-29T11:00:00Z",
    messageAt: "2026-11-29T11:00:30Z",
  });

  const sorted = [newest, oldestActive, middle].sort((a, b) =>
    compareSidebarConversations(a, b, "created-asc", 0),
  );
  assert.deepEqual(
    sorted.map((item) => item.conversation.id),
    ["topic-1", "topic-2", "topic-3"],
  );
});

test("'created-desc' sort places most recently created topics on top even when older ones have newer activity", () => {
  const oldestActive = makeItem("topic-1", {
    createdAt: "2026-11-29T09:00:00Z",
    messageAt: "2026-11-29T12:00:00Z",
    finishedAt: "2026-11-29T12:05:00Z",
  });
  const middle = makeItem("topic-2", {
    createdAt: "2026-11-29T10:00:00Z",
    messageAt: "2026-11-29T10:01:00Z",
  });
  const newest = makeItem("topic-3", {
    createdAt: "2026-11-29T11:00:00Z",
    messageAt: "2026-11-29T11:00:30Z",
  });

  const sorted = [oldestActive, middle, newest].sort((a, b) =>
    compareSidebarConversations(a, b, "created-desc", 0),
  );
  assert.deepEqual(
    sorted.map((item) => item.conversation.id),
    ["topic-3", "topic-2", "topic-1"],
  );
});

test("'recent' sort moves most recently active topics (by messageAt or finishedAt) to the top", () => {
  const oldestFinishedLatest = makeItem("topic-1", {
    createdAt: "2026-11-29T09:00:00Z",
    messageAt: "2026-11-29T11:30:00Z",
    finishedAt: "2026-11-29T12:05:00Z",
  });
  const middleLatestMessage = makeItem("topic-2", {
    createdAt: "2026-11-29T10:00:00Z",
    messageAt: "2026-11-29T12:00:00Z",
  });
  const newestIdle = makeItem("topic-3", {
    createdAt: "2026-11-29T11:00:00Z",
    messageAt: "2026-11-29T11:00:30Z",
  });

  const sorted = [newestIdle, middleLatestMessage, oldestFinishedLatest].sort(
    (a, b) => compareSidebarConversations(a, b, "recent", 0),
  );
  assert.deepEqual(
    sorted.map((item) => item.conversation.id),
    ["topic-1", "topic-2", "topic-3"],
  );
});

test("pinned topics stay at the top in pin order in all sort modes", () => {
  const pinnedSecond = makeItem("pin-2", {
    createdAt: "2026-11-29T08:00:00Z",
    messageAt: "2026-11-29T08:00:00Z",
    pinIndex: 1,
  });
  const pinnedFirst = makeItem("pin-1", {
    createdAt: "2026-11-29T07:00:00Z",
    messageAt: "2026-11-29T07:00:00Z",
    pinIndex: 0,
  });
  const unpinnedOldest = makeItem("topic-old", {
    createdAt: "2026-11-29T09:00:00Z",
    messageAt: "2026-11-29T09:05:00Z",
  });
  const unpinnedActive = makeItem("topic-active", {
    createdAt: "2026-11-29T10:00:00Z",
    messageAt: "2026-11-29T12:00:00Z",
  });
  const unpinnedNewest = makeItem("topic-new", {
    createdAt: "2026-11-29T11:00:00Z",
    messageAt: "2026-11-29T11:00:00Z",
  });

  const byCreatedAsc = [
    unpinnedActive,
    pinnedSecond,
    unpinnedNewest,
    unpinnedOldest,
    pinnedFirst,
  ].sort((a, b) => compareSidebarConversations(a, b, "created-asc", 2));
  assert.deepEqual(
    byCreatedAsc.map((item) => item.conversation.id),
    ["pin-1", "pin-2", "topic-old", "topic-active", "topic-new"],
  );

  const byCreatedDesc = [
    unpinnedActive,
    pinnedSecond,
    unpinnedNewest,
    unpinnedOldest,
    pinnedFirst,
  ].sort((a, b) => compareSidebarConversations(a, b, "created-desc", 2));
  assert.deepEqual(
    byCreatedDesc.map((item) => item.conversation.id),
    ["pin-1", "pin-2", "topic-new", "topic-active", "topic-old"],
  );

  const byRecent = [
    unpinnedActive,
    pinnedSecond,
    unpinnedNewest,
    unpinnedOldest,
    pinnedFirst,
  ].sort((a, b) => compareSidebarConversations(a, b, "recent", 2));
  assert.deepEqual(
    byRecent.map((item) => item.conversation.id),
    ["pin-1", "pin-2", "topic-active", "topic-new", "topic-old"],
  );
});

test("falls back gracefully when conversation.createdAt is omitted on legacy rows", () => {
  const legacyOlder = makeItem("legacy-old", {
    messageAt: "2026-11-29T12:00:00Z",
    chatCreatedAt: "2026-11-29T08:00:00Z",
  });
  const modernNewer = makeItem("modern-new", {
    createdAt: "2026-11-29T10:00:00Z",
    messageAt: "2026-11-29T10:01:00Z",
  });

  const sortedAsc = [modernNewer, legacyOlder].sort((a, b) =>
    compareSidebarConversations(a, b, "created-asc", 0),
  );
  assert.deepEqual(
    sortedAsc.map((item) => item.conversation.id),
    ["legacy-old", "modern-new"],
  );

  const sortedDesc = [legacyOlder, modernNewer].sort((a, b) =>
    compareSidebarConversations(a, b, "created-desc", 0),
  );
  assert.deepEqual(
    sortedDesc.map((item) => item.conversation.id),
    ["modern-new", "legacy-old"],
  );
});

test("new drafts in a Chat or Topic align with the growth direction while keeping pinned topics on top", () => {
  const draftMs = Date.parse("2026-11-29T12:30:00Z");
  const pinnedTopic: SortableSidebarEntry = {
    id: "pin-1",
    pinIndex: 0,
    ...sidebarConversationTimestamps({
      kind: "topic",
      createdAt: "2026-11-29T08:00:00Z",
      messageAt: "2026-11-29T08:00:00Z",
    }),
  };
  const newerTopic: SortableSidebarEntry = {
    id: "topic-new",
    ...sidebarConversationTimestamps({
      kind: "topic",
      createdAt: "2026-11-29T11:00:00Z",
      messageAt: "2026-11-29T11:00:00Z",
    }),
  };
  const olderTopicDraft: SortableSidebarEntry = {
    id: "topic-old-draft",
    ...sidebarConversationTimestamps(
      {
        kind: "topic",
        createdAt: "2026-11-29T09:00:00Z",
        messageAt: "2026-11-29T09:05:00Z",
      },
      undefined,
      Date.parse("2026-11-29T12:20:00Z"),
    ),
  };
  const mainChatDraft: SortableSidebarEntry = {
    id: "main-chat-draft",
    ...sidebarConversationTimestamps(
      {
        kind: "main",
        createdAt: "2026-11-29T07:00:00Z",
        messageAt: "2026-11-29T07:30:00Z",
      },
      undefined,
      draftMs,
    ),
  };
  const standaloneChatDraft: SortableSidebarEntry = {
    id: "standalone-chat-draft",
    ...sidebarDraftTimestamps(
      {
        createdAt: "2026-11-29T06:00:00Z",
        updatedAt: "2026-11-29T06:00:00Z",
      },
      Date.parse("2026-11-29T12:40:00Z"),
    ),
  };
  const untimestampedNewChatDraft: SortableSidebarEntry = {
    id: "legacy-new-chat-draft",
    ...sidebarDraftTimestamps(undefined, undefined),
  };

  // In default 'created-asc' mode: pinned stays on top; existing topics stay in
  // chronological order, and new Chat drafts grow at the bottom.
  const byCreatedAsc = [
    untimestampedNewChatDraft,
    olderTopicDraft,
    mainChatDraft,
    newerTopic,
    standaloneChatDraft,
    pinnedTopic,
  ].sort((a, b) => compareSidebarEntries(a, b, "created-asc", 1));
  assert.deepEqual(
    byCreatedAsc.map((entry) => entry.id),
    [
      "pin-1",
      "topic-old-draft",
      "topic-new",
      "main-chat-draft",
      "standalone-chat-draft",
      "legacy-new-chat-draft",
    ],
  );

  // In 'created-desc' mode: pinned stays on top; Chat drafts sit at the top
  // right below pinned, while existing topics stay in reverse creation order.
  const byCreatedDesc = [
    olderTopicDraft,
    mainChatDraft,
    newerTopic,
    standaloneChatDraft,
    untimestampedNewChatDraft,
    pinnedTopic,
  ].sort((a, b) => compareSidebarEntries(a, b, "created-desc", 1));
  assert.deepEqual(
    byCreatedDesc.map((entry) => entry.id),
    [
      "pin-1",
      "legacy-new-chat-draft",
      "standalone-chat-draft",
      "main-chat-draft",
      "topic-new",
      "topic-old-draft",
    ],
  );

  // In 'recent' mode: pinned stays on top; all drafted rows (standalone Chat,
  // main Chat, and older Topic) sort by latest draft activity ahead of idle topics.
  const byRecent = [
    newerTopic,
    olderTopicDraft,
    mainChatDraft,
    standaloneChatDraft,
    untimestampedNewChatDraft,
    pinnedTopic,
  ].sort((a, b) => compareSidebarEntries(a, b, "recent", 1));
  assert.deepEqual(
    byRecent.map((entry) => entry.id),
    [
      "pin-1",
      "legacy-new-chat-draft",
      "standalone-chat-draft",
      "main-chat-draft",
      "topic-old-draft",
      "topic-new",
    ],
  );
});
