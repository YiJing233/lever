import assert from "node:assert/strict";
import test from "node:test";
import type { Event, Run } from "../src/api/types.gen.ts";
import { applyRunProgress, progressHistory } from "../src/api/runProgress.ts";

test("transient text only extends a matching running item", () => {
  const run = {
    id: "run",
    status: "running",
    items: [{ id: "answer", kind: "text", text: "一🌱", status: "running" }],
  } as Run;
  const event: Event = {
    type: "run-progress",
    sequence: 0,
    runId: "run",
    progress: { id: "answer", kind: "text", base: "一", append: "🌱二" },
  };
  const extended = applyRunProgress(run, event);
  assert.equal(extended.items[0].text, "一🌱二");
  assert.equal(run.items[0].text, "一🌱");
  assert.equal(applyRunProgress(extended, event), extended);
  for (const current of [
    { ...run, status: "completed" },
    { ...run, id: "other" },
    { ...run, items: [] },
    ...[
      { status: "completed" },
      { text: "rewritten" },
      { kind: "reasoning" },
    ].map((patch) => ({ ...run, items: [{ ...run.items[0], ...patch }] })),
  ]) {
    assert.equal(applyRunProgress(current, event), current);
  }
  const history = { pages: [{ runs: [run] }], pageParams: [0] };
  assert.equal(
    progressHistory(history, event)?.pages[0].runs[0].items[0].text,
    "一🌱二",
  );
  assert.equal(
    progressHistory(history, { ...event, runId: "missing" }),
    undefined,
  );
});
