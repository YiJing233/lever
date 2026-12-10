export type SplitDirection = "right" | "down";
export type TerminalLeaf = { id: string; started?: boolean };
export type TerminalLayout =
  | TerminalLeaf
  | {
      direction: SplitDirection;
      first: TerminalLayout;
      second: TerminalLayout;
    };

const UUID_PATTERN =
  /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i;

/**
 * Extracts a bare UUID from legacy workspace tab IDs (e.g. "terminal:<uuid>"
 * or "terminal:<sessionId>:<uuid>") so local and remote hosts always receive
 * canonical terminal IDs.
 */
export function normalizeTerminalId(raw: string): string {
  if (UUID_PATTERN.test(raw)) return raw;
  const parts = raw.split(":");
  const tail = parts[parts.length - 1];
  if (tail && UUID_PATTERN.test(tail)) return tail;
  return raw;
}

export function terminalLeaves(layout: TerminalLayout): TerminalLeaf[] {
  return "id" in layout
    ? [layout]
    : [...terminalLeaves(layout.first), ...terminalLeaves(layout.second)];
}
