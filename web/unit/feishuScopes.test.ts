import assert from "node:assert/strict";
import test from "node:test";
import type { FeishuBotSettings, FeishuBotView } from "../src/api/types.gen.ts";
import {
  effectiveFeishuMissingScopes,
  feishuBotScopeRequirements,
  feishuConsoleAuthUrl,
  feishuScopeApplyUrl,
  feishuScopeDialogRows,
  isFeishuScopeRequired,
} from "../src/features/plugins/feishuScopes.ts";

function makeSettings(
  overrides: Partial<FeishuBotSettings> = {},
): FeishuBotSettings {
  return {
    dmMode: "continuous",
    replyStyle: "card",
    reaction: "OnIt",
    reactionDone: "DONE",
    groupEnabled: false,
    groupSessionMode: "per_group",
    groupIdleResetHours: 0,
    groupMention: "thread_free",
    groupReplyTarget: "quote",
    dmAccess: "admin",
    dmWhitelist: [],
    groupAccess: "whitelist",
    replyMention: "requester",
    admins: [],
    defaultPrompt: "",
    chatOverrides: [],
    advanced: {
      reactionAck: true,
      senderTag: true,
      hideLocalAddresses: true,
      historyLimit: 20,
      trustSameOwnerBots: false,
      sessionMapping: "single_chat_topics",
      approvalMode: "lever",
      blockedUsers: [],
    },
    ...overrides,
  };
}

function makeBot(
  settings: FeishuBotSettings,
  missingScopes?: string[],
): FeishuBotView {
  return {
    id: "bot-1",
    appId: "cli_test",
    brand: "feishu",
    enabled: true,
    connection: "online",
    paired: true,
    missingScopes,
    settings,
  };
}

test("DM-only bot does not require group scopes", () => {
  const settings = makeSettings({
    groupEnabled: false,
    groupMention: "free",
  });
  const req = feishuBotScopeRequirements(settings);
  assert.deepEqual(req, {
    groupRead: false,
    groupMsg: false,
    cardKit: true,
    reactions: true,
  });
  assert.equal(isFeishuScopeRequired(settings, "im:message.group_msg"), false);
  assert.equal(isFeishuScopeRequired(settings, "im:chat:read"), false);
  assert.equal(
    isFeishuScopeRequired(settings, "im:message.group_at_msg:readonly"),
    false,
  );
  assert.equal(isFeishuScopeRequired(settings, "im:message:readonly"), true);
});

test("group at_only with historyLimit=0 does not require im:message.group_msg", () => {
  const settings = makeSettings({
    groupEnabled: true,
    groupAccess: "any",
    groupMention: "at_only",
    advanced: {
      ...makeSettings().advanced,
      historyLimit: 0,
    },
  });
  assert.equal(isFeishuScopeRequired(settings, "im:message.group_msg"), false);
  assert.equal(isFeishuScopeRequired(settings, "im:chat:read"), true);
  assert.equal(
    isFeishuScopeRequired(settings, "im:message.group_at_msg:readonly"),
    true,
  );
  assert.deepEqual(
    effectiveFeishuMissingScopes(
      makeBot(settings, ["im:message.group_msg", "im:message:readonly"]),
    ),
    ["im:message:readonly"],
  );
});

test("group mention-free triggers or positive historyLimit require im:message.group_msg", () => {
  for (const mention of ["thread_free", "yield", "free"] as const) {
    const settings = makeSettings({
      groupEnabled: true,
      groupAccess: "any",
      groupMention: mention,
      advanced: { ...makeSettings().advanced, historyLimit: 0 },
    });
    assert.equal(
      isFeishuScopeRequired(settings, "im:message.group_msg"),
      true,
      `expected ${mention} to require im:message.group_msg`,
    );
  }

  const withHistory = makeSettings({
    groupEnabled: true,
    groupAccess: "any",
    groupMention: "at_only",
    advanced: { ...makeSettings().advanced, historyLimit: 10 },
  });
  assert.equal(
    isFeishuScopeRequired(withHistory, "im:message.group_msg"),
    true,
  );
});

