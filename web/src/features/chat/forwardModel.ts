import type { Chat, MessageQuote, SendInput } from "../../api/types.gen.ts";
import { preferredAgentChat } from "../../components/workbench/chatHistoryModel.ts";

export type ForwardDestinationMode = "topic" | "newChat";

export type ForwardTargetChat = Pick<
  Chat,
  | "id"
  | "agentId"
  | "title"
  | "titleIsCustom"
  | "source"
  | "channel"
  | "delegationGroup"
  | "delegationSender"
>;

/**
 * Filter an Agent's Chats to those that accept direct desktop messages.
 * External IM channel Chats (e.g. Feishu) reject desktop sends and are omitted.
 */
export function eligibleForwardChats<T extends Pick<Chat, "agentId" | "channel">>(
  chats: readonly T[],
  agentId: string,
): T[] {
  if (!agentId) return [];
  return chats.filter((chat) => chat.agentId === agentId && !chat.channel);
}

/**
 * Resolve which Chat a forwarded Topic should land in for the chosen Agent:
 * 1. An explicit selection that is still valid for this Agent.
 * 2. The source Chat itself when forwarding to the same Agent (handy for spinning
 *    a message off into a dedicated Topic in the current Chat).
 * 3. The Agent's preferred normal user Chat (or first eligible Chat).
 */
export function resolveForwardChatId<
  T extends Pick<Chat, "id" | "agentId" | "source" | "channel">,
>(
  chats: readonly T[],
  agentId: string,
  selectedChatId?: string,
  sourceChatId?: string,
): string {
  const owned = eligibleForwardChats(chats, agentId);
  if (!owned.length) return "";
  if (selectedChatId && owned.some((chat) => chat.id === selectedChatId)) {
    return selectedChatId;
  }
  if (sourceChatId && owned.some((chat) => chat.id === sourceChatId)) {
    return sourceChatId;
  }
  return preferredAgentChat(owned, agentId)?.id ?? "";
}

export function buildForwardSendInput({
  commandId,
  agentId,
  mode,
  chatId,
  text,
  quote,
}: {
  commandId: string;
  agentId: string;
  mode: ForwardDestinationMode;
  chatId?: string;
  text: string;
  quote: MessageQuote;
}): SendInput {
  const trimmed = text.trim();
  if (mode === "topic" && chatId) {
    return {
      commandId,
      chatId,
      operation: "topic",
      text: trimmed,
      quote,
    };
  }
  return {
    commandId,
    chatId: "",
    agentId,
    operation: mode === "topic" ? "topic" : "main",
    text: trimmed,
    quote,
  };
}
