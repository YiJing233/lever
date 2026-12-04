import { lazy, Suspense, useEffect, useRef, useState, type ReactNode } from "react";
import {
  Layers,
  LoaderCircle,
  MessageCircle,
  Plus,
  X,
} from "lucide-react";
import { useTranslation } from "react-i18next";
import { queryClient } from "@/api/client";
import type { Overview } from "@/api/types.gen";
import {
  ActionContextMenu,
  rowMenuHandlers,
  type MenuAction,
  type MenuAnchor,
} from "@/components/ui/action-context-menu";
import { ChatSourceIcon } from "@/components/workbench/ChatHistoryPopover";
import { Switch } from "@/components/ui/switch";
import { ToggleGroup, ToggleGroupItem } from "@/components/ui/toggle-group";
import type { AddToNoteTarget } from "@/features/tasks/AddToNoteDialog";
import { cn } from "@/lib/utils";
import {
  RenameConversationDialog,
  type RenameTarget,
} from "./RenameConversationDialog";
import type {
  ActiveChatSummary,
  TopicFilterCounts,
  TopicStatusFilter,
} from "./topicListModel";

const AddToNoteDialog = lazy(
  () => import("@/features/tasks/AddToNoteDialog"),
);

type ChipMenuState = {
  anchor: MenuAnchor;
  chatId: string;
  title: string;
};

