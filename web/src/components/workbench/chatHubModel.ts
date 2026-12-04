import { tabPane, type Pane, type PaneTab } from "./workspacePanes.ts";
import {
  mostRecentlyLeftTab,
  type TabLeftOrder,
  type TabVisit,
} from "./workspaceTabLimits.ts";

export type ChatHubMode = "all" | "chat" | "draft";

export const chatHubTabId = (agentId: string) => `chats:${agentId}`;

type NormalizableTab = PaneTab & {
  kind: string;
  title: string;
  chatMode?: ChatHubMode;
  chatId?: string;
  sendChatId?: string;
  expandedTopicId?: string;
};

type NormalizableWorkspace<T extends NormalizableTab> = {
  tabs: T[];
  selected: string;
  sideSelected?: string;
  previews?: Partial<Record<Pane, string>>;
  tabHistory?: TabVisit[];
  tabLeftOrder?: TabLeftOrder;
  lastChatId?: string;
};

/**
 * Forward-normalizes an Agent's persisted workspace (e.g. from v0.3.0 multi-chat
 * tabs) so main-pane `chat` / `draft` tabs consolidate into one primary `chats`
 * container tab. Detached `side`-pane chat tabs remain intact for side-by-side
 * reference.
 */
export function normalizeWorkspaceChatHub<
  T extends NormalizableTab,
  W extends NormalizableWorkspace<T>,
>(agentId: string, workspace: W): W {
  if (!agentId || agentId === "shared" || !Array.isArray(workspace.tabs)) {
    return workspace;
  }
  const hubId = chatHubTabId(agentId);
  const mainChatTabs = workspace.tabs.filter(
    (tab) =>
      tabPane(tab) === "main" &&
      (tab.kind === "chats" || tab.kind === "chat" || tab.kind === "draft"),
  );
  if (mainChatTabs.length === 0) return workspace;
  if (
    mainChatTabs.length === 1 &&
    mainChatTabs[0].kind === "chats" &&
    mainChatTabs[0].id === hubId &&
    workspace.previews?.main !== hubId
  ) {
    return workspace;
  }

  const existingHub = mainChatTabs.find((tab) => tab.kind === "chats");
  const mergedIds = new Set(mainChatTabs.map((tab) => tab.id));
  const picked =
    mainChatTabs.find((tab) => tab.id === workspace.selected) ??
    existingHub ??
    mainChatTabs.find(
      (tab) => tab.kind === "chat" && tab.id === workspace.lastChatId,
    ) ??
    mostRecentlyLeftTab(mainChatTabs, workspace) ??
    mainChatTabs[0];

  const fallbackChatId =
    (picked.kind === "chat" ? picked.id : undefined) ??
    existingHub?.chatId ??
    mainChatTabs.find((tab) => tab.kind === "chat")?.id ??
    workspace.lastChatId;

  const chatMode: ChatHubMode | undefined =
    picked.kind === "chats"
      ? picked.chatMode
      : picked.kind === "draft"
        ? "draft"
        : undefined;

  const expandedTopicId =
    picked.kind === "chat" || picked.kind === "chats"
      ? picked.expandedTopicId
      : existingHub?.expandedTopicId;

  const hubTab = {
    id: hubId,
    kind: "chats",
    title: existingHub?.title ?? "",
    pane: "main" as const,
    ...(chatMode ? { chatMode } : {}),
    ...(fallbackChatId ? { chatId: fallbackChatId } : {}),
    ...(existingHub?.sendChatId ? { sendChatId: existingHub.sendChatId } : {}),
    ...(expandedTopicId ? { expandedTopicId } : {}),
  } as T;

  let inserted = false;
  const tabs: T[] = [];
  for (const tab of workspace.tabs) {
    if (!mergedIds.has(tab.id)) {
      tabs.push(tab);
      continue;
    }
    if (!inserted) {
      tabs.push(hubTab);
      inserted = true;
    }
  }

  const selected = mergedIds.has(workspace.selected)
    ? hubId
    : workspace.selected;

  const previews =
    workspace.previews &&
    (mergedIds.has(workspace.previews.main ?? "") ||
      workspace.previews.main === hubId)
      ? { ...workspace.previews, main: undefined }
      : workspace.previews;

  let tabHistory: TabVisit[] | undefined;
  if (workspace.tabHistory) {
    const bestById = new Map<string, number>();
    const orderList: string[] = [];
    for (const visit of workspace.tabHistory) {
      const mappedId = mergedIds.has(visit.id) ? hubId : visit.id;
      const prev = bestById.get(mappedId);
      if (prev === undefined) {
        bestById.set(mappedId, visit.order);
        orderList.push(mappedId);
      } else if (visit.order > prev) {
        bestById.set(mappedId, visit.order);
      }
    }
    tabHistory = orderList.map((id) => ({ id, order: bestById.get(id)! }));
  }

  let tabLeftOrder: TabLeftOrder | undefined;
  if (workspace.tabLeftOrder) {
    const nextLeft: TabLeftOrder = {};
    for (const [id, leftOrder] of Object.entries(workspace.tabLeftOrder)) {
      const mappedId = mergedIds.has(id) ? hubId : id;
      if (mappedId === selected) continue;
      nextLeft[mappedId] =
        mappedId in nextLeft
          ? Math.max(nextLeft[mappedId], leftOrder)
          : leftOrder;
    }
    if (Object.keys(nextLeft).length > 0) tabLeftOrder = nextLeft;
  }

  return {
    ...workspace,
    tabs,
    selected,
    previews,
    tabHistory,
    tabLeftOrder,
    lastChatId: fallbackChatId ?? workspace.lastChatId,
  };
}
