import {
  memo,
  useCallback,
  useContext,
  useEffect,
  useMemo,
  useRef,
  useState,
  type ReactNode,
} from "react";
import {
  useInfiniteQuery,
  useQuery,
  type InfiniteData,
  type UseInfiniteQueryResult,
} from "@tanstack/react-query";
import { AnimatePresence, motion } from "motion/react";
import { useTranslation } from "react-i18next";
import {
  ArrowLeft,
  ChevronRight,
  CornerUpLeft,
  EllipsisVertical,
  Maximize2,
  MessageCircle,
  Minimize2,
  Monitor,
  Pin,
} from "lucide-react";
import { active, api, fetchLocalOverview, isPeerMode } from "@/api/client";
import type {
  Agent,
  DelegationTarget,
  Overview,
  Request,
  Run,
  Session,
  SessionRuns,
  SessionView,
  TopicOpening,
  TopicSource,
  MessageQuote,
} from "@/api/types.gen";
import { ErrorNotice, Loading } from "@/components/common";
import { Button } from "@/components/ui/button";
import {
  type MessagePositions,
  MessageScrollerItem,
  MessageScrollerProvider,
  MessageTimeline,
  useMessageScroller,
} from "@/components/ui/message-scroller";
import { AgentAvatar } from "@/features/agents/AgentAvatar";
import { useGitRoots } from "@/features/diff/useGitRoots";
import {
  ConversationNoteLinks,
  useLinkedNotes,
} from "@/features/tasks/ConversationNoteLinks";
import { usePrefersReducedMotion } from "@/hooks/usePrefersReducedMotion";
import { cn } from "@/lib/utils";
import { Composer } from "./Composer";
import { isSettledHistoryStatus } from "./composerActions";
import type { OpenChatFile } from "./ChatResponse";
import { ComposerContext } from "./ComposerContext";
import { displayChatTitle } from "./conversationTitle";
import {
  ImagePreview,
  ImagePreviewProvider,
  useImagePreview,
} from "./ImagePreview";
import type { MessageActionHandlers } from "./MessageActions";
import { Item, ItemContent, ItemGroup, ItemMedia } from "@/components/ui/item";
import { Separator } from "@/components/ui/separator";
import { UserMessage } from "./UserMessage";
import { canRecoverRun, RunRecoveryButton } from "./RunRecoveryButton";
import { canContinueRun } from "./runControls";
import { canEditSentMessage, RunContent } from "./RunContent";
import {
  PendingQuestionPanel,
  selectSessionQuestions,
} from "./PendingQuestionPanel";
import { groupResolvedQuestionsByRun } from "./questionState";
import { isWorking, RunStatus } from "./RunStatus";
import { useRevealEntry } from "./useRevealEntry";
import { useUnreadStart } from "./useUnreadStart";
import type { OpenRun } from "./DelegatedTasks";
import {
  ActiveDelegationsBar,
  isDelegatedRunActive,
  selectSessionDelegations,
} from "./ActiveDelegationsBar";
import { useEventCallback } from "@/hooks/useEventCallback";
import { useFocusComposer } from "./useFocusComposer";
import { TopicOpeningContent, TopicSourceContent } from "./TopicSourceContent";
import { buildTopicPreview } from "./topicPreview";
import { WaitingDependencies } from "./WaitingDependencies";
import { formatChannelOrigin } from "./conversationTitle";
import {
  chatDelegationsQuery,
  conversationIntent,
  sessionQuery,
  topicPreviewQuery,
  topicHistoryQuery,
  useChatActivity,
} from "./queries";
import {
  ConversationFindBar,
  useConversationFind,
} from "./ConversationFindBar";
import {
  countLocalRunMatches,
  countLocalTopicSourceMatches,
  type FindEntryHit,
} from "./conversationFindModel";

type TopicProps = {
  session: Session;
  root: Run;
  agent: Agent;
  activeRuns: Run[];
  replyCount: number;
  previewRuns?: Run[];
  previewUpdatedAt?: number;
  enabled: boolean;
};

function mergeTopicRuns(
  sessionId: string,
  root: Run | undefined,
  history: Run[],
  activeRuns: Run[],
) {
  // A replacement can reach the runs query before the root metadata refreshes.
  const runs = new Map<number, Run>(
    root && !root.superseded ? [[root.sequence, root]] : [],
  );
  for (const run of history) runs.set(run.sequence, run);
  for (const run of activeRuns) {
    if (
      run.sessionId === sessionId &&
      (active(run.status) ||
        run.status === "paused" ||
        (run.status === "queued" && run.id === root?.id))
    )
      runs.set(run.sequence, run);
  }
  return [...runs.values()].sort((a, b) => a.sequence - b.sequence);
}