export function ChatActiveStrip({
  currentChatId,
  temporaryChatId,
  activeChats,
  aggregateAll,
  canAggregate,
  draftActive = false,
  history,
  onSelectAggregate,
  onSelectChat,
  onDetachChat,
  onNewChat,
  onCancelDraft,
  showTopicFilters,
  filter,
  counts,
  onFilterChange,
  foldCleared,
  onFoldClearedChange,
}: {
  currentChatId: string;
  temporaryChatId?: string;
  activeChats: readonly ActiveChatSummary[];
  aggregateAll: boolean;
  canAggregate: boolean;
  draftActive?: boolean;
  history?: ReactNode;
  onSelectAggregate: () => void;
  onSelectChat?: (chatId: string, title: string) => void;
  onDetachChat?: (chatId: string, title: string) => void;
  onNewChat?: () => void;
  onCancelDraft?: () => void;
  showTopicFilters: boolean;
  filter: TopicStatusFilter;
  counts: TopicFilterCounts;
  onFilterChange: (next: TopicStatusFilter) => void;
  foldCleared: boolean;
  onFoldClearedChange: (next: boolean) => void;
}) {
  const { t } = useTranslation();
  const chipsRef = useRef<HTMLDivElement>(null);
  const [chipMenu, setChipMenu] = useState<ChipMenuState>();
  const [renaming, setRenaming] = useState<RenameTarget>();
  const [addingToNote, setAddingToNote] = useState<AddToNoteTarget>();

  useEffect(() => {
    const container = chipsRef.current;
    if (!container || (aggregateAll && !draftActive)) return;
    const activeChip = container.querySelector<HTMLElement>(
      '[aria-current="page"]',
    );
    if (!activeChip) return;
    const chipLeft = activeChip.offsetLeft;
    const chipRight = chipLeft + activeChip.offsetWidth;
    const fadePad = 20;
    if (chipLeft < container.scrollLeft) {
      container.scrollLeft = chipLeft;
    } else if (
      chipRight + fadePad >
      container.scrollLeft + container.clientWidth
    ) {
      container.scrollLeft = chipRight + fadePad - container.clientWidth;
    }
  }, [aggregateAll, currentChatId, draftActive]);

  const showActiveChats =
    Boolean(onSelectChat) &&
    (activeChats.length > 0 || canAggregate || draftActive || Boolean(history));
  const showFilters = showTopicFilters && !draftActive;
  if (!showActiveChats && !showFilters) return null;

  const chipMenuActions: (MenuAction | null)[] = [];
  if (chipMenu) {
    chipMenuActions.push({
      id: "rename",
      label: t("agents.renameConversation") + "…",
      run: () =>
        setRenaming({
          chatId: chipMenu.chatId,
          title: chipMenu.title,
          trigger: chipMenu.anchor.trigger,
        }),
    });
    const overview = queryClient.getQueryData<Overview>(["overview"]);
    const mainSession = overview?.conversations.find(
      (item) => item.chatId === chipMenu.chatId && item.kind === "main",
    );
    if (mainSession) {
      chipMenuActions.push({
        id: "add-to-note",
        label: t("tasks.addToNote") + "…",
        run: () =>
          setAddingToNote({
            conversation: {
              id: mainSession.id,
              chatId: mainSession.chatId,
              kind: "chat",
              label: chipMenu.title,
              agentId: mainSession.agentId,
            },
            trigger: chipMenu.anchor.trigger,
          }),
      });
    }
    if (onDetachChat) {
      chipMenuActions.push(null, {
        id: "detach",
        label: t("chatHistory.openInOtherPane"),
        restoreFocus: false,
        run: () => onDetachChat(chipMenu.chatId, chipMenu.title),
      });
    }
  }

  const totalRunning = activeChats.reduce((n, s) => n + s.runningCount, 0);
  const totalWaiting = activeChats.reduce((n, s) => n + s.waitingCount, 0);
  const totalUnread = activeChats.reduce((n, s) => n + s.unreadCount, 0);
  const totalActiveTopics = activeChats.reduce(
    (n, s) => n + s.entry.activeTopicCount,
    0,
  );
  const totalTopics = activeChats.reduce((n, s) => n + s.entry.topicCount, 0);

  const filterOptions: readonly {
    id: TopicStatusFilter;
    label: string;
    count: number;
  }[] = [
    { id: "all", label: t("chat.topicFilter.all"), count: counts.all },
    { id: "active", label: t("chat.topicFilter.active"), count: counts.active },
    {
      id: "running",
      label: t("chat.topicFilter.running"),
      count: counts.running,
    },
    {
      id: "cleared",
      label: t("chat.topicFilter.cleared"),
      count: counts.cleared,
    },
  ];

  const showNewAction = Boolean(onNewChat && !draftActive);

  return (
    <>
      {showActiveChats && (
        <div className="chat-active-strip">
          <div
            className="chat-active-strip-row"
            role="navigation"
            aria-label={t("chat.activeChats")}
          >
            {canAggregate && (
              <>
                <button
                  type="button"
                  className={cn(
                    "chat-active-chip",
                    aggregateAll && !draftActive && "is-current",
                  )}
                  aria-current={
                    aggregateAll && !draftActive ? "page" : undefined
                  }
                  title={t("chat.activeChatsAllDesc")}
                  onClick={onSelectAggregate}
                >
                  <Layers
                    className="size-3 shrink-0 opacity-75"
                    aria-hidden="true"
                  />
                  <span className="chat-active-chip-title">
                    {t("chat.activeChatsAll")}
                  </span>
                  {totalRunning > 0 ? (
                    <LoaderCircle
                      className="size-2.5 shrink-0 animate-spin text-foreground motion-reduce:animate-none"
                      aria-hidden="true"
                    />
                  ) : totalWaiting > 0 ? (
                    <span
                      className="chat-active-dot is-attention"
                      aria-hidden="true"
                    />
                  ) : totalUnread > 0 ? (
                    <span className="chat-active-dot" aria-hidden="true" />
                  ) : null}
                  {totalTopics > 0 && (
                    <span className="chat-active-chip-count tabular-nums">
                      {totalActiveTopics}
                    </span>
                  )}
                </button>
                {(draftActive || activeChats.length > 0) && (
                  <span className="chat-active-divider" aria-hidden="true" />
                )}
              </>
            )}
            <div className="chat-active-chips" ref={chipsRef}>
              {draftActive && (
                <span
                  className="chat-active-chip is-current is-draft"
                  aria-current="page"
                >
                  <MessageCircle
                    className="size-3 shrink-0 opacity-75"
                    aria-hidden="true"
                  />
                  <span className="chat-active-chip-title">
                    {t("workspace.newChat")}
                  </span>
                  {onCancelDraft && (
                    <button
                      type="button"
                      className="chat-active-draft-close"
                      aria-label={t("workspace.closeTab", {
                        title: t("workspace.newChat"),
                      })}
                      onClick={onCancelDraft}
                    >
                      <X className="size-2.5" aria-hidden="true" />
                    </button>
                  )}
                </span>
              )}
              {activeChats.map(
                ({ entry, runningCount, waitingCount, unreadCount }) => {
                  const isCurrent =
                    !draftActive &&
                    !aggregateAll &&
                    entry.chat.id === currentChatId;
                  const isTemporary =
                    isCurrent && entry.chat.id === temporaryChatId;
                  const showCount =
                    entry.topicCount > 0 ? entry.activeTopicCount : undefined;
                  return (
                    <button
                      key={entry.chat.id}
                      type="button"
                      {...rowMenuHandlers((anchor) =>
                        setChipMenu({
                          anchor,
                          chatId: entry.chat.id,
                          title: entry.title,
                        }),
                      )}
                      className={cn(
                        "chat-active-chip",
                        isCurrent && "is-current",
                        isTemporary && "is-temp",
                      )}
                      aria-current={isCurrent ? "page" : undefined}
                      title={entry.title}
                      onClick={() => onSelectChat?.(entry.chat.id, entry.title)}
                    >
                      <ChatSourceIcon
                        badge={entry.sourceBadge}
                        size={11}
                        className="shrink-0 opacity-70"
                      />
                      <span className="chat-active-chip-title">
                        {entry.title}
                      </span>
                      {runningCount > 0 ? (
                        <LoaderCircle
                          className="size-2.5 shrink-0 animate-spin text-foreground motion-reduce:animate-none"
                          aria-hidden="true"
                        />
                      ) : waitingCount > 0 || entry.status === "waiting_user" ? (
                        <span
                          className="chat-active-dot is-attention"
                          aria-hidden="true"
                        />
                      ) : unreadCount > 0 || entry.unread ? (
                        <span className="chat-active-dot" aria-hidden="true" />
                      ) : null}
                      {showCount !== undefined && (
                        <span className="chat-active-chip-count tabular-nums">
                          {showCount}
                        </span>
                      )}
                    </button>
                  );
                },
              )}
            </div>
            {(history || showNewAction) && (
              <div className="chat-active-actions">
                {history}
                {showNewAction && (
                  <button
                    type="button"
                    className="chat-active-new"
                    aria-label={t("workspace.newChat")}
                    title={t("workspace.newChat")}
                    onClick={onNewChat}
                  >
                    <Plus className="size-3.5" aria-hidden="true" />
                  </button>
                )}
              </div>
            )}
          </div>
        </div>
      )}

      {showFilters && (
        <div className="chat-topic-filter-bar">
          <div className="chat-topic-filter-inner">
            <div className="chat-topic-filter-scroll">
              <ToggleGroup
                type="single"
                size="sm"
                spacing={0.5}
                value={filter}
                aria-label={t("chat.topicFilter.ariaLabel")}
                className="chat-topic-filter-group"
                onValueChange={(value) => {
                  if (value) onFilterChange(value as TopicStatusFilter);
                }}
              >
                {filterOptions.map((option) => (
                  <ToggleGroupItem
                    key={option.id}
                    value={option.id}
                    className="chat-topic-filter-item"
                  >
                    <span>{option.label}</span>
                    <span className="chat-topic-filter-count tabular-nums">
                      {option.count}
                    </span>
                  </ToggleGroupItem>
                ))}
              </ToggleGroup>
            </div>
            {filter === "all" && counts.cleared > 0 && (
              <label className="chat-fold-cleared-label">
                <span>{t("chat.topicFilter.foldCleared")}</span>
                <Switch
                  size="sm"
                  checked={foldCleared}
                  onCheckedChange={onFoldClearedChange}
                />
              </label>
            )}
          </div>
        </div>
      )}
      {chipMenu && (
        <ActionContextMenu
          point={chipMenu.anchor}
          label={chipMenu.title}
          actions={chipMenuActions}
          onClose={(restoreFocus) => {
            setChipMenu(undefined);
            if (restoreFocus) {
              chipMenu.anchor.trigger.focus({ preventScroll: true });
            }
          }}
        />
      )}
      {renaming && (
        <RenameConversationDialog
          target={renaming}
          onClose={() => setRenaming(undefined)}
        />
      )}
      {addingToNote && (
        <Suspense fallback={null}>
          <AddToNoteDialog
            target={addingToNote}
            onClose={() => setAddingToNote(undefined)}
          />
        </Suspense>
      )}
    </>
  );
}
