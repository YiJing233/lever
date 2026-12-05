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
  type ChatHistoryEntry,
  type ChatHistoryOverview,
  type ChatSourceBadge,
} from "../../components/workbench/chatHistoryModel.ts";

export type TopicStatusFilter = "all" | "active" | "running" | "cleared";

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
  badge: ChatSourceBadge;
  isCurrent: boolean;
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

export type ChatStripDensity =
  | "chips"
  | "scope-full"
  | "scope-compact"
  | "scope-icon"
  | "filters-icon"
  | "filters-icon-bare";

export const WIDE_CHIPS_BREAKPOINT = 880;
export const FOLD_LABEL_WIDE_BREAKPOINT = 1080;

/**
 * Picks the tightest necessary single-row presentation for `ChatActiveStrip`
 * so all four topic-status filters stay directly clickable without wrapping
 * onto a second row or collapsing into a dropdown menu.
 */
export function resolveChatStripDensity({
  headerWidth,
  showActiveChats,
  showFilters,
  showFold,
  hasHistory,
  hasNewAction,
  filterOptions,
  foldLabel,
}: {
  headerWidth: number | null;
  showActiveChats: boolean;
  showFilters: boolean;
  showFold: boolean;
  hasHistory: boolean;
  hasNewAction: boolean;
  filterOptions: readonly { label: string; count: number }[];
  foldLabel: string;
}): ChatStripDensity {
  if (headerWidth === null) return "scope-full";
  if (showActiveChats && headerWidth >= WIDE_CHIPS_BREAKPOINT) return "chips";
  if (!showFilters) return "scope-full";

  const actionsW = showActiveChats
    ? (hasHistory ? 24 : 0) +
      (hasNewAction ? 24 : 0) +
      (hasHistory && hasNewAction ? 2 : 0)
    : 0;
  const foldIconW = showFold ? 24 : 0;
  const foldLabelW = showFold
    ? Math.ceil(estimateCompactTextWidth(foldLabel) + 32)
    : 0;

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

  // Standalone filter-only pane (no scope switcher or history/new buttons).
  if (!showActiveChats) {
    const pad = 24;
    if (textFiltersNormalW + (showFold ? foldLabelW + 8 : 0) + pad <= headerWidth) {
      return "scope-full";
    }
    if (textFiltersCompactW + (showFold ? foldIconW + 6 : 0) + 18 <= headerWidth) {
      return "scope-compact";
    }
    if (iconFiltersCountW + (showFold ? foldIconW + 4 : 0) + 14 <= headerWidth) {
      return "filters-icon";
    }
    return "filters-icon-bare";
  }

  const sepW = actionsW > 0 ? 15 : 0;
  // 1) Full scope trigger (readable title + count) + normal text filters.
  const fullNeed =
    120 +
    textFiltersNormalW +
    (showFold ? foldIconW + 6 : 0) +
    sepW +
    actionsW +
    40;
  if (headerWidth >= fullNeed) return "scope-full";

  // 2) Compact scope trigger (readable title without redundant count) + tight text filters.
  const compactNeed =
    92 +
    textFiltersCompactW +
    (showFold ? foldIconW + 4 : 0) +
    actionsW +
    28;
  if (headerWidth >= compactNeed) return "scope-compact";

  // 3) Icon-only scope trigger ([icon · ▾]) while preserving full readable text on all 4 filters.
  const scopeIconNeed =
    46 +
    textFiltersCompactW +
    (showFold ? foldIconW + 4 : 0) +
    actionsW +
    26;
  if (headerWidth >= scopeIconNeed) return "scope-icon";

  // 4) Icon-only scope trigger + semantic icon + count on all 4 filters.
  const iconFilterNeed =
    46 +
    iconFiltersCountW +
    (showFold ? foldIconW + 4 : 0) +
    actionsW +
    22;
  if (headerWidth >= iconFilterNeed) return "filters-icon";

  // 5) Extreme narrow fallback: icon-only scope + bare semantic icons for all 4 filters.
  return "filters-icon-bare";
}
