import type {
  Chat,
  Conversation,
  DelegatedRun,
  DiffFile,
  Reference,
  Request,
  Run,
  TaskNoteSummary,
} from "../../api/types.gen.ts";
import {
  buildChatHistory,
  classifyChatSource,
  type ChatHistoryEntry,
  type ChatHistoryOverview,
  type ChatSourceBadge,
  type ChatSourceFilter,
  type ChatSourceGroup,
} from "../../components/workbench/chatHistoryModel.ts";

export type TopicStatusFilter = "all" | "active" | "running" | "cleared";

export type TopicFacetFilter = {
  source: ChatSourceFilter;
  pinnedOnly: boolean;
  localOnly: boolean;
  chatId?: string;
};

export const EMPTY_TOPIC_FACETS: TopicFacetFilter = {
  source: "all",
  pinnedOnly: false,
  localOnly: false,
};

export function hasActiveTopicFacets(facets: TopicFacetFilter): boolean {
  return (
    facets.source !== "all" ||
    facets.pinnedOnly ||
    facets.localOnly ||
    Boolean(facets.chatId)
  );
}

export function matchesTopicFacets(
  item: {
    sourceGroup: ChatSourceGroup;
    pinned: boolean;
    localOnly: boolean;
    chatId: string;
  },
  facets: TopicFacetFilter,
): boolean {
  if (facets.source !== "all" && item.sourceGroup !== facets.source) {
    return false;
  }
  if (facets.pinnedOnly && !item.pinned) return false;
  if (facets.localOnly && !item.localOnly) return false;
  if (facets.chatId && item.chatId !== facets.chatId) return false;
  return true;
}

export type UnifiedSessionSwitchItem = {
  sessionId: string;
  chatId: string;
  kind: "main" | "topic";
  title: string;
  preview: string;
  sourceGroup: ChatSourceGroup;
  sourceBadge: ChatSourceBadge;
  sourceLabel: string;
  localOnly: boolean;
  pinned: boolean;
  pinnedAt: number;
  lastActivityAt: string;
  lastActivityMs: number;
  running: boolean;
  waiting: boolean;
  unread: boolean;
  hasDraft: boolean;
};

export type UnifiedSessionSwitchGroups = {
  pinned: UnifiedSessionSwitchItem[];
  live: UnifiedSessionSwitchItem[];
  chats: ChatHistoryEntry[];
  quietChats: ChatHistoryEntry[];
};

export type TopicLifecycleState =
  | "running"
  | "waiting_user"
  | "queued"
  | "failed"
  | "paused"
  | "interrupted"
  | "unread"
  | "draft"
  | "active"
  | "cleared";

export type TopicDiffSummary = {
  files: number;
  additions: number;
  deletions: number;
  paths: string[];
};

export type TopicChatSource = {
  id: string;
  title: string;
  group: ChatSourceGroup;
  badge: ChatSourceBadge;
  localOnly: boolean;
  isCurrent: boolean;
  sessionKind: "main" | "topic";
};

export type TopicBlockedTarget = {
  sessionId: string;
  runId: string;
  title: string;
};

export type TopicHandoffInfo = {
  sessionId: string;
  runId?: string;
  kind: string;
  title?: string;
  sameChat: boolean;
};

export type TopicListItemSummary = {
  lifecycle: TopicLifecycleState;
  unread: boolean;
  hasDraft: boolean;
  pendingCount: number;
  runningLike: boolean;
  cleared: boolean;
  canClear: boolean;
  unreadSequence: number;
  diff?: TopicDiffSummary;
  chatSource?: TopicChatSource;
  handoff?: TopicHandoffInfo;
  blocks: TopicBlockedTarget[];
  outgoingDelegations: DelegatedRun[];
  relatedRefs: Reference[];
  linkedNotes: TaskNoteSummary[];
};

export type TopicFilterCounts = {
  all: number;
  active: number;
  running: number;
  cleared: number;
};

export type ActiveChatSummary = {
  entry: ChatHistoryEntry;
  runningCount: number;
  waitingCount: number;
  unreadCount: number;
};

const WORKING_STATUSES = new Set(["starting", "running", "cancelling"]);
const RELATED_REF_KINDS = new Set(["topic", "chat", "note", "noteTask"]);