function TopicUserAvatar() {
  return (
    <span className="topic-avatar" aria-hidden="true">
      <svg viewBox="0 0 20 20" fill="currentColor">
        <circle cx="10" cy="7.4" r="3.2" />
        <path d="M3.6 20v-1.4c0-3.42 2.86-6.2 6.4-6.2s6.4 2.78 6.4 6.2V20Z" />
      </svg>
    </span>
  );
}

export function topicTitle(session: Session, root?: Run) {
  return (
    session.title ||
    root?.input ||
    root?.quote?.text ||
    root?.attachments[0]?.name ||
    root?.references?.[0]?.name
  );
}

const emptyRuns: Run[] = [];

export const Topic = memo(function Topic({
  selected,
  pinned,
  delegationSource,
  delegationSenderName,
  onPinnedChange,
  onExpand,
  onOpen,
  onQuote,
  onForward,
  onEdit,
  onOpenRun,
  ...props
}: TopicProps & {
  selected: boolean;
  pinned: boolean;
  delegationSource?: DelegationTarget;
  delegationSenderName?: string;
  onPinnedChange: (sessionId: string, pinned: boolean) => void;
  onExpand?: (sessionId: string) => void;
  onOpen: (view: SessionView) => void;
  onQuote: (view: SessionView, message: MessageQuote) => void;
  onForward?: (message: MessageQuote) => void;
  onEdit: (session: Session, message: Run) => void;
  onOpenRun?: OpenRun;
}) {
  const { t } = useTranslation();
  const { session, root, agent, activeRuns, previewRuns, previewUpdatedAt } =
    props;
  const handleOpen = useCallback(
    () => onOpen({ session, root }),
    [onOpen, session, root],
  );
  const handleQuote = useCallback(
    (message: MessageQuote) => onQuote({ session, root }, message),
    [onQuote, session, root],
  );
  const handleEdit = useCallback(
    (message: Run) => onEdit(session, message),
    [onEdit, session],
  );
  const handleExpand = useCallback(
    () => onExpand?.(session.id),
    [onExpand, session.id],
  );
  const query = useQuery({
    ...topicPreviewQuery(session.id),
    initialData: previewRuns ? { runs: previewRuns, cursor: 0 } : undefined,
    initialDataUpdatedAt: previewRuns ? previewUpdatedAt : undefined,
    subscribed: props.enabled,
    enabled:
      props.enabled &&
      (props.replyCount > 0 ||
        activeRuns.some(
          (run) =>
            run.sessionId === session.id &&
            run.id !== root.id &&
            active(run.status),
        )),
  });
  const runs = useMemo(
    () => mergeTopicRuns(session.id, root, query.data?.runs ?? [], activeRuns),
    [session.id, root, query.data?.runs, activeRuns],
  );
  const intent = conversationIntent(session.chatId, session.id);
  const latest = runs.at(-1) ?? root;
  const preview = useMemo(
    () =>
      buildTopicPreview({
        root,
        runs,
        replyCount: props.replyCount,
        previewLoaded: !query.isPending,
      }),
    [root, runs, props.replyCount, query.isPending],
  );
  const title = topicTitle(session, root) || t("chat.topic");
  const channelSource = formatChannelOrigin(session.channel, t);
  const channelDelivery =
    latest.channel &&
    (latest.channel.status !== "pending" || !active(latest.status))
      ? latest.channel
      : undefined;
  const delegationOriginLabel = delegationSource
    ? delegationSource.deviceId
      ? t("chat.delegatedFromRemote", {
          device: delegationSource.deviceName || delegationSource.deviceId,
          agent: delegationSource.agentName || t("chat.delegationAgent"),
        })
      : t("chat.delegatedFromAgent", {
          agent:
            delegationSenderName ||
            delegationSource.agentName ||
            t("chat.delegationAgent"),
        })
    : "";
  return (
    <MessageScrollerItem
      className={cn("topic-thread", selected && "is-selected")}
      data-session-id={session.id}
      data-status={latest.status}
    >
      {(channelSource || root.channel || delegationOriginLabel) && (
        <p className="text-right text-xs text-muted-foreground">
          {channelSource ||
            (root.channel ? t("channels.fromChannel") : delegationOriginLabel)}
        </p>
      )}
      <UserMessage
        sessionId={session.id}
        message={root}
        archived={agent.archived}
        onQuote={handleQuote}
        onForward={onForward}
        onEdit={
          !agent.archived &&
          canEditSentMessage(root) &&
          !activeRuns.some(
            (run) => run.sessionId === session.id && active(run.status),
          )
            ? () => handleEdit(root)
            : undefined
        }
        footerActions={
          !agent.archived && (
            <Button
              type="button"
              variant="ghost"
              size="icon-xs"
              aria-pressed={pinned}
              aria-label={t("chat.pinTopic")}
              title={t(pinned ? "agents.unpinConversation" : "chat.pinTopic")}
              onClick={() => onPinnedChange(session.id, !pinned)}
            >
              <Pin className={cn(pinned && "fill-current")} />
            </Button>
          )
        }
      >
        <Separator />
        {preview.items.length > 0 && (
          <button
            className="topic-open"
            aria-label={t("chat.openTopic", { title })}
            aria-expanded={selected}
            aria-controls={
              selected
                ? `panel-${encodeURIComponent(`topic:${session.id}`)}`
                : undefined
            }
            onClick={handleOpen}
            {...intent}
          >
            {preview.hasEarlier && (
              <span className="topic-preview-earlier">
                <span className="topic-preview-earlier-rail" aria-hidden="true">
                  <EllipsisVertical size={13} />
                </span>
                <span className="topic-preview-earlier-label">
                  {preview.hiddenCount !== undefined
                    ? t("chat.viewEarlierRepliesCount", {
                        count: preview.hiddenCount,
                      })
                    : t("chat.viewEarlierReplies")}
                  <ChevronRight size={12} aria-hidden="true" />
                </span>
              </span>
            )}
            <ItemGroup className="topic-previews">
              {preview.items.map((message) => (
                <Item
                  size="xs"
                  className="topic-preview flex-nowrap items-start border-0 p-0"
                  key={message.id}
                >
                  <ItemMedia className="topic-preview-media">
                    {message.user ? (
                      <TopicUserAvatar />
                    ) : (
                      <AgentAvatar agent={agent} size="sm" />
                    )}
                  </ItemMedia>
                  <ItemContent className="min-w-0">
                    <span className="topic-preview-body">
                      {!message.user && (
                        <span className="topic-preview-author">
                          {agent.name}
                        </span>
                      )}
                      <span className="topic-preview-text">{message.text}</span>
                    </span>
                  </ItemContent>
                </Item>
              ))}
            </ItemGroup>
          </button>
        )}
        {latest.status === "queued" && latest.waitingOn?.length ? (
          <WaitingDependencies
            run={latest}
            compact
            disabled={agent.archived}
            onEdit={!agent.archived ? handleEdit : undefined}
            onOpenRun={onOpenRun}
          />
        ) : null}
        {query.error && (
          <ErrorNotice error={query.error} retry={() => void query.refetch()} />
        )}
        <div className="topic-actions">
          <Button
            type="button"
            variant="ghost"
            size="sm"
            className="topic-reply-button"
            onClick={handleOpen}
            {...intent}
          >
            <MessageCircle data-icon="inline-start" />
            {t("chat.replyAction")}
          </Button>
          {latest.status !== "completed" &&
            !(latest.status === "queued" && latest.waitingOn?.length) && (
              <RunStatus
                status={latest.status}
                label={
                  latest.pauseRequested ? t("chat.pausingReply") : undefined
                }
                iconOnly={isWorking(latest.status)}
              />
            )}
          {channelDelivery && (
            <span
              role="status"
              className={cn(
                "text-xs",
                channelDelivery.status === "failed"
                  ? "text-destructive"
                  : channelDelivery.status === "unknown"
                    ? "text-(--status-attention)"
                    : "text-muted-foreground",
              )}
            >
              {t(`channels.reply.${channelDelivery.status}`)}
            </span>
          )}
          {!agent.archived &&
            !latest.channel &&
            !latest.superseded &&
            canRecoverRun(latest.status) && (
              <RunRecoveryButton
                key={latest.id}
                run={latest}
                session={session}
              />
            )}
          {onExpand && (
            <Button
              type="button"
              variant="ghost"
              size="icon-xs"
              className="topic-expand ms-auto"
              aria-label={t("chat.expandTopic")}
              title={t("chat.expandTopic")}
              onClick={handleExpand}
              {...intent}
            >
              <Maximize2 />
            </Button>
          )}
        </div>
      </UserMessage>
    </MessageScrollerItem>
  );
});

