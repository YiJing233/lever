import assert from "node:assert/strict";
import test from "node:test";
import type { Agent, Conversation, Overview, Request, Run } from "../src/api/types.gen.ts";
import {
  buildTrayActivity,
  formatRelativeElapsed,
  pickDefaultDispatchAgent,
  pickDefaultTrayTab,
} from "../src/features/tray/trayModel.ts";

function makeAgent(id: string, name: string, archived = false): Agent {
  return {
    id,
    name,
    archived,
  } as Agent;
}

function makeOverview(partial: Partial<Overview>): Overview {
  return {
    cursor: 1,
    agents: [],
    projects: [],
    chats: [],
    conversations: [],
    runs: [],
    requests: [],
    delegationSettings: {
      visibility: "collapsed",
      waitMode: "auto",
      chatMode: "reuse",
    },
    permissionSettings: { mode: "default" },
    questionSettings: { timeoutMinutes: 0 },
    autoRetrySettings: { enabled: false, maxAttempts: 0 },
    dataDir: "",
    homeDir: "",
    deviceId: "d1",
    deviceName: "Mac",
    platform: "darwin",
    ...partial,
  } as Overview;
}

test("buildTrayActivity sorts pending oldest-first and keeps running stable by start time", () => {
  const overview = makeOverview({
    agents: [makeAgent("a1", "Builder"), makeAgent("a2", "Reviewer")],
    chats: [
      { id: "c1", agentId: "a1", title: "Main Chat", createdAt: "2026-12-03T10:00:00Z", updatedAt: "2026-12-03T10:00:00Z" } as Overview["chats"][number],
    ],
    conversations: [
      {
        id: "t1",
        chatId: "c1",
        agentId: "a1",
        kind: "topic",
        title: "Fix tests",
        preview: "Running go test",
        createdAt: "2026-12-03T10:00:00Z",
        messageAt: "2026-12-03T10:01:00Z",
        finishedAt: "",
        unreadSequence: 0,
        readSequence: 0,
      } as Conversation,
      {
        id: "t2",
        chatId: "c1",
        agentId: "a1",
        kind: "topic",
        title: "Refactor tray",
        preview: "Done!",
        createdAt: "2026-12-03T09:00:00Z",
        messageAt: "2026-12-03T09:05:00Z",
        finishedAt: "2026-12-03T09:06:00Z",
        unreadSequence: 12,
        readSequence: 5,
      } as Conversation,
      {
        id: "bg1",
        chatId: "c1",
        agentId: "a1",
        kind: "topic",
        title: "Background",
        backgroundOnly: true,
        unreadSequence: 99,
        readSequence: 0,
      } as Conversation,
    ],
    runs: [
      {
        id: "r1",
        agentId: "a1",
        chatId: "c1",
        sessionId: "t1",
        status: "running",
        input: "fix failing tests",
        createdAt: "2026-12-03T10:00:00Z",
        startedAt: "2026-12-03T10:02:00Z",
      } as Run,
      {
        id: "r0",
        agentId: "a1",
        chatId: "c1",
        sessionId: "t1",
        status: "waiting_user",
        input: "ask strategy",
        createdAt: "2026-12-03T10:00:00Z",
        startedAt: "2026-12-03T10:01:00Z",
      } as Run,
      {
        id: "r2",
        agentId: "a1",
        chatId: "c1",
        sessionId: "t2",
        status: "completed",
        input: "refactor tray",
        createdAt: "2026-12-03T09:00:00Z",
      } as Run,
    ],
    requests: [
      {
        id: "req-newer",
        chatId: "c1",
        sessionId: "t1",
        runId: "r1",
        kind: "approval",
        status: "pending",
        title: "Run command",
        detail: "go test ./...",
      } as Request,
      {
        id: "req-older",
        chatId: "c1",
        sessionId: "t1",
        runId: "r0",
        kind: "question",
        status: "pending",
        title: "Pick strategy",
        detail: "",
      } as Request,
    ],
  });

  const activity = buildTrayActivity(overview, {});
  assert.equal(activity.pending.length, 2);
  assert.equal(activity.pending[0].id, "req-older");
  assert.equal(activity.pending[1].id, "req-newer");
  assert.equal(activity.pending[0].target.topicId, "t1");

  assert.equal(activity.running.length, 1);
  assert.equal(activity.running[0].id, "r1");
  assert.equal(activity.running[0].title, "Fix tests");

  assert.equal(activity.unreadCount, 1);
  assert.equal(activity.recent.length, 1);
  assert.equal(activity.recent[0].id, "t2");
  assert.equal(activity.recent[0].unread, true);
  assert.equal(pickDefaultTrayTab(activity), "pending");
});

test("pickDefaultTrayTab falls back from pending to running to recent", () => {
  assert.equal(
    pickDefaultTrayTab({ pending: [], running: [{} as never], recent: [], unreadCount: 0 }),
    "running",
  );
  assert.equal(
    pickDefaultTrayTab({ pending: [], running: [], recent: [], unreadCount: 0 }),
    "recent",
  );
});

test("pickDefaultDispatchAgent skips archived agents and honors stored selection", () => {
  const agents = [
    makeAgent("a0", "Archived", true),
    makeAgent("a1", "Alpha"),
    makeAgent("a2", "Beta"),
  ];
  assert.equal(pickDefaultDispatchAgent(agents, "a2")?.id, "a2");
  assert.equal(pickDefaultDispatchAgent(agents, "a0")?.id, "a1");
  assert.equal(pickDefaultDispatchAgent(agents, null)?.id, "a1");
});

test("formatRelativeElapsed formats zh and en concisely", () => {
  const now = 1_700_000_000_000;
  assert.equal(formatRelativeElapsed(now - 25_000, now, true), "25秒");
  assert.equal(formatRelativeElapsed(now - 25_000, now, false), "25s");
  assert.equal(formatRelativeElapsed(now - 180_000, now, true), "3分");
  assert.equal(formatRelativeElapsed(now - 7_200_000, now, false), "2h");
});
