import assert from "node:assert/strict";
import { test } from "node:test";
import type { Chat, Conversation, Reference, Run } from "../src/api/types.gen.ts";
import {
  buildActiveChatSummaries,
  buildReverseWaitingMap,
  classifyTopicState,
  countTopicFilters,
  extractRelatedReferences,
  matchesTopicFilter,
  shouldDefaultAggregateTopics,
  summarizeTopicDiff,
} from "../src/features/chat/topicListModel.ts";

test("classifyTopicState aligns active, running, and cleared semantics with AgentSidebar", () => {
  // Never-cleared completed read topic stays active and clearable.
  const activeIdle = classifyTopicState({
    sessionId: "t1",
    conversation: { id: "t1", unreadSequence: 5 },
    latestStatus: "completed",
    liveRuns: [],
    pendingCount: 0,
    pinned: false,
    hasDraft: false,
    readCursors: { t1: 5 },
    clearedCursors: {},
  });
  assert.equal(activeIdle.lifecycle, "active");
  assert.equal(activeIdle.cleared, false);
  assert.equal(activeIdle.canClear, true);
  assert.equal(matchesTopicFilter(activeIdle, "active"), true);
  assert.equal(matchesTopicFilter(activeIdle, "cleared"), false);

  // Cleared cursor covering unreadSequence marks read-and-idle topic cleared.
  const cleared = classifyTopicState({
    sessionId: "t1",
    conversation: { id: "t1", unreadSequence: 5 },
    latestStatus: "completed",
    liveRuns: [],
    pendingCount: 0,
    pinned: false,
    hasDraft: false,
    readCursors: { t1: 5 },
    clearedCursors: { t1: 5 },
  });
  assert.equal(cleared.lifecycle, "cleared");
  assert.equal(cleared.cleared, true);
  assert.equal(cleared.canClear, false);
  assert.equal(matchesTopicFilter(cleared, "cleared"), true);
  assert.equal(matchesTopicFilter(cleared, "active"), false);

  // New unread reply resurrects a previously cleared topic.
  const resurrected = classifyTopicState({
    sessionId: "t1",
    conversation: { id: "t1", unreadSequence: 6 },
    latestStatus: "completed",
    liveRuns: [],
    pendingCount: 0,
    pinned: false,
    hasDraft: false,
    readCursors: { t1: 5 },
    clearedCursors: { t1: 5 },
  });
  assert.equal(resurrected.lifecycle, "unread");
  assert.equal(resurrected.cleared, false);
  assert.equal(resurrected.unread, true);
  assert.equal(resurrected.canClear, false);

  // Pinned topic is never classified as cleared or clearable.
  const pinned = classifyTopicState({
    sessionId: "t2",
    conversation: { id: "t2", unreadSequence: 3 },
    latestStatus: "completed",
    liveRuns: [],
    pendingCount: 0,
    pinned: true,
    hasDraft: false,
    readCursors: { t2: 3 },
    clearedCursors: { t2: 3 },
  });
  assert.equal(pinned.cleared, false);
  assert.equal(pinned.canClear, false);

  // Running, waiting_user, and queued are grouped under running filter.
  const waiting = classifyTopicState({
    sessionId: "t3",
    conversation: { id: "t3", unreadSequence: 2 },
    latestStatus: "running",
    liveRuns: [{ status: "running" }],
    pendingCount: 1,
    pinned: false,
    hasDraft: false,
    readCursors: { t3: 2 },
    clearedCursors: {},
  });
  assert.equal(waiting.lifecycle, "waiting_user");
  assert.equal(waiting.runningLike, true);
  assert.equal(matchesTopicFilter(waiting, "running"), true);

  const queued = classifyTopicState({
    sessionId: "t4",
    conversation: { id: "t4", unreadSequence: 1 },
    latestStatus: "queued",
    liveRuns: [{ status: "queued" }],
    pendingCount: 0,
    pinned: false,
    hasDraft: false,
    readCursors: { t4: 1 },
    clearedCursors: {},
  });
  assert.equal(queued.lifecycle, "queued");
  assert.equal(queued.runningLike, true);

  const counts = countTopicFilters([activeIdle, cleared, waiting, queued]);
  assert.deepEqual(counts, { all: 4, active: 3, running: 2, cleared: 1 });
});

test("summarizeTopicDiff prefers reported turnDiff and deduplicates paths across runs", () => {
  const root = { id: "r1", path: "/repo", name: "repo" };
  const runs = [
    {
      turnDiff: {
        root,
        reported: true,
        files: [
          { path: "internal/auth/session.go", status: "modified", additions: 10, deletions: 4 },
        ],
      },
      changes: [
        {
          root,
          files: [{ path: "ignored.go", status: "added", additions: 99, deletions: 0 }],
        },
      ],
    },
    {
      changes: [
        {
          root,
          files: [
            { path: "internal/auth/session.go", status: "modified", additions: 5, deletions: 2 },
            { path: "internal/auth/lock.go", status: "added", additions: 20, deletions: 0 },
          ],
        },
      ],
    },
  ] as unknown as Pick<Run, "turnDiff" | "changes">[];

  const diff = summarizeTopicDiff(runs);
  assert.deepEqual(diff, {
    files: 2,
    additions: 35,
    deletions: 6,
    paths: ["internal/auth/session.go", "internal/auth/lock.go"],
  });
});