export function isWorkingStatus(status: string | undefined): boolean {
  return Boolean(status && WORKING_STATUSES.has(status));
}

export function isLiveRunStatus(status: string | undefined): boolean {
  return (
    isWorkingStatus(status) ||
    status === "waiting_user" ||
    status === "queued"
  );
}

/**
 * Classifies a Topic's sidebar-consistent lifecycle state (`active`, `running`,
 * `cleared`, etc.) so Chat filtering and AgentSidebar stay 1:1 aligned.
 */
export function classifyTopicState({
  sessionId,
  conversation,
  latestStatus,
  liveRuns,
  pendingCount,
  pinned,
  hasDraft,
  readCursors,
  clearedCursors,
}: {
  sessionId: string;
  conversation?: Pick<
    Conversation,
    "id" | "unreadSequence" | "clearedSequence"
  >;
  latestStatus: string;
  liveRuns: readonly Pick<Run, "status" | "waitingOn">[];
  pendingCount: number;
  pinned: boolean;
  hasDraft: boolean;
  readCursors?: Record<string, number>;
  clearedCursors?: Record<string, number>;
}): Pick<
  TopicListItemSummary,
  | "lifecycle"
  | "unread"
  | "hasDraft"
  | "pendingCount"
  | "runningLike"
  | "cleared"
  | "canClear"
  | "unreadSequence"
> {
  const unreadSequence = conversation?.unreadSequence ?? 0;
  const unread = Boolean(
    conversation && unreadSequence > (readCursors?.[sessionId] ?? 0),
  );
  const hasWorkingRun =
    liveRuns.some((run) => isWorkingStatus(run.status)) ||
    isWorkingStatus(latestStatus);
  const hasWaitingUser =
    pendingCount > 0 ||
    liveRuns.some((run) => run.status === "waiting_user") ||
    latestStatus === "waiting_user";
  const hasQueuedRun =
    liveRuns.some((run) => run.status === "queued") ||
    latestStatus === "queued";
  const runningLike = hasWorkingRun || hasWaitingUser || hasQueuedRun;

  // Match AgentSidebar.tsx active-run semantics: any non-queued/non-paused live
  // run or waiting dependency keeps the conversation active and non-clearable.
  const sidebarLiveRun = liveRuns.some(
    (run) =>
      (run.status !== "queued" && run.status !== "paused") ||
      Boolean(run.waitingOn?.length),
  );
  const readAndIdle =
    !unread && !sidebarLiveRun && !runningLike && pendingCount === 0 && !hasDraft;

  const hasExplicitCleared =
    clearedCursors !== undefined && Object.hasOwn(clearedCursors, sessionId);
  const clearedSeq = hasExplicitCleared
    ? clearedCursors[sessionId]!
    : conversation?.clearedSequence && conversation.clearedSequence > 0
      ? conversation.clearedSequence
      : -1;
  const cleared =
    readAndIdle && !pinned && clearedSeq >= 0 && unreadSequence <= clearedSeq;
  const canClear = readAndIdle && !pinned && !cleared;

  let lifecycle: TopicLifecycleState;
  if (cleared) lifecycle = "cleared";
  else if (hasWaitingUser) lifecycle = "waiting_user";
  else if (hasWorkingRun) lifecycle = "running";
  else if (hasQueuedRun) lifecycle = "queued";
  else if (latestStatus === "failed") lifecycle = "failed";
  else if (latestStatus === "paused") lifecycle = "paused";
  else if (latestStatus === "interrupted") lifecycle = "interrupted";
  else if (unread) lifecycle = "unread";
  else if (hasDraft) lifecycle = "draft";
  else lifecycle = "active";

  return {
    lifecycle,
    unread,
    hasDraft,
    pendingCount,
    runningLike,
    cleared,
    canClear,
    unreadSequence,
  };
}

export function matchesTopicFilter(
  state: Pick<TopicListItemSummary, "cleared" | "runningLike">,
  filter: TopicStatusFilter,
): boolean {
  switch (filter) {
    case "active":
      return !state.cleared;
    case "running":
      return state.runningLike;
    case "cleared":
      return state.cleared;
    default:
      return true;
  }
}

