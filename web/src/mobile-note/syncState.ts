// Pure sync state helpers for the iOS mobile-note WebView editor.
// Kept framework-free so they can be verified directly by unit tests.

export const UNTITLED_NOTE_TITLE = "未命名笔记";

export function normalizeMobileNoteTitle(value: string): string {
  const trimmed = value.trim();
  return trimmed ? trimmed.slice(0, 100) : UNTITLED_NOTE_TITLE;
}

export function normalizeMobileNoteProject(value: string): string {
  return value.trim();
}

/**
 * 3-way merges note titles using Host-equivalent normalization so transient
 * trailing whitespace or blank-title placeholders (`""` vs `"未命名笔记"`)
 * never cause false conflicts.
 */
export function mergeMobileNoteTitle(
  base: string,
  local: string,
  remote: string,
): string | null {
  const nb = normalizeMobileNoteTitle(base);
  const nl = normalizeMobileNoteTitle(local);
  const nr = normalizeMobileNoteTitle(remote);
  if (nr === nb || nr === nl) return local;
  if (nl === nb) return remote;
  return null;
}

/**
 * 3-way merges note project tags using trimmed comparison.
 */
export function mergeMobileNoteProject(
  base: string,
  local: string,
  remote: string,
): string | null {
  const nb = normalizeMobileNoteProject(base);
  const nl = normalizeMobileNoteProject(local);
  const nr = normalizeMobileNoteProject(remote);
  if (nr === nb || nr === nl) return local;
  if (nl === nb) return remote;
  return null;
}

export type SaveAckAction =
  | "ignore"
  | "advance-only"
  | "apply-merged-clean"
  | "rebase-merged";

export type ClassifySaveAckInput = {
  seq?: number;
  lastAckSeq: number;
  merged?: boolean;
  dirtyContent: boolean;
  dirtyMeta: boolean;
  ackClientEditGen?: number;
  ackSessionId?: string;
  currentEditGen: number;
  currentSessionId: string;
  docMatchesSent: boolean;
  metaMatchesSent: boolean;
};

/**
 * Decides how the WebView editor should react to a `200 OK` save ACK:
 * - Unmerged ACK (`!merged`): strictly an ancestor of current local typing.
 *   Advance the synced baseline ONLY; never mutate editor state or 3-way merge.
 * - Merged ACK (`merged === true`): the Host combined concurrent remote changes
 *   into our submitted snapshot `S1`. Apply directly if no newer local typing
 *   happened during RTT, or rebase newer typing using `S1` (never `oldBase`) as base.
 */
export function classifySaveAck(input: ClassifySaveAckInput): SaveAckAction {
  const seq = input.seq ?? 0;
  if (seq > 0 && seq <= input.lastAckSeq) {
    return "ignore";
  }
  if (!input.merged) {
    return "advance-only";
  }
  const sameSessionNewer =
    Boolean(input.ackSessionId) &&
    input.ackSessionId === input.currentSessionId &&
    (input.ackClientEditGen ?? 0) > 0 &&
    (input.ackClientEditGen ?? 0) < input.currentEditGen;
  const hasNewerLocal =
    input.dirtyContent ||
    input.dirtyMeta ||
    sameSessionNewer ||
    !input.docMatchesSent ||
    !input.metaMatchesSent;
  return hasNewerLocal ? "rebase-merged" : "apply-merged-clean";
}
