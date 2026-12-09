import { useMemo, useRef, useState } from "react";
import { useTranslation } from "react-i18next";
import { useMutation } from "@tanstack/react-query";
import { Forward, LoaderCircle } from "lucide-react";
import { api, queryClient } from "@/api/client";
import type { MessageQuote, Overview, Run, SendInput } from "@/api/types.gen";
import { ErrorNotice } from "@/components/common";
import { Button } from "@/components/ui/button";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import { Field, FieldDescription, FieldLabel } from "@/components/ui/field";
import { SearchableSelect } from "@/components/ui/searchable-select";
import { Textarea } from "@/components/ui/textarea";
import { ToggleGroup, ToggleGroupItem } from "@/components/ui/toggle-group";
import { TaskAgentSelect } from "@/features/tasks/TaskAgentSelect";
import { displayChatTitle } from "./conversationTitle";
import {
  buildForwardSendInput,
  eligibleForwardChats,
  resolveForwardChatId,
  type ForwardDestinationMode,
} from "./forwardModel";
import { QuotedMessage } from "./QuotedMessage";

export type ForwardMessageResult = {
  run: Run;
  agentId: string;
  agentName: string;
  mode: ForwardDestinationMode;
  createdNewChat: boolean;
  chatTitle?: string;
};

export function ForwardMessageDialog({
  message,
  sourceChatId,
  overview,
  onClose,
  onForwarded,
}: {
  message: MessageQuote;
  sourceChatId?: string;
  overview: Pick<Overview, "agents" | "chats"> & {
    runs: readonly Pick<Run, "id" | "chatId">[];
  };
  onClose: () => void;
  onForwarded: (result: ForwardMessageResult) => void;
}) {
  const { t } = useTranslation();
  const [agentId, setAgentId] = useState("");
  const [mode, setMode] = useState<ForwardDestinationMode>("topic");
  const [chatId, setChatId] = useState("");
  const [note, setNote] = useState("");
  const submission = useRef<{
    input: SendInput;
    createdNewChat: boolean;
    chatTitle?: string;
  }>(undefined);
  const clearPendingSubmission = () => {
    submission.current = undefined;
  };

  const agents = useMemo(
    () => overview.agents.filter((agent) => !agent.archived),
    [overview.agents],
  );
  const selectedAgent = agents.find((agent) => agent.id === agentId);
  const resolvedSourceChatId =
    sourceChatId ||
    overview.runs.find((run) => run.id === message.runId)?.chatId;

  const ownedChats = useMemo(
    () => (selectedAgent ? eligibleForwardChats(overview.chats, selectedAgent.id) : []),
    [overview.chats, selectedAgent],
  );
  const effectiveChatId = useMemo(
    () =>
      selectedAgent
        ? resolveForwardChatId(
            overview.chats,
            selectedAgent.id,
            chatId,
            resolvedSourceChatId,
          )
        : "",
    [overview.chats, selectedAgent, chatId, resolvedSourceChatId],
  );
  const targetChat =
    mode === "topic" && effectiveChatId
      ? ownedChats.find((chat) => chat.id === effectiveChatId)
      : undefined;

  const chatOptions = useMemo(() => {
    const currentLabel = t("chat.forwardCurrentChat");
    return ownedChats.map((chat) => {
      const isCurrent = chat.id === resolvedSourceChatId;
      return {
        id: chat.id,
        label: displayChatTitle(chat, t),
        description: isCurrent ? currentLabel : undefined,
        keywords: isCurrent ? [currentLabel] : undefined,
      };
    });
  }, [ownedChats, resolvedSourceChatId, t]);

  const forward = useMutation({
    mutationFn: async (): Promise<ForwardMessageResult> => {
      if (!selectedAgent) {
        throw new Error(t("chat.chooseAgent"));
      }
      // Retrying a lost send response must replay the exact same commandId and
      // payload even if live sync has already added the newly created Chat to
      // overview; only explicit user edits clear the staged submission.
      if (!submission.current) {
        submission.current = {
          input: buildForwardSendInput({
            commandId: crypto.randomUUID(),
            agentId: selectedAgent.id,
            mode,
            chatId: targetChat?.id,
            text: note,
            quote: message,
          }),
          createdNewChat: mode === "newChat" || !targetChat,
          chatTitle: targetChat ? displayChatTitle(targetChat, t) : undefined,
        };
      }
      const staged = submission.current;
      const run = await api<Run>("/messages", staged.input);
      return {
        run,
        agentId: selectedAgent.id,
        agentName: selectedAgent.name,
        mode,
        createdNewChat: staged.createdNewChat,
        chatTitle: staged.chatTitle,
      };
    },
    onSuccess: (result) => {
      void queryClient.invalidateQueries({ queryKey: ["overview"] });
      void queryClient.invalidateQueries({
        queryKey: ["agent-topics", result.agentId],
      });
      if (result.run.chatId) {
        void queryClient.invalidateQueries({
          queryKey: ["chat", result.run.chatId],
        });
      }
      onForwarded(result);
    },
    onSettled: () => {
      void queryClient.invalidateQueries({ queryKey: ["overview"] });
    },
  });

  const canSubmit = Boolean(selectedAgent) && !forward.isPending;

  return (
    <Dialog
      open
      onOpenChange={(open) => {
        if (!open && !forward.isPending) onClose();
      }}
    >
      <DialogContent
        className="sm:max-w-md"
        showCloseButton={!forward.isPending}
      >
        <DialogHeader>
          <DialogTitle>{t("chat.forward")}</DialogTitle>
          <DialogDescription>{t("chat.forwardDescription")}</DialogDescription>
        </DialogHeader>
        <div className="rounded-lg bg-muted p-3">
          <QuotedMessage quote={message} />
        </div>
        <Field>
          <FieldLabel htmlFor="forward-agent">
            {t("chat.forwardAgent")}
          </FieldLabel>
          <TaskAgentSelect
            id="forward-agent"
            label={t("chat.forwardAgent")}
            placeholder={t("chat.chooseAgent")}
            agents={agents}
            value={selectedAgent?.id}
            className="w-full"
            disabled={forward.isPending}
            onChange={(nextAgentId) => {
              clearPendingSubmission();
              setAgentId(nextAgentId);
              setChatId("");
            }}
          />
        </Field>
        <Field>
          <FieldLabel>{t("chat.forwardDestination")}</FieldLabel>
          <ToggleGroup
            type="single"
            required
            variant="outline"
            size="sm"
            spacing={0}
            value={mode}
            disabled={forward.isPending}
            aria-label={t("chat.forwardDestination")}
            onValueChange={(value) => {
              if (value === "topic" || value === "newChat") {
                clearPendingSubmission();
                setMode(value);
              }
            }}
          >
            <ToggleGroupItem value="topic">
              {t("chat.forwardDestinationTopic")}
            </ToggleGroupItem>
            <ToggleGroupItem value="newChat">
              {t("chat.forwardDestinationNewChat")}
            </ToggleGroupItem>
          </ToggleGroup>
          {mode === "topic" && selectedAgent && ownedChats.length === 0 && (
            <FieldDescription>
              {t("chat.forwardNoExistingChats")}
            </FieldDescription>
          )}
        </Field>
        {mode === "topic" && selectedAgent && ownedChats.length > 0 && (
          <Field>
            <FieldLabel htmlFor="forward-chat">
              {t("chat.forwardTargetChat")}
            </FieldLabel>
            <SearchableSelect
              id="forward-chat"
              label={t("chat.forwardTargetChat")}
              placeholder={t("automations.selectChat")}
              searchLabel={t("conversationSearch.searchChats")}
              emptyLabel={t("tasks.noMatches")}
              align="start"
              className="w-full"
              value={effectiveChatId || undefined}
              disabled={forward.isPending}
              options={chatOptions}
              onChange={(nextChatId) => {
                clearPendingSubmission();
                setChatId(nextChatId);
              }}
            />
          </Field>
        )}
        <Field>
          <FieldLabel htmlFor="forward-note">
            {t("chat.forwardNote")}
          </FieldLabel>
          <Textarea
            id="forward-note"
            value={note}
            onChange={(event) => {
              clearPendingSubmission();
              setNote(event.target.value);
            }}
            onKeyDown={(event) => {
              if (
                (event.metaKey || event.ctrlKey) &&
                event.key === "Enter" &&
                !event.nativeEvent.isComposing &&
                canSubmit
              ) {
                event.preventDefault();
                forward.mutate();
              }
            }}
            placeholder={t("chat.forwardNotePlaceholder")}
            disabled={forward.isPending}
          />
        </Field>
        {forward.error && <ErrorNotice error={forward.error} />}
        <DialogFooter>
          <Button
            variant="outline"
            disabled={forward.isPending}
            onClick={onClose}
          >
            {t("common.close")}
          </Button>
          <Button disabled={!canSubmit} onClick={() => forward.mutate()}>
            {forward.isPending ? (
              <LoaderCircle className="animate-spin" />
            ) : (
              <Forward />
            )}
            {t("chat.forwardSend")}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
