import {
  APIError,
  queryClient,
  setPeerNode,
} from "@/api/client";
import {
  useCallback,
  useEffect,
  useLayoutEffect,
  useMemo,
  useRef,
  useState,
} from "react";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { call, on } from "mygo-runtime";
import {
  Bell,
  Laptop,
  LayoutGrid,
  Monitor,
  Plus,
  QrCode,
  Search,
  Settings2,
  Shield,
  Smartphone,
  User,
  Wifi,
  WifiOff,
  X,
} from "lucide-react";
import App, {
  type HubNavigateTarget,
  type HubPrimaryPage,
  type HubWorkbenchHost,
} from "@/App";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import {
  Empty,
  EmptyDescription,
  EmptyHeader,
  EmptyTitle,
} from "@/components/ui/empty";
import { Input } from "@/components/ui/input";
import {
  InputGroup,
  InputGroupAddon,
  InputGroupButton,
  InputGroupInput,
} from "@/components/ui/input-group";
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select";
import {
  ICON_RAIL_WIDTH,
  NAVIGATION_MAX_WIDTH,
  WorkbenchShell,
  type NavigationSizing,
} from "@/components/workbench/PrimaryNavigation";
import { SecondarySidebar } from "@/components/workbench/SecondarySidebar";
import { TaskStatusIcon } from "@/features/tasks/TaskStatusIcon";
import type { TaskStatus } from "@/features/tasks/taskDocument";
import { usePreferences } from "@/features/settings/Preferences";
import { useTheme, type Theme } from "@/hooks/useTheme";
import { cn } from "@/lib/utils";
import type {
  Device,
  InboxItem,
  NodeDescriptor,
  PushNotice,
  Record as Shared,
  Task,
} from "@/api/hub.gen";
import {
  canUsePeerChat,
  clearNodeState,
  type NodeOverview,
} from "@/features/nodes/nodes";
import { fetchArchive, savedArchive } from "./archive";
import {
  clearSaved,
  pairPhone,
  readLocal,
  saveLocal,
  type Account,
  type Transport,
} from "./client";
import { ScanPairing } from "./ScanPairing";
import {
  DevicesPanel,
  ProfilePanel,
  type DeviceFilterKind,
  type HubSettingsSection,
} from "./Devices";
import { Conversation, type Command } from "./Conversation";
import { createTaskFromChat, NewTask, TaskDetail } from "./Tasks";
import { HubNavIcon, LeverMark } from "./ui";
import "./hub.css";

function isHubQueryKey(first: unknown): boolean {
  const s = String(first ?? "");
  return s === "me" || s === "mobile" || s === "hub" || s.startsWith("lever:hub:");
}

function clearWorkbenchQueries() {
  queryClient.removeQueries({
    predicate: (query) => !isHubQueryKey(query.queryKey[0]),
  });
}

export function HubApp({
  transport,
  origin,
}: {
  transport: Transport;
  origin?: string;
}) {
  return <Entry transport={transport} origin={origin} />;
}

export interface Workspace {
  transport: Transport;
  path: string;
  key: string;
  origin: string;
  refresh(): void;
  go(route: string): void;
  act(fn: () => Promise<void>): Promise<void>;
}

function useIsCompact() {
  const [compact, setCompact] = useState(() =>
    typeof window !== "undefined" ? window.innerWidth <= 760 : false,
  );
  useEffect(() => {
    const mq = window.matchMedia("(max-width: 760px)");
    const update = () => setCompact(mq.matches);
    update();
    mq.addEventListener("change", update);
    return () => mq.removeEventListener("change", update);
  }, []);
  return compact;
}

