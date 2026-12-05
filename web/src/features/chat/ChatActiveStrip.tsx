import {
  lazy,
  Suspense,
  useLayoutEffect,
  useMemo,
  useRef,
  useState,
  type ReactNode,
} from "react";
import {
  Activity,
  Archive,
  Check,
  ChevronDown,
  CircleDot,
  Columns2,
  Layers,
  List,
  ListCollapse,
  MessageCircle,
  SquarePen,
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
import {
  Popover,
  PopoverContent,
  PopoverTrigger,
} from "@/components/ui/popover";
import { Toggle } from "@/components/ui/toggle";
import { ToggleGroup, ToggleGroupItem } from "@/components/ui/toggle-group";
import { ChatSourceIcon } from "@/components/workbench/ChatHistoryPopover";
import type { AddToNoteTarget } from "@/features/tasks/AddToNoteDialog";
import { cn } from "@/lib/utils";
import {
  RenameConversationDialog,
  type RenameTarget,
} from "./RenameConversationDialog";
import {
  FOLD_LABEL_WIDE_BREAKPOINT,
  estimateCompactTextWidth,
  partitionActiveChatChips,
  resolveChatStripDensity,
  type ActiveChatSummary,
  type TopicFilterCounts,
  type TopicStatusFilter,
} from "./topicListModel";

const AddToNoteDialog = lazy(
  () => import("@/features/tasks/AddToNoteDialog"),
);

const FILTER_ICONS: Record<TopicStatusFilter, typeof List> = {
  all: List,
  active: CircleDot,
  running: Activity,
  cleared: Archive,
};

type ChipMenuState = {
  anchor: MenuAnchor;
  chatId: string;
  title: string;
  restoreTriggerFocus: boolean;
};

function StatusDot({
  running,
  waiting,
  unread,
}: {
  running: number;
  waiting: number;
  unread: number;
}) {
  if (running > 0) {
    return (
      <span className="chat-active-dot is-running" aria-hidden="true" />
    );
  }
  if (waiting > 0) {
    return (
      <span className="chat-active-dot is-attention" aria-hidden="true" />
    );
  }
  if (unread > 0) {
    return <span className="chat-active-dot" aria-hidden="true" />;
  }
  return null;
}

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
  const stripRef = useRef<HTMLDivElement>(null);
  const [headerWidth, setHeaderWidth] = useState<number | null>(null);
  const [scopeOpen, setScopeOpen] = useState(false);
  const [overflowOpen, setOverflowOpen] = useState(false);
  const [chipMenu, setChipMenu] = useState<ChipMenuState>();
  const [renaming, setRenaming] = useState<RenameTarget>();
  const [addingToNote, setAddingToNote] = useState<AddToNoteTarget>();

  const showActiveChats =
    Boolean(onSelectChat) &&
    (activeChats.length > 0 || canAggregate || draftActive || Boolean(history));
  const showFilters = showTopicFilters && !draftActive;
  const showFold = showFilters && filter === "all" && counts.cleared > 0;
  const showNewAction = Boolean(onNewChat && !draftActive);
  const hasVisibleStrip = showActiveChats || showFilters;

  useLayoutEffect(() => {
    const el = stripRef.current;
    if (!el || !hasVisibleStrip) return;
    const syncWidth = (next: number) => {
      const rounded = Math.round(next);
      setHeaderWidth((prev) => (prev === rounded ? prev : rounded));
    };
    syncWidth(el.getBoundingClientRect().width);
    if (typeof ResizeObserver === "undefined") return;
    const observer = new ResizeObserver((entries) => {
      const width = entries[0]?.contentRect.width;
      if (width !== undefined) syncWidth(width);
    });
    observer.observe(el);
    return () => observer.disconnect();
  }, [hasVisibleStrip]);

  const allLabel = t("chat.activeChatsAll");
  const newChatLabel = t("workspace.newChat");
  const foldLabel = t("chat.topicFilter.foldCleared");

  const filterOptions = useMemo<
    readonly { id: TopicStatusFilter; label: string; count: number }[]
  >(
    () => [
      { id: "all", label: t("chat.topicFilter.all"), count: counts.all },
      {
        id: "active",
        label: t("chat.topicFilter.active"),
        count: counts.active,
      },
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
    ],
    [counts.active, counts.all, counts.cleared, counts.running, t],
  );

  const totalRunning = activeChats.reduce((n, s) => n + s.runningCount, 0);
  const totalWaiting = activeChats.reduce(
    (n, s) =>
      n + s.waitingCount + (s.waitingCount === 0 && s.entry.status === "waiting_user" ? 1 : 0),
    0,
  );
  const totalUnread = activeChats.reduce(
    (n, s) => n + s.unreadCount + (s.unreadCount === 0 && s.entry.unread ? 1 : 0),
    0,
  );
  const totalActiveTopics = activeChats.reduce(
    (n, s) => n + s.entry.activeTopicCount,
    0,
  );
  const totalTopics = activeChats.reduce((n, s) => n + s.entry.topicCount, 0);

  const density = useMemo(
    () =>
      resolveChatStripDensity({
        headerWidth,
        showActiveChats,
        showFilters,
        showFold,
        hasHistory: Boolean(history),
        hasNewAction: showNewAction,
        filterOptions,
        foldLabel,
      }),
    [
      filterOptions,
      foldLabel,
      headerWidth,
      history,
      showActiveChats,
      showFilters,
      showFold,
      showNewAction,
    ],
  );

  const showWideChips = showActiveChats && density === "chips";
  const scopeCompact = density === "scope-compact";
  const scopeIconOnly =
    density === "scope-icon" ||
    density === "filters-icon" ||
    density === "filters-icon-bare";
  const filtersIconOnly =
    density === "filters-icon" || density === "filters-icon-bare";
  const hideFilterCounts = density === "filters-icon-bare";
  const showFoldLabel =
    (density === "chips" &&
      headerWidth !== null &&
      headerWidth >= FOLD_LABEL_WIDE_BREAKPOINT) ||
    (!showActiveChats && density === "scope-full");
  const showActionSep = density === "chips" || density === "scope-full";

  const chipBudget = useMemo(() => {
    if (!showWideChips || headerWidth === null) return 0;
    const actionsWidth =
      (history ? 26 : 0) + (showNewAction ? 26 : 0) + (history && showNewAction ? 2 : 0);
    const filterGroupWidth = showFilters
      ? filterOptions.reduce(
          (sum, opt) =>
            sum +
            Math.ceil(
              estimateCompactTextWidth(opt.label) +
                String(opt.count).length * 6.8 +
                21,
            ),
          10,
        )
      : 0;
    const foldWidth = showFold
      ? headerWidth >= FOLD_LABEL_WIDE_BREAKPOINT
        ? Math.ceil(estimateCompactTextWidth(foldLabel) + 34)
        : 28
      : 0;
    const filtersTotal = showFilters
      ? filterGroupWidth + (showFold ? foldWidth + 6 : 0) + (actionsWidth > 0 ? 18 : 0)
      : 0;
    const aggWidth = canAggregate
      ? Math.ceil(
          estimateCompactTextWidth(allLabel) +
            (totalTopics > 0 ? String(totalActiveTopics).length * 6.8 + 5 : 0) +
            44,
        )
      : 0;
    const draftWidth = draftActive
      ? Math.ceil(estimateCompactTextWidth(newChatLabel) + 52)
      : 0;
    return Math.max(
      0,
      headerWidth - actionsWidth - filtersTotal - aggWidth - draftWidth - 44,
    );
  }, [
    allLabel,
    canAggregate,
    draftActive,
    filterOptions,
    foldLabel,
    headerWidth,
    history,
    newChatLabel,
    showFilters,
    showFold,
    showNewAction,
    showWideChips,
    totalActiveTopics,
    totalTopics,
  ]);

  const { visible: visibleChats, hidden: hiddenChats } = useMemo(() => {
    if (!showWideChips) {
      return { visible: [] as ActiveChatSummary[], hidden: [] as ActiveChatSummary[] };
    }
    return partitionActiveChatChips(activeChats, chipBudget, {
      selectedChatId: !draftActive && !aggregateAll ? currentChatId : undefined,
    });
  }, [activeChats, aggregateAll, chipBudget, currentChatId, draftActive, showWideChips]);

  if (!hasVisibleStrip) return null;

  const hiddenRunning = hiddenChats.reduce((n, s) => n + s.runningCount, 0);
  const hiddenWaiting = hiddenChats.reduce(
    (n, s) =>
      n + s.waitingCount + (s.waitingCount === 0 && s.entry.status === "waiting_user" ? 1 : 0),
    0,
  );
  const hiddenUnread = hiddenChats.reduce(
    (n, s) => n + s.unreadCount + (s.unreadCount === 0 && s.entry.unread ? 1 : 0),
    0,
  );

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

  const currentSummary =
    activeChats.find((item) => item.entry.chat.id === currentChatId) ??
    activeChats[0];
  const isShowingAggregate = aggregateAll && canAggregate && !draftActive;
  const canSwitchScope =
    canAggregate || activeChats.length > 1 || (draftActive && activeChats.length > 0);
  const isCurrentTemp =
    !isShowingAggregate &&
    !draftActive &&
    Boolean(currentSummary && currentSummary.entry.chat.id === temporaryChatId);

  const scopeTitle = isShowingAggregate
    ? allLabel
    : currentSummary?.entry.title ?? "";
  const scopeCount = isShowingAggregate
    ? totalTopics > 0
      ? totalActiveTopics
      : undefined
    : currentSummary && currentSummary.entry.topicCount > 0
      ? currentSummary.entry.activeTopicCount
      : undefined;
  const scopeRunning = isShowingAggregate
    ? totalRunning
    : currentSummary?.runningCount ?? 0;
  const scopeWaiting = isShowingAggregate
    ? totalWaiting
    : (currentSummary?.waitingCount ?? 0) +
      (currentSummary &&
      currentSummary.waitingCount === 0 &&
      currentSummary.entry.status === "waiting_user"
        ? 1
        : 0);
  const scopeUnread = isShowingAggregate
    ? totalUnread
    : (currentSummary?.unreadCount ?? 0) +
      (currentSummary &&
      currentSummary.unreadCount === 0 &&
      currentSummary.entry.unread
        ? 1
        : 0);

  const effectiveScopeOpen = scopeOpen && !showWideChips && canSwitchScope;
  const effectiveOverflowOpen =
    overflowOpen && showWideChips && hiddenChats.length > 0;

  const openChatMenu = (
    anchor: MenuAnchor,
    chatId: string,
    title: string,
    fromPopover: boolean,
  ) => {
    if (fromPopover) {
      setScopeOpen(false);
      setOverflowOpen(false);
    }
    setChipMenu({
      anchor,
      chatId,
      title,
      restoreTriggerFocus: !fromPopover,
    });
  };

  const renderPopoverChatRow = (
    item: ActiveChatSummary,
    closeMenu: () => void,
  ) => {
    const { entry, runningCount, waitingCount, unreadCount } = item;
    const isCurrent =
      !draftActive && !aggregateAll && entry.chat.id === currentChatId;
    const effectiveWaiting =
      waitingCount > 0 || entry.status === "waiting_user" ? 1 : 0;
    const effectiveUnread = unreadCount > 0 || entry.unread ? 1 : 0;
    const showCount =
      entry.topicCount > 0 ? entry.activeTopicCount : undefined;
    const subMeta = [entry.sourceLabel, entry.preview]
      .filter(Boolean)
      .join(" · ");
    return (
      <div
        key={entry.chat.id}
        className={cn("chat-scope-row", isCurrent && "is-current")}
      >
        <button
          type="button"
          {...rowMenuHandlers((anchor) =>
            openChatMenu(anchor, entry.chat.id, entry.title, true),
          )}
          className="chat-scope-row-main"
          aria-current={isCurrent ? "page" : undefined}
          title={entry.title}
          onClick={() => {
            onSelectChat?.(entry.chat.id, entry.title);
            closeMenu();
          }}
        >
          <span className="chat-scope-row-icon">
            <ChatSourceIcon badge={entry.sourceBadge} size={13} />
          </span>
          <span className="chat-scope-row-body">
            <span className="chat-scope-row-title">{entry.title}</span>
            {subMeta && (
              <span className="chat-scope-row-sub">{subMeta}</span>
            )}
          </span>
          <span className="chat-scope-row-trail tabular-nums">
            <StatusDot
              running={runningCount}
              waiting={effectiveWaiting}
              unread={effectiveUnread}
            />
            {showCount !== undefined && (
              <span className="chat-scope-row-count">{showCount}</span>
            )}
            {isCurrent && (
              <Check className="size-3 shrink-0" aria-hidden="true" />
            )}
          </span>
        </button>
        {onDetachChat && (
          <button
            type="button"
            className="chat-scope-row-split"
            aria-label={t("chatHistory.openInOtherPane")}
            title={t("chatHistory.openInOtherPane")}
            onClick={() => {
              onDetachChat(entry.chat.id, entry.title);
              closeMenu();
            }}
          >
            <Columns2 className="size-3" aria-hidden="true" />
          </button>
        )}
      </div>
    );
  };

  const draftPill = draftActive ? (
    <span
      className="chat-active-chip is-current is-draft"
      aria-current="page"
    >
      <MessageCircle
        className="size-3 shrink-0 opacity-75"
        aria-hidden="true"
      />
      <span className="chat-active-chip-title">{newChatLabel}</span>
      {onCancelDraft && (
        <button
          type="button"
          className="chat-active-draft-close"
          aria-label={t("workspace.closeTab", { title: newChatLabel })}
          onClick={onCancelDraft}
        >
          <X className="size-2.5" aria-hidden="true" />
        </button>
      )}
    </span>
  ) : null;

  const filterControls = showFilters ? (
    <div className="chat-active-filters">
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
          {filterOptions.map((option) => {
            const Icon = FILTER_ICONS[option.id];
            const itemTitle = `${option.label} · ${option.count}`;
            return (
              <ToggleGroupItem
                key={option.id}
                value={option.id}
                className="chat-topic-filter-item"
                aria-label={`${option.label} ${option.count}`}
                title={filtersIconOnly ? itemTitle : undefined}
              >
                {filtersIconOnly ? (
                  <Icon className="size-3 shrink-0" aria-hidden="true" />
                ) : (
                  <span>{option.label}</span>
                )}
                {!hideFilterCounts && (
                  <span className="chat-topic-filter-count tabular-nums">
                    {option.count}
                  </span>
                )}
              </ToggleGroupItem>
            );
          })}
        </ToggleGroup>
      </div>
      {showFold && (
        <Toggle
          size="sm"
          pressed={foldCleared}
          onPressedChange={onFoldClearedChange}
          className={cn(
            "chat-fold-toggle",
            showFoldLabel && "has-label",
          )}
          aria-label={foldLabel}
          title={
            foldCleared
              ? t("chat.topicFilter.foldClearedActive", {
                  count: counts.cleared,
                })
              : foldLabel
          }
        >
          <ListCollapse className="size-3 shrink-0" aria-hidden="true" />
          {showFoldLabel && (
            <span className="chat-fold-toggle-label">{foldLabel}</span>
          )}
        </Toggle>
      )}
    </div>
  ) : null;

  const hasActions = Boolean(history || showNewAction);
  const suppressRedundantRunningDot = isShowingAggregate && totalRunning > 0;
  const scopeTooltip = isShowingAggregate
    ? scopeCount !== undefined
      ? `${allLabel} · ${scopeCount} — ${t("chat.activeChatsAllDesc")}`
      : `${allLabel} — ${t("chat.activeChatsAllDesc")}`
    : scopeCount !== undefined
      ? `${scopeTitle} · ${scopeCount}`
      : scopeTitle;

  return (
    <>
      <div
        ref={stripRef}
        data-density={density}
        className={cn(
          "chat-active-strip",
          showFilters && "has-filters",
          !showActiveChats && showFilters && "is-filters-only",
        )}
      >
        <div
          className="chat-active-strip-grid"
          role={showActiveChats ? "navigation" : undefined}
          aria-label={showActiveChats ? t("chat.activeChats") : undefined}
        >
          {showActiveChats && (
            <div className="chat-active-scope">
              {showWideChips ? (
                <>
                  {canAggregate && (
                    <>
                      <button
                        type="button"
                        className={cn(
                          "chat-active-chip is-pinned",
                          isShowingAggregate && "is-current",
                        )}
                        aria-current={isShowingAggregate ? "page" : undefined}
                        title={t("chat.activeChatsAllDesc")}
                        onClick={onSelectAggregate}
                      >
                        <Layers
                          className="size-3 shrink-0 opacity-75"
                          aria-hidden="true"
                        />
                        <span className="chat-active-chip-title">
                          {allLabel}
                        </span>
                        {totalTopics > 0 && (
                          <span className="chat-active-chip-count tabular-nums">
                            {totalActiveTopics}
                          </span>
                        )}
                      </button>
                      {(draftActive || activeChats.length > 0) && (
                        <span
                          className="chat-active-divider"
                          aria-hidden="true"
                        />
                      )}
                    </>
                  )}
                  {draftPill}
                  {visibleChats.map(
                    ({ entry, runningCount, waitingCount, unreadCount }) => {
                      const isCurrent =
                        !draftActive &&
                        !aggregateAll &&
                        entry.chat.id === currentChatId;
                      const isTemporary =
                        isCurrent && entry.chat.id === temporaryChatId;
                      const showCount =
                        entry.topicCount > 0
                          ? entry.activeTopicCount
                          : undefined;
                      const effectiveWaiting =
                        waitingCount > 0 || entry.status === "waiting_user"
                          ? 1
                          : 0;
                      const effectiveUnread =
                        unreadCount > 0 || entry.unread ? 1 : 0;
                      return (
                        <button
                          key={entry.chat.id}
                          type="button"
                          {...rowMenuHandlers((anchor) =>
                            openChatMenu(
                              anchor,
                              entry.chat.id,
                              entry.title,
                              false,
                            ),
                          )}
                          className={cn(
                            "chat-active-chip is-fluid",
                            isCurrent && "is-current",
                            isTemporary && "is-temp",
                          )}
                          aria-current={isCurrent ? "page" : undefined}
                          title={entry.title}
                          onClick={() =>
                            onSelectChat?.(entry.chat.id, entry.title)
                          }
                        >
                          <ChatSourceIcon
                            badge={entry.sourceBadge}
                            size={11}
                            className="shrink-0 opacity-70"
                          />
                          <span className="chat-active-chip-title">
                            {entry.title}
                          </span>
                          <StatusDot
                            running={runningCount}
                            waiting={effectiveWaiting}
                            unread={effectiveUnread}
                          />
                          {showCount !== undefined && (
                            <span className="chat-active-chip-count tabular-nums">
                              {showCount}
                            </span>
                          )}
                        </button>
                      );
                    },
                  )}
                  {hiddenChats.length > 0 && (
                    <Popover
                      open={effectiveOverflowOpen}
                      onOpenChange={setOverflowOpen}
                    >
                      <PopoverTrigger asChild>
                        <button
                          type="button"
                          className="chat-active-overflow tabular-nums"
                          aria-haspopup="dialog"
                          aria-label={t("chat.activeChatsMore", {
                            count: hiddenChats.length,
                          })}
                          title={t("chat.activeChatsMore", {
                            count: hiddenChats.length,
                          })}
                        >
                          <StatusDot
                            running={hiddenRunning}
                            waiting={hiddenWaiting}
                            unread={hiddenUnread}
                          />
                          <span>+{hiddenChats.length}</span>
                          <ChevronDown
                            className="size-2.5 opacity-70"
                            aria-hidden="true"
                          />
                        </button>
                      </PopoverTrigger>
                      <PopoverContent
                        align="start"
                        sideOffset={5}
                        className="chat-scope-popover"
                      >
                        <div className="chat-scope-list">
                          <div className="chat-scope-section-label">
                            {t("chat.activeChatsMore", {
                              count: hiddenChats.length,
                            })}
                          </div>
                          {hiddenChats.map((item) =>
                            renderPopoverChatRow(item, () =>
                              setOverflowOpen(false),
                            ),
                          )}
                        </div>
                      </PopoverContent>
                    </Popover>
                  )}
                </>
              ) : draftActive ? (
                draftPill
              ) : scopeTitle ? (
                canSwitchScope ? (
                  <Popover
                    open={effectiveScopeOpen}
                    onOpenChange={setScopeOpen}
                  >
                    <PopoverTrigger asChild>
                      <button
                        type="button"
                        className={cn(
                          "chat-scope-trigger",
                          scopeIconOnly && "is-icon-only",
                          isCurrentTemp && "is-temp",
                        )}
                        aria-haspopup="dialog"
                        aria-label={`${t("chat.activeChatsSwitch")}: ${scopeTitle}`}
                        title={scopeTooltip}
                      >
                        {isShowingAggregate ? (
                          <Layers
                            className="size-3 shrink-0 opacity-75"
                            aria-hidden="true"
                          />
                        ) : (
                          <ChatSourceIcon
                            badge={currentSummary?.entry.sourceBadge ?? "user"}
                            size={12}
                            className="shrink-0 opacity-75"
                          />
                        )}
                        {!scopeIconOnly && (
                          <span className="chat-scope-trigger-title">
                            {scopeTitle}
                          </span>
                        )}
                        <StatusDot
                          running={scopeRunning}
                          waiting={scopeWaiting}
                          unread={scopeUnread}
                        />
                        {!scopeIconOnly &&
                          !scopeCompact &&
                          scopeCount !== undefined && (
                            <span className="chat-scope-trigger-count tabular-nums">
                              {scopeCount}
                            </span>
                          )}
                        <ChevronDown
                          className="chat-scope-trigger-chev size-3 shrink-0"
                          aria-hidden="true"
                        />
                      </button>
                    </PopoverTrigger>
                    <PopoverContent
                      align="start"
                      sideOffset={5}
                      className="chat-scope-popover"
                    >
                      <div className="chat-scope-list">
                        {canAggregate && (
                          <div
                            className={cn(
                              "chat-scope-row",
                              isShowingAggregate && "is-current",
                            )}
                          >
                            <button
                              type="button"
                              className="chat-scope-row-main"
                              aria-current={
                                isShowingAggregate ? "page" : undefined
                              }
                              onClick={() => {
                                onSelectAggregate();
                                setScopeOpen(false);
                              }}
                            >
                              <span className="chat-scope-row-icon">
                                <Layers className="size-3.5" aria-hidden="true" />
                              </span>
                              <span className="chat-scope-row-body">
                                <span className="chat-scope-row-title">
                                  {allLabel}
                                </span>
                                <span className="chat-scope-row-sub">
                                  {t("chat.activeChatsAllDesc")}
                                </span>
                              </span>
                              <span className="chat-scope-row-trail tabular-nums">
                                <StatusDot
                                  running={totalRunning}
                                  waiting={totalWaiting}
                                  unread={totalUnread}
                                />
                                {totalTopics > 0 && (
                                  <span className="chat-scope-row-count">
                                    {totalActiveTopics}
                                  </span>
                                )}
                                {isShowingAggregate && (
                                  <Check
                                    className="size-3 shrink-0"
                                    aria-hidden="true"
                                  />
                                )}
                              </span>
                            </button>
                          </div>
                        )}
                        {activeChats.length > 0 && (
                          <div className="chat-scope-section-label tabular-nums">
                            {t("chat.activeChats")} · {activeChats.length}
                          </div>
                        )}
                        {activeChats.map((item) =>
                          renderPopoverChatRow(item, () => setScopeOpen(false)),
                        )}
                      </div>
                      {showNewAction && (
                        <div className="chat-scope-footer">
                          <button
                            type="button"
                            className="chat-scope-footer-btn"
                            onClick={() => {
                              setScopeOpen(false);
                              onNewChat?.();
                            }}
                          >
                            <SquarePen
                              className="size-3 shrink-0 opacity-75"
                              aria-hidden="true"
                            />
                            <span>{newChatLabel}</span>
                          </button>
                        </div>
                      )}
                    </PopoverContent>
                  </Popover>
                ) : (
                  <span
                    className={cn(
                      "chat-scope-trigger is-static",
                      scopeIconOnly && "is-icon-only",
                      isCurrentTemp && "is-temp",
                    )}
                    title={scopeTooltip}
                  >
                    <ChatSourceIcon
                      badge={currentSummary?.entry.sourceBadge ?? "user"}
                      size={12}
                      className="shrink-0 opacity-75"
                    />
                    {!scopeIconOnly && (
                      <span className="chat-scope-trigger-title">
                        {scopeTitle}
                      </span>
                    )}
                    <StatusDot
                      running={scopeRunning}
                      waiting={scopeWaiting}
                      unread={scopeUnread}
                    />
                    {!scopeIconOnly &&
                      !scopeCompact &&
                      scopeCount !== undefined && (
                        <span className="chat-scope-trigger-count tabular-nums">
                          {scopeCount}
                        </span>
                      )}
                  </span>
                )
              ) : null}
            </div>
          )}

          {filterControls}

          {showActiveChats && showFilters && hasActions && showActionSep && (
            <span className="chat-active-sep" aria-hidden="true" />
          )}

          {showActiveChats && hasActions && (
            <div
              className={cn(
                "chat-active-actions",
                suppressRedundantRunningDot && "is-running-in-scope",
              )}
            >
              {history}
              {showNewAction && (
                <button
                  type="button"
                  className="chat-active-new"
                  aria-label={newChatLabel}
                  title={newChatLabel}
                  onClick={onNewChat}
                >
                  <SquarePen className="size-3.5" aria-hidden="true" />
                </button>
              )}
            </div>
          )}
        </div>
      </div>

      {chipMenu && (
        <ActionContextMenu
          point={chipMenu.anchor}
          label={chipMenu.title}
          actions={chipMenuActions}
          onClose={(restoreFocus) => {
            const shouldRestore =
              restoreFocus && chipMenu.restoreTriggerFocus;
            const trigger = chipMenu.anchor.trigger;
            setChipMenu(undefined);
            if (shouldRestore && trigger.isConnected) {
              trigger.focus({ preventScroll: true });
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