export function countTopicFilters(
  states: Iterable<Pick<TopicListItemSummary, "cleared" | "runningLike">>,
): TopicFilterCounts {
  let all = 0;
  let active = 0;
  let running = 0;
  let cleared = 0;
  for (const state of states) {
    all += 1;
    if (state.cleared) cleared += 1;
    else active += 1;
    if (state.runningLike) running += 1;
  }
  return { all, active, running, cleared };
}

/**
 * Aggregates changed files across a topic's available runs, preferring native
 * reported turnDiff over workspace snapshots (matching TurnChanges.tsx).
 */
export function summarizeTopicDiff(
  runs: readonly Pick<Run, "turnDiff" | "changes">[],
): TopicDiffSummary | undefined {
  const byKey = new Map<string, { path: string; add: number; del: number }>();
  const recordFiles = (rootKey: string, files: readonly DiffFile[]) => {
    for (const file of files) {
      if (!file.path) continue;
      const key = `${rootKey}:${file.path}`;
      const prev = byKey.get(key);
      if (prev) {
        prev.add += file.additions;
        prev.del += file.deletions;
      } else {
        byKey.set(key, {
          path: file.path,
          add: file.additions,
          del: file.deletions,
        });
      }
    }
  };
  for (const run of runs) {
    const native = run.turnDiff;
    if (native) {
      if (native.reported && !native.error && native.files?.length) {
        recordFiles(native.root.id || native.root.path || "", native.files);
      }
      continue;
    }
    if (!run.changes?.length) continue;
    for (const change of run.changes) {
      if (change.error || !change.files?.length) continue;
      recordFiles(change.root.id || change.root.path || "", change.files);
    }
  }
  if (byKey.size === 0) return undefined;
  let additions = 0;
  let deletions = 0;
  const paths: string[] = [];
  for (const entry of byKey.values()) {
    additions += entry.add;
    deletions += entry.del;
    paths.push(entry.path);
  }
  return { files: byKey.size, additions, deletions, paths };
}

/**
 * Normal user Chats default to the cross-chat aggregated topic list when the
 * Agent has 2+ active Chats. Dedicated channel, task, and delegation Chats stay
 * focused on their own single Chat by default.
 */
export function shouldDefaultAggregateTopics({
  chat,
  hasDelegationSource,
  activeChatCount,
}: {
  chat?: Pick<Chat, "source" | "channel" | "taskId">;
  hasDelegationSource: boolean;
  activeChatCount: number;
}): boolean {
  if (activeChatCount < 2 || hasDelegationSource) return false;
  if (!chat) return false;
  if (chat.channel || chat.taskId) return false;
  return !chat.source || chat.source === "user";
}

export function extractRelatedReferences(
  references: readonly Reference[] | undefined,
  exclude?: readonly Reference[] | undefined,
): Reference[] {
  if (!references?.length) return [];
  const seen = new Set<string>();
  for (const ref of exclude ?? []) {
    if (ref.id) seen.add(`${ref.kind}:${ref.id}`);
  }
  const out: Reference[] = [];
  for (const ref of references) {
    if (!RELATED_REF_KINDS.has(ref.kind) || !ref.id) continue;
    const key = `${ref.kind}:${ref.id}`;
    if (seen.has(key)) continue;
    seen.add(key);
    out.push(ref);
  }
  return out;
}

export function buildReverseWaitingMap(
  items: readonly {
    sessionId: string;
    runId: string;
    title: string;
    status: string;
    waitingOn?: Run["waitingOn"];
  }[],
): Map<string, TopicBlockedTarget[]> {
  const map = new Map<string, TopicBlockedTarget[]>();
  for (const item of items) {
    if (item.status !== "queued" || !item.waitingOn?.length) continue;
    for (const dep of item.waitingOn) {
      if (!dep.sessionId || dep.sessionId === item.sessionId) continue;
      const list = map.get(dep.sessionId);
      if (list?.some((existing) => existing.sessionId === item.sessionId)) {
        continue;
      }
      const target: TopicBlockedTarget = {
        sessionId: item.sessionId,
        runId: item.runId,
        title: item.title,
      };
      if (list) list.push(target);
      else map.set(dep.sessionId, [target]);
    }
  }
  return map;
}

