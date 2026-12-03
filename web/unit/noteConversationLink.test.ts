import test from "node:test";
import assert from "node:assert/strict";
import {
  appendConversationBlock,
  compareMentionConversations,
  conversationLinkParagraph,
  isConversationCleared,
  notesLinkingSession,
  withSessionLink,
} from "../src/features/tasks/noteConversationLink.ts";

const target = {
  id: "11111111-1111-4111-8111-111111111111",
  chatId: "22222222-2222-4222-8222-222222222222",
  kind: "topic" as const,
  label: "Payment refactor",
  agentId: "33333333-3333-4333-8333-333333333333",
};

test("conversationLinkParagraph includes optional remark and task marker", () => {
  const plain = conversationLinkParagraph(target);
  assert.equal(plain.type, "paragraph");
  assert.equal(plain.attrs, undefined);
  assert.deepEqual(plain.content, [
    { type: "conversationLink", attrs: target },
  ]);

  const taskId = "44444444-4444-4444-8444-444444444444";
  const withRemark = conversationLinkParagraph(target, {
    remark: "  wait for v2 API  ",
    taskId,
  });
  assert.deepEqual(withRemark.attrs, { taskId, done: false });
  assert.deepEqual(withRemark.content, [
    { type: "conversationLink", attrs: target },
    { type: "text", text: " wait for v2 API" },
  ]);
});

test("appendConversationBlock replaces trailing empty paragraph and preserves content", () => {
  const emptyDoc = { type: "doc", content: [{ type: "paragraph" }] };
  const replaced = appendConversationBlock(emptyDoc, target);
  assert.equal(replaced.content?.length, 1);
  assert.equal(replaced.content?.[0].content?.[0].type, "conversationLink");

  const existingTaskDoc = {
    type: "doc",
    content: [
      {
        type: "paragraph",
        attrs: { taskId: "55555555-5555-4555-8555-555555555555", done: false },
      },
    ],
  };
  const appended = appendConversationBlock(existingTaskDoc, target);
  assert.equal(appended.content?.length, 2);

  const nonEmptyDoc = {
    type: "doc",
    content: [{ type: "paragraph", content: [{ type: "text", text: "Notes" }] }],
  };
  const afterText = appendConversationBlock(nonEmptyDoc, target, {
    remark: "deferred",
  });
  assert.equal(afterText.content?.length, 2);
  assert.equal(afterText.content?.[1].content?.[1].text, " deferred");
});

test("withSessionLink deduplicates and notesLinkingSession ignores deleted notes", () => {
  const summary = {
    id: "note-1",
    title: "Backlog",
    state: "active" as const,
  };
  const once = withSessionLink(summary, target.id);
  assert.deepEqual(once.sessionLinks, [target.id]);
  const twice = withSessionLink(once, target.id);
  assert.equal(twice, once);

  const deleted = {
    id: "note-2",
    title: "Trash",
    state: "deleted" as const,
    sessionLinks: [target.id],
  };
  const other = {
    id: "note-3",
    title: "Other",
    state: "active" as const,
    sessionLinks: ["99999999-9999-4999-8999-999999999999"],
  };
  const archived = {
    id: "note-4",
    title: "Archived",
    state: "archived" as const,
    sessionLinks: [target.id],
  };
  const linked = notesLinkingSession([once, deleted, other, archived], target.id);
  assert.deepEqual(
    linked.map((n) => n.id),
    ["note-1", "note-4"],
  );
  assert.deepEqual(notesLinkingSession([once], undefined), []);
});

test("isConversationCleared respects pinned, active runs, server/local cursors, and resurfacing", () => {
  assert.equal(
    isConversationCleared({
      id: "s1",
      unreadSequence: 3,
      clearedSequence: 0,
    }),
    false,
  );
  assert.equal(
    isConversationCleared({
      id: "s1",
      unreadSequence: 3,
      clearedSequence: 3,
    }),
    true,
  );
  assert.equal(
    isConversationCleared({
      id: "s1",
      unreadSequence: 4,
      clearedSequence: 3,
    }),
    false,
  );
  assert.equal(
    isConversationCleared(
      { id: "s1", unreadSequence: 3, clearedSequence: 3, pinnedAt: 100 },
    ),
    false,
  );
  assert.equal(
    isConversationCleared(
      { id: "s1", unreadSequence: 3, clearedSequence: 3 },
      { active: true },
    ),
    false,
  );
  assert.equal(
    isConversationCleared(
      { id: "s1", unreadSequence: 3, clearedSequence: 0 },
      { local: { cleared: { s1: 3 }, pinnedIds: new Set() } },
    ),
    true,
  );
  assert.equal(
    isConversationCleared(
      { id: "s1", unreadSequence: 3, clearedSequence: 3 },
      { local: { cleared: { s1: 3 }, pinnedIds: new Set(["s1"]) } },
    ),
    false,
  );
});

test("compareMentionConversations ranks uncleared (pinned then recent) ahead of newer cleared and archived", () => {
  const items = [
    {
      name: "newer-cleared",
      pinned: false,
      pinnedOrder: Number.MAX_SAFE_INTEGER,
      pinnedAt: 0,
      cleared: true,
      backgroundOnly: false,
      archivedAgent: false,
      lastActivityMs: 9000,
    },
    {
      name: "archived-agent",
      pinned: true,
      pinnedOrder: 0,
      pinnedAt: 500,
      cleared: false,
      backgroundOnly: false,
      archivedAgent: true,
      lastActivityMs: 10000,
    },
    {
      name: "older-uncleared",
      pinned: false,
      pinnedOrder: Number.MAX_SAFE_INTEGER,
      pinnedAt: 0,
      cleared: false,
      backgroundOnly: false,
      archivedAgent: false,
      lastActivityMs: 2000,
    },
    {
      name: "recent-uncleared",
      pinned: false,
      pinnedOrder: Number.MAX_SAFE_INTEGER,
      pinnedAt: 0,
      cleared: false,
      backgroundOnly: false,
      archivedAgent: false,
      lastActivityMs: 5000,
    },
    {
      name: "pinned-old",
      pinned: true,
      pinnedOrder: 1,
      pinnedAt: 100,
      cleared: false,
      backgroundOnly: false,
      archivedAgent: false,
      lastActivityMs: 1000,
    },
    {
      name: "pinned-first",
      pinned: true,
      pinnedOrder: 0,
      pinnedAt: 50,
      cleared: false,
      backgroundOnly: false,
      archivedAgent: false,
      lastActivityMs: 500,
    },
  ];
  const sorted = [...items].sort(compareMentionConversations).map((i) => i.name);
  assert.deepEqual(sorted, [
    "pinned-first",
    "pinned-old",
    "recent-uncleared",
    "older-uncleared",
    "newer-cleared",
    "archived-agent",
  ]);
});
