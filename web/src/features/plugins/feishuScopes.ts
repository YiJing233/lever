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