/**
 * Lists active sibling Chats for an Agent (including the currently open Chat)
 * with live running, waiting, and unread session counters.
 */
export function buildActiveChatSummaries({
  agentId,
  currentChatId,
  overview,
  readCursors,
  clearedCursors,
  draftActivity,
  openTabIds,
  titleOf,
  sourceLabelOf,
}: {
  agentId: string;
  currentChatId: string;
  overview?: ChatHistoryOverview & {
    requests: readonly Pick<Request, "chatId" | "sessionId">[];
  };
  readCursors: Record<string, number>;
  clearedCursors?: Record<string, number>;
  draftActivity?: ReadonlyMap<string, number>;
  openTabIds: ReadonlySet<string>;
  titleOf: (chat: Chat) => string;
  sourceLabelOf: (badge: ChatSourceBadge) => string;
}): ActiveChatSummary[] {
  if (!overview) return [];
  const { entries } = buildChatHistory({
    agentId,
    overview,
    readCursors,
    clearedCursors,
    draftActivity,
    openTabIds,
    activeTabId: currentChatId,
    titleOf,
    sourceLabelOf,
  });

  const runningSessionsByChat = new Map<string, Set<string>>();
  const waitingSessionsByChat = new Map<string, Set<string>>();
  for (const run of overview.runs) {
    if (run.quiet) continue;
    if (isWorkingStatus(run.status)) {
      const set = runningSessionsByChat.get(run.chatId) ?? new Set<string>();
      set.add(run.sessionId);
      runningSessionsByChat.set(run.chatId, set);
    } else if (run.status === "waiting_user") {
      const set = waitingSessionsByChat.get(run.chatId) ?? new Set<string>();
      set.add(run.sessionId);
      waitingSessionsByChat.set(run.chatId, set);
    }
  }
  for (const req of overview.requests) {
    const set = waitingSessionsByChat.get(req.chatId) ?? new Set<string>();
    set.add(req.sessionId);
    waitingSessionsByChat.set(req.chatId, set);
  }

  const unreadByChat = new Map<string, number>();
  for (const conv of overview.conversations) {
    if (conv.agentId !== agentId || conv.backgroundOnly) continue;
    if (conv.unreadSequence > (readCursors[conv.id] ?? 0)) {
      unreadByChat.set(conv.chatId, (unreadByChat.get(conv.chatId) ?? 0) + 1);
    }
  }

  const active = entries.filter((entry) => {
    if (entry.chat.id === currentChatId) return true;
    if (entry.quiet) return false;
    return (
      entry.tabState !== "closed" ||
      entry.status !== undefined ||
      entry.unread ||
      Boolean(entry.hasDraft) ||
      entry.activeTopicCount > 0
    );
  });

  // Keep current chat first only if needed? Preserve recency/attention order
  // from buildChatHistory while ensuring current chat is always visible.
  return active.map((entry) => ({
    entry,
    runningCount: runningSessionsByChat.get(entry.chat.id)?.size ?? 0,
    waitingCount: waitingSessionsByChat.get(entry.chat.id)?.size ?? 0,
    unreadCount: unreadByChat.get(entry.chat.id) ?? 0,
  }));
}

/**
 * Estimates inline text width in pixels for compact 11.5px header labels,
 * distinguishing CJK / wide glyphs from Latin characters without DOM reflow.
 */
export function estimateCompactTextWidth(text: string): number {
  let width = 0;
  for (const ch of text) {
    const code = ch.codePointAt(0) ?? 0;
    width += code > 0x2e7f ? 11.8 : 6.9;
  }
  return width;
}

const CHIP_GAP_PX = 4;
const OVERFLOW_TRIGGER_PX = 48;

function estimateChatChipWidth(
  item: ActiveChatSummary,
  maxChipWidth: number,
): number {
  const hasIndicator =
    item.runningCount > 0 ||
    item.waitingCount > 0 ||
    item.entry.status === "waiting_user" ||
    item.unreadCount > 0 ||
    Boolean(item.entry.unread);
  const countWidth =
    item.entry.topicCount > 0
      ? 5 + String(item.entry.activeTopicCount).length * 6.8
      : 0;
  const chrome = 16 + 12 + 5 + (hasIndicator ? 10 : 0) + countWidth + 4;
  return Math.min(
    maxChipWidth,
    Math.ceil(chrome + estimateCompactTextWidth(item.entry.title)),
  );
}

