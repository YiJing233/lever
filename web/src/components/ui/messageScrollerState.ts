export type SavedMessagePositionMeta = {
  anchor?: string;
  tailKey?: string;
  activitySequence?: number;
};

export type TimelineVisibleSnapshot = {
  itemsSig: string;
  activitySequence: number;
  tailContentSig: string;
};

/**
 * Returns whether a saved non-bottom reading position is still valid for the
 * conversation's current activity sequence and tail item.
 *
 * A saved position becomes stale when:
 * - New completed/unread activity arrived after the position was saved
 *   (`activitySequence` advanced), even if another device already marked it read;
 * - Or a newer item was appended to the latest window (`tailKey` changed when
 *   the saved position was not anchored inside an older history window).
 */
export function isSavedMessagePositionFresh(
  saved: SavedMessagePositionMeta | undefined,
  current: {
    activitySequence?: number;
    tailKey?: string;
  },
): boolean {
  if (!saved) return false;
  const savedSeq = saved.activitySequence ?? 0;
  const currentSeq = current.activitySequence ?? 0;
  if (currentSeq > savedSeq) return false;
  if (
    !saved.anchor &&
    saved.tailKey &&
    current.tailKey &&
    saved.tailKey !== current.tailKey
  ) {
    return false;
  }
  return true;
}

/**
 * Computes whether a retained (hidden) timeline changed while inactive and
 * needs scroll restoration upon becoming active again.
 */
export function timelineChangedWhileHidden(
  lastVisible: TimelineVisibleSnapshot,
  current: TimelineVisibleSnapshot,
): boolean {
  return (
    lastVisible.itemsSig !== current.itemsSig ||
    lastVisible.activitySequence !== current.activitySequence ||
    lastVisible.tailContentSig !== current.tailContentSig
  );
}

/**
 * Computes the effective read cursor to acknowledge for an actively viewed
 * conversation, including when SSE delivered a newly settled run in place
 * before the history query's HTTP snapshot advanced `page.cursor`.
 */
export function resolveVisibleReadCursor({
  pageCursor,
  conversationUnreadSequence,
  latestRun,
}: {
  pageCursor: number | undefined;
  conversationUnreadSequence: number;
  latestRun?: { status: string; unreadSequence?: number };
}): number | undefined {
  if (pageCursor === undefined) return undefined;
  if (
    conversationUnreadSequence > pageCursor &&
    latestRun &&
    !["starting", "running", "cancelling"].includes(latestRun.status) &&
    !(latestRun.unreadSequence && latestRun.unreadSequence > 0)
  ) {
    return conversationUnreadSequence;
  }
  return pageCursor;
}

/**
 * Returns the `messagePositions` key to evict when a React Query cache entry is
 * removed. Handles both Chat (`["chat", chatId]`) and Topic runs
 * (`["session", sessionId, "runs", ...]`).
 */
export function messagePositionKeyForRemovedQuery(
  queryKey: readonly unknown[],
): string | undefined {
  if (
    queryKey[0] === "chat" &&
    queryKey.length === 2 &&
    typeof queryKey[1] === "string"
  ) {
    return queryKey[1];
  }
  if (
    queryKey[0] === "session" &&
    queryKey.length === 4 &&
    typeof queryKey[1] === "string" &&
    queryKey[2] === "runs"
  ) {
    return `topic:${queryKey[1]}`;
  }
  return undefined;
}
