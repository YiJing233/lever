import { useEffect, useState } from "react";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import {
  ChevronDown,
  ChevronRight,
  CircleHelp,
  Laptop,
  LoaderCircle,
  MessageSquare,
  Plus,
  RefreshCw,
  Server,
  Terminal,
  WifiOff,
} from "lucide-react";
import { active, localApi } from "@/api/client";
import { subscribeChannel } from "@/api/realtime";
import type { NodeDescriptor } from "@/api/hub.gen";
import type { Event as LeverEvent, Overview } from "@/api/types.gen";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select";
import { AgentAvatar } from "@/features/agents/AgentAvatar";
import { nodeAgentKey, type NodeOverview } from "./nodes";

const directoryKey = ["remote", "nodes"] as const;

const ROUTE_SHORT_LABEL: Record<string, string> = {
  ssh: "SSH",
  lan: "局域网",
  hub: "Hub",
};

const ROUTE_LONG_LABEL: Record<string, string> = {
  ssh: "SSH 直连",
  lan: "局域网直连",
  hub: "经 Hub 连接",
};

const ACCESS_LABEL: Record<string, string> = {
  admin: "管理权限",
  workspace: "工作区权限",
  chat: "仅对话",
};

export function useNodeDirectory(enabled = true) {
  const client = useQueryClient();
  const directory = useQuery({
    queryKey: directoryKey,
    queryFn: () => localApi<NodeOverview[]>("/nodes"),
    enabled,
    refetchInterval: enabled ? 5000 : false,
  });
  const onlineNodeKey = enabled
    ? (directory.data ?? [])
        .filter(({ node }) => node.online)
        .map(({ node }) => node.nodeId)
        .sort()
        .join(",")
    : "";
  useEffect(() => {
    if (!onlineNodeKey) return;
    const nodeIds = onlineNodeKey.split(",").filter(Boolean);
    let refreshTimer: ReturnType<typeof setTimeout> | undefined;
    const scheduleDirectoryRefresh = () => {
      if (refreshTimer) return;
      refreshTimer = setTimeout(() => {
        refreshTimer = undefined;
        void client.invalidateQueries({ queryKey: directoryKey });
      }, 250);
    };
    const handleEvent = (e: LeverEvent) => {
      if (!e || typeof e !== "object") return;
      if (e.type === "conversation-read" && e.readSequence) {
        const read = e.readSequence;
        client.setQueryData<NodeOverview[]>(directoryKey, (entries) =>
          entries?.map((v) => {
            if (v.node.nodeId !== e.nodeId) return v;
            const conversations = (v.conversations ?? []).map((c) =>
              c.id === e.sessionId
                ? { ...c, readSequence: Math.max(c.readSequence ?? 0, read) }
                : c,
            );
            return { ...v, conversations };
          }),
        );
        return;
      }
      if (
        e.type === "reset" ||
        e.type === "run" ||
        e.type === "request" ||
        e.type === "chats" ||
        e.type === "agents" ||
        e.type === "topic-created" ||
        e.type === "conversation-title"
      ) {
        scheduleDirectoryRefresh();
      }
    };
    const unsubs = nodeIds.map((nodeId) =>
      subscribeChannel<LeverEvent>("/api/realtime", `node:${nodeId}:overview`, {
        onMessage: handleEvent,
        onGap: scheduleDirectoryRefresh,
      }),
    );
    return () => {
      for (const stop of unsubs) stop();
      if (refreshTimer) clearTimeout(refreshTimer);
    };
  }, [onlineNodeKey, client]);
  return directory;
}

export function NodeFilter({
  nodes,
  value,
  onChange,
}: {
  nodes: NodeOverview[];
  value: string;
  onChange: (v: string) => void;
}) {
  return (
    <div className="mx-(--sidebar-gutter) mb-1">
      <Select value={value} onValueChange={onChange}>
        <SelectTrigger size="sm" className="w-full" aria-label="按设备筛选">
          <SelectValue />
        </SelectTrigger>
        <SelectContent>
          <SelectItem value="all">全部设备</SelectItem>
          <SelectItem value="local">
            <span className="flex items-center gap-1.5">
              <Laptop className="size-3.5 text-muted-foreground" />
              <span>本机</span>
            </span>
          </SelectItem>
          {nodes.map(({ node, route }) => (
            <SelectItem key={node.nodeId} value={node.nodeId}>
              <span className="flex items-center gap-1.5">
                <span
                  className={
                    node.online
                      ? "size-1.5 shrink-0 rounded-full bg-emerald-500"
                      : "size-1.5 shrink-0 rounded-full bg-muted-foreground/50"
                  }
                />
                <span className="truncate">{node.name}</span>
                {route && ROUTE_SHORT_LABEL[route] && (
                  <span className="text-[10.5px] text-muted-foreground">
                    · {ROUTE_SHORT_LABEL[route]}
                  </span>
                )}
              </span>
            </SelectItem>
          ))}
        </SelectContent>
      </Select>
    </div>
  );
}

