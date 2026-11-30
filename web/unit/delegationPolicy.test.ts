import assert from "node:assert/strict";
import test from "node:test";
import {
  allowsRemoteDelegation,
  canAcceptDelegations,
  defaultDelegationSettings,
  effectiveDelegationChatMode,
  effectiveDelegationPolicy,
  effectiveDelegationVisibility,
  effectiveDelegationWaitMode,
  effectiveGlobalDelegationWaitMode,
  effectiveMaxDelegationDepth,
} from "../src/features/agents/delegationPolicyModel.ts";

test("effectiveDelegationPolicy defaults new/unconfigured agents to none unless global default is all", () => {
  assert.equal(
    effectiveDelegationPolicy({ delegations: [] }, defaultDelegationSettings),
    "none",
  );
  assert.equal(
    effectiveDelegationPolicy({ delegations: [] }, { defaultPolicy: "all" }),
    "all",
  );
  assert.equal(
    effectiveDelegationPolicy(
      { delegationPolicy: "none", delegations: [] },
      { defaultPolicy: "all" },
    ),
    "none",
  );
});

test("effectiveDelegationPolicy preserves legacy explicit delegations as selected", () => {
  assert.equal(
    effectiveDelegationPolicy(
      { delegations: [{ agentId: "a1", confirm: false }] },
      { defaultPolicy: "all" },
    ),
    "selected",
  );
  assert.equal(
    effectiveDelegationPolicy(
      {
        delegationPolicy: "all",
        delegations: [{ agentId: "a1", confirm: true }],
      },
      defaultDelegationSettings,
    ),
    "all",
  );
});

test("canAcceptDelegations and allowsRemoteDelegation default to true and honor explicit false", () => {
  assert.equal(canAcceptDelegations({}), true);
  assert.equal(canAcceptDelegations({ acceptDelegations: true }), true);
  assert.equal(canAcceptDelegations({ acceptDelegations: false }), false);
  assert.equal(allowsRemoteDelegation({}), true);
  assert.equal(allowsRemoteDelegation({ allowRemoteDelegation: false }), false);
});

test("effectiveMaxDelegationDepth defaults to 1, inherits global 2, and honors per-agent override", () => {
  assert.equal(effectiveMaxDelegationDepth({}, defaultDelegationSettings), 1);
  assert.equal(
    effectiveMaxDelegationDepth({}, { maxDepth: 2 }),
    2,
  );
  assert.equal(
    effectiveMaxDelegationDepth({ maxDelegationDepth: 1 }, { maxDepth: 2 }),
    1,
  );
  assert.equal(
    effectiveMaxDelegationDepth({ maxDelegationDepth: 2 }, { maxDepth: 1 }),
    2,
  );
});

test("effectiveDelegationVisibility and effectiveDelegationChatMode default to silent and single", () => {
  assert.equal(effectiveDelegationVisibility(undefined), "silent");
  assert.equal(effectiveDelegationVisibility({}), "silent");
  assert.equal(
    effectiveDelegationVisibility(defaultDelegationSettings),
    "silent",
  );
  assert.equal(
    effectiveDelegationVisibility({ visibility: "running" }),
    "running",
  );
  assert.equal(
    effectiveDelegationVisibility({ visibility: "always" }),
    "always",
  );

  assert.equal(effectiveDelegationChatMode(undefined), "single");
  assert.equal(effectiveDelegationChatMode({}), "single");
  assert.equal(
    effectiveDelegationChatMode(defaultDelegationSettings),
    "single",
  );
  assert.equal(
    effectiveDelegationChatMode({ chatMode: "bySender" }),
    "bySender",
  );
  assert.equal(effectiveDelegationChatMode({ chatMode: "newChat" }), "newChat");
});

test("effectiveDelegationWaitMode defaults to async, inherits global auto, and honors per-agent override", () => {
  assert.equal(effectiveGlobalDelegationWaitMode(undefined), "async");
  assert.equal(
    effectiveGlobalDelegationWaitMode(defaultDelegationSettings),
    "async",
  );
  assert.equal(effectiveGlobalDelegationWaitMode({ waitMode: "auto" }), "auto");

  assert.equal(effectiveDelegationWaitMode({}, defaultDelegationSettings), "async");
  assert.equal(effectiveDelegationWaitMode({}, { waitMode: "auto" }), "auto");
  assert.equal(
    effectiveDelegationWaitMode(
      { delegationWaitMode: "auto" },
      defaultDelegationSettings,
    ),
    "auto",
  );
  assert.equal(
    effectiveDelegationWaitMode(
      { delegationWaitMode: "async" },
      { waitMode: "auto" },
    ),
    "async",
  );
});
