import assert from "node:assert/strict";
import test from "node:test";
import {
  normalizeTerminalId,
  terminalLeaves,
} from "../src/features/terminal/terminalId.ts";

test("normalizeTerminalId preserves bare UUID and unwraps legacy workspace tab prefixes", () => {
  const uuid = "11111111-2222-3333-4444-555555555555";
  assert.equal(normalizeTerminalId(uuid), uuid);
  assert.equal(normalizeTerminalId(`terminal:${uuid}`), uuid);
  assert.equal(normalizeTerminalId(`terminal:sess-abc:${uuid}`), uuid);
  assert.equal(normalizeTerminalId("custom-shell-1"), "custom-shell-1");
});

test("terminalLeaves flattens split layouts in order", () => {
  const leaves = terminalLeaves({
    direction: "right",
    first: { id: "a", started: true },
    second: {
      direction: "down",
      first: { id: "b" },
      second: { id: "c", started: true },
    },
  });
  assert.deepEqual(leaves, [
    { id: "a", started: true },
    { id: "b" },
    { id: "c", started: true },
  ]);
});
