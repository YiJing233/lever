import assert from "node:assert/strict";
import test from "node:test";
import {
  compareIsoTimestamps,
  compareSidebarConversations,
  type SortableSidebarConversation,
} from "../src/features/agents/topicOrder.ts";

function makeItem(
  id: string,
  {
    createdAt,
    messageAt,
    finishedAt,
    chatCreatedAt,
    chatUpdatedAt,
    pinIndex,
  }: {
    createdAt?: string;
    messageAt?: string;
    finishedAt?: string;
    chatCreatedAt?: string;
    chatUpdatedAt?: string;
    pinIndex?: number;
  },
): SortableSidebarConversation {
  return {
    conversation: {
      id,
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