export interface RemoteOpenTarget {
  agentId: string;
  chatId?: string;
  topicId?: string;
  newChat?: boolean;
}

export function NodeDirectory({
  nodes,
  filter,
  selected,
  excludeNodeId,
  onOpen,
}: {
  nodes: NodeOverview[];
  filter: string;
  selected: string;
  excludeNodeId?: string;
  onOpen: (node: NodeDescriptor, target: RemoteOpenTarget) => void;
}) {
  const [expanded, setExpanded] = useState<Record<string, boolean>>({});

  const visibleNodes = nodes.filter(
    (v) =>
      v.node.nodeId !== excludeNodeId &&
      (filter === "all" || filter === v.node.nodeId) &&
      (v.agents?.filter((a) => !a.archived).length ?? 0) > 0,
  );

  if (visibleNodes.length === 0) return null;

  return (
    <div className="mt-2 flex flex-col gap-2 px-(--sidebar-gutter)">
      {visibleNodes.map(({ node, agents, chats, conversations, runs, requests, route }) => {
        const activeAgents = (agents ?? []).filter((a) => !a.archived);
        const routeBadge = route ? ROUTE_SHORT_LABEL[route] : undefined;
        return (
          <div key={node.nodeId} className="flex flex-col gap-0.5">
            <div className="flex items-center gap-1.5 px-2 pt-1 pb-0.5 text-[11px] font-medium text-muted-foreground">
              <span
                className={
                  node.online
                    ? "size-1.5 shrink-0 rounded-full bg-emerald-500"
                    : "size-1.5 shrink-0 rounded-full bg-muted-foreground/50"
                }
                aria-label={node.online ? "在线" : "离线"}
              />
              <span className="min-w-0 truncate">{node.name}</span>
              {routeBadge && (
                <span className="shrink-0 text-[10px] text-muted-foreground/80">
                  · {routeBadge}
                </span>
              )}
              {!node.online && (
                <span className="ml-auto shrink-0 text-[10px] text-muted-foreground/80">
                  离线
                </span>
              )}
            </div>

            {activeAgents.map((agent) => {
              const key = nodeAgentKey(node.nodeId, agent.id);
              const agentChats = (chats ?? []).filter(
                (c) => c.agentId === agent.id,
              );
              const agentConvs = (conversations ?? []).filter(
                (c) => c.agentId === agent.id,
              );
              const isRunning = (runs ?? []).some(
                (r) =>
                  r.agentId === agent.id &&
                  (r.status === "running" || r.status === "starting"),
              );
              const hasWaiting =
                (runs ?? []).some(
                  (r) => r.agentId === agent.id && r.status === "waiting_user",
                ) ||
                (requests ?? []).some(
                  (req) =>
                    req.status === "pending" &&
                    agentChats.some((c) => c.id === req.chatId),
                );
              const unread = agentConvs.some(
                (c) => c.unreadSequence > (c.readSequence ?? 0),
              );
              const isExpanded = !!expanded[key];
              const hasExpandable = agentChats.length > 0;

              // Sort chats by latest conversation sequence descending
              const convByChat = new Map<
                string,
                { seq: number; unread: boolean; title?: string }
              >();
              for (const conv of agentConvs) {
                const prev = convByChat.get(conv.chatId);
                const seq = Math.max(
                  prev?.seq ?? 0,
                  conv.unreadSequence ?? 0,
                );
                const convUnread =
                  (prev?.unread ?? false) ||
                  conv.unreadSequence > (conv.readSequence ?? 0);
                convByChat.set(conv.chatId, {
                  seq,
                  unread: convUnread,
                  title: conv.kind === "main" ? conv.title : prev?.title,
                });
              }
              const sortedChats = [...agentChats]
                .sort((a, b) => {
                  const seqDiff =
                    (convByChat.get(b.id)?.seq ?? 0) -
                    (convByChat.get(a.id)?.seq ?? 0);
                  if (seqDiff !== 0) return seqDiff;
                  return (b.updatedAt || b.createdAt).localeCompare(
                    a.updatedAt || a.createdAt,
                  );
                })
                .slice(0, 8);

              return (
                <div key={key} className="flex flex-col">
                  <div className="group flex items-center gap-0.5">
                    {hasExpandable ? (
                      <button
                        type="button"
                        aria-label={isExpanded ? "收起对话" : "展开对话"}
                        className="flex size-5 shrink-0 items-center justify-center rounded text-muted-foreground/70 transition-colors hover:bg-muted hover:text-foreground"
                        onClick={() =>
                          setExpanded((prev) => ({
                            ...prev,
                            [key]: !prev[key],
                          }))
                        }
                      >
                        {isExpanded ? (
                          <ChevronDown className="size-3" />
                        ) : (
                          <ChevronRight className="size-3" />
                        )}
                      </button>
                    ) : (
                      <span className="size-5 shrink-0" aria-hidden="true" />
                    )}

                    <Button
                      className="h-8 min-w-0 flex-1 justify-start gap-2 px-1.5"
                      variant={selected === key ? "secondary" : "ghost"}
                      onClick={() => onOpen(node, { agentId: agent.id })}
                      title={`${agent.name} · ${node.name}`}
                    >
                      <AgentAvatar
                        agent={agent}
                        nodeId={node.nodeId}
                        size="sm"
                      />
                      <span className="min-w-0 flex-1 truncate text-left text-[13px]">
                        {agent.name}
                      </span>
                      {hasWaiting ? (
                        <CircleHelp
                          className="size-3.5 shrink-0 text-amber-500"
                          aria-label="等待输入或确认"
                        />
                      ) : isRunning ? (
                        <LoaderCircle
                          className="size-3.5 shrink-0 animate-spin text-muted-foreground"
                          aria-label="运行中"
                        />
                      ) : unread ? (
                        <span
                          className="size-1.5 shrink-0 rounded-full bg-foreground"
                          role="img"
                          aria-label="有未读消息"
                        />
                      ) : null}
                    </Button>

                    {node.online && (
                      <Button
                        type="button"
                        size="icon-xs"
                        variant="ghost"
                        aria-label={`在 ${node.name} 为 ${agent.name} 新建对话`}
                        title="新建对话"
                        className="shrink-0 opacity-0 transition-opacity group-hover:opacity-100 focus-visible:opacity-100"
                        onClick={() =>
                          onOpen(node, { agentId: agent.id, newChat: true })
                        }
                      >
                        <Plus className="size-3.5" />
                      </Button>
                    )}
                  </div>

                  {isExpanded && sortedChats.length > 0 && (
                    <div className="ml-6 flex flex-col gap-0.5 border-l border-border/70 py-0.5 pl-2">
                      {sortedChats.map((chat) => {
                        const meta = convByChat.get(chat.id);
                        const chatTopics = agentConvs
                          .filter(
                            (c) =>
                              c.chatId === chat.id &&
                              c.kind === "topic",
                          )
                          .slice(0, 4);
                        const chatRunning = (runs ?? []).some(
                          (r) => r.chatId === chat.id && active(r.status),
                        );
                        return (
                          <div key={chat.id} className="flex flex-col gap-0.5">
                            <button
                              type="button"
                              className="flex items-center gap-1.5 rounded-md px-2 py-1 text-left text-xs text-muted-foreground transition-colors hover:bg-muted/70 hover:text-foreground"
                              onClick={() =>
                                onOpen(node, {
                                  agentId: agent.id,
                                  chatId: chat.id,
                                })
                              }
                            >
                              <MessageSquare className="size-3 shrink-0 opacity-70" />
                              <span className="min-w-0 flex-1 truncate">
                                {chat.title || meta?.title || "新对话"}
                              </span>
                              {chatRunning ? (
                                <LoaderCircle className="size-3 shrink-0 animate-spin" />
                              ) : meta?.unread ? (
                                <span className="size-1.5 shrink-0 rounded-full bg-foreground" />
                              ) : null}
                            </button>
                            {chatTopics.map((topic) => (
                              <button
                                key={topic.id}
                                type="button"
                                className="ml-3 flex items-center gap-1.5 rounded-md px-2 py-0.5 text-left text-[11.5px] text-muted-foreground/85 transition-colors hover:bg-muted/70 hover:text-foreground"
                                onClick={() =>
                                  onOpen(node, {
                                    agentId: agent.id,
                                    chatId: chat.id,
                                    topicId: topic.id,
                                  })
                                }
                              >
                                <span className="shrink-0 opacity-50">#</span>
                                <span className="min-w-0 flex-1 truncate">
                                  {topic.title || "子话题"}
                                </span>
                                {topic.unreadSequence >
                                  (topic.readSequence ?? 0) && (
                                  <span className="size-1.5 shrink-0 rounded-full bg-foreground" />
                                )}
                              </button>
                            ))}
                          </div>
                        );
                      })}
                    </div>
                  )}
                </div>
              );
            })}
          </div>
        );
      })}
    </div>
  );
}