/**
 * Splits active sibling chats into inline chips that fit within `budgetPx`
 * and overflow items tucked behind a `+N` menu, keeping the selected single
 * chat visible whenever at least one chip slot exists.
 */
export function partitionActiveChatChips(
  items: readonly ActiveChatSummary[],
  budgetPx: number,
  {
    selectedChatId,
    maxChipWidth = 176,
  }: { selectedChatId?: string; maxChipWidth?: number } = {},
): { visible: ActiveChatSummary[]; hidden: ActiveChatSummary[] } {
  if (items.length === 0) return { visible: [], hidden: [] };
  const budget = Math.max(0, budgetPx);
  const widths = new Map<string, number>();
  for (const item of items) {
    widths.set(item.entry.chat.id, estimateChatChipWidth(item, maxChipWidth));
  }
  const widthOf = (item: ActiveChatSummary) =>
    widths.get(item.entry.chat.id) ?? maxChipWidth;

  const visible: ActiveChatSummary[] = [];
  const hidden: ActiveChatSummary[] = [];
  let used = 0;

  for (let i = 0; i < items.length; i++) {
    const item = items[i];
    const w = widthOf(item);
    const hasMore = i < items.length - 1;
    const overflowReserve = hasMore ? OVERFLOW_TRIGGER_PX : 0;
    const gap = visible.length > 0 ? CHIP_GAP_PX : 0;
    if (used + gap + w + overflowReserve <= budget) {
      visible.push(item);
      used += gap + w;
    } else {
      hidden.push(...items.slice(i));
      break;
    }
  }

  if (
    visible.length === 0 &&
    hidden.length > 0 &&
    budget >= (hidden.length > 1 ? 96 + OVERFLOW_TRIGGER_PX : 80)
  ) {
    visible.push(hidden.shift()!);
  }

  if (selectedChatId && visible.length > 0) {
    const hiddenIdx = hidden.findIndex(
      (item) => item.entry.chat.id === selectedChatId,
    );
    if (hiddenIdx !== -1) {
      const selected = hidden[hiddenIdx];
      const displaced = visible.pop()!;
      visible.push(selected);
      hidden.splice(hiddenIdx, 1, displaced);

      const totalUsed = () =>
        visible.reduce(
          (sum, item, idx) => sum + widthOf(item) + (idx > 0 ? CHIP_GAP_PX : 0),
          0,
        ) + (hidden.length > 0 ? CHIP_GAP_PX + OVERFLOW_TRIGGER_PX : 0);

      while (visible.length > 1 && totalUsed() > budget) {
        const dropIdx = visible.findIndex(
          (item) => item.entry.chat.id !== selectedChatId,
        );
        if (dropIdx === -1) break;
        hidden.unshift(visible.splice(dropIdx, 1)[0]);
      }
    }
  }

  return { visible, hidden };
}

/**
 * Resolves the implicit destination Chat when launching a new message/topic
 * from the unified `all` sessions view. Prefers the most recent normal user
 * Chat (matching iOS `defaultSendChat`) so new topics never leak into external
 * channels, automations, or task containers.
 */
export function resolveDefaultSendChatId(
  chats: readonly Pick<Chat, "id" | "agentId" | "source" | "channel" | "taskId" | "updatedAt" | "createdAt">[],
  agentId: string,
  fallbackChatId: string,
): string {
  const isNormalUser = (c: Pick<Chat, "source" | "channel" | "taskId">) =>
    !c.channel && !c.taskId && (!c.source || c.source === "user");
  let bestNormal: { id: string; ms: number } | undefined;
  let fallback: string | undefined;
  let fallbackChatIsFeishu = false;
  for (const chat of chats) {
    if (chat.agentId !== agentId) continue;
    if (chat.id === fallbackChatId && chat.channel === "feishu") {
      fallbackChatIsFeishu = true;
    }
    if (chat.channel === "feishu") continue;
    fallback ??= chat.id;
    if (!isNormalUser(chat)) continue;
    const ms = Date.parse(chat.updatedAt || chat.createdAt || "") || 0;
    if (!bestNormal || ms > bestNormal.ms) {
      bestNormal = { id: chat.id, ms };
    }
  }
  if (bestNormal) return bestNormal.id;
  if (fallbackChatId && !fallbackChatIsFeishu) return fallbackChatId;
  return fallback ?? fallbackChatId;
}