test("per-group overrides drive im:message.group_msg in both any and whitelist modes", () => {
  // Any-group with at_only + 0, but one enabled override turns on history -> required.
  const anyWithOverride = makeSettings({
    groupEnabled: true,
    groupAccess: "any",
    groupMention: "at_only",
    advanced: { ...makeSettings().advanced, historyLimit: 0 },
    chatOverrides: [
      { id: "r1", chatId: "oc_1", enabled: false, groupMention: "free" },
      { id: "r2", chatId: "oc_2", enabled: true, historyLimit: 10 },
    ],
  });
  assert.equal(
    isFeishuScopeRequired(anyWithOverride, "im:message.group_msg"),
    true,
  );

  // Disabled override does not trigger requirement.
  const anyDisabledOnly = makeSettings({
    groupEnabled: true,
    groupAccess: "any",
    groupMention: "at_only",
    advanced: { ...makeSettings().advanced, historyLimit: 0 },
    chatOverrides: [
      { id: "r1", chatId: "oc_1", enabled: false, groupMention: "free" },
    ],
  });
  assert.equal(
    isFeishuScopeRequired(anyDisabledOnly, "im:message.group_msg"),
    false,
  );

  // Whitelist where all enabled rules override both trigger and history -> not required.
  const whitelistAllAtOnly = makeSettings({
    groupEnabled: true,
    groupAccess: "whitelist",
    groupMention: "thread_free",
    advanced: { ...makeSettings().advanced, historyLimit: 20 },
    chatOverrides: [
      {
        id: "r1",
        chatId: "oc_1",
        enabled: true,
        groupMention: "at_only",
        historyLimit: 0,
      },
    ],
  });
  assert.equal(
    isFeishuScopeRequired(whitelistAllAtOnly, "im:message.group_msg"),
    false,
  );
});

test("text-only reply style and disabled reactions mark CardKit and reaction scopes not needed", () => {
  const textOnly = makeSettings({
    replyStyle: "text",
    reaction: "",
    reactionDone: "",
    advanced: { ...makeSettings().advanced, reactionAck: false },
  });
  assert.equal(isFeishuScopeRequired(textOnly, "cardkit:card:write"), false);
  assert.equal(
    isFeishuScopeRequired(textOnly, "im:message.reactions:write_only"),
    false,
  );
  assert.deepEqual(
    effectiveFeishuMissingScopes(makeBot(textOnly, ["cardkit:card:write"])),
    [],
  );

  // An enabled group rule overriding replyStyle to card restores CardKit requirement.
  const groupCardOverride = makeSettings({
    replyStyle: "text",
    groupEnabled: true,
    chatOverrides: [
      { id: "r1", chatId: "oc_1", enabled: true, replyStyle: "card" },
    ],
  });
  assert.equal(
    isFeishuScopeRequired(groupCardOverride, "cardkit:card:write"),
    true,
  );
});

test("scope dialog orders missing scopes first, then ready, then not needed, and never drops unknown missing scopes", () => {
  const settings = makeSettings({
    groupEnabled: true,
    groupAccess: "whitelist",
    groupMention: "thread_free",
    replyStyle: "text",
    chatOverrides: [{ id: "r1", chatId: "oc_1", enabled: true }],
  });
  const rows = feishuScopeDialogRows(
    makeBot(settings, [
      "im:message.group_msg",
      "im:resource",
      "im:chat.members:read",
      "cardkit:card:write", // not required under replyStyle=text -> filtered out
      "im:message.group_msg", // duplicate
    ]),
  );

  // Missing scopes appear at the top in stable order, including unexpected Feishu scopes.
  assert.deepEqual(
    rows.filter((r) => r.status === "missing"),
    [
      {
        key: "im:message.group_msg",
        descKey: "channels.bot.scope.groupMsg",
        status: "missing",
      },
      {
        key: "im:resource",
        descKey: undefined,
        status: "missing",
      },
      {
        key: "im:chat.members:read",
        descKey: "channels.bot.scope.chatMembers",
        status: "missing",
      },
    ],
  );

  // Missing rows precede ready rows, which precede not_needed rows.
  const firstReadyIdx = rows.findIndex((r) => r.status === "ready");
  const firstNotNeededIdx = rows.findIndex((r) => r.status === "not_needed");
  assert.equal(firstReadyIdx, 3);
  assert.ok(firstNotNeededIdx > firstReadyIdx);
  assert.deepEqual(
    rows.slice(firstNotNeededIdx).map((r) => r.key),
    ["cardkit:card:write"],
  );
});

test("feishuScopeApplyUrl builds official /page/scope-apply deep links for Feishu and Lark", () => {
  assert.equal(
    feishuScopeApplyUrl("feishu", "cli_aa771bf1", ["im:message.group_msg"]),
    "https://open.feishu.cn/page/scope-apply?clientID=cli_aa771bf1&scopes=im%3Amessage.group_msg",
  );
  assert.equal(
    feishuScopeApplyUrl("lark", "cli_lark123", [
      "im:message.group_msg",
      " cardkit:card:write ",
      "im:message.group_msg",
      "",
    ]),
    "https://open.larksuite.com/page/scope-apply?clientID=cli_lark123&scopes=im%3Amessage.group_msg%2Ccardkit%3Acard%3Awrite",
  );
  assert.equal(
    feishuScopeApplyUrl("feishu", "cli_aa771bf1", []),
    "https://open.feishu.cn/page/scope-apply?clientID=cli_aa771bf1",
  );
  assert.equal(
    feishuScopeApplyUrl("feishu", "  ", ["im:message.group_msg"]),
    "https://open.feishu.cn/app",
  );
  assert.equal(
    feishuConsoleAuthUrl("lark", "cli_lark123"),
    "https://open.larksuite.com/app/cli_lark123/auth",
  );
});
