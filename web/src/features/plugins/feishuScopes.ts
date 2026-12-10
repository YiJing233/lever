import type { FeishuBotSettings, FeishuBotView } from "../../api/types.gen.ts";

export function feishuBotEffectiveReaction(settings: FeishuBotSettings) {
  const reaction =
    settings.reaction !== undefined
      ? settings.reaction.trim()
      : settings.advanced?.reactionAck
        ? "OnIt"
        : "";
  const reactionDone =
    settings.reactionDone !== undefined
      ? settings.reactionDone.trim()
      : settings.reaction === undefined && settings.advanced?.reactionAck
        ? "DONE"
        : "";
  return { reaction, reactionDone };
}

export interface FeishuBotScopeRequirements {
  groupRead: boolean; // im:chat:read, im:message.group_at_msg:readonly
  groupMsg: boolean; // im:message.group_msg (non-@ triggers or group history > 0)
  cardKit: boolean; // cardkit:card:write (Card 2.0 streaming)
  reactions: boolean; // im:message.reactions:write_only
}

export function feishuBotScopeRequirements(
  settings: FeishuBotSettings,
): FeishuBotScopeRequirements {
  const groupEnabled = Boolean(settings.groupEnabled);
  const replyStyle = settings.replyStyle || "card";
  const groupMention = settings.groupMention || "thread_free";
  const groupAccess = settings.groupAccess || "whitelist";
  const historyLimit = settings.advanced?.historyLimit ?? 0;
  const { reaction } = feishuBotEffectiveReaction(settings);

  const req: FeishuBotScopeRequirements = {
    groupRead: groupEnabled,
    groupMsg: false,
    cardKit: replyStyle !== "text",
    reactions: reaction !== "",
  };

  if (groupEnabled) {
    let hasEnabledOverride = false;
    for (const rule of settings.chatOverrides ?? []) {
      if (!rule.enabled) continue;
      hasEnabledOverride = true;
      const mention = rule.groupMention || groupMention;
      const history =
        rule.historyLimit !== undefined ? rule.historyLimit : historyLimit;
      if (mention !== "at_only" || history > 0) {
        req.groupMsg = true;
      }
      if (rule.replyStyle === "card") {
        req.cardKit = true;
      }
    }
    if (groupAccess === "any" || !hasEnabledOverride) {
      if (groupMention !== "at_only" || historyLimit > 0) {
        req.groupMsg = true;
      }
    }
  }

  return req;
}

export function isFeishuScopeRequired(
  settings: FeishuBotSettings,
  scope: string,
): boolean {
  const req = feishuBotScopeRequirements(settings);
  switch (scope) {
    case "im:message.group_msg":
      return req.groupMsg;
    case "im:chat:read":
    case "im:message.group_at_msg:readonly":
      return req.groupRead;
    case "cardkit:card:write":
      return req.cardKit;
    case "im:message.reactions:write_only":
      return req.reactions;
    default:
      return true;
  }
}

export function effectiveFeishuMissingScopes(bot: FeishuBotView): string[] {
  return (bot.missingScopes ?? []).filter((scope) =>
    isFeishuScopeRequired(bot.settings, scope),
  );
}

export interface FeishuScopeCatalogItem {
  key: string;
  descKey: string;
}

export const FEISHU_SCOPE_ITEMS: readonly FeishuScopeCatalogItem[] = [
  { key: "im:message:send_as_bot", descKey: "channels.bot.scope.sendAsBot" },
  { key: "cardkit:card:write", descKey: "channels.bot.scope.cardkitWrite" },
  { key: "im:message:readonly", descKey: "channels.bot.scope.msgRead" },
  { key: "im:message.p2p_msg:readonly", descKey: "channels.bot.scope.p2p" },
  {
    key: "im:message.group_at_msg:readonly",
    descKey: "channels.bot.scope.groupAt",
  },
  { key: "im:message.group_msg", descKey: "channels.bot.scope.groupMsg" },
  { key: "im:chat:read", descKey: "channels.bot.scope.chatRead" },
  {
    key: "im:message.reactions:write_only",
    descKey: "channels.bot.scope.reactions",
  },
];

export const FEISHU_CONTACT_SCOPE_ITEMS: readonly FeishuScopeCatalogItem[] = [
  {
    key: "contact:user.base:readonly",
    descKey: "channels.bot.scope.contactUserBase",
  },
  {
    key: "contact:contact.base:readonly",
    descKey: "channels.bot.scope.contactBase",
  },
  {
    key: "contact:user.id:readonly",
    descKey: "channels.bot.scope.contactUserId",
  },
  {
    key: "im:chat.members:read",
    descKey: "channels.bot.scope.chatMembers",
  },
];

export type FeishuScopeRowStatus = "missing" | "ready" | "not_needed";

export interface FeishuScopeDialogRow {
  key: string;
  descKey?: string;
  status: FeishuScopeRowStatus;
}

export function feishuScopeDialogRows(
  bot: FeishuBotView,
): FeishuScopeDialogRow[] {
  const missingList = effectiveFeishuMissingScopes(bot);
  const missing = new Set(missingList);
  const contactDescByKey = new Map(
    FEISHU_CONTACT_SCOPE_ITEMS.map((item) => [item.key, item.descKey]),
  );
  const seenKeys = new Set<string>();
  const missingRows: FeishuScopeDialogRow[] = [];
  const readyRows: FeishuScopeDialogRow[] = [];
  const notNeededRows: FeishuScopeDialogRow[] = [];

  for (const item of FEISHU_SCOPE_ITEMS) {
    seenKeys.add(item.key);
    const required = isFeishuScopeRequired(bot.settings, item.key);
    if (!required) {
      notNeededRows.push({
        key: item.key,
        descKey: item.descKey,
        status: "not_needed",
      });
    } else if (missing.has(item.key)) {
      missingRows.push({
        key: item.key,
        descKey: item.descKey,
        status: "missing",
      });
    } else {
      readyRows.push({
        key: item.key,
        descKey: item.descKey,
        status: "ready",
      });
    }
  }

  for (const scope of missingList) {
    if (seenKeys.has(scope)) continue;
    seenKeys.add(scope);
    missingRows.push({
      key: scope,
      descKey: contactDescByKey.get(scope),
      status: "missing",
    });
  }

  return [...missingRows, ...readyRows, ...notNeededRows];
}

export function feishuOpenBaseUrl(brand?: string): string {
  return brand === "lark"
    ? "https://open.larksuite.com"
    : "https://open.feishu.cn";
}

export function feishuConsoleAuthUrl(brand?: string, appId?: string): string {
  const base = feishuOpenBaseUrl(brand);
  const id = appId?.trim();
  if (!id) return `${base}/app`;
  return `${base}/app/${encodeURIComponent(id)}/auth`;
}

export function feishuScopeApplyUrl(
  brand: string | undefined,
  appId: string | undefined,
  scopes: readonly string[],
): string {
  const base = feishuOpenBaseUrl(brand);
  const id = appId?.trim();
  if (!id) return `${base}/app`;
  const uniqueScopes: string[] = [];
  const seen = new Set<string>();
  for (const raw of scopes) {
    const scope = raw.trim();
    if (!scope || seen.has(scope)) continue;
    seen.add(scope);
    uniqueScopes.push(scope);
  }
  const params = new URLSearchParams({ clientID: id });
  if (uniqueScopes.length > 0) {
    params.set("scopes", uniqueScopes.join(","));
  }
  return `${base}/page/scope-apply?${params.toString()}`;
}
