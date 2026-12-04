import { useTranslation } from "react-i18next";
import {
  memo,
  useCallback,
  useContext,
  useEffect,
  useMemo,
  useRef,
  useState,
} from "react";
import { useInfiniteQuery, useMutation, useQuery } from "@tanstack/react-query";
import { ArrowLeft, MessageCircle, Minimize2, Monitor } from "lucide-react";
import { toast } from "sonner";
import { active, api, isPeerMode, queryClient } from "@/api/client";
import type {
  Agent,
  Comparison,
  MessageQuote,
  Request,
  Run,
  Session,
  SessionView,
  TimelineEntry,
} from "@/api/types.gen";
import { Button } from "@/components/ui/button";
import { Badge } from "@/components/ui/badge";
import { InputGroupButton } from "@/components/ui/input-group";
import {
  Empty,
  EmptyContent,
  EmptyDescription,
  EmptyHeader,
  EmptyMedia,
  EmptyTitle,
} from "@/components/ui/empty";
import {
  type MessagePositions,
  MessageScrollerProvider,
  MessageTimeline,
  useMessageScroller,
} from "@/components/ui/message-scroller";
import { ErrorNotice, Loading } from "@/components/common";
import { useEventCallback } from "@/hooks/useEventCallback";
import { useProviders } from "@/features/runtime/queries";
import { useFeishuChannel } from "@/features/plugins/channelQuery";
import { usePreferences } from "@/features/settings/Preferences";
import { Composer } from "./Composer";
import { isSettledHistoryStatus } from "./composerActions";
import { hasDraggedFiles } from "./composerFiles";
import type { OpenChatFile } from "./ChatResponse";
import { ComparisonMessage } from "./ComparisonMessage";
import { ComposerContext } from "./ComposerContext";
import { QueuedMessages } from "./QueuedMessages";
import {
  PendingQuestionPanel,
  selectSessionQuestions,
} from "./PendingQuestionPanel";
import { groupResolvedQuestionsByRun } from "./questionState";
import { RunContent } from "./RunContent";
import { canContinueRun } from "./runControls";
import { Topic, type TopicConversationProps } from "./Topic";
import { ChatTopicView } from "./ChatTopicView";
import { useRevealEntry } from "./useRevealEntry";
import { useUnreadStart } from "./useUnreadStart";
import { useFocusComposer } from "./useFocusComposer";
import { isWorking } from "./RunStatus";
import {
  chatDelegationsQuery,
  chatQuery,
  sessionQuery,
  useChatActivity,
} from "./queries";
import type { OpenRun } from "./DelegatedTasks";
import {
  ActiveDelegationsBar,
  isDelegatedRunActive,
  selectSessionDelegations,
} from "./ActiveDelegationsBar";
import {
  ImagePreview,
  ImagePreviewProvider,
  useImagePreview,
} from "./ImagePreview";
import {
  ConversationNoteLinks,
  useLinkedNotes,
} from "@/features/tasks/ConversationNoteLinks";
import {
  ConversationFindBar,
  ConversationFindContext,
  useConversationFind,
} from "./ConversationFindBar";
import {
  countLocalRunMatches,
  countLocalTopicCardMatches,
  countTextOccurrences,
  type FindEntryHit,
} from "./conversationFindModel";

type ChatProps = {
  positions: MessagePositions;
  chatId: string;
  agent: Agent;
  onForward: (message: MessageQuote) => void;
  onOpenFile: OpenChatFile;
  onOpenComparisonTopic: (session: Session) => void;
  onOpenRun: OpenRun;
  onOpenAgent: (id: string) => void;
  visible: boolean;
  enabled: boolean;
  focusedPane?: boolean;
  findRequest?: { scopeId: string; key: number };
  onFindHandled?: (key: number) => void;
  focus: boolean | number;
  onFocused?: (key?: number) => void;
  lastReadCursor?: number;
  unreadSequence?: number;
  expandedTopicReadCursor?: number;
  expandedTopicUnreadSequence?: number;
  onRead: (sessionId: string, cursor: number) => void;
  expandedTopicId?: string;
  onSelectTopic: (agentId: string, chatId: string, sessionId?: string) => void;
  onOpenTopicTool: (
    chatId: string,
    sessionId: string,
    kind: Parameters<TopicConversationProps["onOpenTool"]>[0],
  ) => void;
  openTopics: string[];
  onOpenTopic: (view: SessionView, quote?: MessageQuote) => void;
  pinnedTopicIds: ReadonlySet<string>;
  onPinTopic: (id: string, pinned: boolean) => void;
  revealKey?: number;
  revealTopic?: string;
  revealRun?: string;
  revealComparison?: string;
  focusRevealedEntry?: boolean;
  onRevealed?: (key?: number) => void;
  onLocateTask: (id: string) => void;
  onLocateChannel: (channel: string) => void;
};