test("shouldDefaultAggregateTopics enables aggregate mode only for normal user chats with multiple active chats", () => {
  assert.equal(
    shouldDefaultAggregateTopics({
      chat: { source: "user" },
      hasDelegationSource: false,
      activeChatCount: 2,
    }),
    true,
  );
  assert.equal(
    shouldDefaultAggregateTopics({
      chat: { source: "" },
      hasDelegationSource: false,
      activeChatCount: 3,
    }),
    true,
  );
  assert.equal(
    shouldDefaultAggregateTopics({
      chat: { source: "user" },
      hasDelegationSource: false,
      activeChatCount: 1,
    }),
    false,
  );
  assert.equal(
    shouldDefaultAggregateTopics({
      chat: undefined,
      hasDelegationSource: false,
      activeChatCount: 2,
    }),
    false,
  );
  assert.equal(
    shouldDefaultAggregateTopics({
      chat: { source: "user", channel: "feishu" },
      hasDelegationSource: false,
      activeChatCount: 2,
    }),
    false,
  );
  assert.equal(
    shouldDefaultAggregateTopics({
      chat: { source: "user", taskId: "task-1" },
      hasDelegationSource: false,
      activeChatCount: 2,
    }),
    false,
  );
  assert.equal(
    shouldDefaultAggregateTopics({
      chat: { source: "delegation" },
      hasDelegationSource: false,
      activeChatCount: 2,
    }),
    false,
  );
  assert.equal(
    shouldDefaultAggregateTopics({
      chat: { source: "automation" },
      hasDelegationSource: false,
      activeChatCount: 2,
    }),
    false,
  );
  assert.equal(
    shouldDefaultAggregateTopics({
      chat: { source: "user" },
      hasDelegationSource: true,
      activeChatCount: 2,
    }),
    false,
  );
});

test("buildReverseWaitingMap and extractRelatedReferences map topic links cleanly", () => {
  const reverse = buildReverseWaitingMap([
    {
      sessionId: "t6",
      runId: "r6",
      title: "Update iOS Keychain",
      status: "queued",
      waitingOn: [
        {
          runId: "r1",
          sessionId: "t1",
          chatId: "c1",
          agentId: "a1",
          title: "Refresh race",
          status: "waiting_user",
        },
      ],
    },
    {
      sessionId: "t7",
      runId: "r7",
      title: "Already completed",
      status: "completed",
      waitingOn: [
        {
          runId: "r1",
          sessionId: "t1",
          chatId: "c1",
          agentId: "a1",
          title: "Refresh race",
          status: "completed",
        },
      ],
    },
  ]);
  assert.deepEqual(reverse.get("t1"), [
    { sessionId: "t6", runId: "r6", title: "Update iOS Keychain" },
  ]);

  const refs: Reference[] = [
    { kind: "file", name: "session.go", path: "internal/auth/session.go" },
    { kind: "topic", id: "t10", name: "0-RTT handshake", path: "" },
    { kind: "topic", id: "t10", name: "0-RTT handshake", path: "" },
    { kind: "chat", id: "c2", name: "Hub v2", path: "" },
    { kind: "note", id: "n1", name: "Auth notes", path: "" },
  ];
  assert.deepEqual(
    extractRelatedReferences(refs, [
      { kind: "note", id: "n1", name: "Auth notes", path: "" },
    ]).map((r) => `${r.kind}:${r.id}`),
    ["topic:t10", "chat:c2"],
  );
});

test("buildActiveChatSummaries keeps current and active sibling chats with live counters", () => {
  const chats: Chat[] = [
    {
      id: "c1",
      agentId: "a1",
      title: "Auth refactor",
      source: "user",
      createdAt: "2026-12-04T01:00:00Z",
      updatedAt: "2026-12-04T02:00:00Z",
    },
    {
      id: "c2",
      agentId: "a1",
      title: "Hub v2",
      source: "user",
      createdAt: "2026-12-04T01:00:00Z",
      updatedAt: "2026-12-04T02:05:00Z",
    },
    {
      id: "c3",
      agentId: "a1",
      title: "Cleared archive",
      source: "user",
      createdAt: "2026-12-01T01:00:00Z",
      updatedAt: "2026-12-01T02:00:00Z",
    },
  ];
  const conversations: Conversation[] = [
    {
      id: "s1",
      chatId: "c1",
      agentId: "a1",
      kind: "topic",
      title: "Refresh",
      preview: "",
      messageAt: "2026-12-04T02:00:00Z",
      unreadSequence: 2,
    },
    {
      id: "s2",
      chatId: "c2",
      agentId: "a1",
      kind: "topic",
      title: "QUIC",
      preview: "",
      messageAt: "2026-12-04T02:05:00Z",
      unreadSequence: 4,
    },
    {
      id: "s3",
      chatId: "c3",
      agentId: "a1",
      kind: "topic",
      title: "Old",
      preview: "",
      messageAt: "2026-12-01T02:00:00Z",
      unreadSequence: 1,
      clearedSequence: 1,
    },
  ];

  const summaries = buildActiveChatSummaries({
    agentId: "a1",
    currentChatId: "c1",
    overview: {
      chats,
      conversations,
      runs: [{ chatId: "c2", sessionId: "s2", status: "running" }],
      requests: [{ chatId: "c1", sessionId: "s1" }],
    },
    readCursors: { s1: 1, s2: 4, s3: 1 },
    clearedCursors: { s3: 1 },
    openTabIds: new Set(["c1"]),
    titleOf: (c) => c.title,
    sourceLabelOf: () => "",
  });

  assert.deepEqual(
    summaries.map((s) => s.entry.chat.id),
    ["c2", "c1"],
  );
  const c1 = summaries.find((s) => s.entry.chat.id === "c1")!;
  const c2 = summaries.find((s) => s.entry.chat.id === "c2")!;
  assert.equal(c1.waitingCount, 1);
  assert.equal(c1.unreadCount, 1);
  assert.equal(c2.runningCount, 1);
});