export type TopicConversationProps = {
  compactReply?: boolean;
  positions: MessagePositions;
  chatId?: string;
  sessionId: string;
  agent: Agent;
  onForward: (message: MessageQuote) => void;
  onOpenFile: OpenChatFile;
  onOpenTool: (
    kind: "files" | "diff" | "terminal",
    sessionId: string,
    agentId: string,
  ) => void;
  onOpenRun: OpenRun;
  onOpenAgent: (id: string) => void;
  onOpenSiblingTopic?: (sessionId: string) => void;
  onCollapseTopic?: () => void;
  onLocate?: (session: Session) => void;
  onLocateChannel?: (channel: string) => void;
  focus: boolean | number;
  onFocused?: (key?: number) => void;
  revealKey?: number;
  revealRun?: string;
  onRevealed?: (key?: number) => void;
  visible: boolean;
  enabled: boolean;
  focusedPane?: boolean;
  findRequestKey?: number;
  onFindHandled?: (key: number) => void;
  lastReadCursor?: number;
  unreadSequence?: number;
  onRead: (sessionId: string, cursor: number) => void;
};

const cornerEase = [0.22, 1, 0.36, 1] as const;

function TopicCornerButton({
  icon,
  label,
  className,
  visible = true,
  onClick,
}: {
  icon: ReactNode;
  label: string;
  className?: string;
  visible?: boolean;
  onClick: () => void;
}) {
  const reduceMotion = usePrefersReducedMotion();
  const [hovered, setHovered] = useState(false);
  const [focused, setFocused] = useState(false);
  useEffect(() => {
    if (!visible) {
      setHovered(false);
      setFocused(false);
    }
  }, [visible]);
  const expanded = hovered || focused;
  return (
    <Button
      type="button"
      variant="ghost"
      size="sm"
      className={cn("topic-corner-action", className)}
      data-expanded={expanded || undefined}
      aria-label={label}
      onPointerEnter={(event) => {
        if (event.pointerType !== "touch") setHovered(true);
      }}
      onPointerLeave={() => setHovered(false)}
      onPointerCancel={() => setHovered(false)}
      onFocus={(event) => {
        if (event.currentTarget.matches(":focus-visible")) setFocused(true);
      }}
      onBlur={() => setFocused(false)}
      onClick={() => {
        setHovered(false);
        setFocused(false);
        onClick();
      }}
    >
      <span className="topic-corner-action-icon" aria-hidden="true">
        {icon}
      </span>
      <AnimatePresence initial={false}>
        {expanded && (
          <motion.span
            key="label"
            className="topic-corner-action-label"
            aria-hidden="true"
            initial={reduceMotion ? false : { width: 0, opacity: 0 }}
            animate={{ width: "auto", opacity: 1 }}
            exit={reduceMotion ? { opacity: 0 } : { width: 0, opacity: 0 }}
            transition={
              reduceMotion
                ? { duration: 0 }
                : {
                    width: { duration: 0.18, ease: cornerEase },
                    opacity: { duration: 0.12, ease: "easeOut" },
                  }
            }
          >
            <motion.span
              className="topic-corner-action-text"
              initial={reduceMotion ? false : { x: -4 }}
              animate={{ x: 0 }}
              exit={reduceMotion ? undefined : { x: -4 }}
              transition={
                reduceMotion
                  ? { duration: 0 }
                  : { duration: 0.18, ease: cornerEase }
              }
            >
              {label}
            </motion.span>
          </motion.span>
        )}
      </AnimatePresence>
    </Button>
  );
}