const timelineKey = (entry: TimelineEntry) => entry.comparisonId || entry.runId;
const emptyRuns: Run[] = [];
const emptyRequests: Request[] = [];
const emptyRequestIds: ReadonlySet<string> = new Set();

export const Chat = memo(function Chat(props: ChatProps) {
  return (
    <MessageScrollerProvider
      key={props.chatId}
      historyId={props.chatId}
      positions={props.positions}
      active={props.enabled}
    >
      <ImagePreviewProvider>
        <ChatContent {...props} />
      </ImagePreviewProvider>
    </MessageScrollerProvider>
  );
});

function ChatContent(props: ChatProps) {
  const {
    chatId,
    agent,
    onForward,
    onOpenFile,
    onOpenComparisonTopic,
    onOpenRun,
    onOpenAgent,
    visible,
    enabled,
    focusedPane,
    findRequest,
    onFindHandled,
    focus,
    onFocused,
    lastReadCursor = 0,
    unreadSequence = 0,
    expandedTopicReadCursor = 0,
    expandedTopicUnreadSequence = 0,
    onRead,
    openTopics,
    onOpenTopic,
    expandedTopicId,
    onSelectTopic,
    onOpenTopicTool,
    pinnedTopicIds,
    onPinTopic,
    revealKey,
    revealTopic,
    revealRun,
    revealComparison,
    focusRevealedEntry,
    onRevealed,
    onLocateTask,
    onLocateChannel,
  } = props;
  const [returnToTopic, setReturnToTopic] = useState<string>();
  const [writingChat, setWritingChat] = useState(false);
  const onReturned = useCallback(() => setReturnToTopic(undefined), []);
  const onExpand = (id: string) => {
    setWritingChat(false);
    onSelectTopic(agent.id, chatId, id);
  };
  const externalReveal = !!(revealTopic || revealRun || revealComparison);
  const inlineTopic = !externalReveal ? expandedTopicId : undefined;
  useEffect(() => {
    if (externalReveal) {
      setReturnToTopic(undefined);
      if (expandedTopicId) onSelectTopic(agent.id, chatId);
    }
  }, [externalReveal, expandedTopicId, onSelectTopic, agent.id, chatId]);
  const { t } = useTranslation();
  const { preferences } = usePreferences();
  const composer = useContext(ComposerContext);
  const quote = composer?.quote;
  const edit = composer?.edit;
  const quoteMessage = useCallback(
    (message: MessageQuote) => quote?.(chatId, message),
    [chatId, quote],
  );
  const editMessage = useCallback(
    (run: Run) => edit?.(chatId, run),
    [chatId, edit],
  );
  const providers = useProviders();
  const preview = useImagePreview();
  const [anchor, setAnchor] = useState(() => props.positions.get(chatId)?.anchor);
  const view = useInfiniteQuery({
    ...chatQuery(chatId, anchor),
    enabled,
    subscribed: enabled,
  });
  const { data: delegations } = useQuery({
    ...chatDelegationsQuery(chatId),
    enabled,
    subscribed: enabled,
  });
  const { data: overview } = useChatActivity(chatId, enabled);
  const liveRuns = useMemo(
    () => new Map(overview?.runs.map((run) => [run.id, run])),
    [overview?.runs],
  );
  const scroller = useMessageScroller();
  const {
    entries,
    sessions,
    runs,
    comparisons,
    topicPreviews,
    hasMainMessages,
  } = useMemo(() => {
    const pages = [...(view.data?.pages ?? [])].reverse();
    const entries = pages.flatMap((page) => page.entries);
    return {
      entries,
      sessions: new Map(
        pages.flatMap((page) => page.sessions.map((s) => [s.id, s])),
      ),
      runs: new Map(
        pages.flatMap((page) => page.runs.map((run) => [run.id, run])),
      ),
      comparisons: new Map(
        pages.flatMap((page) =>
          (page.comparisons ?? []).map((item) => [item.id, item]),
        ),
      ),
      topicPreviews: new Map(
        pages.flatMap((page) => Object.entries(page.topicPreviews ?? {})),
      ),
      hasMainMessages: entries.some((entry) => entry.kind === "main"),
    };
  }, [view.data?.pages]);
  const latestPage = view.data?.pages[0];
  const lastChatRef = useRef(latestPage?.chat);
  if (latestPage?.chat) lastChatRef.current = latestPage.chat;
  const chatMeta = latestPage?.chat ?? lastChatRef.current;
  const channel = chatMeta?.channel;
  const botChat = channel === "feishu";
  const { data: feishu } = useFeishuChannel(visible && botChat);
  const activeFeishuBot = feishu?.bots?.find((b) => b.chatId === chatId);
  const feishuActiveHere = feishu
    ? activeFeishuBot
      ? feishu.enabled && activeFeishuBot.enabled
      : feishu.chatId === chatId && feishu.enabled && !feishu.paused
    : false;
  const feishuHistoryChat = feishu
    ? feishu.bots?.length
      ? !activeFeishuBot && feishu.bots.every((b) => !b.enabled)
      : feishu.chatId !== chatId
    : false;
  const stop = useMutation({
    mutationFn: (runId: string) => api(`/runs/${runId}/stop`, {}),
    onError: (error) => toast.error(error.message),
  });
  const sourceTopic = useMutation({
    mutationFn: ({
      runId,
      sourceTopicId,
    }: Pick<TimelineEntry, "runId" | "sourceTopicId">) =>
      sourceTopicId
        ? queryClient.fetchQuery(sessionQuery(sourceTopicId))
        : api<SessionView>(`/chats/${chatId}/topics`, { sourceRunId: runId }),
    onSuccess: (topic, { sourceTopicId }) => {
      if (!sourceTopicId) {
        void queryClient.invalidateQueries({ queryKey: ["chat", chatId] });
        void queryClient.invalidateQueries({ queryKey: ["overview"] });
      }
      onOpenTopic(topic);
    },
    onError: (error) => toast.error(error.message),
  });
  const main = latestPage?.sessions.find((session) => session.kind === "main");
  const linkedNotes = useLinkedNotes(main?.id, enabled);
  const readCursor = view.hasPreviousPage ? undefined : latestPage?.cursor;
  useEffect(() => {
    if (
      visible &&
      !inlineTopic &&
      !preview.file &&
      main &&
      hasMainMessages &&
      readCursor !== undefined
    )
      onRead(main.id, readCursor);
  }, [
    main?.id,
    visible,
    inlineTopic,
    preview.file,
    hasMainMessages,
    readCursor,
    onRead,
  ]);
  const panel = useRef<HTMLDivElement>(null);
  const onSent = useEventCallback(
    (result: Run | Comparison, launchedFromTopicId?: string) => {
      if (!launchedFromTopicId) {
        if (!inlineTopic) {
          setAnchor(undefined);
          requestAnimationFrame(() => scroller.current?.scrollToEnd());
        }
        return;
      }
      if (!("operation" in result) || result.operation !== "topic") return;
      const root = panel.current;
      if (
        preferences.openNewTopicOnCreate &&
        enabled &&
        inlineTopic === launchedFromTopicId &&
        root &&
        (document.activeElement === document.body ||
          root.contains(document.activeElement))
      ) {
        onExpand(result.sessionId);
      } else toast.success(t("chat.topicCreated"));
    },
  );
  const topicToReveal = externalReveal ? revealTopic : returnToTopic;
  const mainRuns = useMemo(
    () =>
      entries
        .filter((entry) => entry.kind === "main")
        .map((entry) => liveRuns.get(entry.runId) ?? runs.get(entry.runId))
        .filter((run): run is Run => !!run),
    [entries, liveRuns, runs],
  );
  const hasActiveMainDelegations = useMemo(
    () =>
      selectSessionDelegations(delegations, main?.id, mainRuns).some((d) =>
        isDelegatedRunActive(d.status),
      ),
    [delegations, main?.id, mainRuns],
  );
  const requestsByRun = useMemo(() => {
    const map = new Map<string, Request[]>();
    for (const request of overview?.requests ?? emptyRequests) {
      const list = map.get(request.runId);
      if (list) list.push(request);
      else map.set(request.runId, [request]);
    }
    return map;
  }, [overview?.requests]);
  const resolvedQuestionsByRun = useMemo(
    () => groupResolvedQuestionsByRun(view.data?.pages),
    [view.data?.pages],
  );
  const resolvedApprovalsByRun = useMemo(() => {
    if (!isPeerMode()) return undefined;
    const map = new Map<string, Request[]>();
    const seen = new Set<string>();
    for (const page of view.data?.pages ?? []) {
      for (const req of page.requests ?? []) {
        if (
          req.kind !== "approval" ||
          req.status === "pending" ||
          seen.has(req.id)
        )
          continue;
        seen.add(req.id);
        const list = map.get(req.runId);
        if (list) list.push(req);
        else map.set(req.runId, [req]);
      }
    }
    return map;
  }, [view.data?.pages]);
  const mainQuestions = useMemo(
    () => selectSessionQuestions(overview?.requests, main?.id, mainRuns),
    [overview?.requests, main?.id, mainRuns],
  );
  const dockedMainQuestionIds = useMemo(
    () =>
      inlineTopic
        ? undefined
        : mainQuestions.length
          ? new Set(mainQuestions.map((request) => request.id))
          : emptyRequestIds,
    [inlineTopic, mainQuestions],
  );
  const findScope = useMemo(
    () => ({ kind: "chat" as const, chatId }),
    [chatId],
  );
  const loadedOrder = useMemo(() => entries.map(timelineKey), [entries]);
  const computeLocalHits = useCallback(
    (q: string): FindEntryHit[] => {
      const out: FindEntryHit[] = [];
      for (const entry of entries) {
        if (entry.comparisonId) {
          const comparison = comparisons.get(entry.comparisonId);
          if (!comparison) continue;
          const count = countTextOccurrences(comparison.message.input, q);
          if (count > 0) out.push({ entryId: comparison.id, count });
          continue;
        }
        const run = liveRuns.get(entry.runId) ?? runs.get(entry.runId);
        if (!run) continue;
        if (entry.kind === "topic") {
          const count = countLocalTopicCardMatches(
            run,
            topicPreviews.get(entry.sessionId) ?? [],
            entry.replyCount,
            q,
          );
          if (count > 0) out.push({ entryId: entry.runId, count });
        } else {
          const count = countLocalRunMatches(run, q);
          if (count > 0) out.push({ entryId: entry.runId, count });
        }
      }
      return out;
    },
    [entries, comparisons, liveRuns, runs, topicPreviews],
  );
  const chatFindKey =
    !inlineTopic && findRequest?.scopeId === `chat:${chatId}`
      ? findRequest.key
      : 0;
  const find = useConversationFind({
    scope: findScope,
    active: enabled && visible && !inlineTopic && !preview.file,
    focused: focusedPane ?? (enabled && visible),
    findRequestKey: chatFindKey,
    onFindHandled,
    loadedOrder,
    computeLocalHits,
    hasNewer: Boolean(view.hasPreviousPage),
    onNeedAnchor: setAnchor,
  });
  useFocusComposer(
    panel,
    !inlineTopic && !find.open && !!latestPage ? focus : false,
    onFocused,
  );
  const queuedRuns = useMemo(() => {
    const items = overview?.runs.filter(
      (r) => r.sessionId === main?.id && r.status === "queued",
    );
    return items?.length ? items : emptyRuns;
  }, [overview?.runs, main?.id]);
  const openInlineTopicTool = useCallback(
    (
      kind: Parameters<TopicConversationProps["onOpenTool"]>[0],
      sessionId: string,
    ) => onOpenTopicTool(chatId, sessionId, kind),
    [onOpenTopicTool, chatId],
  );
  const handleReplyFocus = useCallback(() => setWritingChat(false), []);
  const handleEditTopic = useEventCallback((session: Session, message: Run) => {
    onOpenTopic({ session, root: message });
    composer?.edit(session.id, message);
  });
  const handleOpenHandoffTopic = useEventCallback((run: Run) => {
    if (inlineTopic) onExpand(run.sessionId);
    else
      onOpenRun(
        {
          chatId: run.chatId,
          sessionId: run.sessionId,
          runId: run.id,
          agentId: run.agentId,
          topic: true,
        },
        run.input,
      );
  });
  const collapseTopic = useEventCallback(() => {
    setReturnToTopic(inlineTopic);
    onSelectTopic(agent.id, chatId);
  });
  const topicLauncher = useMemo(
    () =>
      inlineTopic
        ? {
            topicId: inlineTopic,
            backButton: (
              <InputGroupButton
                size="icon-sm"
                aria-label={t("chat.collapseTopic")}
                title={t("chat.collapseTopic")}
                className="topic-collapse text-muted-foreground"
                onClick={collapseTopic}
              >
                <Minimize2 />
              </InputGroupButton>
            ),
          }
        : undefined,
    [inlineTopic, collapseTopic, t],
  );
  useUnreadStart({
    active: enabled && !inlineTopic,
    ready: !!overview && !!latestPage,
    suppressed: externalReveal || !!returnToTopic || !!anchor || find.open,
    readCursor: lastReadCursor,
    unreadSequence,
    latestCursor: readCursor,
    runs: mainRuns,
    view,
  });
  useRevealEntry(
    panel,
    revealComparison ||
      revealRun ||
      (topicToReveal &&
        entries.find(
          (entry) =>
            entry.sessionId === topicToReveal ||
            entry.sourceTopicId === topicToReveal,
        )?.runId),
    enabled && !!overview && (externalReveal || !!returnToTopic),
    view,
    externalReveal ? onRevealed : onReturned,
    externalReveal ? (visible ? focusRevealedEntry : false) : "expand",
    externalReveal ? revealKey : undefined,
    revealRun && !revealComparison && !revealTopic ? "start" : "center",
    {
      anchor,
      target: revealComparison || revealRun || topicToReveal,
      setAnchor,
    },
  );
  if (!overview || !chatMeta)
    return view.error ? (
      <ErrorNotice error={view.error} retry={() => void view.refetch()} />
    ) : (
      <Loading />
    );
  const { taskId } = chatMeta;
  const source = delegations?.source;
  const sender = overview.agents.find((item) => item.id === source?.agentId);
  const activeRun = overview.runs.find(
    (r) => r.sessionId === main?.id && active(r.status),
  );
  const latestMainRun = mainRuns.at(-1);
  const pausedMainRun = overview.runs.find(
    (run) => run.sessionId === main?.id && run.status === "paused",
  );
  const resumableMainRun =
    pausedMainRun ??
    (!activeRun && latestMainRun && canContinueRun(latestMainRun, main)
      ? latestMainRun
      : undefined);
  return (
    <div
      className={inlineTopic ? "chat-panel chat-topic-view" : "chat-panel"}
      ref={panel}
    >
      {chatMeta.localOnly && (
        <span className="self-start px-3 text-xs text-muted-foreground">
          仅本机可见
        </span>
      )}
      <div key={inlineTopic ? "topic" : "list"} className="chat-view-content">
        {inlineTopic ? (
          <ChatTopicView
            {...props}
            sessionId={inlineTopic}
            focusedPane={focusedPane}
            findRequestKey={
              findRequest?.scopeId === `topic:${inlineTopic}`
                ? findRequest.key
                : 0
            }
            onFindHandled={onFindHandled}
            lastReadCursor={expandedTopicReadCursor}
            unreadSequence={expandedTopicUnreadSequence}
            compactReply={writingChat}
            onReplyFocus={handleReplyFocus}
            onSelect={onExpand}
            onCollapseTopic={collapseTopic}
            onOpenTool={openInlineTopicTool}
          />
        ) : (
          <>
            {source && (
              <div className="flex shrink-0 items-center border-b px-3 py-1">
                {source.deviceId ? (
                  <span className="inline-flex min-w-0 items-center gap-1.5 py-1 text-xs text-muted-foreground">
                    <Monitor className="size-3.5 shrink-0" aria-hidden />
                    <span className="truncate">
                      {t("chat.delegatedFromRemote", {
                        device: source.deviceName || source.deviceId,
                        agent: source.agentName || t("chat.delegationAgent"),
                      })}
                    </span>
                  </span>
                ) : (
                  <Button
                    variant="ghost"
                    size="sm"
                    className="min-w-0"
                    onClick={() => onOpenRun(source, source.title)}
                  >
                    <ArrowLeft data-icon="inline-start" />
                    <span className="truncate">
                      {sender
                        ? t("chat.backToDelegationBy", { agent: sender.name })
                        : t("chat.backToDelegation")}
                    </span>
                  </Button>
                )}
              </div>
            )}
            {taskId && (
              <div className="flex shrink-0 items-center border-b px-3 py-1">
                <Button
                  variant="ghost"
                  size="sm"
                  onClick={() => onLocateTask(taskId)}
                >
                  <ArrowLeft data-icon="inline-start" />
                  {t("tasks.backToTask")}
                </Button>
              </div>
            )}
            {channel && (
              <div className="flex shrink-0 items-center justify-between gap-2 border-b px-3 py-1">
                <span className="text-xs text-muted-foreground">
                  {t(
                    botChat
                      ? "channels.privateChat"
                      : entries.some((entry) => entry.kind === "topic") &&
                          !entries.some((entry) => entry.kind === "main")
                        ? "personal.topicConversation"
                        : "personal.conversation",
                  )}
                </span>
                <Button
                  variant="ghost"
                  size="sm"
                  onClick={() => onLocateChannel(channel)}
                >
                  {t("channels.settings")}
                </Button>
              </div>
            )}
            {linkedNotes.length > 0 && (
              <div className="topic-toolbar">
                <ConversationNoteLinks notes={linkedNotes} />
              </div>
            )}
            <div className="relative flex min-h-0 flex-1 flex-col overflow-hidden">
              {!preview.file && (
                <ConversationFindBar
                  open={find.open}
                  query={find.query}
                  current={find.current}
                  total={find.total}
                  searching={find.searching}
                  placeholder={t("conversationFind.placeholderChat")}
                  inputRef={find.inputRef}
                  onQueryChange={find.onQueryChange}
                  onNext={find.onNext}
                  onPrevious={find.onPrevious}
                  onClose={find.onClose}
                />
              )}
              {!latestPage ? (
                view.error ? (
                  <ErrorNotice
                    error={view.error}
                    retry={() => void view.refetch()}
                  />
                ) : (
                  <Loading />
                )
              ) : (
                <ConversationFindContext.Provider value={find.contextValue}>
                  <MessageTimeline
                    items={entries}
                    historyAnchor={anchor}
                    itemKey={timelineKey}
                    className="chat-history"
              busy={
                view.isFetchingNextPage ||
                (!!activeRun && isWorking(activeRun.status))
              }
              inert={!!preview.file}
              overlay={<ImagePreview />}
              onLoadNewer={
                view.hasPreviousPage
                  ? () => void view.fetchPreviousPage({ cancelRefetch: false })
                  : undefined
              }
              loadingNewer={view.isFetching}
              onLatest={anchor ? () => setAnchor(undefined) : undefined}
              onLoadEarlier={
                view.hasNextPage && !view.isFetching && !view.error
                  ? () => void view.fetchNextPage({ cancelRefetch: false })
                  : undefined
              }
              notice={
                view.error && (
                  <ErrorNotice
                    error={view.error}
                    retry={() =>
                      void (view.isFetchPreviousPageError
                        ? view.fetchPreviousPage()
                        : view.isFetchNextPageError
                          ? view.fetchNextPage()
                          : view.refetch())
                    }
                  />
                )
              }
              empty={
                <Empty>
                  <EmptyHeader>
                    <EmptyMedia variant="icon">
                      <MessageCircle />
                    </EmptyMedia>
                    <EmptyTitle>
                      {channel
                        ? t(
                            feishuHistoryChat
                              ? "channels.history"
                              : botChat
                                ? "channels.firstMessage"
                                : "personal.first",
                          )
                        : t("chat.welcome", { name: agent.name })}
                    </EmptyTitle>
                    {!channel && (
                      <EmptyDescription>
                        {t("chat.description")}
                      </EmptyDescription>
                    )}
                  </EmptyHeader>
                  {!channel && (
                    <EmptyContent className="flex-row flex-wrap justify-center">
                      <Badge variant="outline">
                        {providers.data?.find(
                          (provider) => provider.id === agent.profile.provider,
                        )?.name ?? agent.profile.provider}
                      </Badge>
                      <Badge variant="outline">{t("common.local")}</Badge>
                      <Badge
                        variant="outline"
                        className="max-w-full"
                        title={
                          agent.profile.roots.find(
                            (r) => r.id === agent.profile.primaryRootId,
                          )?.path
                        }
                      >
                        <span className="truncate">
                          {agent.profile.roots
                            .find((r) => r.id === agent.profile.primaryRootId)
                            ?.path.split(/[\\/]/)
                            .pop()}
                        </span>
                      </Badge>
                    </EmptyContent>
                  )}
                </Empty>
              }
            >
              {(entry) => {
                const comparison =
                  entry.comparisonId && comparisons.get(entry.comparisonId);
                if (comparison) {
                  return (
                    <ComparisonMessage
                      key={comparison.id}
                      comparison={comparison}
                      enabled={enabled}
                      agents={overview.agents}
                      requests={overview.requests}
                      archived={agent.archived}
                      onOpenTopic={onOpenComparisonTopic}
                      onOpenFile={onOpenFile}
                      onQuote={quoteMessage}
                      onForward={onForward}
                    />
                  );
                }
                const run = liveRuns.get(entry.runId) ?? runs.get(entry.runId);
                const session = sessions.get(entry.sessionId);
                if (!run || !session) return null;
                const topicDelegationSource =
                  entry.kind === "topic"
                    ? delegations?.sources?.[session.id]
                    : undefined;
                const topicDelegationSenderName =
                  topicDelegationSource && !topicDelegationSource.deviceId
                    ? (overview.agents.find(
                        (item) => item.id === topicDelegationSource.agentId,
                      )?.name ?? topicDelegationSource.agentName)
                    : topicDelegationSource?.agentName;
                return entry.kind === "topic" ? (
                  <Topic
                    key={entry.runId}
                    session={session}
                    root={run}
                    agent={agent}
                    activeRuns={overview.runs}
                    replyCount={entry.replyCount}
                    previewRuns={topicPreviews.get(session.id)}
                    previewUpdatedAt={view.dataUpdatedAt}
                    enabled={enabled}
                    selected={openTopics.includes(session.id)}
                    pinned={pinnedTopicIds.has(session.id)}
                    delegationSource={topicDelegationSource}
                    delegationSenderName={topicDelegationSenderName}
                    onPinnedChange={onPinTopic}
                    onExpand={botChat ? undefined : onExpand}
                    onOpen={onOpenTopic}
                    onQuote={onOpenTopic}
                    onForward={onForward}
                    onEdit={handleEditTopic}
                    onOpenRun={onOpenRun}
                  />
                ) : (
                  <RunContent
                    key={entry.runId}
                    run={run}
                    agent={agent}
                    session={session}
                    onOpenFile={onOpenFile}
                    agents={overview.agents}
                    delegatedRuns={delegations?.outgoing[run.id]}
                    onOpenRun={onOpenRun}
                    onOpenAgent={onOpenAgent}
                    requests={requestsByRun.get(run.id) ?? emptyRequests}
                    resolvedQuestions={resolvedQuestionsByRun.get(run.id)}
                    resolvedApprovals={resolvedApprovalsByRun?.get(run.id)}
                    dockedRequestIds={dockedMainQuestionIds}
                    sessionBusy={!!activeRun}
                    canRecover={entry.runId === latestMainRun?.id}
                    onQuote={botChat ? undefined : quoteMessage}
                    onForward={onForward}
                    onEdit={botChat || !edit ? undefined : editMessage}
                    sourceTopicId={entry.sourceTopicId}
                    onOpenSourceTopic={
                      !botChat &&
                      run.status === "completed" &&
                      !run.superseded &&
                      (entry.sourceTopicId || !agent.archived)
                        ? sourceTopic.mutate
                        : undefined
                    }
                    openingSourceTopic={sourceTopic.isPending}
                  />
                );
              }}
                  </MessageTimeline>
                </ConversationFindContext.Provider>
              )}
            </div>
          </>
        )}
      </div>
      {botChat ? (
        <div className="chat-composer-wrap">
          <ActiveDelegationsBar
            chatId={chatId}
            sessionId={main?.id}
            delegations={delegations}
            sessionRuns={mainRuns}
            agents={overview.agents}
            requests={overview.requests}
            onOpenRun={onOpenRun}
          />
          {!inlineTopic && (
            <PendingQuestionPanel
              requests={mainQuestions}
              runs={mainRuns}
              visible={enabled}
            />
          )}
          <QueuedMessages
            runs={queuedRuns}
            activeRun={activeRun}
            queuePaused={main?.queuePaused}
            disabled={agent.archived}
          />
          <div className="flex flex-wrap items-center justify-center gap-2">
            {topicLauncher?.backButton}
            {feishuActiveHere && (
              <p className="text-xs text-muted-foreground">
                {t("channels.continueInFeishu")}
              </p>
            )}
            {activeRun &&
              (isWorking(activeRun.status) ||
                activeRun.status === "waiting_user") && (
                <Button
                  variant="outline"
                  size="sm"
                  disabled={stop.isPending || activeRun.status === "cancelling"}
                  onClick={() => stop.mutate(activeRun.id)}
                >
                  {t("chat.stop")}
                </Button>
              )}
          </div>
        </div>
      ) : (
        <div
          className="chat-composer-wrap"
          onFocusCapture={(event) => {
            if (inlineTopic && !event.target.closest(".topic-collapse"))
              setWritingChat(true);
          }}
          onDropCapture={(event) => {
            if (inlineTopic && hasDraggedFiles(event.dataTransfer))
              setWritingChat(true);
          }}
        >
          <ActiveDelegationsBar
            chatId={chatId}
            sessionId={main?.id}
            delegations={delegations}
            sessionRuns={mainRuns}
            agents={overview.agents}
            requests={overview.requests}
            onOpenRun={onOpenRun}
          />
          {!inlineTopic && (
            <PendingQuestionPanel
              requests={mainQuestions}
              runs={mainRuns}
              visible={enabled}
            />
          )}
          <Composer
            agentId={agent.id}
            agents={overview.agents}
            chatId={chatId}
            topicLauncher={topicLauncher}
            compact={inlineTopic ? !writingChat : undefined}
            session={main}
            profile={agent.profile}
            activeRun={activeRun}
            resumableRun={resumableMainRun}
            queuedRuns={queuedRuns}
            hasActiveDelegations={hasActiveMainDelegations}
            hasHistory={
              Boolean(main) &&
              (mainRuns.some((run) => isSettledHistoryStatus(run.status)) ||
                Boolean(view.hasNextPage))
            }
            archived={agent.archived}
            visible={enabled}
            onSent={onSent}
            onOpenHandoffTopic={handleOpenHandoffTopic}
          />
        </div>
      )}
    </div>
  );
}
