import assert from "node:assert/strict";
import test from "node:test";
import {
  computeRangeSelection,
  computeSnoozePresetUntil,
  formatSnoozeUntilLabel,
  isHiddenFromDefaultBoard,
  isTaskSnoozeEnded,
  isTaskSnoozed,
  resolveInboxReason,
} from "../src/features/tasks/taskTriageLogic.ts";

test("computeSnoozePresetUntil computes accurate relative and workday targets", () => {
  // Wednesday, Dec 2, 2026 at 14:30 local time.
  const wed = new Date(2026, 11, 2, 14, 30, 0, 0).getTime();
  assert.equal(computeSnoozePresetUntil("1h", wed), wed + 60 * 60 * 1000);
  assert.equal(computeSnoozePresetUntil("3h", wed), wed + 3 * 60 * 60 * 1000);
  assert.equal(
    computeSnoozePresetUntil("tomorrow", wed),
    new Date(2026, 11, 3, 9, 0, 0, 0).getTime(),
  );
  assert.equal(
    computeSnoozePresetUntil("3days", wed),
    new Date(2026, 11, 5, 9, 0, 0, 0).getTime(),
  );
  // Next Monday from Wednesday Dec 2 is Monday Dec 7 at 09:00.
  assert.equal(
    computeSnoozePresetUntil("nextMonday", wed),
    new Date(2026, 11, 7, 9, 0, 0, 0).getTime(),
  );

  // Sunday Dec 6 -> next Monday is Dec 7 at 09:00.
  const sun = new Date(2026, 11, 6, 18, 0, 0, 0).getTime();
  assert.equal(
    computeSnoozePresetUntil("nextMonday", sun),
    new Date(2026, 11, 7, 9, 0, 0, 0).getTime(),
  );

  // Monday Dec 7 -> next Monday is Dec 14 at 09:00 (not same day).
  const mon = new Date(2026, 11, 7, 8, 0, 0, 0).getTime();
  assert.equal(
    computeSnoozePresetUntil("nextMonday", mon),
    new Date(2026, 11, 14, 9, 0, 0, 0).getTime(),
  );
});

test("formatSnoozeUntilLabel formats today, tomorrow, and future dates cleanly", () => {
  const now = new Date(2026, 11, 3, 10, 0, 0, 0).getTime();
  const labels = { today: "今天", tomorrow: "明天" };
  assert.equal(
    formatSnoozeUntilLabel(
      new Date(2026, 11, 3, 15, 30, 0, 0).getTime(),
      now,
      labels,
      "zh-CN",
    ),
    "今天 15:30",
  );
  assert.equal(
    formatSnoozeUntilLabel(
      new Date(2026, 11, 4, 9, 0, 0, 0).getTime(),
      now,
      labels,
      "zh-CN",
    ),
    "明天 09:00",
  );
  const later = formatSnoozeUntilLabel(
    new Date(2026, 11, 10, 9, 0, 0, 0).getTime(),
    now,
    labels,
    "zh-CN",
  );
  assert.match(later, /09:00$/);
  assert.ok(!later.startsWith("今天") && !later.startsWith("明天"));
});

test("isTaskSnoozed and isTaskSnoozeEnded respect time boundaries and terminal statuses", () => {
  const now = 1_000_000;
  assert.equal(isTaskSnoozed({ status: "todo", snoozedUntil: now + 1 }, now), true);
  assert.equal(isTaskSnoozed({ status: "todo", snoozedUntil: now }, now), false);
  assert.equal(isTaskSnoozeEnded({ status: "todo", snoozedUntil: now }, now), true);
  assert.equal(isTaskSnoozed({ status: "done", snoozedUntil: now + 1000 }, now), false);
  assert.equal(isTaskSnoozed({ status: "closed", snoozedUntil: now + 1000 }, now), false);
  assert.equal(isTaskSnoozeEnded({ status: "done", snoozedUntil: now - 1000 }, now), false);
});

