import assert from "node:assert/strict";
import test from "node:test";
import {
  recentAgentSelection,
  selectionForAgentProvider,
  type RuntimePreferences,
} from "../src/features/runtime/runtimePreferences.ts";
import {
  hasDispatchNotePreset,
  resolveTaskDispatchAgent,
  toggleDispatchNotePreset,
} from "../src/features/tasks/taskDispatchDefaults.ts";

const profile = { provider: "codex", model: "gpt-5.3-codex" };

test("recentAgentSelection returns undefined when no manual recent provider exists", () => {
  assert.equal(recentAgentSelection(profile, undefined), undefined);
  assert.equal(recentAgentSelection(profile, { models: {} }), undefined);
});

test("recentAgentSelection returns the Agent's recent model without inheriting permission", () => {
  const preferences: RuntimePreferences = {
    provider: "claude",
    models: {
      claude: { model: "claude-opus-4-6", effort: "high", fast: true },
      codex: { model: "gpt-5.4", effort: "medium", fast: false },
    },
    permissions: {
      claude: "full_access",
      codex: "full_access",
    },
  };
  const recent = recentAgentSelection(profile, preferences);
  assert.deepEqual(recent, {
    provider: "claude",
    model: "claude-opus-4-6",
    effort: "high",
    fast: true,
    speed: "fast",
  });
  assert.equal("permission" in (recent ?? {}), false);

  const ultraPrefs: RuntimePreferences = {
    provider: "codex",
    models: {
      codex: {
        model: "gpt-6.2-sol",
        effort: "high",
        fast: false,
        speed: "ultrafast",
      },
    },
  };
  assert.deepEqual(recentAgentSelection(profile, ultraPrefs), {
    provider: "codex",
    model: "gpt-6.2-sol",
    effort: "high",
    fast: false,
    speed: "ultrafast",
  });
});

test("selectionForAgentProvider prefers in-picker previous choice, then remembered, then profile fallback", () => {
  const preferences: RuntimePreferences = {
    provider: "codex",
    models: {
      codex: { model: "gpt-5.4", effort: "high", fast: false },
    },
  };

  // Remembers per-provider choice when no previous in-picker choice exists.
  assert.deepEqual(selectionForAgentProvider(profile, "codex", preferences), {
    provider: "codex",
    model: "gpt-5.4",
    effort: "high",
    fast: false,
  });

  // Falls back to empty model when switching to a provider without remembered or profile defaults.
  assert.deepEqual(selectionForAgentProvider(profile, "claude", preferences), {
    provider: "claude",
    model: "",
    effort: "",
    fast: false,
  });

  // Falls back to profile model when switching back to profile provider without remembered model.
  assert.deepEqual(selectionForAgentProvider(profile, "codex", { models: {} }), {
    provider: "codex",
    model: "gpt-5.3-codex",
    effort: "",
    fast: false,
  });

  // Preserves previous choice made during the same picker session while stripping permission.
  assert.deepEqual(
    selectionForAgentProvider(profile, "claude", preferences, {
      provider: "claude",
      model: "claude-sonnet-4-6",
      effort: "medium",
      fast: false,
      permission: "full_access",
    }),
    {
      provider: "claude",
      model: "claude-sonnet-4-6",
      effort: "medium",
      fast: false,
    },
  );
});

test("resolveTaskDispatchAgent follows override > assigned > source default > note default > recent > only", () => {
  const agents = [{ id: "a" }, { id: "b" }, { id: "c" }];

  assert.deepEqual(
    resolveTaskDispatchAgent(agents, {
      overrideAgentId: "c",
      taskAgentId: "a",
      sourceDefaultAgentId: "b",
      recentGlobalAgentId: "b",
    }),
    { agent: { id: "c" }, reason: "manual" },
  );

  // Explicit task owner that is archived/unavailable stays unselected instead of falling back silently.
  assert.deepEqual(
    resolveTaskDispatchAgent(agents, {
      taskAgentId: "archived",
      sourceDefaultAgentId: "b",
      recentGlobalAgentId: "a",
    }),
    {},
  );

  assert.deepEqual(
    resolveTaskDispatchAgent(agents, {
      sourceDefaultAgentId: "b",
      noteHandoverAgentId: "a",
      recentSourceAgentId: "c",
      recentGlobalAgentId: "a",
    }),
    { agent: { id: "b" }, reason: "sourceDefault" },
  );

  // Archived source default falls through to recent source then recent global.
  assert.deepEqual(
    resolveTaskDispatchAgent(agents, {
      sourceDefaultAgentId: "archived",
      recentSourceAgentId: "c",
      recentGlobalAgentId: "a",
    }),
    { agent: { id: "c" }, reason: "recent" },
  );

  assert.deepEqual(
    resolveTaskDispatchAgent(agents, {
      sourceDefaultAgentId: "archived",
      recentSourceAgentId: "missing",
      recentGlobalAgentId: "a",
    }),
    { agent: { id: "a" }, reason: "recent" },
  );

  assert.deepEqual(resolveTaskDispatchAgent([{ id: "only" }], {}), {
    agent: { id: "only" },
    reason: "only",
  });
  assert.deepEqual(resolveTaskDispatchAgent(agents, {}), {});
});

test("toggleDispatchNotePreset appends and removes standalone preset lines", () => {
  assert.equal(toggleDispatchNotePreset("", "只出方案"), "只出方案");
  assert.equal(hasDispatchNotePreset("只出方案", "只出方案"), true);
  assert.equal(
    toggleDispatchNotePreset("只出方案", "先排查原因"),
    "只出方案\n先排查原因",
  );
  assert.equal(
    toggleDispatchNotePreset("只出方案\n先排查原因", "只出方案"),
    "先排查原因",
  );
  assert.equal(
    hasDispatchNotePreset("不要只出方案，直接修", "只出方案"),
    false,
  );
});
