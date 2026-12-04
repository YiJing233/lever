import type {
  Agent,
  Chat,
  Conversation,
  Overview,
  Request,
  Run,
} from "../../api/types.gen.ts";
import type { NotificationTarget } from "../../api/desktop.gen.ts";
import { effectiveDelegationVisibility } from "../agents/delegationPolicyModel.ts";

export type TrayTab = "pending" | "running" | "recent";

export interface TrayPendingItem {
  id: string;
  request: Request;
  agent?: Agent;
  title: string;
  subtitle: string;
  detail: string;
  createdAtMs: number;
  target: NotificationTarget;
}

export interface TrayRunningItem {
  id: string;
  sessionId: string;
  run: Run;
  agent?: Agent;
  title: string;
  subtitle: string;
  status: string;
  startedAtMs: number;
  target: NotificationTarget;
}

export interface TrayRecentItem {
  id: string;
  conversation: Conversation;
  agent?: Agent;
  title: string;
  preview: string;
  unread: boolean;
  failed: boolean;
  lastActivityMs: number;
  target: NotificationTarget;
}

export interface TrayActivity {
  pending: TrayPendingItem[];
  running: TrayRunningItem[];
  recent: TrayRecentItem[];
  unreadCount: number;
}

const ACTIVE_RUN_STATUSES = new Set([
  "starting",
  "running",
  "waiting_user",
  "cancelling",
  "unknown",
]);

function parseMs(iso?: string): number {
  if (!iso) return 0;
  const v = Date.parse(iso);
  return Number.isFinite(v) ? v : 0;
}

function conversationTitle(
  conv: Conversation | undefined,
  chat: Chat | undefined,
  fallback: string,
): string {
  const cTitle = conv?.title?.trim();
  if (cTitle) return cTitle;
  const chatTitle = chat?.title?.trim();
  if (chatTitle) return chatTitle;
  const preview = conv?.preview?.trim();
  if (preview) return preview;
  return fallback;
}

function targetForConversation(
  chatId: string,
  conv: Conversation | undefined,
  runId?: string,
): NotificationTarget {
  return {
    kind: "chat",
    chatId,
    topicId: conv?.kind === "topic" ? conv.id : undefined,
    runId,
  };
}