/**
 * Renders the user's Local Agents at the top of the unified sidebar while a
 * Remote/Devbox node is mounted in the full Desktop workbench.
 */
export function LocalAgentsDirectory({
  overview,
  onSelectLocal,
}: {
  overview?: Overview;
  onSelectLocal: (target: {
    agentId: string;
    chatId?: string;
    newChat?: boolean;
  }) => void;
}) {
  const [expanded, setExpanded] = useState<Record<string, boolean>>({});
  const activeAgents = (overview?.agents ?? []).filter((a) => !a.archived);
  if (activeAgents.length === 0) return null;

  const chats = overview?.chats ?? [];
  const conversations = overview?.conversations ?? [];
  const runs = overview?.runs ?? [];
  const requests = overview?.requests ?? [];

  return (
    <div className="mb-2 flex flex-col gap-0.5 border-b border-border/60 px-(--sidebar-gutter) pb-2">
      <div className="flex items-center gap-1.5 px-2 pt-1 pb-0.5 text-[11px] font-medium text-muted-foreground">
        <Laptop className="size-3 shrink-0" />
        <span>本机</span>
      </div>

      {activeAgents.map((agent) => {
        const agentChats = chats.filter(
          (c) => c.agentId === agent.id,
        );
        const agentConvs = conversations.filter((c) => c.agentId === agent.id);
        const isRunning = runs.some(
          (r) =>
            r.agentId === agent.id &&
            (r.status === "running" || r.status === "starting"),
        );
        const hasWaiting =
          runs.some(
            (r) => r.agentId === agent.id && r.status === "waiting_user",
          ) ||
          requests.some(
            (req) =>
              req.status === "pending" &&
              agentChats.some((c) => c.id === req.chatId),
          );
        const unread = agentConvs.some(
          (c) => c.unreadSequence > (c.readSequence ?? 0),
        );
        const isExpanded = !!expanded[agent.id];
        const sortedChats = [...agentChats]
          .sort((a, b) =>
            (b.updatedAt || b.createdAt).localeCompare(
              a.updatedAt || a.createdAt,
            ),
          )
          .slice(0, 6);

        return (
          <div key={agent.id} className="flex flex-col">
            <div className="group flex items-center gap-0.5">
              {agentChats.length > 0 ? (
                <button
                  type="button"
                  aria-label={isExpanded ? "收起对话" : "展开对话"}
                  className="flex size-5 shrink-0 items-center justify-center rounded text-muted-foreground/70 transition-colors hover:bg-muted hover:text-foreground"
                  onClick={() =>
                    setExpanded((prev) => ({
                      ...prev,
                      [agent.id]: !prev[agent.id],
                    }))
                  }
                >
                  {isExpanded ? (
                    <ChevronDown className="size-3" />
                  ) : (
                    <ChevronRight className="size-3" />
                  )}
                </button>
              ) : (
                <span className="size-5 shrink-0" aria-hidden="true" />
              )}

              <Button
                className="h-8 min-w-0 flex-1 justify-start gap-2 px-1.5"
                variant="ghost"
                onClick={() => onSelectLocal({ agentId: agent.id })}
                title={`${agent.name} · 本机`}
              >
                <AgentAvatar agent={agent} local size="sm" />
                <span className="min-w-0 flex-1 truncate text-left text-[13px]">
                  {agent.name}
                </span>
                {hasWaiting ? (
                  <CircleHelp
                    className="size-3.5 shrink-0 text-amber-500"
                    aria-label="等待输入或确认"
                  />
                ) : isRunning ? (
                  <LoaderCircle
                    className="size-3.5 shrink-0 animate-spin text-muted-foreground"
                    aria-label="运行中"
                  />
                ) : unread ? (
                  <span
                    className="size-1.5 shrink-0 rounded-full bg-foreground"
                    role="img"
                    aria-label="有未读消息"
                  />
                ) : null}
              </Button>

              <Button
                type="button"
                size="icon-xs"
                variant="ghost"
                aria-label={`为本机 ${agent.name} 新建对话`}
                title="新建对话"
                className="shrink-0 opacity-0 transition-opacity group-hover:opacity-100 focus-visible:opacity-100"
                onClick={() =>
                  onSelectLocal({ agentId: agent.id, newChat: true })
                }
              >
                <Plus className="size-3.5" />
              </Button>
            </div>

            {isExpanded && sortedChats.length > 0 && (
              <div className="ml-6 flex flex-col gap-0.5 border-l border-border/70 py-0.5 pl-2">
                {sortedChats.map((chat) => (
                  <button
                    key={chat.id}
                    type="button"
                    className="flex items-center gap-1.5 rounded-md px-2 py-1 text-left text-xs text-muted-foreground transition-colors hover:bg-muted/70 hover:text-foreground"
                    onClick={() =>
                      onSelectLocal({ agentId: agent.id, chatId: chat.id })
                    }
                  >
                    <MessageSquare className="size-3 shrink-0 opacity-70" />
                    <span className="min-w-0 flex-1 truncate">
                      {chat.title || "新对话"}
                    </span>
                  </button>
                ))}
              </div>
            )}
          </div>
        );
      })}
    </div>
  );
}

