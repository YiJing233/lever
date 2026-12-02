import assert from "node:assert/strict";
import { test } from "node:test";
import type {
  AutomationRun,
  Request,
  TaskExecution,
  TaskWorkflow,
  WorkItem,
} from "../src/api/types.gen.ts";
import {
  canReopenAutomationRun,
  isAutomationRunDismissible,
  isAutomationRunDone,
  runNeedsAttention,
} from "../src/features/automations/automationAttention.ts";

function makeRun(overrides: Partial<AutomationRun> = {}): AutomationRun {
  return {
    id: "ar-1",
    automationId: "plan-1",
    name: "Daily check",
    trigger: "schedule",
    createdAt: "2026-12-02T01:00:00Z",
    status: "failed",
    ...overrides,
  };
}

const emptyWorkItems = new Map<string, WorkItem>();
const emptyWorkflows = new Map<string, TaskWorkflow>();
const emptyExecutions = new Map<string, TaskExecution>();

test("failed automation runs leave attention once marked done or closed on board", () => {
  const openFailed = makeRun();
  assert.equal(isAutomationRunDone(openFailed, emptyWorkflows), false);
  assert.equal(isAutomationRunDismissible(openFailed, emptyWorkflows), true);
  assert.equal(canReopenAutomationRun(openFailed, emptyWorkflows), false);
  assert.equal(
    runNeedsAttention(
      openFailed,
      [],
      emptyWorkItems,
      emptyWorkflows,
      emptyExecutions,
    ),
    true,
  );

  // Top-level done covers pre-dispatch failures without an execution record.
  const donePreDispatch = makeRun({ done: true });
  assert.equal(isAutomationRunDone(donePreDispatch, emptyWorkflows), true);
  assert.equal(
    isAutomationRunDismissible(donePreDispatch, emptyWorkflows),
    false,
  );
  assert.equal(canReopenAutomationRun(donePreDispatch, emptyWorkflows), true);
  assert.equal(
    runNeedsAttention(
      donePreDispatch,
      [],
      emptyWorkItems,
      emptyWorkflows,
      emptyExecutions,
    ),
    false,
  );

  // Legacy/execution done also resolves failure attention.
  const doneViaExecution = makeRun({
    execution: {
      taskId: "ar-1",
      record: "automation",
      chatId: "chat-1",
      sessionId: "sess-1",
      agentId: "agent-1",
      runId: "run-1",
      status: "failed",
      dispatchedAt: "2026-12-02T01:00:00Z",
      done: true,
    },
  });
  assert.equal(
    runNeedsAttention(
      doneViaExecution,
      [],
      emptyWorkItems,
      emptyWorkflows,
      emptyExecutions,
    ),
    false,
  );
  assert.equal(canReopenAutomationRun(doneViaExecution, emptyWorkflows), true);

  // Runs closed or deleted via Works board triage do not stay stuck and cannot be reopened via done patch.
  const closedWorkflows = new Map<string, TaskWorkflow>([
    ["ar-1", { taskId: "ar-1", accepted: false, closed: true, disposition: "deleted" }],
  ]);
  assert.equal(isAutomationRunDone(openFailed, closedWorkflows), true);
  assert.equal(isAutomationRunDismissible(openFailed, closedWorkflows), false);
  assert.equal(canReopenAutomationRun(openFailed, closedWorkflows), false);
  assert.equal(
    runNeedsAttention(
      openFailed,
      [],
      emptyWorkItems,
      closedWorkflows,
      emptyExecutions,
    ),
    false,
  );
});

test("waiting_user runs and pending requests remain in attention even if done was set", () => {
  const waiting = makeRun({ status: "waiting_user", done: true });
  assert.equal(isAutomationRunDismissible(waiting, emptyWorkflows), false);
  assert.equal(
    runNeedsAttention(
      waiting,
      [],
      emptyWorkItems,
      emptyWorkflows,
      emptyExecutions,
    ),
    true,
  );

  const runningWithRequest = makeRun({
    status: "running",
    done: true,
    execution: {
      taskId: "ar-1",
      record: "automation",
      chatId: "chat-1",
      sessionId: "sess-1",
      agentId: "agent-1",
      runId: "run-99",
      status: "running",
      dispatchedAt: "2026-12-02T01:00:00Z",
      done: true,
    },
  });
  const pendingReq: Request = {
    id: "req-1",
    runId: "run-99",
    chatId: "chat-1",
    sessionId: "sess-1",
    kind: "approval",
    status: "pending",
    title: "Approve",
    createdAt: "2026-12-02T01:00:00Z",
  };
  assert.equal(
    runNeedsAttention(
      runningWithRequest,
      [pendingReq],
      emptyWorkItems,
      emptyWorkflows,
      emptyExecutions,
    ),
    true,
  );
});

test("pending linked work items remain in attention until triaged", () => {
  const item: WorkItem = {
    id: "wi-1",
    title: "Fix tech debt",
    body: "",
    done: false,
    createdAt: "2026-12-02T01:00:00Z",
    updatedAt: "2026-12-02T01:00:00Z",
  };
  const workItems = new Map([[item.id, item]]);
  const run = makeRun({
    status: "failed",
    done: true,
    workItemIds: [item.id],
  });
  assert.equal(
    runNeedsAttention(run, [], workItems, emptyWorkflows, emptyExecutions),
    true,
  );

  const acceptedWorkflows = new Map<string, TaskWorkflow>([
    [item.id, { taskId: item.id, accepted: true, closed: false }],
  ]);
  assert.equal(
    runNeedsAttention(run, [], workItems, acceptedWorkflows, emptyExecutions),
    false,
  );
});