export function buildTrayActivity(
  overview: Overview | undefined,
  readCursors: Record<string, number>,
  fallbackTitle = "Topic",
): TrayActivity {
  if (!overview) {
    return { pending: [], running: [], recent: [], unreadCount: 0 };
  }

  const agentById = new Map<string, Agent>();
  for (const agent of overview.agents) agentById.set(agent.id, agent);

  const chatById = new Map<string, Chat>();
  for (const chat of overview.chats) chatById.set(chat.id, chat);

  const convById = new Map<string, Conversation>();
  for (const conv of overview.conversations) convById.set(conv.id, conv);

  const runById = new Map<string, Run>();
  for (const run of overview.runs) runById.set(run.id, run);

  const showDelegations =
    effectiveDelegationVisibility(overview.delegationSettings) === "running";

  // 1. Pending requests (oldest first so longest-waiting approval stays at top).
  const pending: TrayPendingItem[] = [];
  for (const request of overview.requests) {
    if (request.status !== "pending") continue;
    const conv = convById.get(request.sessionId);
    const chat = chatById.get(request.chatId);
    const run = runById.get(request.runId);
    const agentId = conv?.agentId || chat?.agentId || run?.agentId || "";
    const agent = agentById.get(agentId);
    const title = conversationTitle(conv, chat, fallbackTitle);
    const subtitle = request.title?.trim() || "";
    const detail = (request.detail ?? "").trim();
    const createdAtMs =
      parseMs(run?.startedAt) ||
      parseMs(run?.createdAt) ||
      parseMs(conv?.messageAt) ||
      parseMs(conv?.createdAt);
    pending.push({
      id: request.id,
      request,
      agent,
      title,
      subtitle,
      detail,
      createdAtMs,
      target: targetForConversation(request.chatId, conv, request.runId),
    });
  }
  pending.sort(
    (a, b) => a.createdAtMs - b.createdAtMs || a.id.localeCompare(b.id),
  );

  // 2. Active runs (deduplicated per session, stably ordered by start time so streaming never reorders rows).
  const activeBySession = new Map<string, TrayRunningItem>();
  for (const run of overview.runs) {
    if (!ACTIVE_RUN_STATUSES.has(run.status)) continue;
    if (run.quiet && run.status !== "waiting_user" && run.status !== "unknown") {
      if (!(showDelegations && run.localDelegation)) continue;
    }
    const sessionKey = run.sessionId || run.id;
    const conv = convById.get(run.sessionId);
    const chat = chatById.get(run.chatId);
    const agent = agentById.get(run.agentId || conv?.agentId || chat?.agentId || "");
    const startedAtMs = parseMs(run.startedAt) || parseMs(run.createdAt);
    const existing = activeBySession.get(sessionKey);
    if (existing && existing.startedAtMs >= startedAtMs) continue;
    const rawInput = (run.input ?? "").trim().replace(/\s+/g, " ");
    const title = conversationTitle(conv, chat, rawInput || fallbackTitle);
    const subtitle = rawInput && rawInput !== title ? rawInput : "";
    activeBySession.set(sessionKey, {
      id: run.id,
      sessionId: sessionKey,
      run,
      agent,
      title,
      subtitle,
      status: run.status,
      startedAtMs,
      target: targetForConversation(run.chatId, conv, run.id),
    });
  }
  const running = Array.from(activeBySession.values()).sort(
    (a, b) => b.startedAtMs - a.startedAtMs || a.id.localeCompare(b.id),
  );

  // Latest run per session to detect failures in recent items.
  const latestRunBySession = new Map<string, Run>();
  for (const run of overview.runs) {
    if (!run.sessionId || run.superseded) continue;
    const prev = latestRunBySession.get(run.sessionId);
    if (!prev || parseMs(run.createdAt) >= parseMs(prev.createdAt)) {
      latestRunBySession.set(run.sessionId, run);
    }
  }

  // 3. Recent conversations (unread first, then newest activity; excludes currently running unless unread).
  const recent: TrayRecentItem[] = [];
  let unreadCount = 0;
  for (const conv of overview.conversations) {
    if (conv.backgroundOnly) continue;
    const chat = chatById.get(conv.chatId);
    const agent = agentById.get(conv.agentId || chat?.agentId || "");
    const effectiveRead = Math.max(
      conv.readSequence ?? 0,
      readCursors[conv.id] ?? 0,
    );
    const unread = conv.unreadSequence > effectiveRead;
    if (unread) unreadCount += 1;
    const isRunning = activeBySession.has(conv.id);
    if (isRunning && !unread) continue;
    const lastActivityMs = Math.max(
      parseMs(conv.finishedAt),
      parseMs(conv.messageAt),
      parseMs(conv.createdAt),
    );
    if (lastActivityMs === 0 && !unread) continue;
    const latestRun = latestRunBySession.get(conv.id);
    const title = conversationTitle(conv, chat, fallbackTitle);
    const preview = (conv.preview ?? "").trim();
    recent.push({
      id: conv.id,
      conversation: conv,
      agent,
      title,
      preview: preview === title ? "" : preview,
      unread,
      failed: latestRun?.status === "failed",
      lastActivityMs,
      target: targetForConversation(conv.chatId, conv, latestRun?.id),
    });
  }
  recent.sort((a, b) => {
    if (a.unread !== b.unread) return a.unread ? -1 : 1;
    return b.lastActivityMs - a.lastActivityMs || a.id.localeCompare(b.id);
  });

  return {
    pending,
    running,
    recent: recent.slice(0, 12),
    unreadCount,
  };
}

export function pickDefaultTrayTab(activity: TrayActivity): TrayTab {
  if (activity.pending.length > 0) return "pending";
  if (activity.running.length > 0) return "running";
  return "recent";
}

export function pickDefaultDispatchAgent(
  agents: readonly Agent[],
  storedAgentId: string | null | undefined,
): Agent | undefined {
  const active = agents.filter((agent) => !agent.archived);
  if (!active.length) return undefined;
  if (storedAgentId) {
    const matched = active.find((agent) => agent.id === storedAgentId);
    if (matched) return matched;
  }
  return active[0];
}

export function formatRelativeElapsed(
  timestampMs: number,
  nowMs: number,
  zh: boolean,
): string {
  if (!timestampMs || timestampMs <= 0) return "";
  const deltaSec = Math.max(0, Math.floor((nowMs - timestampMs) / 1000));
  if (deltaSec < 60) return zh ? `${deltaSec}秒` : `${deltaSec}s`;
  const mins = Math.floor(deltaSec / 60);
  if (mins < 60) return zh ? `${mins}分` : `${mins}m`;
  const hours = Math.floor(mins / 60);
  if (hours < 24) return zh ? `${hours}时` : `${hours}h`;
  const days = Math.floor(hours / 24);
  return zh ? `${days}天` : `${days}d`;
}