/**
 * Slim status bar at the top of the Desktop workbench when operating on a
 * remote/Devbox node, giving clear context and offline reconnect action.
 */
export function RemoteWorkbenchBanner({
  node,
  route,
  rttMs,
  onReconnect,
  onReturnLocal,
}: {
  node: NodeDescriptor;
  route?: string;
  rttMs?: number;
  onReconnect?: () => Promise<void>;
  onReturnLocal: () => void;
}) {
  const [reconnecting, setReconnecting] = useState(false);
  const routeLabel = route ? ROUTE_LONG_LABEL[route] ?? route : "远程连接";
  const accessLabel = ACCESS_LABEL[node.accessLevel] ?? node.accessLevel;
  const offline = !node.online;

  return (
    <div
      className={`flex shrink-0 items-center justify-between gap-2 border-b px-3 py-1 text-xs ${
        offline
          ? "border-amber-500/30 bg-amber-500/10 text-foreground"
          : "border-border/70 bg-muted/30 text-muted-foreground"
      }`}
    >
      <div className="flex min-w-0 items-center gap-2">
        {offline ? (
          <WifiOff className="size-3.5 shrink-0 text-amber-600 dark:text-amber-400" />
        ) : route === "ssh" ? (
          <Terminal className="size-3.5 shrink-0 text-muted-foreground" />
        ) : (
          <Server className="size-3.5 shrink-0 text-muted-foreground" />
        )}
        <span className="truncate font-medium text-foreground">
          {node.name}
        </span>
        <Badge variant="outline" className="h-4.5 px-1.5 text-[10.5px]">
          {routeLabel}
        </Badge>
        {!offline && rttMs && rttMs > 0 ? (
          <span className="tabular-nums text-[11px]">{rttMs}ms</span>
        ) : null}
        {accessLabel && (
          <span className="hidden text-[11px] sm:inline">· {accessLabel}</span>
        )}
        {offline && (
          <span className="truncate text-[11px] text-amber-700 dark:text-amber-300">
            · 节点离线，当前为只读缓存
          </span>
        )}
        {!offline && node.draining && (
          <span className="truncate text-[11px] text-amber-700 dark:text-amber-300">
            · 暂停接单
          </span>
        )}
      </div>

      <div className="flex shrink-0 items-center gap-1.5">
        {offline && route === "ssh" && onReconnect && (
          <Button
            type="button"
            size="xs"
            variant="outline"
            disabled={reconnecting}
            onClick={async () => {
              setReconnecting(true);
              try {
                await onReconnect();
              } finally {
                setReconnecting(false);
              }
            }}
          >
            <RefreshCw
              className={`size-3 ${reconnecting ? "animate-spin" : ""}`}
              data-icon="inline-start"
            />
            重新连接
          </Button>
        )}
        <Button
          type="button"
          size="xs"
          variant="ghost"
          onClick={onReturnLocal}
        >
          切回本机
        </Button>
      </div>
    </div>
  );
}
