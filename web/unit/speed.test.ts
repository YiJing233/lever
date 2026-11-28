import assert from "node:assert/strict";
import test from "node:test";
import type { ModelInfo, Selection } from "../src/api/types.gen.ts";
import {
  modelSpeeds,
  resolveModelSpeed,
  selectionSpeed,
  withSpeed,
} from "../src/features/runtime/speed.ts";

function model(overrides: Partial<ModelInfo>): ModelInfo {
  return {
    id: "model",
    name: "Model",
    default: false,
    efforts: [],
    defaultEffort: "",
    fast: false,
    ...overrides,
  };
}

test("selectionSpeed normalizes speed and legacy fast flag", () => {
  assert.equal(selectionSpeed({ fast: false }), "");
  assert.equal(selectionSpeed({ fast: true }), "fast");
  assert.equal(selectionSpeed({ fast: false, speed: "fast" }), "fast");
  assert.equal(selectionSpeed({ fast: false, speed: "ultrafast" }), "ultrafast");
  assert.equal(selectionSpeed({ fast: true, speed: "standard" }), "");
});

test("withSpeed synchronizes fast and omits speed when standard", () => {
  const base: Selection = {
    provider: "codex",
    model: "gpt-6.2-sol",
    effort: "high",
    fast: false,
  };
  assert.deepEqual(withSpeed(base, "fast"), {
    provider: "codex",
    model: "gpt-6.2-sol",
    effort: "high",
    fast: true,
    speed: "fast",
  });
  assert.deepEqual(withSpeed(base, "ultrafast"), {
    provider: "codex",
    model: "gpt-6.2-sol",
    effort: "high",
    fast: false,
    speed: "ultrafast",
  });
  const reset = withSpeed(withSpeed(base, "ultrafast"), "");
  assert.deepEqual(reset, base);
  assert.equal("speed" in reset, false);
});

test("modelSpeeds reflects provider/subscription capabilities and legacy fast fallback", () => {
  assert.deepEqual(modelSpeeds(undefined), []);
  assert.deepEqual(modelSpeeds(model({})), []);
  assert.deepEqual(modelSpeeds(model({ fast: true })), ["fast"]);
  assert.deepEqual(
    modelSpeeds(model({ fast: true, speeds: ["fast", "ultrafast"] })),
    ["fast", "ultrafast"],
  );
  assert.deepEqual(
    modelSpeeds(model({ fast: false, speeds: ["ultrafast"] })),
    ["ultrafast"],
  );
  assert.deepEqual(
    modelSpeeds(
      model({
        fast: true,
        speeds: ["fast", "ultrafast"],
        requiresVersion: "0.999.0",
      }),
    ),
    [],
  );
});

test("resolveModelSpeed clears unsupported speed tiers when switching models", () => {
  const sol = model({ id: "gpt-6.2-sol", fast: true, speeds: ["fast", "ultrafast"] });
  const astra = model({ id: "gpt-6-astra", fast: true, speeds: ["fast"] });
  const standardOnly = model({ id: "claude-sonnet-5-5", fast: false });

  assert.equal(resolveModelSpeed({ fast: false, speed: "ultrafast" }, sol), "ultrafast");
  assert.equal(resolveModelSpeed({ fast: false, speed: "ultrafast" }, astra), "");
  assert.equal(resolveModelSpeed({ fast: true, speed: "fast" }, astra), "fast");
  assert.equal(resolveModelSpeed({ fast: true, speed: "fast" }, standardOnly), "");
});