/**
 * Projects pinned sessions, currently live/unread sessions, and remaining Chats
 * for the single unified header switcher dropdown without duplicating entries.
 */
export function buildUnifiedSessionSwitchGroups({
  agentId,
  currentChatId,
  overview,
  pinnedIds,
  readCursors,
  clearedCursors,
  draftActivity,
  openTabIds,
  titleOf,
  sourceLabelOf,
}: {
  agentId: string;
  currentChatId: string;
  overview?: ChatHistoryOverview & {
    requests: readonly Pick<Request, "chatId" | "sessionId">[];
  };
  pinnedIds: ReadonlySet<string>;
  readCursors: Record<string, number>;
  clearedCursors?: Record<string, number>;
  draftActivity?: ReadonlyMap<string, number>;
  openTabIds: ReadonlySet<string>;
  titleOf: (chat: Chat) => string;
  sourceLabelOf: (badge: ChatSourceBadge) => string;
}): UnifiedSessionSwitchGroups {
  if (!overview) {
    return { pinned: [], live: [], chats: [], quietChats: [] };
  }
  const { entries } = buildChatHistory({
    agentId,
    overview,
    readCursors,
    clearedCursors,
    draftActivity,
    openTabIds,
    activeTabId: currentChatId,
    titleOf,
    sourceLabelOf,
  });

  const chatById = new Map<string, Chat>();
  for (const chat of overview.chats) {
    if (chat.agentId === agentId) chatById.set(chat.id, chat);
  }
  const quietChatIds = new Set(
    entries.filter((e) => e.quiet).map((e) => e.chat.id),
  );

  const runningSessions = new Set<string>();
  const waitingSessions = new Set<string>();
  for (const run of overview.runs) {
    if (run.quiet) continue;
    if (isWorkingStatus(run.status)) runningSessions.add(run.sessionId);
    else if (run.status === "waiting_user") waitingSessions.add(run.sessionId);
  }
  for (const req of overview.requests) {
    waitingSessions.add(req.sessionId);
  }

  const pinned: UnifiedSessionSwitchItem[] = [];
  const live: UnifiedSessionSwitchItem[] = [];
  const pinnedMainChatIds = new Set<string>();

  for (const conv of overview.conversations) {
    if (conv.agentId !== agentId || conv.backgroundOnly) continue;
    const chat = chatById.get(conv.chatId);
    if (!chat) continue;
    const kind: "main" | "topic" = conv.kind === "topic" ? "topic" : "main";
    const isPinned = pinnedIds.has(conv.id) || (conv.pinnedAt ?? 0) > 0;
    const running = runningSessions.has(conv.id);
    const waiting = waitingSessions.has(conv.id);
    const unread = conv.unreadSequence > (readCursors[conv.id] ?? 0);
    const draftKey = kind === "topic" ? conv.id : conv.chatId;
    const hasDraft = Boolean(draftActivity?.has(draftKey));
    if (!isPinned && !running && !waiting && !unread && !hasDraft) continue;
    if (!isPinned && quietChatIds.has(conv.chatId) && !waiting) continue;

    const classified = classifyChatSource(chat);
    const chatTitle = titleOf(chat);
    const title = kind === "topic" ? conv.title || chatTitle : chatTitle;
    const lastActivityAt = conv.messageAt || chat.updatedAt || chat.createdAt;
    const lastActivityMs = Date.parse(lastActivityAt || "") || 0;
    const item: UnifiedSessionSwitchItem = {
      sessionId: conv.id,
      chatId: conv.chatId,
      kind,
      title,
      preview: conv.preview || "",
      sourceGroup: classified.group,
      sourceBadge: classified.badge,
      sourceLabel: sourceLabelOf(classified.badge),
      localOnly: Boolean(chat.localOnly),
      pinned: isPinned,
      pinnedAt: conv.pinnedAt ?? 0,
      lastActivityAt,
      lastActivityMs,
      running,
      waiting,
      unread,
      hasDraft,
    };
    if (isPinned) {
      pinned.push(item);
      if (kind === "main") pinnedMainChatIds.add(conv.chatId);
    } else {
      live.push(item);
    }
  }

  pinned.sort((a, b) => {
    if (a.pinnedAt !== b.pinnedAt) return b.pinnedAt - a.pinnedAt;
    return b.lastActivityMs - a.lastActivityMs;
  });
  const liveRank = (s: UnifiedSessionSwitchItem) =>
    s.waiting ? 4 : s.running ? 3 : s.unread ? 2 : 1;
  live.sort((a, b) => {
    const diff = liveRank(b) - liveRank(a);
    return diff !== 0 ? diff : b.lastActivityMs - a.lastActivityMs;
  });

  const chats: ChatHistoryEntry[] = [];
  const quietChats: ChatHistoryEntry[] = [];
  for (const entry of entries) {
    if (entry.quiet) quietChats.push(entry);
    else if (!pinnedMainChatIds.has(entry.chat.id)) chats.push(entry);
  }
  return { pinned, live, chats, quietChats };
}

