import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { useQuery } from "@tanstack/react-query";
import { toast } from "sonner";
import App, {
  type DesktopRemoteHost,
  type HubNavigateTarget,
} from "./App";
import { localApi, queryClient, setPeerNode } from "@/api/client";
import { subscribeChannel } from "@/api/realtime";
import type { NodeDescriptor } from "@/api/hub.gen";
import type { Event as LeverEvent, Overview } from "@/api/types.gen";
import type { PrimaryPage } from "@/components/workbench/PrimaryNavigation";
import {
  useNodeDirectory,
  type RemoteOpenTarget,
} from "@/features/nodes/NodeDirectory";

function isDesktopShellQueryKey(first: unknown): boolean {
  const s = String(first ?? "");
  return s === "desktop-local-overview" || s === "remote" || s === "node";
}

function clearDesktopWorkbenchQueries() {
  queryClient.removeQueries({
    predicate: (query) => !isDesktopShellQueryKey(query.queryKey[0]),
  });
}

export function DesktopApp() {
  const nodeDirectory = useNodeDirectory(true);
  const [nodeFilter, setNodeFilter] = useState("all");
  const [activeNodeId, setActiveNodeId] = useState<string | null>(null);
  const [activeNodeSnapshot, setActiveNodeSnapshot] =
    useState<NodeDescriptor | null>(null);
  const [initialLocalPage, setInitialLocalPage] = useState<
    PrimaryPage | undefined
  >(undefined);
  const [initialSettingsSection, setInitialSettingsSection] = useState<
    "usage" | undefined
  >(undefined);
  const navKeyRef = useRef(0);
  const [navigateTarget, setNavigateTarget] = useState<
    HubNavigateTarget | undefined
  >(undefined);

  const liveNodeEntry = useMemo(
    () =>
      activeNodeId
        ? nodeDirectory.data?.find((e) => e.node.nodeId === activeNodeId)
        : undefined,
    [activeNodeId, nodeDirectory.data],
  );

  const activeNode: NodeDescriptor | null = activeNodeId
    ? (liveNodeEntry?.node ?? activeNodeSnapshot)
    : null;

  // Keep a lightweight live copy of the local overview while operating on a
  // remote node so Local Agents stay visible & up-to-date in the unified sidebar.
  const localOverview = useQuery({
    queryKey: ["desktop-local-overview"],
    enabled: activeNodeId !== null,
    staleTime: 5_000,
    queryFn: () =>
      localApi<Overview>("/overview?scope=local&toolOutput=lazy"),
  });

  useEffect(() => {
    if (activeNodeId === null) return;
    let timer: ReturnType<typeof setTimeout> | undefined;
    const scheduleRefresh = () => {
      if (timer) return;
      timer = setTimeout(() => {
        timer = undefined;
        void queryClient.invalidateQueries({
          queryKey: ["desktop-local-overview"],
        });
      }, 300);
    };
    const stop = subscribeChannel<LeverEvent>(
      "/api/realtime",
      "local:overview",
      {
        onMessage: (e) => {
          if (!e || typeof e !== "object") return;
          if (
            e.type === "reset" ||
            e.type === "run" ||
            e.type === "request" ||
            e.type === "chats" ||
            e.type === "agents" ||
            e.type === "topic-created" ||
            e.type === "conversation-title" ||
            e.type === "conversation-read"
          ) {
            scheduleRefresh();
          }
        },
        onGap: scheduleRefresh,
      },
    );
    return () => {
      stop();
      if (timer) clearTimeout(timer);
    };
  }, [activeNodeId]);

  // Synchronously bind peer transport before <App /> renders or switches nodes.
  const prevNodeIdRef = useRef<string | null>(null);
  const nextNodeId = activeNode ? activeNode.nodeId : null;
  if (nextNodeId !== prevNodeIdRef.current) {
    // Snapshot local overview right before switching away from local so
    // LocalAgentsDirectory renders with zero flicker.
    if (prevNodeIdRef.current === null && nextNodeId !== null) {
      const currentLocal = queryClient.getQueryData<Overview>(["overview"]);
      if (currentLocal) {
        queryClient.setQueryData(["desktop-local-overview"], currentLocal);
      }
    }
    prevNodeIdRef.current = nextNodeId;
    setPeerNode(
      activeNode
        ? {
            nodeId: activeNode.nodeId,
            node: activeNode,
            spaceId: "",
          }
        : null,
    );
    clearDesktopWorkbenchQueries();
  } else if (activeNode) {
    setPeerNode({
      nodeId: activeNode.nodeId,
      node: activeNode,
      spaceId: "",
    });
  }

  useEffect(() => {
    return () => {
      setPeerNode(null);
    };
  }, []);

  // Auto-refresh remote workbench when a disconnected node comes back online.
  const prevOnlineRef = useRef<boolean | undefined>(undefined);
  useEffect(() => {
    const online = activeNode?.online;
    if (prevOnlineRef.current === false && online === true) {
      void queryClient.invalidateQueries({
        predicate: (query) => !isDesktopShellQueryKey(query.queryKey[0]),
      });
    }
    prevOnlineRef.current = online;
  }, [activeNode?.nodeId, activeNode?.online]);

  // Keep snapshot synced with live updates from nodeDirectory.
  useEffect(() => {
    if (liveNodeEntry?.node) {
      setActiveNodeSnapshot(liveNodeEntry.node);
    }
  }, [liveNodeEntry]);

  const handleSelectLocal = useCallback<DesktopRemoteHost["onSelectLocal"]>(
    (target) => {
      setActiveNodeId(null);
      setActiveNodeSnapshot(null);
      setNodeFilter((prev) =>
        prev !== "all" && prev !== "local" ? "all" : prev,
      );
      setInitialLocalPage(target?.page ?? "agents");
      setInitialSettingsSection(target?.settingsSection);
      if (
        target?.agentId ||
        target?.chatId ||
        target?.topicId ||
        target?.runId ||
        target?.newChat ||
        target?.openCreate
      ) {
        setNavigateTarget({
          agentId: target.agentId,
          chatId: target.chatId,
          topicId: target.topicId,
          runId: target.runId,
          newChat: target.newChat,
          openCreate: target.openCreate,
          createDraft: target.createDraft,
          key: ++navKeyRef.current,
        });
      } else {
        setNavigateTarget(undefined);
      }
    },
    [],
  );

  const handleSelectRemote = useCallback(
    (node: NodeDescriptor, target: RemoteOpenTarget) => {
      setInitialLocalPage(undefined);
      setInitialSettingsSection(undefined);
      setActiveNodeId(node.nodeId);
      setActiveNodeSnapshot(node);
      setNavigateTarget({
        agentId: target.agentId,
        chatId: target.chatId,
        topicId: target.topicId,
        newChat: target.newChat,
        key: ++navKeyRef.current,
      });
    },
    [],
  );

  const handleReconnectSSH = useCallback(async (nodeId: string) => {
    try {
      await localApi("/remote", { action: "ssh_reconnect", id: nodeId });
      await Promise.all([
        queryClient.invalidateQueries({ queryKey: ["remote", "nodes"] }),
        queryClient.invalidateQueries({ queryKey: ["remote", "ssh"] }),
        queryClient.invalidateQueries({ queryKey: ["overview"] }),
      ]);
      toast.success("已重新发起 SSH 连接");
    } catch (e) {
      toast.error(e instanceof Error ? e.message : String(e));
    }
  }, []);

  const handleNavigateHandled = useCallback(() => {
    setNavigateTarget(undefined);
  }, []);

  const desktopRemote = useMemo<DesktopRemoteHost>(
    () => ({
      activeNode,
      route: liveNodeEntry?.route,
      rttMs: liveNodeEntry?.rttMs,
      localOverview: localOverview.data,
      nodeDirectory: nodeDirectory.data ?? [],
      nodeFilter,
      onNodeFilterChange: setNodeFilter,
      initialPage: activeNode ? undefined : initialLocalPage,
      initialSettingsSection: activeNode ? undefined : initialSettingsSection,
      navigateTarget,
      onNavigateHandled: handleNavigateHandled,
      onSelectLocal: handleSelectLocal,
      onSelectRemote: handleSelectRemote,
      onReconnectSSH: handleReconnectSSH,
    }),
    [
      activeNode,
      liveNodeEntry?.route,
      liveNodeEntry?.rttMs,
      localOverview.data,
      nodeDirectory.data,
      nodeFilter,
      initialLocalPage,
      initialSettingsSection,
      navigateTarget,
      handleNavigateHandled,
      handleSelectLocal,
      handleSelectRemote,
      handleReconnectSSH,
    ],
  );

  return (
    <App
      key={activeNode?.nodeId ?? "local"}
      desktopRemote={desktopRemote}
    />
  );
}
