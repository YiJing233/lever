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

test("default 'created' sort places most recently created topics on top even when older ones have newer activity", () => {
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
    compareSidebarConversations(a, b, "created", 0),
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

test("pinned topics stay at the top in pin order in both 'created' and 'recent' modes", () => {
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
  const unpinnedNewest = makeItem("topic-new", {
    createdAt: "2026-11-29T11:00:00Z",
    messageAt: "2026-11-29T11:00:00Z",
  });
  const unpinnedActive = makeItem("topic-active", {
    createdAt: "2026-11-29T09:00:00Z",
    messageAt: "2026-11-29T12:00:00Z",
  });

  const byCreated = [
    unpinnedActive,
    pinnedSecond,
    unpinnedNewest,
    pinnedFirst,
  ].sort((a, b) => compareSidebarConversations(a, b, "created", 2));
  assert.deepEqual(
    byCreated.map((item) => item.conversation.id),
    ["pin-1", "pin-2", "topic-new", "topic-active"],
  );

  const byRecent = [
    unpinnedActive,
    pinnedSecond,
    unpinnedNewest,
    pinnedFirst,
  ].sort((a, b) => compareSidebarConversations(a, b, "recent", 2));
  assert.deepEqual(
    byRecent.map((item) => item.conversation.id),
    ["pin-1", "pin-2", "topic-active", "topic-new"],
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

  const sorted = [legacyOlder, modernNewer].sort((a, b) =>
    compareSidebarConversations(a, b, "created", 0),
  );
  assert.deepEqual(
    sorted.map((item) => item.conversation.id),
    ["modern-new", "legacy-old"],
  );
});

test("new drafts in a Chat or Topic count as recent activity while keeping pinned topics on top", () => {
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

  // In default 'created' mode: pinned stays on top; Chat drafts (both standalone
  // and main) sit at the top right below pinned, while existing topics stay in
  // creation order.
  const byCreated = [
    olderTopicDraft,
    mainChatDraft,
    newerTopic,
    standaloneChatDraft,
    pinnedTopic,
  ].sort((a, b) => compareSidebarEntries(a, b, "created", 1));
  assert.deepEqual(
    byCreated.map((entry) => entry.id),
    [
      "pin-1",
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
    pinnedTopic,
  ].sort((a, b) => compareSidebarEntries(a, b, "recent", 1));
  assert.deepEqual(
    byRecent.map((entry) => entry.id),
    [
      "pin-1",
      "standalone-chat-draft",
      "main-chat-draft",
      "topic-old-draft",
      "topic-new",
    ],
  );
});
