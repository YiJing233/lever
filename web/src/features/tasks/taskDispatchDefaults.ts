export type TaskDispatchAgentReason =
  | "manual"
  | "assigned"
  | "sourceDefault"
  | "noteDefault"
  | "recent"
  | "only";

export interface RecentDispatchAgents {
  global?: string;
  bySource?: Record<string, string>;
}

const storageKey = "lever.taskDispatch.recentAgents.v1";

export function readRecentDispatchAgents(): RecentDispatchAgents {
  try {
    const raw = globalThis.localStorage?.getItem(storageKey);
    if (!raw) return {};
    const parsed = JSON.parse(raw) as unknown;
    if (!parsed || typeof parsed !== "object") return {};
    const obj = parsed as Record<string, unknown>;
    const global = typeof obj.global === "string" ? obj.global : undefined;
    const bySource: Record<string, string> = {};
    if (obj.bySource && typeof obj.bySource === "object") {
      for (const [key, value] of Object.entries(
        obj.bySource as Record<string, unknown>,
      )) {
        if (typeof value === "string" && key && value) {
          bySource[key] = value;
        }
      }
    }
    return { global, bySource };
  } catch {
    return {};
  }
}

export function rememberDispatchAgent(agentId: string, sourceId?: string) {
  if (!agentId) return;
  try {
    const current = readRecentDispatchAgents();
    const bySource = { ...(current.bySource ?? {}) };
    if (sourceId) bySource[sourceId] = agentId;
    globalThis.localStorage?.setItem(
      storageKey,
      JSON.stringify({ global: agentId, bySource }),
    );
  } catch {
    // Ignore storage quota / privacy mode failures.
  }
}

export function resolveTaskDispatchAgent<T extends { id: string }>(
  agents: readonly T[],
  options: {
    overrideAgentId?: string;
    taskAgentId?: string;
    sourceDefaultAgentId?: string;
    noteHandoverAgentId?: string;
    recentSourceAgentId?: string;
    recentGlobalAgentId?: string;
  },
): { agent?: T; reason?: TaskDispatchAgentReason } {
  const find = (id?: string) =>
    id ? agents.find((agent) => agent.id === id) : undefined;
  const manual = find(options.overrideAgentId);
  if (manual) return { agent: manual, reason: "manual" };

  // When a task explicitly names an owner that is unavailable, do not silently
  // pick someone else; let the user see the warning and choose deliberately.
  if (options.taskAgentId) {
    const assigned = find(options.taskAgentId);
    return assigned ? { agent: assigned, reason: "assigned" } : {};
  }

  const sourceDefault = find(options.sourceDefaultAgentId);
  if (sourceDefault) return { agent: sourceDefault, reason: "sourceDefault" };

  const noteDefault = find(options.noteHandoverAgentId);
  if (noteDefault) return { agent: noteDefault, reason: "noteDefault" };

  const recentSource = find(options.recentSourceAgentId);
  if (recentSource) return { agent: recentSource, reason: "recent" };

  const recentGlobal = find(options.recentGlobalAgentId);
  if (recentGlobal) return { agent: recentGlobal, reason: "recent" };

  if (agents.length === 1) return { agent: agents[0], reason: "only" };
  return {};
}

export function toggleDispatchNotePreset(
  current: string,
  phrase: string,
): string {
  const clean = phrase.trim();
  if (!clean) return current;
  const lines = current
    .split(/\r?\n/)
    .map((line) => line.trim())
    .filter(Boolean);
  if (lines.includes(clean)) {
    return lines.filter((line) => line !== clean).join("\n");
  }
  const trimmed = current.trimEnd();
  return trimmed ? `${trimmed}\n${clean}` : clean;
}

export function hasDispatchNotePreset(
  current: string,
  phrase: string,
): boolean {
  const clean = phrase.trim();
  if (!clean) return false;
  return current
    .split(/\r?\n/)
    .some((line) => line.trim() === clean);
}

export type ConfidentDispatchReason =
  | "assigned"
  | "sourceDefault"
  | "noteMention"
  | "noteDefault"
  | "only";

export function resolveConfidentTaskTarget<
  T extends { id: string; archived?: boolean },
>(
  task: {
    record?: string;
    agentId?: string;
    defaultAgentId?: string;
    isNoteUnpromoted?: boolean;
  },
  agents: readonly T[],
  noteHandoverAgentId?: string,
): {
  confident: boolean;
  agent?: T;
  reason?: ConfidentDispatchReason;
} {
  const activeAgents = agents.filter((agent) => !agent.archived);
  const find = (id?: string) =>
    id ? activeAgents.find((agent) => agent.id === id) : undefined;

  if (task.agentId) {
    const found = find(task.agentId);
    if (!found) return { confident: false };
    return {
      confident: true,
      agent: found,
      reason:
        task.record === "note" && task.isNoteUnpromoted
          ? "noteMention"
          : "assigned",
    };
  }

  const sourceDefault = find(task.defaultAgentId);
  if (sourceDefault) {
    return { confident: true, agent: sourceDefault, reason: "sourceDefault" };
  }

  const noteDefault = find(noteHandoverAgentId);
  if (noteDefault) {
    return { confident: true, agent: noteDefault, reason: "noteDefault" };
  }

  if (activeAgents.length === 1) {
    return { confident: true, agent: activeAgents[0], reason: "only" };
  }

  return { confident: false };
}