export const TopicConversation = memo(function TopicConversation(
  props: TopicConversationProps,
) {
  const { t } = useTranslation();
  const [anchorState, setAnchorState] = useState<{
    sessionId: string;
    anchor?: string;
  }>(() => ({
    sessionId: props.sessionId,
    anchor: props.positions.get(`topic:${props.sessionId}`)?.anchor,
  }));
  const anchor =
    anchorState.sessionId === props.sessionId
      ? anchorState.anchor
      : props.positions.get(`topic:${props.sessionId}`)?.anchor;
  const setAnchor = useCallback(
    (next?: string) =>
      setAnchorState({ sessionId: props.sessionId, anchor: next }),
    [props.sessionId],
  );
  const view = useQuery({
    ...sessionQuery(props.sessionId),
    enabled: props.enabled,
    subscribed: props.enabled,
  });
  const history = useInfiniteQuery({
    ...topicHistoryQuery(props.sessionId, anchor),
    enabled: props.enabled,
    subscribed: props.enabled,
  });
  useQuery({
    ...chatDelegationsQuery(props.chatId ?? ""),
    enabled: props.enabled && Boolean(props.chatId),
    subscribed: false,
  });
  if (!view.data)
    return (
      <section className="topic-conversation" aria-label={t("chat.topic")}>
        <div className="topic-timeline-wrap">
          {props.onCollapseTopic && (
            <div className="topic-floating-actions">
              <TopicCornerButton
                icon={<Minimize2 />}
                label={t("chat.collapseTopic")}
                className="topic-collapse"
                visible={props.visible}
                onClick={props.onCollapseTopic}
              />
            </div>
          )}
          <div className="min-h-0 flex-1">
            {view.error ? (
              <ErrorNotice
                error={view.error}
                retry={() => void view.refetch()}
              />
            ) : (
              <Loading />
            )}
          </div>
        </div>
      </section>
    );
  return (
    <MessageScrollerProvider
      active={props.enabled}
      historyId={`topic:${props.sessionId}`}
      positions={props.positions}
    >
      <ImagePreviewProvider>
        <TopicConversationContent
          {...props}
          {...view.data}
          query={history}
          anchor={anchor}
          setAnchor={setAnchor}
        />
      </ImagePreviewProvider>
    </MessageScrollerProvider>
  );
});

