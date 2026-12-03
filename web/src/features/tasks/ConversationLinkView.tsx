import { createContext, useContext } from "react";
import { MessageCircle, MessagesCircle } from "lucide-react";
import { useTranslation } from "react-i18next";
import { NodeViewWrapper, type NodeViewProps } from "@tiptap/react";
import type { Agent, Chat, Conversation } from "@/api/types.gen";
import { Button } from "@/components/ui/button";
import { displayChatTitle } from "@/features/chat/conversationTitle";
import {
  isConversationCleared,
  readLocalRecentSnapshot,
} from "./noteConversationLink";

export type ConversationLinkKind = "topic" | "chat";

export type ConversationLinkAttrs = {
  id: string;
  chatId: string;
  kind: ConversationLinkKind;
  label: string;
  agentId: string;
};

export type NoteConversationStatus = "running" | "attention";

export type NoteConversationsContextValue = {
  loaded: boolean;
  conversations: ReadonlyMap<string, Conversation>;
  chats: ReadonlyMap<string, Chat>;
  agents: ReadonlyMap<string, Agent>;
  statuses: ReadonlyMap<string, NoteConversationStatus>;
  canSplit?: boolean;
  onOpen: (attrs: ConversationLinkAttrs, mode?: "keep" | "other") => void;
};

export const NoteConversationsContext =
  createContext<NoteConversationsContextValue | null>(null);

export function ConversationLinkView({ node }: NodeViewProps) {
  const { t } = useTranslation();
  const ctx = useContext(NoteConversationsContext);
  const attrs: ConversationLinkAttrs = {
    id: String(node.attrs.id ?? ""),
    chatId: String(node.attrs.chatId ?? ""),
    kind: node.attrs.kind === "chat" ? "chat" : "topic",
    label: String(node.attrs.label ?? ""),
    agentId: String(node.attrs.agentId ?? ""),
  };

  const session = ctx?.conversations.get(attrs.id);
  const kind: ConversationLinkKind = session
    ? session.kind === "topic"
      ? "topic"
      : "chat"
    : attrs.kind;
  const chatId = session?.chatId || attrs.chatId;
  const chat = chatId ? ctx?.chats.get(chatId) : undefined;
  const agent = ctx?.agents.get(session?.agentId || attrs.agentId);
  const unavailable = Boolean(ctx?.loaded && (!session || !chat));
  const status = session && chat ? ctx?.statuses.get(attrs.id) : undefined;
  const cleared = session
    ? isConversationCleared(session, {
        local: readLocalRecentSnapshot(),
        active: Boolean(status),
      })
    : false;
  const fallbackLabel =
    attrs.label || t(kind === "topic" ? "chat.topic" : "workspace.chat");
  const displayTitle = session
    ? kind === "topic"
      ? session.title || fallbackLabel
      : (chat && displayChatTitle(chat, t)) || fallbackLabel
    : fallbackLabel;

  const meta = unavailable
    ? t("tasks.conversationUnavailable")
    : [
        t(kind === "topic" ? "chat.topic" : "workspace.chat"),
        kind === "topic" && chat ? displayChatTitle(chat, t) : "",
        agent?.name,
        cleared ? t("tasks.conversationCleared") : "",
      ]
        .filter(Boolean)
        .join(" · ");
  const tooltip = meta ? `${displayTitle}\n${meta}` : displayTitle;
  const Icon = kind === "topic" ? MessagesCircle : MessageCircle;
  const resolvedAttrs: ConversationLinkAttrs = {
    id: attrs.id,
    chatId,
    kind,
    label: displayTitle,
    agentId: session?.agentId || attrs.agentId,
  };

  const inner = (
    <>
      <Icon className="task-conversation-link-icon" aria-hidden="true" />
      <span className="task-conversation-link-name">{displayTitle}</span>
      {status && (
        <span
          className="task-conversation-link-dot"
          data-status={status}
          aria-hidden="true"
        />
      )}
    </>
  );

  return (
    <NodeViewWrapper
      as="span"
      contentEditable={false}
      data-conversation-link={attrs.id}
      data-conversation-chat={chatId || undefined}
      data-conversation-kind={kind}
      data-conversation-agent={resolvedAttrs.agentId || undefined}
      data-conversation-label={displayTitle}
    >
      {ctx ? (
        <Button
          type="button"
          variant="ghost"
          size="xs"
          className="task-conversation-link"
          data-unavailable={unavailable || undefined}
          data-cleared={cleared || undefined}
          aria-label={displayTitle}
          title={tooltip}
          onMouseDown={(event) => event.preventDefault()}
          onClick={(event) => {
            event.stopPropagation();
            const openOther =
              ctx.canSplit && (event.metaKey || event.ctrlKey || event.altKey);
            ctx.onOpen(resolvedAttrs, openOther ? "other" : undefined);
          }}
        >
          {inner}
        </Button>
      ) : (
        <button
          type="button"
          className="task-conversation-link"
          aria-label={displayTitle}
          title={displayTitle}
          onMouseDown={(event) => event.preventDefault()}
        >
          {inner}
        </button>
      )}
    </NodeViewWrapper>
  );
}