export type ChatStripDensity =
  | "scope-full"
  | "scope-compact"
  | "scope-icon"
  | "filters-icon"
  | "filters-icon-bare";

/**
 * Picks the tightest necessary single-row presentation for `ChatActiveStrip`
 * so the switcher, four status filters, filter popover trigger, and search
 * button stay on a single row without wrapping or overflowing.
 */
export function resolveChatStripDensity({
  headerWidth,
  showActiveChats,
  showFilters,
  hasFacetButton = false,
  hasSearch = false,
  hasPin = false,
  filterOptions,
}: {
  headerWidth: number | null;
  showActiveChats: boolean;
  showFilters: boolean;
  hasFacetButton?: boolean;
  hasSearch?: boolean;
  hasPin?: boolean;
  filterOptions: readonly { label: string; count: number }[];
}): ChatStripDensity {
  if (headerWidth === null) return "scope-full";
  if (!showFilters) return "scope-full";

  const rightFullW =
    (hasFacetButton ? 68 : 0) +
    (hasPin ? 28 : 0) +
    (hasSearch ? 28 : 0);
  const rightCompactW =
    (hasFacetButton ? 28 : 0) +
    (hasPin ? 26 : 0) +
    (hasSearch ? 26 : 0);

  const textFiltersNormalW = filterOptions.reduce(
    (sum, opt) =>
      sum +
      Math.ceil(
        estimateCompactTextWidth(opt.label) +
          String(opt.count).length * 6.8 +
          22,
      ),
    10,
  );
  const textFiltersCompactW = filterOptions.reduce(
    (sum, opt) =>
      sum +
      Math.ceil(
        estimateCompactTextWidth(opt.label) * 0.94 +
          String(opt.count).length * 6.4 +
          15,
      ),
    8,
  );
  const iconFiltersCountW = filterOptions.reduce(
    (sum, opt) => sum + Math.ceil(24 + String(opt.count).length * 6.4),
    8,
  );

  if (!showActiveChats) {
    if (textFiltersNormalW + rightFullW + 32 <= headerWidth) return "scope-full";
    if (textFiltersCompactW + rightCompactW + 24 <= headerWidth) return "scope-compact";
    if (iconFiltersCountW + rightCompactW + 18 <= headerWidth) return "filters-icon";
    return "filters-icon-bare";
  }

  if (128 + textFiltersNormalW + rightFullW + 44 <= headerWidth) return "scope-full";
  if (96 + textFiltersCompactW + rightCompactW + 30 <= headerWidth) return "scope-compact";
  if (46 + textFiltersCompactW + rightCompactW + 26 <= headerWidth) return "scope-icon";
  if (46 + iconFiltersCountW + rightCompactW + 22 <= headerWidth) return "filters-icon";
  return "filters-icon-bare";
}