type TopicTimelineRow = Run | TopicSource | { opening: TopicOpening };

const topicRowKey = (row: TopicTimelineRow) =>
  "opening" in row ? "topic-opening" : "message" in row ? row.message.id : row.id;

function TopicConversationContent({
  query,
  anchor,
  setAnchor,
  onForward,
  onOpenFile,
  onOpenTool,
  onOpenRun,
  onOpenAgent,
  onOpenSiblingTopic,
  onCollapseTopic,
  onLocate,
  onLocateChannel,
  focus,
  onFocused,
  revealKey,
  revealRun,
  onRevealed,
  visible,
  enabled,
  focusedPane,
  findRequestKey = 0,
  onFindHandled,
  lastReadCursor = 0,
  unreadSequence = 0,
  onRead,
  ...props
}: TopicConversationProps &
  SessionView & {
    query: UseInfiniteQueryResult<InfiniteData<SessionRuns>>;
    anchor?: string;
    setAnchor: (id?: string) => void;
  }) {
  const { t } = useTranslation();
  const composer = useContext(ComposerContext);
  const preview = useImagePreview();
  const { session, agent } = props;
  const handoffFrom = session.handoffFrom;
  const { data: overview } = useChatActivity(session.chatId, enabled);
  const linkedNotes = useLinkedNotes(session.id, enabled);
  const { data: handoffSourceTitle } = useQuery({
    queryKey: ["overview"],
    queryFn: fetchLocalOverview,
    enabled: enabled && Boolean(handoffFrom),
    select: (data) => {
      if (!handoffFrom) return "";
      if (handoffFrom.kind === "topic") {
        return (
          data.conversations.find((item) => item.id === handoffFrom.sessionId)
            ?.title ?? ""
        );
      }
      const parentChat = data.chats.find((item) => item.id === session.chatId);
      return parentChat ? displayChatTitle(parentChat, t) : "";
    },
  });
  const { data: delegations } = useQuery({
    ...chatDelegationsQuery(session.chatId),
    enabled,
    subscribed: enabled,
  });
  const runs = useMemo(
    () =>
      mergeTopicRuns(
        session.id,
        query.hasNextPage ? undefined : props.root,
        query.data?.pages.flatMap((page) => page.runs) ?? [],
        query.hasPreviousPage ? [] : overview?.runs ?? [],
      ),
    [session.id, props.root, query.data?.pages, query.hasNextPage, query.hasPreviousPage, overview?.runs],
  );
  const gitRoots = useGitRoots(
    agent.id,
    undefined,
    session.workingCopyId || session.comparison ? session.id : undefined,
  );
  const cwd = session.roots.find(
    (root) => root.id === session.primaryRootId,
  )?.path;
  const readCursor =
    query.isSuccess && !query.hasPreviousPage
      ? query.data.pages[0]?.cursor
      : undefined;
  useEffect(() => {
    if (visible && !preview.file && readCursor !== undefined)
      onRead(session.id, readCursor);
  }, [session.id, visible, preview.file, readCursor, onRead]);
  const scroller = useMessageScroller();
  const rows = useMemo<TopicTimelineRow[]>(() => {
    if (query.hasNextPage) return runs;
    const head: TopicTimelineRow[] = [];
    if (props.source) head.push(props.source);
    if (session.opening?.brief.trim()) head.push({ opening: session.opening });
    return head.length > 0 ? [...head, ...runs] : runs;
  }, [props.source, session.opening, query.hasNextPage, runs]);
  const topicQuestions = useMemo(
    () => selectSessionQuestions(overview?.requests, session.id, runs),
    [overview?.requests, session.id, runs],
  );
  const resolvedQuestionsByRun = useMemo(
    () => groupResolvedQuestionsByRun(query.data?.pages),
    [query.data?.pages],
  );
  const resolvedApprovalsByRun = useMemo(() => {
    if (!isPeerMode()) return undefined;
    const map = new Map<string, Request[]>();
    const seen = new Set<string>();
    for (const page of query.data?.pages ?? []) {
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
  }, [query.data?.pages]);
  const dockedTopicQuestionIds = useMemo(
    () => new Set(topicQuestions.map((request) => request.id)),
    [topicQuestions],
  );
  const quote = composer?.quote;
  const edit = composer?.edit;
  const onQuote = useCallback(
    (message: MessageQuote) => quote?.(session.id, message),
    [session.id, quote],
  );
  const onEdit = useCallback(
    (run: Run) => edit?.(session.id, run),
    [session.id, edit],
  );
  const activeRun = overview?.runs.find(
    (run) => run.sessionId === session.id && active(run.status),
  );
  const latestRun = query.hasPreviousPage ? undefined : runs.at(-1);
  const pausedRun = overview?.runs.find(
    (run) => run.sessionId === session.id && run.status === "paused",
  );
  const resumableRun =
    pausedRun ??
    (!activeRun && latestRun && canContinueRun(latestRun, session)
      ? latestRun
      : undefined);
  const panel = useRef<HTMLElement>(null);
  const findScope = useMemo(
    () => ({ kind: "topic" as const, sessionId: session.id }),
    [session.id],
  );
  const loadedOrder = useMemo(() => rows.map(topicRowKey), [rows]);
  const computeLocalHits = useCallback(
    (q: string): FindEntryHit[] => {
      const out: FindEntryHit[] = [];
      for (const row of rows) {
        if ("opening" in row) {
          const needle = q.trim().toLowerCase();
          if (needle) {
            const hay = row.opening.brief.toLowerCase();
            let count = 0;
            let pos = 0;
            while ((pos = hay.indexOf(needle, pos)) !== -1) {
              count++;
              pos += needle.length;
            }
            if (count > 0) {
              out.push({
                entryId: "topic-opening",
                anchorId: props.root?.id,
                count,
              });
            }
          }
        } else if ("message" in row) {
          const count = countLocalTopicSourceMatches(row, q);
          if (count > 0) {
            out.push({
              entryId: row.message.id,
              anchorId: props.root?.id,
              count,
            });
          }
        } else {
          const count = countLocalRunMatches(row, q);
          if (count > 0) out.push({ entryId: row.id, count });
        }
      }
      return out;
    },
    [rows, props.root?.id],
  );
  const find = useConversationFind({
    scope: findScope,
    active: enabled && visible && !preview.file,
    focused: focusedPane ?? (enabled && visible),
    findRequestKey,
    onFindHandled,
    loadedOrder,
    computeLocalHits,
    hasNewer: Boolean(query.hasPreviousPage),
    onNeedAnchor: setAnchor,
  });
  useUnreadStart({
    active: enabled,
    ready: !!overview && !!query.data,
    suppressed: !!revealRun || !!anchor || find.open,
    sessionKey: session.id,
    readCursor: lastReadCursor,
    unreadSequence,
    latestCursor: readCursor,
    oldestPagedRunId: query.data?.pages.at(-1)?.runs.at(-1)?.id,
    runs,
    view: query,
  });
  useRevealEntry(
    panel,
    revealRun,
    enabled && !!overview && !!revealRun,
    query,
    onRevealed,
    visible,
    revealKey,
    "start",
    { anchor, target: revealRun, setAnchor },
  );
  useFocusComposer(panel, find.open ? false : focus, onFocused);
  const queuedRuns = useMemo(() => {
    const items = overview?.runs.filter(
      (run) =>
        run.sessionId === session.id &&
        run.status === "queued" &&
        !(props.root?.status === "queued" && run.id === props.root.id),
    );
    return items?.length ? items : emptyRuns;
  }, [overview?.runs, session.id, props.root?.status, props.root?.id]);
  const handleSent = useCallback(() => {
    setAnchor(undefined);
    requestAnimationFrame(() => scroller.current?.scrollToEnd());
  }, [scroller, setAnchor]);
  const handleOpenHandoffTopic = useEventCallback((run: Run) => {
    if (onOpenSiblingTopic) onOpenSiblingTopic(run.sessionId);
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
  const channelOrigin =
    session.channel && session.channel.channel !== "feishu"
      ? session.channel
      : undefined;
  const channelNotice = channelOrigin
    ? [formatChannelOrigin(channelOrigin, t), t("personal.conversation")]
        .filter(Boolean)
        .join(" · ")
    : "";
  const cornerAction = onCollapseTopic ? (
    <TopicCornerButton
      icon={<Minimize2 />}
      label={t("chat.collapseTopic")}
      className="topic-collapse"
      visible={visible}
      onClick={onCollapseTopic}
    />
  ) : onLocate ? (
    <TopicCornerButton
      icon={<ArrowLeft />}
      label={t(
        session.taskId
          ? "tasks.backToTask"
          : session.comparison
            ? "comparison.back"
            : "chat.locateTopic",
      )}
      visible={visible}
      onClick={() => onLocate(session)}
    />
  ) : null;
  if (!overview)
    return (
      <section
        ref={panel}
        className="topic-conversation"
        aria-label={t("chat.topic")}
      >
        <div className="topic-timeline-wrap">
          {cornerAction && (
            <div className="topic-floating-actions">{cornerAction}</div>
          )}
          <Loading />
        </div>
      </section>
    );
  const handoffLabelTitle =
    handoffSourceTitle ||
    (handoffFrom?.kind === "topic" ? t("chat.topic") : t("workspace.chat"));
  const delegationSource = delegations?.sources?.[session.id];
  const delegationSender =
    delegationSource && !delegationSource.deviceId
      ? overview.agents.find((item) => item.id === delegationSource.agentId)
      : undefined;
  return (
    <section
      ref={panel}
      className="topic-conversation"
      aria-label={t("chat.topic")}
    >
      {delegationSource && (
        <div className="flex shrink-0 items-center border-b px-3 py-1">
          {delegationSource.deviceId ? (
            <span className="inline-flex min-w-0 items-center gap-1.5 py-1 text-xs text-muted-foreground">
              <Monitor className="size-3.5 shrink-0" aria-hidden />
              <span className="truncate">
                {t("chat.delegatedFromRemote", {
                  device:
                    delegationSource.deviceName || delegationSource.deviceId,
                  agent:
                    delegationSource.agentName || t("chat.delegationAgent"),
                })}
              </span>
            </span>
          ) : (
            <Button
              variant="ghost"
              size="sm"
              className="min-w-0"
              onClick={() =>
                onOpenRun(delegationSource, delegationSource.title)
              }
            >
              <ArrowLeft data-icon="inline-start" />
              <span className="truncate">
                {delegationSender || delegationSource.agentName
                  ? t("chat.backToDelegationBy", {
                      agent:
                        delegationSender?.name ?? delegationSource.agentName,
                    })
                  : t("chat.backToDelegation")}
              </span>
            </Button>
          )}
        </div>
      )}
      {channelOrigin && (
        <div className="flex shrink-0 items-center justify-between gap-2 border-b px-3 py-1">
          <span
            className="min-w-0 truncate text-xs text-muted-foreground"
            title={channelNotice}
          >
            {channelNotice}
          </span>
          {onLocateChannel && (
            <Button
              variant="ghost"
              size="sm"
              onClick={() => onLocateChannel(channelOrigin.channel)}
            >
              {t("channels.settings")}
            </Button>
          )}
        </div>
      )}
      {(handoffFrom ||
        session.workingCopyId ||
        session.comparison ||
        linkedNotes.length > 0) && (
        <div className="topic-toolbar">
          {handoffFrom && (
            <Button
              variant="ghost"
              size="sm"
              className="min-w-0 max-w-64 text-muted-foreground"
              title={t("context.handoffFrom", { title: handoffLabelTitle })}
              onClick={() =>
                onOpenRun(
                  {
                    chatId: session.chatId,
                    sessionId: handoffFrom.sessionId,
                    runId: handoffFrom.upToRunId ?? "",
                    agentId: session.agentId,
                    topic: handoffFrom.kind === "topic",
                  },
                  handoffLabelTitle,
                )
              }
            >
              <CornerUpLeft data-icon="inline-start" />
              <span className="truncate">
                {t("context.handoffFrom", { title: handoffLabelTitle })}
              </span>
            </Button>
          )}
          <ConversationNoteLinks notes={linkedNotes} />
          {(session.workingCopyId || session.comparison) && (
            <div className="flex min-w-0 flex-wrap items-center gap-1">
              <span
                className="max-w-48 truncate px-1 text-xs text-muted-foreground"
                title={cwd}
              >
                {session.workingCopyName || cwd?.split(/[/\\]/).at(-1)}
              </span>
              {(["files", "diff", "terminal"] as const)
                .filter((kind) => kind !== "diff" || !!gitRoots.data?.length)
                .map((kind) => (
                  <Button
                    key={kind}
                    variant="ghost"
                    size="sm"
                    onClick={() => onOpenTool(kind, session.id, agent.id)}
                  >
                    {t(`workspace.${kind}`)}
                  </Button>
                ))}
            </div>
          )}
        </div>
      )}
      <div className="topic-timeline-wrap">
        {cornerAction && !preview.file && (
          <div className="topic-floating-actions">{cornerAction}</div>
        )}
        {!preview.file && (
          <ConversationFindBar
            open={find.open}
            query={find.query}
            current={find.current}
            total={find.total}
            searching={find.searching}
            placeholder={t("conversationFind.placeholderTopic")}
            inputRef={find.inputRef}
            onQueryChange={find.onQueryChange}
            onNext={find.onNext}
            onPrevious={find.onPrevious}
            onClose={find.onClose}
          />
        )}
        {!query.data ? (
          <div className="min-h-0 flex-1">
            {query.error ? (
              <ErrorNotice
                error={query.error}
                retry={() => void query.refetch()}
              />
            ) : (
              <Loading />
            )}
          </div>
        ) : (
          <MessageTimeline
            key={session.id}
            items={rows}
            historyAnchor={anchor}
            itemKey={topicRowKey}
            busy={
              query.isFetchingNextPage ||
              (!!activeRun && isWorking(activeRun.status))
            }
            inert={!!preview.file}
            overlay={<ImagePreview />}
            onLoadNewer={
              query.hasPreviousPage
                ? () => void query.fetchPreviousPage({ cancelRefetch: false })
                : undefined
            }
            loadingNewer={query.isFetching}
            onLatest={anchor ? () => setAnchor(undefined) : undefined}
            onLoadEarlier={
              query.hasNextPage && !query.isFetching && !query.error
                ? () => void query.fetchNextPage({ cancelRefetch: false })
                : undefined
            }
            notice={
              query.error && (
                <ErrorNotice
                  error={query.error}
                  retry={() =>
                    void (query.isFetchPreviousPageError
                      ? query.fetchPreviousPage()
                      : query.isFetchNextPageError
                        ? query.fetchNextPage()
                        : query.refetch())
                  }
                />
              )
            }
          >
            {(run) =>
              "opening" in run ? (
                <TopicOpeningContent
                  opening={run.opening}
                  session={session}
                  onOpenFile={onOpenFile}
                  onOpenRun={onOpenRun}
                />
              ) : "message" in run ? (
                <TopicSourceContent
                  source={run}
                  session={session}
                  agent={agent}
                  onOpenFile={onOpenFile}
                  onQuote={onQuote}
                  onForward={onForward}
                />
              ) : (
                <RunContent
                  showRuntimeHandoff={
                    run !== runs[0] ||
                    (!props.source &&
                      !session.handoffFrom &&
                      !session.opening?.brief.trim())
                  }
                  run={run}
                  agent={agent}
                  session={session}
                  onOpenFile={onOpenFile}
                  agents={overview.agents}
                  delegatedRuns={delegations?.outgoing[run.id]}
                  onOpenRun={onOpenRun}
                  onOpenAgent={onOpenAgent}
                  requests={overview.requests}
                  resolvedQuestions={resolvedQuestionsByRun.get(run.id)}
                  resolvedApprovals={resolvedApprovalsByRun?.get(run.id)}
                  dockedRequestIds={dockedTopicQuestionIds}
                  sessionBusy={!!activeRun}
                  canRecover={run.id === latestRun?.id}
                  onQuote={onQuote}
                  onForward={onForward}
                  onEdit={onEdit}
                />
              )
            }
          </MessageTimeline>
        )}
      </div>
      <footer className="topic-composer-wrap">
        <ActiveDelegationsBar
          chatId={session.chatId}
          sessionId={session.id}
          delegations={delegations}
          sessionRuns={runs}
          agents={overview.agents}
          requests={overview.requests}
          onOpenRun={onOpenRun}
        />
        <PendingQuestionPanel
          requests={topicQuestions}
          runs={runs}
          visible={enabled}
        />
        <Composer
          agentId={agent.id}
          chatId={session.chatId}
          session={session}
          profile={agent.profile}
          reply
          compact={props.compactReply}
          activeRun={activeRun}
          resumableRun={resumableRun}
          queuedRuns={queuedRuns}
          hasActiveDelegations={selectSessionDelegations(
            delegations,
            session.id,
            runs,
          ).some((d) => isDelegatedRunActive(d.status))}
          hasHistory={
            Boolean(props.source) ||
            Boolean(session.handoffFrom) ||
            runs.some((run) => isSettledHistoryStatus(run.status)) ||
            Boolean(query.hasNextPage)
          }
          archived={agent.archived}
          visible={enabled}
          onSent={handleSent}
          onOpenHandoffTopic={handleOpenHandoffTopic}
        />
      </footer>
    </section>
  );
}