function Entry({
  transport,
  origin,
}: {
  transport: Transport;
  origin?: string;
}) {
  const { theme, setTheme } = useTheme();
  const qc = useQueryClient();
  const me = useQuery({
    queryKey: ["me"],
    queryFn: () => transport.request<Account>("/api/me"),
    retry: false,
    staleTime: 1000,
  });
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const act = async (fn: () => Promise<void>) => {
    setError("");
    setBusy(true);
    try {
      await fn();
    } catch (e) {
      setError(String(e instanceof Error ? e.message : e));
    } finally {
      setBusy(false);
    }
  };
  const [link, setLink] = useState("");
  const submitPairLink = (pairLink: string) =>
    void act(async () => {
      await pairPhone(pairLink);
      const account = await transport.request<Account>("/api/me");
      const status = await transport
        .request<{
          available: boolean;
        }>("/api/spaces/" + account.spaces[0].id + "/push")
        .catch(() => null);
      if (status?.available) void call("Mobile.SetPush", true).catch(() => {});
      await qc.invalidateQueries();
    });
  const pairedRef = useRef(false);
  pairedRef.current = !!me.data;
  useEffect(() => {
    if (transport.kind !== "mobile") return;
    const check = () =>
      void call<string>("Mobile.PairingLink")
        .then((v) => {
          if (!v) return;
          if (pairedRef.current) {
            submitPairLink(v);
          } else {
            setLink(v);
          }
        })
        .catch(() => {});
    check();
    const timer = setInterval(check, 1200);
    return () => clearInterval(timer);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [transport]);

  useEffect(() => {
    if (!me.data) {
      setPeerNode(null);
      clearWorkbenchQueries();
    }
  }, [me.data]);

  if (me.isLoading) {
    return (
      <main className="hub-login">
        <div className="flex flex-col items-center gap-3">
          <LeverMark size={52} />
          <span className="text-xs text-muted-foreground">正在连接 Lever…</span>
        </div>
      </main>
    );
  }

  if (!me.data) {
    return (
      <main className="hub-login">
        <form
          className="hub-login-card dialog-surface"
          onSubmit={(e) => {
            e.preventDefault();
            if (transport.kind === "mobile") {
              submitPairLink(link);
              return;
            }
            const f = new FormData(e.currentTarget);
            void act(async () => {
              await transport.request("/api/login", "POST", {
                name: f.get("user"),
                password: f.get("password"),
              });
              await qc.invalidateQueries({ queryKey: ["me"] });
            });
          }}
        >
          <div className="flex flex-col items-center gap-2.5 text-center">
            <LeverMark size={56} />
            <div className="flex flex-col gap-0.5">
              <h1 className="text-[22px] font-semibold tracking-tight">
                {transport.kind === "mobile" ? "Lever" : "登录 Lever Hub"}
              </h1>
              <p className="text-xs text-muted-foreground">
                {transport.kind === "mobile"
                  ? "连接你的工作电脑，随时与 Agent 对话并审批操作"
                  : "登录你的自托管 Lever Hub 协作空间"}
              </p>
            </div>
          </div>

          {transport.kind === "mobile" ? (
            <div className="flex flex-col gap-3.5">
              <ScanPairing
                onLink={(scanned) => {
                  setLink(scanned);
                  submitPairLink(scanned);
                }}
              />
              <div className="flex items-center gap-2.5 text-[11px] text-muted-foreground">
                <span className="h-px flex-1 bg-border" />
                <span>或粘贴配对链接</span>
                <span className="h-px flex-1 bg-border" />
              </div>
              <label className="flex flex-col gap-1.5 text-[13px] font-medium">
                配对链接
                <Input
                  aria-label="配对链接"
                  placeholder="粘贴局域网直连或 Hub 配对链接"
                  value={link}
                  onChange={(e) => setLink(e.target.value)}
                  required
                />
              </label>
            </div>
          ) : (
            <div className="flex flex-col gap-3">
              <label className="flex flex-col gap-1.5 text-[13px] font-medium">
                账号
                <Input
                  name="user"
                  autoComplete="username"
                  defaultValue="admin"
                  required
                />
              </label>
              <label className="flex flex-col gap-1.5 text-[13px] font-medium">
                密码
                <Input
                  name="password"
                  type="password"
                  autoComplete="current-password"
                  required
                />
              </label>
            </div>
          )}

          <Button type="submit" className="h-9 w-full" disabled={busy}>
            {transport.kind === "mobile"
              ? busy
                ? "正在配对…"
                : "连接并配对"
              : "登录"}
          </Button>
          {error && (
            <p role="alert" className="text-center text-xs text-destructive">
              {error}
            </p>
          )}
        </form>
      </main>
    );
  }

  return (
    <Workbench
      key={me.data.hub.id + me.data.userId}
      account={me.data}
      transport={transport}
      origin={origin ?? me.data.origin}
      theme={theme}
      onThemeChange={setTheme}
      onLogout={() =>
        void act(async () => {
          setPeerNode(null);
          if (transport.kind === "mobile") await call("Mobile.Unpair");
          else await transport.request("/api/logout", "POST", {});
          clearSaved(me.data.hub.id, me.data.userId);
          qc.clear();
          await me.refetch();
        })
      }
    />
  );
}

function useSavedFilter<T>(key: string, initial: T): [T, (value: T) => void] {
  const [local, setLocal] = useState(() => ({
    key,
    value: readLocal(key, initial),
  }));
  return [
    local.key === key ? local.value : readLocal(key, initial),
    (value) => {
      saveLocal(key, value);
      setLocal({ key, value });
    },
  ];
}

function useSavedScroll(key: string) {
  const ref = useRef<HTMLDivElement>(null);
  useLayoutEffect(() => {
    const node = ref.current;
    if (!node) return;
    const target = readLocal<number>(key, 0);
    const observer = new MutationObserver(restore);
    function restore() {
      if (node && node.scrollHeight - node.clientHeight >= target) {
        node.scrollTop = target;
        observer.disconnect();
      }
    }
    const stop = () => observer.disconnect();
    const save = () => saveLocal(key, node.scrollTop);
    observer.observe(node, { childList: true, subtree: true });
    restore();
    node.addEventListener("wheel", stop, { passive: true });
    node.addEventListener("touchstart", stop, { passive: true });
    window.addEventListener("pagehide", save);
    return () => {
      stop();
      save();
      node.removeEventListener("wheel", stop);
      node.removeEventListener("touchstart", stop);
      window.removeEventListener("pagehide", save);
    };
  }, [key]);
  return ref;
}

function Workbench({
  account,
  transport,
  origin,
  theme,
  onThemeChange,
  onLogout,
}: {
  account: Account;
  transport: Transport;
  origin?: string;
  theme: Theme;
  onThemeChange: (next: Theme) => void;
  onLogout: () => void;
}) {
  const qc = useQueryClient();
  const compact = useIsCompact();
  const isMobileUI = transport.kind === "mobile" || compact;
  const { preferences } = usePreferences();

  const prefix = `lever:hub:${account.hub.id}:${account.userId}:${account.deviceId || "browser"}:`;
  const [route, setRoute] = useState(() =>
    transport.kind === "web" && location.pathname.startsWith("/s/")
      ? location.pathname
      : readLocal(prefix + "route", ""),
  );
  const parts = route.split("/").filter(Boolean);
  const space =
    account.spaces.find((v) => v.id === parts[1]) ?? account.spaces[0];
  const base = "/s/" + space.id;

  const isConversationRoute =
    parts[2] === "devices" && parts.length >= 5 && !!parts[3];
  const isDevicesTab = parts[2] === "devices" && !isConversationRoute;
  const section: HubPrimaryPage =
    parts[2] === "tasks"
      ? "tasks"
      : parts[2] === "settings" || parts[2] === "me"
        ? "settings"
        : isDevicesTab
          ? "devices"
          : "agents";

  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const [sidebarOpen, setSidebarOpen] = useState(true);
  const [pairDialogOpen, setPairDialogOpen] = useState(
    () => isDevicesTab && parts[3] === "pair",
  );
  const [deviceFilterKind, setDeviceFilterKind] =
    useState<DeviceFilterKind>("all");
  const [settingsSection, setSettingsSection] =
    useState<HubSettingsSection>("general");
  const [showClosedTasks, setShowClosedTasks] = useState(false);

  useEffect(() => {
    if (isDevicesTab && parts[3] === "pair") {
      setPairDialogOpen(true);
    }
  }, [isDevicesTab, parts]);

  const path = "/api/spaces/" + space.id;
  const key = prefix + space.id;

  const go = useCallback(
    (s: string) => {
      const next = base + "/" + s;
      setRoute(next);
      saveLocal(prefix + "route", next);
      if (transport.kind === "web" && location.pathname !== next)
        history.pushState(null, "", next);
      setError("");
    },
    [base, prefix, transport.kind],
  );

  useEffect(() => {
    if (transport.kind !== "web") return;
    const pop = () => setRoute(location.pathname);
    window.addEventListener("popstate", pop);
    return () => window.removeEventListener("popstate", pop);
  }, [transport]);

  const refresh = useCallback(() => {
    void qc.invalidateQueries({ queryKey: [key] });
  }, [qc, key]);

  useEffect(() => {
    const sync = () => {
      void qc.invalidateQueries(
        { queryKey: [key] },
        { cancelRefetch: false },
      );
    };
    const wake = () => {
      if (document.visibilityState !== "hidden") sync();
    };
    window.addEventListener("focus", wake);
    document.addEventListener("visibilitychange", wake);
    window.addEventListener("online", wake);
    let alive = true;
    const openNotice = async () => {
      const n = await call<PushNotice | null>("Mobile.OpenedNotice");
      if (!alive || !n || n.hubId !== account.hub.id || n.spaceId !== space.id)
        return;
      const ids = [
        n.deviceId,
        n.chatId,
        n.sessionId,
        n.requestId,
        n.runId,
      ].filter(Boolean);
      if (!ids.every((id) => /^[\w-]{1,160}$/.test(id!))) return;
      const dest =
        base +
        "/devices/" +
        n.deviceId +
        "/chats/" +
        n.chatId +
        (n.sessionId ? "/topics/" + n.sessionId : "") +
        (n.requestId
          ? "/requests/" + n.requestId
          : n.runId
            ? "/runs/" + n.runId
            : "");
      setRoute(dest);
      saveLocal(prefix + "route", dest);
      sync();
    };
    const watch = () => {
      void call("Mobile.Watch", document.visibilityState !== "hidden").catch(
        () => {},
      );
    };
    let off: (() => void) | undefined;
    if (transport.kind === "mobile") {
      off = on<string>("lever:mobile-changed", (reason) => {
        void qc.invalidateQueries({ queryKey: ["overview"] });
        if (reason === "unpaired") {
          clearSaved(account.hub.id, account.userId);
          setPeerNode(null);
          qc.clear();
          void qc.invalidateQueries({ queryKey: ["me"] });
          window.location.reload();
        } else if (reason === "opened") void openNotice().catch(() => {});
        else wake();
      });
      watch();
      void openNotice().catch(() => {});
      document.addEventListener("visibilitychange", watch);
    }
    const stream =
      transport.kind === "web" ? new EventSource(path + "/events") : undefined;
    if (stream) stream.onmessage = sync;
    const timer = setInterval(wake, stream ? 60000 : 4000);
    return () => {
      alive = false;
      off?.();
      if (transport.kind === "mobile") {
        document.removeEventListener("visibilitychange", watch);
        void call("Mobile.Watch", false).catch(() => {});
      }
      window.removeEventListener("online", wake);
      stream?.close();
      clearInterval(timer);
      window.removeEventListener("focus", wake);
      document.removeEventListener("visibilitychange", wake);
    };
  }, [
    key,
    path,
    qc,
    transport,
    account.hub.id,
    account.userId,
    space.id,
    base,
    prefix,
  ]);

  const ws: Workspace = useMemo(
    () => ({
      transport,
      path,
      key,
      origin: origin ?? (transport.kind === "mobile" ? "" : location.origin),
      refresh,
      go,
      act: async (fn) => {
        setBusy(true);
        setError("");
        try {
          await fn();
          refresh();
        } catch (e) {
          setError(e instanceof Error ? e.message : String(e));
        } finally {
          setBusy(false);
        }
      },
    }),
    [transport, path, key, origin, refresh, go],
  );

  const native = transport.kind !== "web";
  const cachedQuery = <T,>(resource: string) => ({
    queryKey: [key, resource],
    initialData: native
      ? readLocal<T | undefined>(key + ":" + resource, undefined)
      : undefined,
    initialDataUpdatedAt: 0,
    retry: false,
    staleTime: 1000,
    queryFn: async () => {
      const value = await transport.request<T>(path + "/" + resource);
      if (native) saveLocal(key + ":" + resource, value);
      return value;
    },
  });

  const devices = useQuery(cachedQuery<Device[]>("devices"));
  const tasks = useQuery(cachedQuery<Task[]>("tasks"));

  type CachedIndex = Record<string, { epoch: string; rows: Shared[] }>;
  const cacheKey = key + ":node-index-v1";
  const epochFor = (d: Device) =>
    d.node?.features?.includes("peer_v1") ? d.node.cacheEpoch : "legacy";
  function cachedIndex() {
    const stored = readLocal<CachedIndex>(cacheKey, {});
    const visible: Record<string, Shared[]> = {};
    for (const d of devices.data ?? []) {
      const epoch = epochFor(d);
      if (!d.revoked && epoch && stored[d.id]?.epoch === epoch)
        visible[d.id] = stored[d.id].rows;
    }
    return visible;
  }

  // Only needed for Tasks dispatch agent dropdowns & legacy archive fallback.
  const archive = useQuery({
    queryKey: [
      key,
      "index",
      devices.data?.map((d) => [d.id, d.revoked, epochFor(d)]),
    ],
    enabled: !!devices.data,
    initialData: native ? cachedIndex : undefined,
    initialDataUpdatedAt: 0,
    retry: false,
    staleTime: 5000,
    queryFn: async ({ signal }) => {
      const previousIndex = native ? cachedIndex() : {};
      const epochs = new Map<string, string>();
      const entries = await Promise.all(
        (devices.data ?? [])
          .filter((d) => !d.revoked && d.role !== "controller")
          .map(async (d) => {
            if (d.node && canUsePeerChat(d.node)) {
              const resource = "/nodes/" + encodeURIComponent(d.id) + "/overview";
              try {
                const view = await transport.request<NodeOverview>(
                  (transport.kind === "mobile" ? "/api" : path) + resource,
                );
                if (view.node.cacheEpoch && view.node.cacheEpoch === epochFor(d))
                  epochs.set(d.id, view.node.cacheEpoch);
                const rows: Shared[] = [
                  ...(view.agents ?? []).map((a) => ({
                    kind: "agent",
                    id: a.id,
                    title: a.name,
                    description: a.profile.description,
                    provider: a.profile.provider,
                    model: a.profile.model,
                    avatarSpec: a.avatar ?? undefined,
                  })),
                  ...(view.chats ?? []).map((c) => ({ ...c, kind: "chat" })),
                  ...(view.conversations ?? []).map((c) => ({
                    ...c,
                    kind: "session",
                    type: c.kind,
                  })),
                ];
                return [d.id, rows] as const;
              } catch (err) {
                const unavailable =
                  err instanceof APIError &&
                  [502, 503, 504].includes(err.status);
                const epoch = epochFor(d);
                if (
                  native &&
                  !d.online &&
                  unavailable &&
                  epoch &&
                  previousIndex[d.id]
                ) {
                  epochs.set(d.id, epoch);
                  return [d.id, previousIndex[d.id]] as const;
                }
                return [d.id, [] as Shared[]] as const;
              }
            }
            const epoch = epochFor(d);
            if (epoch) epochs.set(d.id, epoch);
            const previous =
              savedArchive(key, d.id)?.records ??
              readLocal<Shared[]>(key + ":index:" + d.id, []).filter(
                (v) => !v.private,
              );
            const shared = fetchArchive(
              qc,
              transport,
              key,
              path,
              d.id,
              "",
              signal,
            ).then((v) => v.records);
            const privateRows =
              native && !d.revoked
                ? transport
                    .request<Shared[]>(path + "/private-archive/" + d.id)
                    .catch(() => [])
                : Promise.resolve([]);
            const records = [
              ...(await shared.catch((e) => {
                if (!native) throw e;
                if (!epoch) return [];
                return previous.filter((v) => !v.private);
              })),
              ...(await privateRows),
            ];
            return [d.id, records] as const;
          }),
      );
      const result = Object.fromEntries(entries);
      if (native && !signal.aborted) {
        const cache: CachedIndex = {};
        for (const [id, epoch] of epochs)
          cache[id] = { epoch, rows: result[id].filter((v) => !v.private) };
        saveLocal(cacheKey, cache);
        localStorage.removeItem(key + ":index");
      }
      return result;
    },
  });

  const resourceError =
    devices.error ??
    (section === "tasks" ? tasks.error : null);
  const hubOffline = !error && resourceError?.message === "暂时无法连接 Hub";
  const list = devices.data ?? [];
  const index = archive.data ?? {};

  const peerDevices = useMemo(
    () =>
      list.filter(
        (d) =>
          !d.revoked &&
          d.role !== "controller" &&
          !!d.node &&
          canUsePeerChat(d.node) &&
          (d.online || !!d.node.cacheEpoch),
      ),
    [list],
  );

  const [savedDeviceId, setSavedDeviceId] = useSavedFilter(
    key + ":active-peer-device",
    "",
  );

  const taskId = section === "tasks" ? parts[3] : undefined;
  const routeDevice = isConversationRoute
    ? list.find((d) => d.id === parts[3])
    : undefined;
  const privateChat = isConversationRoute && parts[4] === "private";
  const routeChat =
    isConversationRoute && (parts[4] === "chats" || privateChat)
      ? parts[5]
      : undefined;
  const routeAgent =
    isConversationRoute && parts[4] === "agents" ? parts[5] : undefined;
  const routeTopic = parts[6] === "topics" ? parts[7] : undefined;
  const routeRecordKind = ["requests", "runs"].includes(parts.at(-2) ?? "")
    ? parts.at(-2)
    : undefined;
  const routeRecordId = routeRecordKind ? parts.at(-1) : undefined;

  const isLegacyConversationRoute = Boolean(
    routeDevice &&
      (routeChat || routeAgent) &&
      !(
        routeDevice.node &&
        canUsePeerChat(routeDevice.node) &&
        (routeDevice.online || !!routeDevice.node.cacheEpoch)
      ),
  );

  const activePeerDevice = useMemo(() => {
    if (isLegacyConversationRoute) return undefined;
    if (routeDevice && peerDevices.some((d) => d.id === routeDevice.id)) {
      return routeDevice;
    }
    if (savedDeviceId) {
      const saved = peerDevices.find((d) => d.id === savedDeviceId);
      if (saved) return saved;
    }
    return peerDevices.find((d) => d.online) ?? peerDevices[0];
  }, [isLegacyConversationRoute, routeDevice, peerDevices, savedDeviceId]);

  const activeNodeDescriptor = useMemo<NodeDescriptor | undefined>(() => {
    if (!activePeerDevice?.node) return undefined;
    return {
      ...activePeerDevice.node,
      name: activePeerDevice.name,
      online: activePeerDevice.online,
      draining: activePeerDevice.draining,
    };
  }, [activePeerDevice]);

  // Synchronously bind peer transport before <App /> mounts or switches devices.
  const prevPeerIdRef = useRef<string | null>(null);
  const nextPeerId = activeNodeDescriptor ? activePeerDevice!.id : null;
  if (nextPeerId !== prevPeerIdRef.current) {
    prevPeerIdRef.current = nextPeerId;
    setPeerNode(
      activeNodeDescriptor && activePeerDevice
        ? {
            nodeId: activePeerDevice.id,
            node: activeNodeDescriptor,
            spaceId: space.id,
          }
        : null,
    );
    clearWorkbenchQueries();
  } else if (activeNodeDescriptor && activePeerDevice) {
    setPeerNode({
      nodeId: activePeerDevice.id,
      node: activeNodeDescriptor,
      spaceId: space.id,
    });
  }

  useEffect(() => {
    return () => {
      setPeerNode(null);
    };
  }, []);

  // Translate Hub conversation URLs into Desktop App navigation targets.
  const routeNavSig =
    isConversationRoute && !isLegacyConversationRoute && routeDevice
      ? `${routeDevice.id}|${routeAgent ?? ""}|${routeChat ?? ""}|${routeTopic ?? ""}|${routeRecordKind ?? ""}|${routeRecordId ?? ""}`
      : "";
  const lastNavSigRef = useRef("");
  const navKeyRef = useRef(0);
  const [navigateTarget, setNavigateTarget] = useState<
    HubNavigateTarget | undefined
  >(undefined);
  useEffect(() => {
    if (!routeNavSig || routeNavSig === lastNavSigRef.current) return;
    lastNavSigRef.current = routeNavSig;
    setNavigateTarget({
      agentId: routeAgent,
      chatId: routeChat,
      topicId: routeTopic,
      runId: routeRecordKind === "runs" ? routeRecordId : undefined,
      requestId: routeRecordKind === "requests" ? routeRecordId : undefined,
      key: ++navKeyRef.current,
    });
  }, [routeNavSig, routeAgent, routeChat, routeTopic, routeRecordKind, routeRecordId]);

  const [search, setSearch] = useSavedFilter(
    key + ":" + section + ":search",
    "",
  );
  const [filter, setFilter] = useSavedFilter(key + ":task-filter", "");
  const [deviceFilter, setDeviceFilter] = useSavedFilter(
    key + ":device-filter",
    "",
  );
  const listScroll = useSavedScroll(key + ":" + section + ":scroll");

  const allTasks = tasks.data ?? [];
  const attentionTasks = useMemo(
    () =>
      allTasks.filter(
        (t) => t.status === "review" || t.status === "attention",
      ).length,
    [allTasks],
  );
  const taskCounts = useMemo(() => {
    const counts: Record<string, number> = { "": allTasks.length };
    for (const t of allTasks) {
      counts[t.status] = (counts[t.status] ?? 0) + 1;
    }
    return counts;
  }, [allTasks]);

  const filteredSidebarTasks = useMemo(() => {
    const q = search.trim().toLowerCase();
    return allTasks.filter(
      (t) =>
        (!filter || t.status === filter) &&
        (!q ||
          t.title.toLowerCase().includes(q) ||
          (t.project ?? "").toLowerCase().includes(q)),
    );
  }, [allTasks, filter, search]);

  const deviceCounts = useMemo(() => {
    const active = list.filter((d) => !d.revoked);
    return {
      all: list.length,
      online: active.filter((d) => d.online).length,
      offline: active.filter((d) => !d.online).length,
      executors: active.filter((d) => d.role !== "controller").length,
      controllers: active.filter((d) => d.role === "controller").length,
    };
  }, [list]);

  const isDirectMobile = transport.kind === "mobile" && !ws.origin;

  const boardColumns: TaskStatus[] = useMemo(() => {
    const cols: TaskStatus[] = ["todo", "running", "attention", "review", "done"];
    if (
      showClosedTasks ||
      filter === "closed" ||
      (taskCounts.closed ?? 0) > 0
    ) {
      cols.push("closed");
    }
    return cols;
  }, [showClosedTasks, filter, taskCounts.closed]);

  const boardTasks = useMemo(
    () =>
      allTasks.filter(
        (t) =>
          !deviceFilter ||
          t.deviceId === deviceFilter ||
          (!t.deviceId &&
            (index[deviceFilter] ?? []).some((v) => v.taskId === t.id)),
      ),
    [allTasks, deviceFilter, index],
  );

  const browser = !!account.sessionId;

  const handlePageChange = useCallback(
    (next: HubPrimaryPage) => {
      go(next);
    },
    [go],
  );

  const renderNavigation = useCallback(
    (navigation: NavigationSizing) => {
      const { sizing, restingWidth, width, resizing, toggle, handleProps } =
        navigation;
      return (
        <nav
          aria-label="工作区"
          className="primary-navigation"
          data-expanded={sizing.expanded}
          data-resizing={resizing}
        >
          <div className="navigation-drag-area" aria-hidden="true">
            <span className="navigation-wordmark">Lever</span>
          </div>

          <button
            type="button"
            className={cn("navigation-item", section === "agents" && "active")}
            aria-label="智能体"
            title="智能体"
            aria-current={section === "agents" ? "page" : undefined}
            onClick={() => go("agents")}
          >
            <HubNavIcon name="agents" />
            <span>智能体</span>
          </button>

          <button
            type="button"
            className={cn("navigation-item", section === "tasks" && "active")}
            aria-label={isMobileUI ? "任务" : "Tasks"}
            title="任务"
            aria-current={section === "tasks" ? "page" : undefined}
            onClick={() => go("tasks")}
          >
            <HubNavIcon name="tasks" />
            <span>任务</span>
            {attentionTasks > 0 && (
              <span
                className="navigation-item-dot"
                aria-label={`${attentionTasks} 项待处理`}
              />
            )}
          </button>

          <button
            type="button"
            className={cn("navigation-item", section === "devices" && "active")}
            aria-label="设备"
            title="设备"
            aria-current={section === "devices" ? "page" : undefined}
            onClick={() => go("devices")}
          >
            <HubNavIcon name="devices" />
            <span>设备</span>
          </button>

          <div className="hub-nav-spacer flex-1" />

          {account.spaces.length > 1 && (
            <div className="hub-space-switcher">
              <Select
                value={space.id}
                onValueChange={(nextSpace) => {
                  const next = "/s/" + nextSpace + "/" + section;
                  setRoute(next);
                  saveLocal(prefix + "route", next);
                  if (transport.kind === "web" && location.pathname !== next)
                    history.pushState(null, "", next);
                }}
              >
                <SelectTrigger
                  size="sm"
                  aria-label="空间"
                  className="h-8 w-full border-(--surface-border) bg-background/70 text-xs"
                >
                  <SelectValue />
                </SelectTrigger>
                <SelectContent>
                  {account.spaces.map((s) => (
                    <SelectItem key={s.id} value={s.id}>
                      {s.name}
                    </SelectItem>
                  ))}
                </SelectContent>
              </Select>
            </div>
          )}

          <button
            type="button"
            className={cn(
              "navigation-item",
              section === "settings" && "active",
            )}
            aria-label={isMobileUI ? "我" : "设置"}
            title="设置"
            aria-current={section === "settings" ? "page" : undefined}
            onClick={() => go("settings")}
          >
            <HubNavIcon name="settings" />
            <span>{isMobileUI ? "我" : "设置"}</span>
          </button>

          <div
            className="navigation-resize"
            role="separator"
            tabIndex={0}
            aria-label="调整导航栏宽度"
            aria-orientation="vertical"
            aria-valuemin={ICON_RAIL_WIDTH}
            aria-valuemax={NAVIGATION_MAX_WIDTH}
            aria-valuenow={resizing ? Math.round(width.get()) : restingWidth}
            onDoubleClick={toggle}
            {...handleProps}
          />
        </nav>
      );
    },
    [
      section,
      isMobileUI,
      attentionTasks,
      account.spaces,
      space.id,
      prefix,
      transport.kind,
      go,
    ],
  );

  const deviceSelector = useMemo(() => {
    if (!activePeerDevice) return undefined;
    if (
      peerDevices.length <= 1 &&
      activePeerDevice.online &&
      !activePeerDevice.draining
    ) {
      return undefined;
    }
    return (
      <div className="mx-(--sidebar-gutter) mb-1 flex flex-col gap-1">
        {peerDevices.length > 1 ? (
          <Select
            value={activePeerDevice.id}
            onValueChange={(nextId) => {
              setSavedDeviceId(nextId);
              if (isConversationRoute) go("agents");
            }}
          >
            <SelectTrigger
              size="sm"
              className="h-8 w-full text-xs"
              aria-label="切换设备"
            >
              <SelectValue />
            </SelectTrigger>
            <SelectContent>
              {peerDevices.map((d) => (
                <SelectItem key={d.id} value={d.id}>
                  <span className="inline-flex items-center gap-1.5">
                    <span
                      className={cn(
                        "size-1.5 rounded-full",
                        d.online && !d.draining
                          ? "bg-emerald-500"
                          : d.draining
                            ? "bg-amber-500"
                            : "bg-muted-foreground/45",
                      )}
                    />
                    <span>{d.name}</span>
                  </span>
                </SelectItem>
              ))}
            </SelectContent>
          </Select>
        ) : (
          <div className="flex items-center gap-1.5 rounded-md border border-(--surface-border) bg-muted/40 px-2.5 py-1 text-[11px] text-muted-foreground">
            <span
              className={cn(
                "size-1.5 shrink-0 rounded-full",
                activePeerDevice.draining
                  ? "bg-amber-500"
                  : "bg-muted-foreground/50",
              )}
            />
            <span className="truncate">
              {activePeerDevice.name} ·{" "}
              {activePeerDevice.draining ? "暂停接单" : "离线缓存模式"}
            </span>
          </div>
        )}
      </div>
    );
  }, [activePeerDevice, peerDevices, setSavedDeviceId, isConversationRoute, go]);

  const renderHubPage = useCallback(
    (page: Exclude<HubPrimaryPage, "agents">) => (
      <div
        className={cn(
          "workspace-frame",
          page === "tasks" && "hub-tasks-frame",
          page === "settings" && "settings-page",
        )}
        aria-busy={busy}
      >
        <SecondarySidebar
          id={`hub-${page}-sidebar`}
          open={sidebarOpen}
          onOpenChange={setSidebarOpen}
          label={sidebarOpen ? "隐藏侧栏" : "显示侧栏"}
        >
          {page === "tasks" && (
            <>
              <div className="sidebar-heading">
                <h1>任务</h1>
                <Button
                  type="button"
                  variant="ghost"
                  size="icon-sm"
                  aria-label="新建任务"
                  title="新建任务"
                  onClick={() => go("tasks/new")}
                >
                  <Plus className="size-4" />
                </Button>
              </div>
              <div className="hub-sidebar-search">
                <InputGroup className="sidebar-search-control">
                  <InputGroupAddon>
                    <Search className="size-3.5" aria-hidden="true" />
                  </InputGroupAddon>
                  <InputGroupInput
                    type="search"
                    aria-label="搜索"
                    placeholder="搜索任务"
                    value={search}
                    onChange={(e) => setSearch(e.target.value)}
                  />
                  {search && (
                    <InputGroupAddon align="inline-end">
                      <InputGroupButton
                        size="icon-xs"
                        aria-label="清空搜索"
                        onClick={() => setSearch("")}
                      >
                        <X />
                      </InputGroupButton>
                    </InputGroupAddon>
                  )}
                </InputGroup>
              </div>

              <div className="hub-sidebar-nav" ref={listScroll}>
                <div className="hub-sidebar-nav-group">
                  <div className="hub-sidebar-nav-label">状态</div>
                  {(
                    [
                      ["", "全部"],
                      ["todo", "待办"],
                      ["running", "进行中"],
                      ["attention", "需处理"],
                      ["review", "待验收"],
                      ["done", "已完成"],
                      ["closed", "已关闭"],
                    ] as const
                  ).map(([val, text]) => {
                    const count = taskCounts[val] ?? 0;
                    const active = !taskId && filter === val;
                    return (
                      <Button
                        key={val || "all"}
                        type="button"
                        variant="ghost"
                        className="sidebar-nav-item hub-sidebar-nav-row"
                        aria-current={active ? "page" : undefined}
                        onClick={() => {
                          setFilter(val);
                          if (taskId) go("tasks");
                        }}
                      >
                        {val ? (
                          <TaskStatusIcon status={val as TaskStatus} />
                        ) : (
                          <LayoutGrid className="size-3.5 shrink-0 opacity-75" />
                        )}
                        <span className="min-w-0 flex-1 truncate text-left">
                          {text}
                        </span>
                        <span className="text-[11px] tabular-nums opacity-70">
                          {count}
                        </span>
                      </Button>
                    );
                  })}
                </div>

                <div className="hub-sidebar-nav-group mt-3">
                  <div className="hub-sidebar-nav-label">
                    共享任务 ({filteredSidebarTasks.length})
                  </div>
                  {filteredSidebarTasks.length === 0 ? (
                    <p className="px-2 py-6 text-center text-xs text-muted-foreground">
                      暂无共享任务
                    </p>
                  ) : (
                    filteredSidebarTasks.map((t) => {
                      const active = taskId === t.id;
                      const devName = t.deviceId
                        ? list.find((d) => d.id === t.deviceId)?.name
                        : undefined;
                      return (
                        <Button
                          key={t.id}
                          type="button"
                          variant="ghost"
                          className="sidebar-nav-item h-auto min-h-8 items-start py-1.5"
                          aria-current={active ? "page" : undefined}
                          onClick={() => {
                            go("tasks/" + t.id);
                            if (compact) setSidebarOpen(false);
                          }}
                        >
                          <span className="mt-0.5 shrink-0">
                            <TaskStatusIcon status={t.status as TaskStatus} />
                          </span>
                          <span className="flex min-w-0 flex-1 flex-col gap-0.5 text-left">
                            <span className="truncate text-[12.5px] font-medium text-foreground">
                              {t.title}
                            </span>
                            {(t.project || devName) && (
                              <span className="truncate text-[11px] font-normal text-muted-foreground">
                                {[t.project, devName]
                                  .filter(Boolean)
                                  .join(" · ")}
                              </span>
                            )}
                          </span>
                        </Button>
                      );
                    })
                  )}
                </div>
              </div>
            </>
          )}

          {page === "devices" && (
            <>
              <div className="sidebar-heading">
                <h1>设备</h1>
                {!isDirectMobile && (
                  <Button
                    type="button"
                    variant="ghost"
                    size="icon-sm"
                    aria-label="配对新设备"
                    title="配对新设备"
                    onClick={() => setPairDialogOpen(true)}
                  >
                    <Plus className="size-4" />
                  </Button>
                )}
              </div>
              <div className="hub-sidebar-search">
                <InputGroup className="sidebar-search-control">
                  <InputGroupAddon>
                    <Search className="size-3.5" aria-hidden="true" />
                  </InputGroupAddon>
                  <InputGroupInput
                    type="search"
                    aria-label="搜索设备"
                    placeholder="搜索设备"
                    value={search}
                    onChange={(e) => setSearch(e.target.value)}
                  />
                  {search && (
                    <InputGroupAddon align="inline-end">
                      <InputGroupButton
                        size="icon-xs"
                        aria-label="清空搜索"
                        onClick={() => setSearch("")}
                      >
                        <X />
                      </InputGroupButton>
                    </InputGroupAddon>
                  )}
                </InputGroup>
              </div>
              <nav className="hub-sidebar-nav" aria-label="设备筛选">
                <div className="hub-sidebar-nav-group">
                  <div className="hub-sidebar-nav-label">视图</div>
                  {(
                    [
                      ["all", "全部设备", Monitor, deviceCounts.all],
                      ["online", "在线", Wifi, deviceCounts.online],
                      ["offline", "离线", WifiOff, deviceCounts.offline],
                      [
                        "executors",
                        "工作机 / 执行机",
                        Laptop,
                        deviceCounts.executors,
                      ],
                      [
                        "controllers",
                        "控制端",
                        Smartphone,
                        deviceCounts.controllers,
                      ],
                    ] as const
                  ).map(([val, text, Icon, count]) => (
                    <Button
                      key={val}
                      type="button"
                      variant="ghost"
                      className="sidebar-nav-item hub-sidebar-nav-row"
                      aria-current={deviceFilterKind === val ? "page" : undefined}
                      onClick={() => {
                        setDeviceFilterKind(val);
                        if (compact) setSidebarOpen(false);
                      }}
                    >
                      <Icon className="size-3.5 shrink-0 opacity-75" />
                      <span className="min-w-0 flex-1 truncate text-left">
                        {text}
                      </span>
                      <span className="text-[11px] tabular-nums opacity-70">
                        {count}
                      </span>
                    </Button>
                  ))}
                </div>
              </nav>
            </>
          )}

          {page === "settings" && (
            <>
              <div className="sidebar-heading">
                <h1>设置</h1>
              </div>
              <nav className="settings-navigation pt-3" aria-label="设置分类">
                <section className="settings-navigation-group">
                  <h2>偏好设置</h2>
                  <Button
                    type="button"
                    variant="ghost"
                    className="sidebar-nav-item"
                    aria-current={
                      settingsSection === "general" ? "page" : undefined
                    }
                    onClick={() => {
                      setSettingsSection("general");
                      if (compact) setSidebarOpen(false);
                    }}
                  >
                    <Settings2 data-icon="inline-start" />
                    <span className="truncate">外观与对话</span>
                  </Button>
                  {transport.kind === "mobile" && (
                    <Button
                      type="button"
                      variant="ghost"
                      className="sidebar-nav-item"
                      aria-current={
                        settingsSection === "notifications" ? "page" : undefined
                      }
                      onClick={() => {
                        setSettingsSection("notifications");
                        if (compact) setSidebarOpen(false);
                      }}
                    >
                      <Bell data-icon="inline-start" />
                      <span className="truncate">推送通知</span>
                    </Button>
                  )}
                </section>
                <section className="settings-navigation-group">
                  <h2>空间与安全</h2>
                  {browser && (
                    <Button
                      type="button"
                      variant="ghost"
                      className="sidebar-nav-item"
                      aria-current={
                        settingsSection === "sessions" ? "page" : undefined
                      }
                      onClick={() => {
                        setSettingsSection("sessions");
                        if (compact) setSidebarOpen(false);
                      }}
                    >
                      <Shield data-icon="inline-start" />
                      <span className="truncate">登录会话</span>
                    </Button>
                  )}
                  <Button
                    type="button"
                    variant="ghost"
                    className="sidebar-nav-item"
                    aria-current={
                      settingsSection === "account" ? "page" : undefined
                    }
                    onClick={() => {
                      setSettingsSection("account");
                      if (compact) setSidebarOpen(false);
                    }}
                  >
                    <User data-icon="inline-start" />
                    <span className="truncate">空间与账号</span>
                  </Button>
                </section>
              </nav>
            </>
          )}
        </SecondarySidebar>

        <main className="workbench">
          {(error || resourceError) && (
            <div
              className={cn(
                "mx-4 mt-3 flex items-center justify-between gap-2 rounded-xl border px-3 py-2 text-xs",
                hubOffline
                  ? "border-border bg-muted/50 text-muted-foreground"
                  : "border-destructive/30 bg-destructive/10 text-destructive",
              )}
              role={hubOffline ? "status" : "alert"}
            >
              <span>
                {hubOffline ? "Hub 离线" : error || resourceError?.message}
              </span>
              <Button type="button" size="xs" variant="ghost" onClick={refresh}>
                刷新
              </Button>
            </div>
          )}

          {page === "devices" && transport.kind === "mobile" && (
            <PhonePairings
              devices={list}
              done={(id) => {
                if (id) clearNodeState(id, qc);
                void qc.invalidateQueries({ queryKey: ["me"] });
                refresh();
              }}
            />
          )}

          {page === "devices" ? (
            <DevicesPanel
              ws={ws}
              devices={list}
              ownDevice={account.deviceId}
              spaceName={space.name}
              filter={isMobileUI ? "all" : deviceFilterKind}
              search={isMobileUI ? "" : search}
              pairOpen={pairDialogOpen}
              onPairOpenChange={setPairDialogOpen}
            />
          ) : page === "settings" ? (
            <ProfilePanel
              ws={ws}
              logout={onLogout}
              browser={browser}
              ownDevice={account.deviceId}
              spaceName={space.name}
              theme={theme}
              onThemeChange={onThemeChange}
              section={isMobileUI ? "all" : settingsSection}
            />
          ) : taskId === "new" ? (
            <NewTask key={parts[4] ?? "new"} ws={ws} draftId={parts[4]} />
          ) : taskId ? (
            <TaskDetail
              key={taskId}
              ws={ws}
              id={taskId}
              devices={list}
              index={index}
            />
          ) : (
            <div className="flex min-h-0 flex-1 flex-col">
              <header className="hub-board-toolbar">
                <div className="hub-heading-clearance flex min-w-0 items-center gap-2">
                  <LayoutGrid className="size-4 shrink-0 text-muted-foreground" />
                  <h2 className="truncate text-[14px] font-semibold tracking-[-0.015em]">
                    {filter ? label(filter) : "全部任务"}
                  </h2>
                  <span className="text-xs text-muted-foreground tabular-nums">
                    {
                      boardTasks.filter((t) => !filter || t.status === filter)
                        .length
                    }{" "}
                    项
                  </span>
                </div>
                <div className="flex flex-wrap items-center gap-2">
                  <select
                    aria-label="执行设备"
                    className="hub-mini-select"
                    value={deviceFilter}
                    onChange={(e) => setDeviceFilter(e.target.value)}
                  >
                    <option value="">全部设备</option>
                    {list.map((v) => (
                      <option key={v.id} value={v.id}>
                        {v.name}
                      </option>
                    ))}
                  </select>
                  <Button
                    type="button"
                    size="sm"
                    variant={showClosedTasks ? "secondary" : "ghost"}
                    className="h-7 px-2 text-xs text-muted-foreground"
                    onClick={() => setShowClosedTasks((v) => !v)}
                  >
                    {showClosedTasks ? "隐藏已关闭" : "显示已关闭"}
                  </Button>
                </div>
              </header>

              <div className="hub-board-columns">
                {boardColumns
                  .filter((s) => !filter || filter === s)
                  .map((s) => {
                    const colTasks = boardTasks.filter((t) => t.status === s);
                    return (
                      <section key={s} className="hub-board-column">
                        <div className="hub-board-column-title">
                          <TaskStatusIcon status={s} />
                          <span>{label(s)}</span>
                          <span className="text-[11.5px] font-medium text-muted-foreground tabular-nums">
                            {colTasks.length}
                          </span>
                        </div>
                        <div className="hub-board-column-scroll">
                          {colTasks.length === 0 ? (
                            <div className="flex min-h-20 flex-1 items-center justify-center text-xs text-muted-foreground/70">
                              暂无任务
                            </div>
                          ) : (
                            colTasks.map((t) => {
                              const assignedDevice = t.deviceId
                                ? list.find((d) => d.id === t.deviceId)
                                : undefined;
                              return (
                                <button
                                  type="button"
                                  key={t.id}
                                  data-attention={
                                    t.status === "attention" ||
                                    t.status === "review"
                                      ? "true"
                                      : undefined
                                  }
                                  className="hub-board-card"
                                  onClick={() => go("tasks/" + t.id)}
                                >
                                  <span className="line-clamp-2 text-[13px] leading-snug font-medium text-foreground">
                                    {t.title}
                                  </span>
                                  {(t.project || assignedDevice) && (
                                    <div className="flex flex-wrap items-center gap-1.5 text-[11px] text-muted-foreground">
                                      {t.project && (
                                        <Badge
                                          variant="outline"
                                          className="h-4 px-1.5 text-[10.5px] font-normal"
                                        >
                                          {t.project}
                                        </Badge>
                                      )}
                                      {assignedDevice && (
                                        <span className="inline-flex min-w-0 items-center gap-1">
                                          <span
                                            className={cn(
                                              "size-1.5 shrink-0 rounded-full",
                                              assignedDevice.online &&
                                                !assignedDevice.revoked
                                                ? "bg-emerald-500"
                                                : "bg-muted-foreground/45",
                                            )}
                                          />
                                          <span className="truncate">
                                            {assignedDevice.name}
                                          </span>
                                        </span>
                                      )}
                                    </div>
                                  )}
                                </button>
                              );
                            })
                          )}
                        </div>
                      </section>
                    );
                  })}
              </div>
            </div>
          )}
        </main>
      </div>
    ),
    [
      busy,
      sidebarOpen,
      search,
      listScroll,
      taskCounts,
      taskId,
      filter,
      filteredSidebarTasks,
      list,
      compact,
      isDirectMobile,
      deviceCounts,
      deviceFilterKind,
      settingsSection,
      transport.kind,
      browser,
      error,
      resourceError,
      hubOffline,
      refresh,
      ws,
      account.deviceId,
      space.name,
      isMobileUI,
      onLogout,
      theme,
      onThemeChange,
      parts,
      index,
      boardTasks,
      deviceFilter,
      showClosedTasks,
      boardColumns,
      qc,
      go,
      setSearch,
      setFilter,
      setDeviceFilter,
    ],
  );

  const hubHost = useMemo<HubWorkbenchHost | undefined>(() => {
    if (!activeNodeDescriptor || !activePeerDevice) return undefined;
    return {
      page: section,
      onPageChange: handlePageChange,
      activeNode: activeNodeDescriptor,
      deviceSelector,
      renderNavigation,
      renderPage: renderHubPage,
      navigateTarget,
      onCreateTaskFromChat:
        transport.kind === "mobile" && !origin
          ? undefined
          : (chatId, title, topicId) =>
              createTaskFromChat(
                ws,
                { deviceId: activePeerDevice.id, chatId, sessionId: topicId },
                title,
              ),
    };
  }, [
    activeNodeDescriptor,
    activePeerDevice,
    section,
    handlePageChange,
    deviceSelector,
    renderNavigation,
    renderHubPage,
    navigateTarget,
    transport.kind,
    origin,
    ws,
  ]);

  if (hubHost && activePeerDevice) {
    return <App key={activePeerDevice.id} hub={hubHost} />;
  }

  // Fallback shell when no peer_v1 device is paired yet or viewing a legacy archive device.
  const noop = () => {};
  return (
    <WorkbenchShell
      className="hub-workbench-shell"
      customNavigation={renderNavigation}
      secondarySidebarWidth={preferences.secondarySidebarWidth}
      page="agents"
      providers={[]}
      onPreview={noop}
      onAgents={() => go("agents")}
      onTasks={() => go("tasks")}
      onAutomations={noop}
      onSkills={noop}
      onUsageStats={noop}
      onSettings={() => go("settings")}
      onPlugins={noop}
    >
      {section !== "agents" ? (
        renderHubPage(section)
      ) : isLegacyConversationRoute && routeDevice ? (
        <div className="workspace-frame agents-frame">
          <main className="workbench">
            <Conversation
              key={[routeDevice.id, routeChat, routeAgent, parts[6], parts[7]].join(
                "/",
              )}
              ws={ws}
              device={routeDevice}
              chat={routeChat}
              privateChat={privateChat}
              agent={routeAgent}
              session={routeTopic}
              target={routeRecordId}
              index={index[routeDevice.id] ?? []}
              otherUnreadCount={0}
            />
          </main>
        </div>
      ) : (
        <div className="workspace-frame agents-frame">
          <main className="workbench">
            <div className="flex flex-1 items-center justify-center p-6">
              <Empty>
                <EmptyHeader>
                  <div className="mb-2 flex justify-center">
                    <LeverMark size={52} />
                  </div>
                  <EmptyTitle>Lever Hub</EmptyTitle>
                  <EmptyDescription>
                    {devices.isLoading
                      ? "正在加载设备列表…"
                      : list.length === 0
                        ? "配对一台运行 Lever 的电脑后，即可在这里直接使用完整桌面工作台。"
                        : "当前空间暂无在线的可控设备，请前往设备页查看连接状态。"}
                  </EmptyDescription>
                </EmptyHeader>
                {!devices.isLoading && (
                  <Button
                    type="button"
                    variant="outline"
                    size="sm"
                    onClick={() => {
                      if (list.length === 0) setPairDialogOpen(true);
                      go(list.length === 0 ? "devices/pair" : "devices");
                    }}
                  >
                    <QrCode data-icon="inline-start" />
                    {list.length === 0 ? "配对第一台设备" : "查看设备状态"}
                  </Button>
                )}
              </Empty>
            </div>
          </main>
        </div>
      )}
    </WorkbenchShell>
  );
}

export const statuses: Record<string, string> = {
  closed: "已关闭",
  todo: "待办",
  running: "进行中",
  attention: "需处理",
  review: "待验收",
  done: "已完成",
  pending: "待设备确认",
  reviewing: "设备确认中",
  accepted: "已受理",
  completed: "执行完成",
  unknown: "待核实",
  interrupted: "已中断",
  failed: "失败",
  declined: "已拒绝",
  waiting_user: "等待回答",
  queued: "已排队",
  answered: "已回答",
  cancelled: "已取消",
};

export function label(s?: string) {
  return s ? (statuses[s] ?? s) : "";
}

export function deviceStatus(d: Device) {
  return d.revoked
    ? "已撤销"
    : d.draining
      ? "暂停接单"
      : d.online
        ? "在线"
        : "离线";
}

export async function submit(ws: Workspace, cmd: Command) {
  const k =
    ws.key + ":command:" + cmd.deviceId + ":" + (cmd.chatId || cmd.agentId);
  const hash = JSON.stringify(cmd);
  const prev = readLocal(k, { hash: "", id: "" });
  const id = hash === prev.hash ? prev.id : crypto.randomUUID();
  saveLocal(k, { hash, id });
  const result = await ws.transport.request<InboxItem>(
    ws.path + "/commands",
    "POST",
    {
      ...cmd,
      id,
    },
  );
  localStorage.removeItem(k);
  return result;
}

function PhonePairings({
  devices,
  done,
}: {
  devices: { id: string; name: string }[];
  done: (removed?: string) => void;
}) {
  const [link, setLink] = useState("");
  const [error, setError] = useState("");
  const peers = useQuery({
    queryKey: ["mobile", "direct-peers"],
    queryFn: () => call<string[]>("Mobile.DirectPeers"),
  });
  const [busy, setBusy] = useState(false);
  const [confirm, setConfirm] = useState("");
  async function update(id?: string) {
    setBusy(true);
    setError("");
    try {
      if (id) await call("Mobile.UnpairPeer", id);
      else await pairPhone(link.trim());
      await call("Mobile.Watch", true).catch(() => {});
      setLink("");
      setConfirm("");
      await peers.refetch();
      done(id);
    } catch (err) {
      setError(String(err));
    } finally {
      setBusy(false);
    }
  }
  return (
    <details className="panel-surface m-3 p-3 text-sm">
      <summary className="cursor-pointer font-medium">管理直连设备</summary>
      <div className="mt-2.5 flex flex-wrap items-center gap-2">
        <ScanPairing onLink={setLink} />
        <Input
          aria-label="设备配对链接"
          placeholder="粘贴配对链接"
          value={link}
          onChange={(e) => setLink(e.target.value)}
        />
        <Button disabled={!link.trim() || busy} onClick={() => void update()}>
          配对
        </Button>
      </div>
      {(peers.data ?? []).map((id) => (
        <div key={id} className="mt-2 flex items-center gap-2 text-sm">
          <span className="mr-auto">
            {devices.find((d) => d.id === id)?.name ?? id}
          </span>
          {confirm === id ? (
            <>
              <Button size="sm" variant="ghost" onClick={() => setConfirm("")}>
                取消
              </Button>
              <Button
                size="sm"
                variant="destructive"
                disabled={busy}
                onClick={() => void update(id)}
              >
                确认解除
              </Button>
            </>
          ) : (
            <Button size="sm" variant="ghost" onClick={() => setConfirm(id)}>
              解除直连
            </Button>
          )}
        </div>
      ))}
      {error && (
        <p role="alert" className="mt-2 text-xs text-destructive">
          {error}
        </p>
      )}
    </details>
  );
}
