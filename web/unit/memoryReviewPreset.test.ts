import assert from "node:assert/strict";
import test from "node:test";
import type { Automation } from "../src/api/types.gen.ts";
import {
  buildMemoryReviewAutomation,
  buildMemoryReviewPrompt,
  findAgentMemoryReviewAutomation,
  memoryReviewModeFields,
  nextPromptForMemoryReviewSwitch,
  presetModeFromAutomation,
} from "../src/features/agents/memoryReviewPreset.ts";

test("builds a weekly review-only preset by default", () => {
  const plan = buildMemoryReviewAutomation("ag-1", "Coder", "review", true);
  assert.equal(plan.trigger.kind, "schedule");
  assert.deepEqual(plan.trigger.schedule?.weekdays, [0]);
  assert.equal(plan.trigger.schedule?.time, "20:00");
  assert.deepEqual(plan.destination, { mode: "topic", agentId: "ag-1" });
  assert.equal(plan.memoryReview, "review");
  assert.equal(plan.notifyPolicy, "actionable");
  assert.equal(plan.deliveryMode, "propose");
  assert.equal(plan.quiet, false);
  assert.equal(plan.workItem, false);
  assert.match(plan.prompt, /lever memory utterances/);
  assert.match(plan.prompt, /lever context read/);
  assert.match(plan.prompt, /lever memory suggest/);
});

test("maps review, auto, and silent modes accurately", () => {
  assert.deepEqual(memoryReviewModeFields("auto"), {
    memoryReview: "auto",
    notifyPolicy: "actionable",
    deliveryMode: "curate",
    quiet: false,
  });
  assert.deepEqual(memoryReviewModeFields("silent"), {
    memoryReview: "auto",
    notifyPolicy: "silent",
    deliveryMode: "curate",
    quiet: true,
  });
  assert.equal(
    presetModeFromAutomation({
      memoryReview: "auto",
      notifyPolicy: "silent",
      quiet: true,
    }),
    "silent",
  );
  assert.equal(
    presetModeFromAutomation({
      memoryReview: "auto",
      notifyPolicy: "actionable",
      quiet: false,
    }),
    "auto",
  );
  assert.equal(
    presetModeFromAutomation({
      memoryReview: "review",
      notifyPolicy: "actionable",
      quiet: false,
    }),
    "review",
  );
});

test("updates stock prompts on write-mode switch without overwriting custom prompts", () => {
  const stockReview = buildMemoryReviewPrompt("review", true);
  assert.equal(
    nextPromptForMemoryReviewSwitch(stockReview, "review", "auto", true),
    buildMemoryReviewPrompt("auto", true),
  );

  const custom = "My customized memory review prompt";
  assert.equal(
    nextPromptForMemoryReviewSwitch(custom, "review", "auto", false),
    custom,
  );
});

test("finds a memory review automation matching single destination or targets", () => {
  const base: Automation = {
    id: "a-1",
    name: "Review",
    prompt: "p",
    trigger: { kind: "schedule" },
    destination: { mode: "topic", agentId: "ag-1" },
    memoryReview: "review",
    enabled: true,
    pendingEvents: 0,
  };
  const multi: Automation = {
    ...base,
    id: "a-2",
    destination: { mode: "topic", agentId: "ag-x" },
    targets: [{ id: "t1", agentId: "ag-2", enabled: true }],
  };
  const nonReview: Automation = { ...base, id: "a-3", memoryReview: "" };
  assert.equal(
    findAgentMemoryReviewAutomation([nonReview, base], "ag-1")?.id,
    "a-1",
  );
  assert.equal(findAgentMemoryReviewAutomation([multi], "ag-2")?.id, "a-2");
  assert.equal(
    findAgentMemoryReviewAutomation([nonReview], "ag-1"),
    undefined,
  );
});
