import assert from "node:assert/strict";
import test from "node:test";
import type { Catalog } from "../src/api/types.gen.ts";
import {
  AGENT_PERMISSION_POLICIES,
  resolveAgentPermissionForCatalog,
} from "../src/features/runtime/permissionPolicy.ts";

test("Profile offers inheritance and three explicit policies", () => {
  assert.deepEqual(AGENT_PERMISSION_POLICIES, ["", "ask", "auto", "full_access"]);
});

test("permission previews use the target runtime's declared native modes", () => {
  const catalog = {
    defaultPermission: "default-native",
    policyPermissions: { ask: "manual-42", full_access: "turbo" },
  } as Catalog;
  assert.equal(resolveAgentPermissionForCatalog("", catalog), "default-native");
  assert.equal(resolveAgentPermissionForCatalog("ask", catalog), "manual-42");
  assert.equal(resolveAgentPermissionForCatalog("full_access", catalog), "turbo");
  assert.equal(resolveAgentPermissionForCatalog("auto", catalog), "");
  assert.equal(resolveAgentPermissionForCatalog("ask", undefined), "");
});