test("isHiddenFromDefaultBoard keeps unconfirmed, closed, and actively snoozed items off the default Board", () => {
  const now = 1_000_000;
  // Unconfirmed items stay off default Board unless explicitly filtered.
  assert.equal(
    isHiddenFromDefaultBoard({ status: "unconfirmed" }, { nowMs: now }),
    true,
  );
  assert.equal(
    isHiddenFromDefaultBoard(
      { status: "unconfirmed" },
      { statusFilter: ["unconfirmed"], nowMs: now },
    ),
    false,
  );

  // Actively snoozed todo stays off default Board unless searched or has pending request.
  assert.equal(
    isHiddenFromDefaultBoard(
      { status: "todo", snoozedUntil: now + 60_000 },
      { nowMs: now },
    ),
    true,
  );
  assert.equal(
    isHiddenFromDefaultBoard(
      { status: "todo", snoozedUntil: now + 60_000 },
      { hasSearch: true, nowMs: now },
    ),
    false,
  );
  assert.equal(
    isHiddenFromDefaultBoard(
      { status: "todo", snoozedUntil: now + 60_000 },
      { hasPendingRequest: true, nowMs: now },
    ),
    false,
  );

  // Expired snooze returns to default Board immediately.
  assert.equal(
    isHiddenFromDefaultBoard(
      { status: "todo", snoozedUntil: now - 1 },
      { nowMs: now },
    ),
    false,
  );
  // Active running/queued tasks never hide on snooze.
  assert.equal(
    isHiddenFromDefaultBoard(
      { status: "running", snoozedUntil: now + 60_000 },
      { nowMs: now },
    ),
    false,
  );
});

test("resolveInboxReason hides actively snoozed items except pending requests, and resurfaces expired snoozes", () => {
  const now = 1_000_000;
  const noReq = new Set<string>();
  const reqs = new Set<string>(["run-1"]);

  // Active snooze suppresses unconfirmed / review / deadline / attention.
  assert.equal(
    resolveInboxReason(
      { status: "unconfirmed", snoozedUntil: now + 60_000 },
      noReq,
      now,
    ),
    undefined,
  );
  assert.equal(
    resolveInboxReason(
      { status: "review", snoozedUntil: now + 60_000 },
      noReq,
      now,
    ),
    undefined,
  );
  // Pending approval request ALWAYS breaks through active snooze.
  assert.equal(
    resolveInboxReason(
      {
        status: "running",
        snoozedUntil: now + 60_000,
        execution: { runId: "run-1" },
      },
      reqs,
      now,
    ),
    "request",
  );
  // Expired snooze surfaces an ordinary todo item back to Inbox with reason "snoozed".
  assert.equal(
    resolveInboxReason({ status: "todo", snoozedUntil: now }, noReq, now),
    "snoozed",
  );
  // Priority order: deadline still outranks snooze-ended; snooze-ended outranks review/unconfirmed.
  assert.equal(
    resolveInboxReason(
      {
        status: "unconfirmed",
        snoozedUntil: now - 10,
      },
      noReq,
      now,
    ),
    "snoozed",
  );
  assert.equal(
    resolveInboxReason(
      {
        status: "todo",
        snoozedUntil: now - 10,
        deadline: { attentionActive: true },
      },
      noReq,
      now,
    ),
    "deadline",
  );
});

test("computeRangeSelection supports forward, backward, uncheck ranges, and prunes stale IDs", () => {
  const ordered = ["a", "b", "c", "d", "e"];
  const selected = computeRangeSelection(ordered, new Set(["a", "stale"]), "a", "d", true);
  assert.deepEqual([...selected], ["a", "b", "c", "d"]);

  // Backward range uncheck from d to b.
  const reduced = computeRangeSelection(ordered, selected, "d", "b", false);
  assert.deepEqual([...reduced], ["a"]);

  // Missing anchor falls back to single item toggle.
  const single = computeRangeSelection(ordered, new Set(["a"]), "missing", "e", true);
  assert.deepEqual([...single], ["a", "e"]);
});
