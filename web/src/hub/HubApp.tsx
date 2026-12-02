import { APIError } from "@/api/client";
import {
  Dialog,
  DialogContent,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import {
  lazy,
  Suspense,
  useEffect,
  useLayoutEffect,
  useMemo,
  useRef,
  useState,
  type KeyboardEvent as ReactKeyboardEvent,
  type PointerEvent as ReactPointerEvent,
} from "react";
import {
  QueryClient,
  QueryClientProvider,
  useQuery,
  useQueryClient,
} from "@tanstack/react-query";
import { call, on } from "mygo-runtime";
import {
  animate,
  motion,
  useMotionValue,
  useReducedMotion,
  type MotionStyle,
} from "motion/react";
import {
  Bell,
  ChevronDown,
  Ellipsis,
  Hash,
  Laptop,
  LayoutGrid,
  Lock,
  MessageCircle,
  MessageSquarePlus,
  Monitor,
  Plus,
  QrCode,
  RefreshCw,
  Search,
  Settings2,
  Shield,
  Smartphone,
  User,
  Wifi,
  WifiOff,
  X,
} from "lucide-react";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import {
  Collapsible,
  CollapsibleContent,
  CollapsibleTrigger,
} from "@/components/ui/collapsible";
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from "@/components/ui/dropdown-menu";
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
import { Tabs, TabsList, TabsTrigger } from "@/components/ui/tabs";
import { SecondarySidebar } from "@/components/workbench/SecondarySidebar";
import { TaskStatusIcon } from "@/features/tasks/TaskStatusIcon";
import type { TaskStatus } from "@/features/tasks/taskDocument";
import { usePreferences } from "@/features/settings/Preferences";
import { useTheme, type Theme } from "@/hooks/useTheme";
import { cn } from "@/lib/utils";
import type {
  Device,
  InboxItem,
  PushNotice,
  Record as Shared,
  Task,
} from "@/api/hub.gen";
import {
  NodeAgentForm,
  NodeTargetSelect,
  canManage,
} from "@/features/nodes/NodeAgentForm";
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
import { HubAgentAvatar, HubNavIcon, LeverMark } from "./ui";
import "./hub.css";

const NodeWorkspace = lazy(() =>
  import("@/features/nodes/NodeWorkspace").then((m) => ({
    default: m.NodeWorkspace,
  })),
);

const NAV_STORAGE_KEY = "lever:hub:navigation";
const NAVIGATION_ITEM_SIZE = 36;
const NAVIGATION_INSET = 8;
const ICON_RAIL_WIDTH = NAVIGATION_ITEM_SIZE + 2 * NAVIGATION_INSET;
const MIN_EXPANDED_WIDTH = 112;
const DEFAULT_EXPANDED_WIDTH = 128;
const MAX_NAV_WIDTH = 240;

type NavSizing = { expanded: boolean; width: number };

const clampNavWidth = (width: number, minimum: number) =>
  Math.max(minimum, Math.min(MAX_NAV_WIDTH, Math.round(width)));

function readNavSizing(): NavSizing {
  try {
    const value = JSON.parse(localStorage.getItem(NAV_STORAGE_KEY) ?? "null");
    if (typeof value?.expanded === "boolean" && Number.isFinite(value.width)) {
      return {
        expanded: value.expanded,
        width: clampNavWidth(value.width, MIN_EXPANDED_WIDTH),
      };
    }
  } catch {
    /* Fall back to defaults */
  }
  return { expanded: true, width: DEFAULT_EXPANDED_WIDTH };
}

function useHubNavigationSizing() {
  const widthOf = (sizing: NavSizing) =>
    sizing.expanded
      ? Math.max(sizing.width, MIN_EXPANDED_WIDTH)
      : ICON_RAIL_WIDTH;
  const [saved, setSaved] = useState(readNavSizing);
  const [preview, setPreview] = useState<NavSizing | null>(null);
  const width = useMotionValue(widthOf(saved));
  const reduceMotion = useReducedMotion();
  const gesture = useRef<{
    pointer: number;
    startX: number;
    startWidth: number;
    original: NavSizing;
    next: NavSizing;
    handle: HTMLDivElement;
  } | null>(null);

  const settle = (next: NavSizing) => {
    animate(width, widthOf(next), {
      duration: reduceMotion ? 0 : 0.22,
      ease: [0.22, 1, 0.36, 1],
    });
  };
  const commit = (next: NavSizing) => {
    setSaved(next);
    settle(next);
    try {
      localStorage.setItem(NAV_STORAGE_KEY, JSON.stringify(next));
    } catch {
      /* ignore */
    }
  };
  const finish = (save: boolean) => {
    const current = gesture.current;
    if (!current) return;
    gesture.current = null;
    if (current.handle.hasPointerCapture(current.pointer))
      current.handle.releasePointerCapture(current.pointer);
    setPreview(null);
    if (save) commit(current.next);
    else settle(current.original);
  };

  useEffect(() => {
    const cancel = () => finish(false);
    const escape = (event: globalThis.KeyboardEvent) => {
      if (event.key === "Escape" && gesture.current) {
        event.preventDefault();
        cancel();
      }
    };
    window.addEventListener("blur", cancel);
    window.addEventListener("keydown", escape);
    return () => {
      cancel();
      window.removeEventListener("blur", cancel);
      window.removeEventListener("keydown", escape);
    };
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [reduceMotion, width]);

  const move = (event: ReactPointerEvent<HTMLDivElement>) => {
    const current = gesture.current;
    if (!current || current.pointer !== event.pointerId) return;
    const requested = current.startWidth + event.clientX - current.startX;
    const expanded = requested >= MIN_EXPANDED_WIDTH - (current.next.expanded ? 8 : 0);
    current.next = {
      expanded,
      width: expanded
        ? clampNavWidth(requested, MIN_EXPANDED_WIDTH)
        : current.original.width,
    };
    width.set(Math.max(ICON_RAIL_WIDTH, Math.min(MAX_NAV_WIDTH, requested)));
    setPreview(current.next);
  };

  const keyDown = (event: ReactKeyboardEvent<HTMLDivElement>) => {
    if (gesture.current) return;
    let next = saved;
    switch (event.key) {
      case "Enter":
      case " ":
        next = { ...saved, expanded: !saved.expanded };
        break;
      case "Home":
        next = { ...saved, expanded: false };
        break;
      case "End":
        next = { expanded: true, width: MAX_NAV_WIDTH };
        break;
      case "ArrowLeft": {
        if (!saved.expanded) return;
        const current = widthOf(saved);
        const requested = current - 8;
        const expanded = current > MIN_EXPANDED_WIDTH;
        next = {
          expanded,
          width: expanded
            ? clampNavWidth(requested, MIN_EXPANDED_WIDTH)
            : saved.width,
        };
        break;
      }
      case "ArrowRight":
        next = {
          expanded: true,
          width: saved.expanded
            ? clampNavWidth(widthOf(saved) + 8, MIN_EXPANDED_WIDTH)
            : saved.width,
        };
        break;
      default:
        return;
    }
    event.preventDefault();
    commit(next);
  };

  return {
    sizing: preview ?? saved,
    restingWidth: widthOf(preview ?? saved),
    width,
    resizing: preview !== null,
    toggle: () => {
      if (!gesture.current) commit({ ...saved, expanded: !saved.expanded });
    },
    handleProps: {
      onPointerDown: (event: ReactPointerEvent<HTMLDivElement>) => {
        if (event.button !== 0 || !event.isPrimary || gesture.current) return;
        event.preventDefault();
        width.stop();
        gesture.current = {
          pointer: event.pointerId,
          startX: event.clientX,
          startWidth: event.currentTarget
            .closest("nav")!
            .getBoundingClientRect().width,
          original: saved,
          next: saved,
          handle: event.currentTarget,
        };
        event.currentTarget.setPointerCapture(event.pointerId);
        setPreview(saved);
      },
      onPointerMove: move,
      onPointerUp: (event: ReactPointerEvent<HTMLDivElement>) => {
        if (gesture.current?.pointer !== event.pointerId) return;
        move(event);
        finish(true);
      },
      onPointerCancel: () => finish(false),
      onLostPointerCapture: () => finish(false),
      onKeyDown: keyDown,
    },
  };
}

export function HubApp({
  transport,
  origin,
}: {
  transport: Transport;
  origin?: string;
}) {
  const client = useMemo(
    () =>
      new QueryClient({
        defaultOptions: {
          queries: { retry: false, staleTime: 1000 },
          mutations: { retry: false },
        },
      }),
    [transport],
  );
  return (
    <QueryClientProvider client={client}>
      <Entry transport={transport} origin={origin} />
    </QueryClientProvider>
  );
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
    typeof window !== "undefined" ? window.innerWidth <= 768 : false,
  );
  useEffect(() => {
    const mq = window.matchMedia("(max-width: 768px)");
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

interface AgentTreeConversation {
  key: string;
  chatId: string;
  topicId?: string;
  title: string;
  isPrivate: boolean;
  unread: boolean;
  sortTime: number;
}

interface AgentRowItem {
  key: string;
  device: Device;
  agentId: string;
  name: string;
  avatar?: string;
  avatarSpec?: Shared["avatarSpec"];
  model?: string;
  provider?: string;
  latestChat?: Shared;
  chatCount: number;
  unreadCount: number;
  sortTime: number;
  conversations: AgentTreeConversation[];
}

const DEFAULT_AGENT_CHILDREN_LIMIT = 5;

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
  const navigation = useHubNavigationSizing();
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
  const section: "agents" | "tasks" | "devices" | "settings" =
    parts[2] === "tasks"
      ? "tasks"
      : parts[2] === "settings" || parts[2] === "me"
        ? "settings"
        : isDevicesTab
          ? "devices"
          : "agents";

  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const [createNode, setCreateNode] = useState("");
  const [sidebarOpen, setSidebarOpen] = useState(true);
  const [pairDialogOpen, setPairDialogOpen] = useState(
    () => isDevicesTab && parts[3] === "pair",
  );
  const [deviceFilterKind, setDeviceFilterKind] =
    useState<DeviceFilterKind>("all");
  const [settingsSection, setSettingsSection] =
    useState<HubSettingsSection>("general");
  const [showClosedTasks, setShowClosedTasks] = useState(false);
  const [collapsedAgents, setCollapsedAgents] = useState<
    Record<string, boolean>
  >({});
  const [expandedAllChildren, setExpandedAllChildren] = useState<
    Record<string, boolean>
  >({});

  useEffect(() => {
    if (isDevicesTab && parts[3] === "pair") {
      setPairDialogOpen(true);
    }
  }, [isDevicesTab, parts]);

  const path = "/api/spaces/" + space.id;
  const key = prefix + space.id;

  const go = (s: string) => {
    const next = base + "/" + s;
    setRoute(next);
    saveLocal(prefix + "route", next);
    if (transport.kind === "web" && location.pathname !== next)
      history.pushState(null, "", next);
    setError("");
  };

  useEffect(() => {
    if (transport.kind !== "web") return;
    const pop = () => setRoute(location.pathname);
    window.addEventListener("popstate", pop);
    return () => window.removeEventListener("popstate", pop);
  }, [transport]);

  const refresh = () => {
    void qc.invalidateQueries({ queryKey: [key] });
  };

  useEffect(() => {
    const sync = () => {
      void qc.invalidateQueries({ queryKey: [key] }, { cancelRefetch: false });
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
        void qc.invalidateQueries({ queryKey: ["node"] });
        if (reason === "unpaired") {
          clearSaved(account.hub.id, account.userId);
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

  const ws: Workspace = {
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
  };

  const native = transport.kind !== "web";
  const cachedQuery = <T,>(resource: string) => ({
    queryKey: [key, resource],
    initialData: native
      ? readLocal<T | undefined>(key + ":" + resource, undefined)
      : undefined,
    initialDataUpdatedAt: 0,
    queryFn: async () => {
      const value = await transport.request<T>(path + "/" + resource);
      if (native) saveLocal(key + ":" + resource, value);
      return value;
    },
  });

  const devices = useQuery(cachedQuery<Device[]>("devices"));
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
  const archive = useQuery({
    queryKey: [
      key,
      "index",
      devices.data?.map((d) => [d.id, d.revoked, epochFor(d)]),
    ],
    enabled: !!devices.data,
    initialData: native ? cachedIndex : undefined,
    initialDataUpdatedAt: 0,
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
  const tasks = useQuery(cachedQuery<Task[]>("tasks"));

  const resourceError =
    devices.error ??
    archive.error ??
    (section === "tasks" ? tasks.error : null);
  const hubOffline = !error && resourceError?.message === "暂时无法连接 Hub";
  const list = devices.data ?? [];
  const executorDevices = useMemo(
    () => list.filter((d) => !d.revoked && d.role !== "controller"),
    [list],
  );
  const adminNodes = list.flatMap((d) =>
    d.node &&
    !d.revoked &&
    d.online &&
    canManage({ ...d.node, online: d.online, draining: d.draining })
      ? [{ ...d.node, name: d.name, online: d.online, draining: d.draining }]
      : [],
  );
  const createTarget = adminNodes.find((n) => n.nodeId === createNode);
  const index = archive.data ?? {};

  const [search, setSearch] = useSavedFilter(
    key + ":" + section + ":search",
    "",
  );
  const [filter, setFilter] = useSavedFilter(key + ":task-filter", "");
  const [deviceFilter, setDeviceFilter] = useSavedFilter(
    key + ":device-filter",
    "",
  );
  const [agentDeviceFilter, setAgentDeviceFilter] = useSavedFilter(
    key + ":agent-device-filter",
    "all",
  );
  const [unread, setUnread] = useSavedFilter(key + ":unread", false);
  const listScroll = useSavedScroll(key + ":" + section + ":scroll");

  const taskId = section === "tasks" ? parts[3] : undefined;
  const device = isConversationRoute
    ? list.find((d) => d.id === parts[3])
    : undefined;
  const privateChat = isConversationRoute && parts[4] === "private";
  const chat =
    isConversationRoute && (parts[4] === "chats" || privateChat)
      ? parts[5]
      : undefined;
  const agent =
    isConversationRoute && parts[4] === "agents" ? parts[5] : undefined;
  const activeTopic = parts[6] === "topics" ? parts[7] : undefined;

  const activeAgentId = useMemo(() => {
    if (!device) return undefined;
    if (agent) return agent;
    if (chat) {
      return (index[device.id] ?? []).find(
        (v) => v.kind === "chat" && v.id === chat,
      )?.agentId;
    }
    return undefined;
  }, [device, agent, chat, index]);

  // Build Desktop-style Agents tree (Agent -> recent active chats & topics).
  const agentRows = useMemo<AgentRowItem[]>(() => {
    const rows: AgentRowItem[] = [];
    for (const d of list.filter((x) => x.role !== "controller")) {
      const records = index[d.id] ?? [];
      const agentsMap = new Map<string, Shared>();
      const chatsByAgent = new Map<string, Shared[]>();
      const sessionsByChat = new Map<string, Shared[]>();

      for (const r of records) {
        if (r.kind === "agent") {
          agentsMap.set(r.id, r);
        } else if (r.kind === "chat") {
          const aid = r.agentId || "__chat:" + r.id;
          const arr = chatsByAgent.get(aid) ?? [];
          arr.push(r);
          chatsByAgent.set(aid, arr);
        } else if (r.kind === "session" && r.chatId) {
          const arr = sessionsByChat.get(r.chatId) ?? [];
          arr.push(r);
          sessionsByChat.set(r.chatId, arr);
        }
      }

      const allAgentIds = new Set<string>([
        ...agentsMap.keys(),
        ...chatsByAgent.keys(),
      ]);

      for (const aid of allAgentIds) {
        const a = agentsMap.get(aid);
        const chats = [...(chatsByAgent.get(aid) ?? [])].sort((x, y) => {
          const tx = Date.parse(x.updatedAt || x.createdAt || "") || 0;
          const ty = Date.parse(y.updatedAt || y.createdAt || "") || 0;
          return ty - tx;
        });
        const latestChat = chats[0];
        let unreadCount = 0;
        const conversations: AgentTreeConversation[] = [];

        for (const c of chats) {
          const chatSessions = sessionsByChat.get(c.id) ?? [];
          const mainSession = chatSessions.find((s) => s.type === "main");
          const mainSeen = mainSession
            ? Math.max(
                mainSession.readSequence ?? 0,
                readLocal(key + d.id + mainSession.id, 0),
              )
            : 0;
          const mainUnread = mainSession
            ? (mainSession.unreadSequence ?? 0) > mainSeen
            : false;
          if (mainUnread) unreadCount += 1;

          const mainTime = Math.max(
            Date.parse(c.updatedAt || c.createdAt || "") || 0,
            Date.parse(mainSession?.messageAt || "") || 0,
          );
          conversations.push({
            key: `chat:${c.id}`,
            chatId: c.id,
            title: c.title || "未命名对话",
            isPrivate: !!c.private,
            unread: mainUnread,
            sortTime: mainTime,
          });

          for (const s of chatSessions) {
            if (s.type !== "topic") continue;
            const seen = Math.max(
              s.readSequence ?? 0,
              readLocal(key + d.id + s.id, 0),
            );
            const topicUnread = (s.unreadSequence ?? 0) > seen;
            if (topicUnread) unreadCount += 1;
            const topicTime =
              Date.parse(
                s.messageAt || s.updatedAt || s.createdAt || c.updatedAt || "",
              ) || 0;
            conversations.push({
              key: `topic:${c.id}:${s.id}`,
              chatId: c.id,
              topicId: s.id,
              title: s.title || "话题",
              isPrivate: !!c.private,
              unread: topicUnread,
              sortTime: topicTime,
            });
          }
        }

        conversations.sort((x, y) => y.sortTime - x.sortTime);

        const sortTime =
          conversations[0]?.sortTime ||
          (latestChat
            ? Date.parse(latestChat.updatedAt || latestChat.createdAt || "") ||
              0
            : 0);
        const name = a?.title || latestChat?.title || "本地对话";
        rows.push({
          key: d.id + ":" + aid,
          device: d,
          agentId: aid,
          name,
          avatar: a?.avatar,
          avatarSpec: a?.avatarSpec,
          model: a?.model,
          provider: a?.provider,
          latestChat,
          chatCount: chats.length,
          unreadCount,
          sortTime,
          conversations,
        });
      }
    }

    return rows.sort((a, b) => {
      if (a.sortTime !== b.sortTime) return b.sortTime - a.sortTime;
      if (a.unreadCount !== b.unreadCount) return b.unreadCount - a.unreadCount;
      if (a.device.online !== b.device.online) return a.device.online ? -1 : 1;
      return a.name.localeCompare(b.name);
    });
  }, [list, index, key]);

  const totalUnread = useMemo(
    () => agentRows.reduce((sum, row) => sum + row.unreadCount, 0),
    [agentRows],
  );

  const currentAgentUnread = useMemo(() => {
    if (!device || !activeAgentId) return 0;
    return (
      agentRows.find(
        (r) => r.device.id === device.id && r.agentId === activeAgentId,
      )?.unreadCount ?? 0
    );
  }, [agentRows, device, activeAgentId]);

  const filteredAgentRows = useMemo(() => {
    const q = search.trim().toLowerCase();
    return agentRows.flatMap((row) => {
      if (agentDeviceFilter !== "all" && row.device.id !== agentDeviceFilter)
        return [];
      if (unread && row.unreadCount === 0) return [];
      const agentMatches =
        !q ||
        row.name.toLowerCase().includes(q) ||
        row.device.name.toLowerCase().includes(q);
      const visibleConversations = row.conversations.filter((conv) => {
        if (unread && !conv.unread) return false;
        if (!q || agentMatches) return true;
        return conv.title.toLowerCase().includes(q);
      });
      if (!agentMatches && visibleConversations.length === 0) return [];
      return [{ ...row, conversations: visibleConversations }];
    });
  }, [agentRows, search, unread, agentDeviceFilter]);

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
  const onlineExecutors = list.filter(
    (d) => d.role !== "controller" && d.online && !d.revoked,
  ).length;
  const approvalGatedDevices = list.filter(
    (d) =>
      !d.revoked &&
      d.online &&
      d.role !== "controller" &&
      d.node?.requireApproval &&
      (index[d.id]?.length ?? 0) === 0,
  );

  const mobileMaster = section === "agents" || section === "tasks";
  const detail = !!(
    taskId ||
    device ||
    section === "devices" ||
    section === "settings"
  );
  const inImmersiveChat = !!(device && (chat || agent));

  const openAgentRow = (row: AgentRowItem) => {
    if (row.latestChat) {
      go(
        "devices/" +
          row.device.id +
          (row.latestChat.private ? "/private/" : "/chats/") +
          row.latestChat.id,
      );
    } else {
      go("devices/" + row.device.id + "/agents/" + row.agentId);
    }
  };

  const openConversationEntry = (
    deviceId: string,
    item: AgentTreeConversation,
  ) => {
    go(
      "devices/" +
        deviceId +
        (item.isPrivate ? "/private/" : "/chats/") +
        item.chatId +
        (item.topicId ? "/topics/" + item.topicId : ""),
    );
  };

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
  const { sizing, restingWidth, width, resizing, toggle, handleProps } =
    navigation;

  return (
    <motion.div
      className="app-shell hub-app-shell"
      data-section={section}
      data-mobile-master={mobileMaster}
      data-detail={detail}
      data-immersive={inImmersiveChat}
      aria-busy={busy}
      style={
        {
          "--navigation-motion-width": width,
          "--navigation-collapsed-width": ICON_RAIL_WIDTH,
          "--navigation-item-size": `${NAVIGATION_ITEM_SIZE}px`,
          "--navigation-inset": `${NAVIGATION_INSET}px`,
          "--secondary-sidebar-width": preferences.secondarySidebarWidth
            ? `${preferences.secondarySidebarWidth}px`
            : undefined,
        } as MotionStyle
      }
    >
      {/* Create Agent on Remote Admin Node Dialog */}
      <Dialog
        open={!!createNode}
        onOpenChange={(open) => {
          if (!open) setCreateNode("");
        }}
      >
        <DialogContent className="dialog-surface max-h-[85dvh] max-w-xl overflow-auto">
          <DialogHeader>
            <DialogTitle>新建 Agent</DialogTitle>
          </DialogHeader>
          {createTarget ? (
            <div className="flex flex-col gap-4">
              <NodeTargetSelect
                nodes={adminNodes}
                value={createNode}
                change={setCreateNode}
              />
              <NodeAgentForm
                key={createNode}
                node={createTarget}
                done={(created) => {
                  setCreateNode("");
                  refresh();
                  go("devices/" + createTarget.nodeId + "/agents/" + created.id);
                }}
              />
            </div>
          ) : (
            <p className="text-sm text-muted-foreground">
              设备离线或已关闭管理权限。
            </p>
          )}
        </DialogContent>
      </Dialog>

      {/* Primary Navigation: Desktop Left Rail on Canvas / Mobile Bottom Tab Bar */}
      <nav
        aria-label="工作区"
        className="primary-navigation"
        data-expanded={sizing.expanded}
        data-resizing={resizing}
      >
        <div className="hub-primary-brand" aria-hidden="true">
          <span className="hub-primary-wordmark">Lever</span>
          <span className="hub-primary-icon">
            <LeverMark size={26} />
          </span>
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
          {totalUnread > 0 && (
            <span
              className="navigation-item-dot"
              aria-label={`${totalUnread} 条未读`}
            />
          )}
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
          className={cn("navigation-item", section === "settings" && "active")}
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
          aria-valuemax={MAX_NAV_WIDTH}
          aria-valuenow={resizing ? Math.round(width.get()) : restingWidth}
          onDoubleClick={toggle}
          {...handleProps}
        />
      </nav>

      {/* Main Inset Rounded Frame (aligned with Desktop .workspace-frame) */}
      <div
        className={cn(
          "workspace-frame",
          section === "agents" && "agents-frame",
          section === "tasks" && "hub-tasks-frame",
          section === "settings" && "settings-page",
        )}
      >
        <SecondarySidebar
          id={`hub-${section}-sidebar`}
          open={sidebarOpen}
          onOpenChange={setSidebarOpen}
          label={sidebarOpen ? "隐藏侧栏" : "显示侧栏"}
        >
          {section === "agents" && (
            <>
              <div className="sidebar-heading">
                <div className="flex min-w-0 items-center gap-2">
                  <h1>智能体</h1>
                  <button
                    type="button"
                    className="hub-conn-pill hub-mobile-only"
                    onClick={() => go("devices")}
                  >
                    <span
                      className={cn(
                        "size-1.5 rounded-full",
                        hubOffline
                          ? "bg-muted-foreground/50"
                          : onlineExecutors > 0
                            ? "bg-emerald-500"
                            : "bg-amber-500",
                      )}
                    />
                    <span>
                      {hubOffline
                        ? "离线"
                        : isDirectMobile
                          ? onlineExecutors > 0
                            ? "局域网"
                            : "未连 Wi-Fi"
                          : onlineExecutors > 0
                            ? `${onlineExecutors} 在线`
                            : "已连接"}
                    </span>
                  </button>
                </div>
                <div className="flex items-center gap-0.5">
                  {adminNodes.length > 0 && (
                    <Button
                      type="button"
                      variant="ghost"
                      size="icon-sm"
                      aria-label="新建 Agent"
                      title="新建 Agent"
                      onClick={() => setCreateNode(adminNodes[0].nodeId)}
                    >
                      <Plus className="size-4" />
                    </Button>
                  )}
                  <DropdownMenu modal={false}>
                    <DropdownMenuTrigger asChild>
                      <Button
                        type="button"
                        variant="ghost"
                        size="icon-sm"
                        aria-label="快捷操作"
                        title="快捷操作"
                      >
                        {adminNodes.length > 0 ? (
                          <Ellipsis className="size-4" />
                        ) : (
                          <Plus className="size-4" />
                        )}
                      </Button>
                    </DropdownMenuTrigger>
                    <DropdownMenuContent align="end" className="w-44">
                      {adminNodes.length > 0 && (
                        <DropdownMenuItem
                          onClick={() => setCreateNode(adminNodes[0].nodeId)}
                        >
                          <Plus className="size-4" />
                          新建 Agent
                        </DropdownMenuItem>
                      )}
                      <DropdownMenuItem
                        onClick={() => {
                          setPairDialogOpen(true);
                          go("devices/pair");
                        }}
                      >
                        <QrCode className="size-4" />
                        配对新设备
                      </DropdownMenuItem>
                      <DropdownMenuItem onClick={() => go("tasks/new")}>
                        <Plus className="size-4" />
                        新建共享任务
                      </DropdownMenuItem>
                      <DropdownMenuSeparator />
                      <DropdownMenuItem onClick={refresh}>
                        <RefreshCw className="size-4" />
                        刷新同步
                      </DropdownMenuItem>
                    </DropdownMenuContent>
                  </DropdownMenu>
                </div>
              </div>

              <div className="hub-sidebar-search">
                <InputGroup className="sidebar-search-control">
                  <InputGroupAddon>
                    <Search className="size-3.5" aria-hidden="true" />
                  </InputGroupAddon>
                  <InputGroupInput
                    type="search"
                    aria-label="搜索"
                    placeholder="搜索智能体或对话"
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

              {executorDevices.length > 1 && (
                <div className="hub-sidebar-filter-select">
                  <Select
                    value={agentDeviceFilter}
                    onValueChange={setAgentDeviceFilter}
                  >
                    <SelectTrigger
                      size="sm"
                      className="h-8 w-full text-xs"
                      aria-label="按设备筛选"
                    >
                      <SelectValue />
                    </SelectTrigger>
                    <SelectContent>
                      <SelectItem value="all">
                        全部设备 ({executorDevices.length})
                      </SelectItem>
                      {executorDevices.map((d) => (
                        <SelectItem key={d.id} value={d.id}>
                          <span className="inline-flex items-center gap-1.5">
                            <span
                              className={cn(
                                "size-1.5 rounded-full",
                                d.online
                                  ? "bg-emerald-500"
                                  : "bg-muted-foreground/45",
                              )}
                            />
                            <span>{d.name}</span>
                          </span>
                        </SelectItem>
                      ))}
                    </SelectContent>
                  </Select>
                </div>
              )}

              <div className="sidebar-filters">
                <Tabs
                  value={unread ? "unread" : "all"}
                  onValueChange={(v) => setUnread(v === "unread")}
                >
                  <TabsList variant="line" aria-label="视图筛选">
                    <TabsTrigger value="all">全部</TabsTrigger>
                    <TabsTrigger value="unread">
                      未读
                      {totalUnread > 0 && (
                        <span className="ml-1 text-[11px] tabular-nums opacity-80">
                          {totalUnread}
                        </span>
                      )}
                    </TabsTrigger>
                  </TabsList>
                </Tabs>
                <div className="sidebar-filter-actions">
                  <Button
                    type="button"
                    variant="ghost"
                    size="icon-sm"
                    className="size-7 text-muted-foreground hover:text-foreground"
                    aria-label="刷新同步"
                    title="刷新同步"
                    onClick={refresh}
                  >
                    <RefreshCw className="size-3.5" />
                  </Button>
                </div>
              </div>

              {(error || resourceError) && isMobileUI && (
                <div className="mx-3 mt-2 flex items-center justify-between gap-2 rounded-lg border border-border bg-muted/60 px-2.5 py-1.5 text-xs">
                  <span
                    className={
                      hubOffline ? "text-muted-foreground" : "text-destructive"
                    }
                  >
                    {hubOffline
                      ? "Hub 离线 · 显示本地缓存"
                      : error || resourceError?.message}
                  </span>
                  <Button
                    type="button"
                    size="xs"
                    variant="ghost"
                    onClick={refresh}
                  >
                    刷新
                  </Button>
                </div>
              )}

              <div className="agent-list" ref={listScroll}>
                {filteredAgentRows.length === 0 ? (
                  <div className="flex flex-col items-center gap-3 px-4 py-12 text-center">
                    <div className="text-[13px] font-medium text-foreground">
                      {list.length === 0
                        ? "还没有已配对的电脑"
                        : search || unread || agentDeviceFilter !== "all"
                          ? "没有匹配的智能体"
                          : approvalGatedDevices.length > 0
                            ? "等待目标电脑允许接入"
                            : "暂无已开放的智能体"}
                    </div>
                    <p className="text-xs leading-relaxed text-muted-foreground">
                      {list.length === 0
                        ? "在设备页生成配对码，将你的工作电脑接入此空间。"
                        : search || unread || agentDeviceFilter !== "all"
                          ? "尝试更换关键词或清除筛选条件。"
                          : approvalGatedDevices.length > 0
                            ? transport.kind === "web"
                              ? "目标电脑开启了「新设备接入需本机确认」。请在目标电脑「设置 → 远程与设备」关闭该开关，或使用手机/桌面端接入。"
                              : "请在目标电脑 Lever「设置 → 远程与设备」中允许本设备接入。"
                            : "请在电脑端 Lever「设置 → 远程与设备」开放智能体。"}
                    </p>
                    {list.length === 0 && (
                      <Button
                        type="button"
                        size="sm"
                        variant="outline"
                        onClick={() => {
                          setPairDialogOpen(true);
                          go("devices/pair");
                        }}
                      >
                        <QrCode data-icon="inline-start" />
                        配对第一台设备
                      </Button>
                    )}
                  </div>
                ) : (
                  filteredAgentRows.map((row) => {
                    const isAgentSelected =
                      device?.id === row.device.id &&
                      activeAgentId === row.agentId;
                    const hasChildren = row.conversations.length > 0;
                    const isOpen =
                      hasChildren &&
                      (search.trim().length > 0 || !collapsedAgents[row.key]);
                    const showAll = !!expandedAllChildren[row.key];
                    const shownConversations = showAll
                      ? row.conversations
                      : row.conversations.slice(
                          0,
                          DEFAULT_AGENT_CHILDREN_LIMIT,
                        );
                    const hiddenCount = Math.max(
                      0,
                      row.conversations.length - shownConversations.length,
                    );
                    const hasActiveChild =
                      isAgentSelected &&
                      !!chat &&
                      row.conversations.some(
                        (c) =>
                          c.chatId === chat &&
                          (c.topicId ?? undefined) === activeTopic,
                      );

                    return (
                      <Collapsible
                        key={row.key}
                        open={isOpen}
                        onOpenChange={(next) =>
                          setCollapsedAgents((prev) => ({
                            ...prev,
                            [row.key]: !next,
                          }))
                        }
                        className="agent-group"
                        data-agent-id={row.agentId}
                        data-layout="single"
                      >
                        <div
                          className={cn(
                            "agent-contact",
                            isAgentSelected && !hasActiveChild && "selected",
                          )}
                          data-layout="single"
                          data-has-status={
                            !isOpen && row.unreadCount > 0 ? "true" : undefined
                          }
                          onClick={() => openAgentRow(row)}
                        >
                          <HubAgentAvatar
                            id={row.agentId}
                            name={row.name}
                            avatar={row.avatar}
                            avatarSpec={row.avatarSpec}
                            size="sm"
                          />
                          <div className="agent-contact-content">
                            <button
                              type="button"
                              className="agent-select"
                              aria-label={row.name}
                              aria-current={
                                isAgentSelected && !hasActiveChild
                                  ? "true"
                                  : undefined
                              }
                            >
                              <span className="contact-name">
                                <span className="truncate">{row.name}</span>
                              </span>
                            </button>

                            <div className="agent-contact-tail">
                              {executorDevices.length > 1 &&
                                agentDeviceFilter === "all" && (
                                  <span
                                    className="hub-agent-device-meta"
                                    title={`${row.device.name} · ${deviceStatus(row.device)}`}
                                  >
                                    <span
                                      className={cn(
                                        "hub-agent-device-dot",
                                        row.device.online && !row.device.revoked
                                          ? "bg-emerald-500"
                                          : "bg-muted-foreground/45",
                                      )}
                                    />
                                    <span className="truncate">
                                      {row.device.name}
                                    </span>
                                  </span>
                                )}

                              {!isOpen && row.unreadCount > 0 && (
                                <span className="agent-contact-status">
                                  <span
                                    className="agent-unread"
                                    role="img"
                                    aria-label={`${row.unreadCount} 条未读`}
                                  />
                                </span>
                              )}

                              <div
                                className="agent-quick-actions"
                                onClick={(e) => e.stopPropagation()}
                              >
                                <Button
                                  type="button"
                                  variant="ghost"
                                  size="icon-sm"
                                  aria-label={`与 ${row.name} 新建对话`}
                                  title="新建对话"
                                  onClick={() =>
                                    go(
                                      "devices/" +
                                        row.device.id +
                                        "/agents/" +
                                        row.agentId,
                                    )
                                  }
                                >
                                  <MessageSquarePlus />
                                </Button>
                              </div>

                              <span
                                className="agent-activity-toggle-slot"
                                onClick={(e) => e.stopPropagation()}
                              >
                                {hasChildren ? (
                                  <CollapsibleTrigger asChild>
                                    <Button
                                      type="button"
                                      variant="ghost"
                                      size="icon-xs"
                                      className="agent-activity-toggle"
                                      aria-label={`展开或收起 ${row.name} 的对话`}
                                    >
                                      <ChevronDown />
                                    </Button>
                                  </CollapsibleTrigger>
                                ) : (
                                  <span
                                    className="agent-activity-toggle-empty"
                                    aria-hidden="true"
                                  >
                                    <ChevronDown />
                                  </span>
                                )}
                              </span>
                            </div>
                          </div>
                        </div>

                        {hasChildren && (
                          <CollapsibleContent>
                            <ul className="agent-activity-list">
                              {shownConversations.map((conv) => {
                                const convSelected =
                                  isAgentSelected &&
                                  chat === conv.chatId &&
                                  (conv.topicId ?? undefined) === activeTopic;
                                return (
                                  <li
                                    key={conv.key}
                                    className="agent-activity-row"
                                  >
                                    <button
                                      type="button"
                                      className={cn(
                                        "agent-activity-item",
                                        convSelected && "selected",
                                      )}
                                      aria-current={
                                        convSelected ? "true" : undefined
                                      }
                                      title={conv.title}
                                      onClick={() =>
                                        openConversationEntry(
                                          row.device.id,
                                          conv,
                                        )
                                      }
                                    >
                                      {conv.topicId ? (
                                        <Hash className="size-3 shrink-0 text-muted-foreground" />
                                      ) : conv.isPrivate ? (
                                        <Lock className="size-3 shrink-0 text-muted-foreground" />
                                      ) : (
                                        <MessageCircle className="size-3 shrink-0 text-muted-foreground" />
                                      )}
                                      <span className="truncate">
                                        {conv.title}
                                      </span>
                                      {conv.unread && (
                                        <span
                                          className="agent-unread"
                                          role="img"
                                          aria-label="未读"
                                        />
                                      )}
                                    </button>
                                  </li>
                                );
                              })}
                              {hiddenCount > 0 && (
                                <li>
                                  <button
                                    type="button"
                                    className="hub-agent-more-btn"
                                    onClick={() =>
                                      setExpandedAllChildren((prev) => ({
                                        ...prev,
                                        [row.key]: true,
                                      }))
                                    }
                                  >
                                    <Plus className="size-3 shrink-0" />
                                    <span>其余 {hiddenCount} 条对话</span>
                                  </button>
                                </li>
                              )}
                              {showAll &&
                                row.conversations.length >
                                  DEFAULT_AGENT_CHILDREN_LIMIT && (
                                  <li>
                                    <button
                                      type="button"
                                      className="hub-agent-more-btn"
                                      onClick={() =>
                                        setExpandedAllChildren((prev) => ({
                                          ...prev,
                                          [row.key]: false,
                                        }))
                                      }
                                    >
                                      <span>收起</span>
                                    </button>
                                  </li>
                                )}
                            </ul>
                          </CollapsibleContent>
                        )}
                      </Collapsible>
                    );
                  })
                )}
              </div>
            </>
          )}

          {section === "tasks" && (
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
                          onClick={() => go("tasks/" + t.id)}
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

          {section === "devices" && (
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
                      onClick={() => setDeviceFilterKind(val)}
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

          {section === "settings" && (
            <>
              <div className="sidebar-heading">
                <h1>设置</h1>
              </div>
              <nav
                className="settings-navigation pt-3"
                aria-label="设置分类"
              >
                <section className="settings-navigation-group">
                  <h2>偏好设置</h2>
                  <Button
                    type="button"
                    variant="ghost"
                    className="sidebar-nav-item"
                    aria-current={
                      settingsSection === "general" ? "page" : undefined
                    }
                    onClick={() => setSettingsSection("general")}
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
                      onClick={() => setSettingsSection("notifications")}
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
                      onClick={() => setSettingsSection("sessions")}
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
                    onClick={() => setSettingsSection("account")}
                  >
                    <User data-icon="inline-start" />
                    <span className="truncate">空间与账号</span>
                  </Button>
                </section>
              </nav>
            </>
          )}
        </SecondarySidebar>

        {/* Main Content Workbench */}
        <main className="workbench">
          {account.spaces.length > 1 && isMobileUI && !inImmersiveChat && (
            <div className="flex items-center justify-end border-b border-(--surface-border) px-3 py-1.5">
              <select
                aria-label="空间"
                className="hub-mini-select"
                value={space.id}
                onChange={(e) => {
                  const next = "/s/" + e.target.value + "/" + section;
                  setRoute(next);
                  saveLocal(prefix + "route", next);
                }}
              >
                {account.spaces.map((s) => (
                  <option key={s.id} value={s.id}>
                    {s.name}
                  </option>
                ))}
              </select>
            </div>
          )}

          {(error || resourceError) && !isMobileUI && (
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

          {section === "devices" && transport.kind === "mobile" && (
            <PhonePairings
              devices={list}
              done={(id) => {
                if (id) clearNodeState(id, qc);
                void qc.invalidateQueries({ queryKey: ["me"] });
                refresh();
              }}
            />
          )}

          {section === "devices" ? (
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
          ) : section === "settings" ? (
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
          ) : section === "tasks" ? (
            taskId === "new" ? (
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
                      {boardTasks.filter((t) => !filter || t.status === filter).length} 项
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
            )
          ) : (transport.kind === "web" || transport.kind === "mobile") &&
            device?.node &&
            canUsePeerChat(device.node) &&
            (device.online || !!device.node.cacheEpoch) &&
            activeAgentId ? (
            <Suspense fallback={null}>
              <NodeWorkspace
                key={[device.id, activeAgentId].join("/")}
                node={{
                  ...device.node,
                  online: device.online,
                  draining: device.draining,
                }}
                agentId={activeAgentId}
                hideTopicsSidebar={sidebarOpen}
                onBack={() => go("agents")}
                onAgentCreated={(id) =>
                  go("devices/" + device.id + "/agents/" + id)
                }
                onSelectChat={(chatId, topicId) => {
                  if (!chatId) {
                    go("devices/" + device.id + "/agents/" + activeAgentId);
                  } else {
                    go(
                      "devices/" +
                        device.id +
                        "/chats/" +
                        chatId +
                        (topicId ? "/topics/" + topicId : ""),
                    );
                  }
                }}
                openWorkspace={
                  transport.kind === "mobile"
                    ? () => {
                        void call(
                          "Mobile.OpenWorkspace",
                          device.id,
                          activeAgentId,
                          chat ?? "",
                        ).catch((e) => setError(String(e)));
                      }
                    : undefined
                }
                onCreateTask={
                  transport.kind === "mobile" && !origin
                    ? undefined
                    : (chatId, title, sessionId) =>
                        createTaskFromChat(
                          ws,
                          { deviceId: device.id, chatId, sessionId },
                          title,
                        )
                }
                targetRecord={
                  ["requests", "runs"].includes(parts.at(-2) ?? "")
                    ? parts.at(-1)
                    : undefined
                }
                initialChat={chat ?? (agent ? "" : undefined)}
                initialTopic={activeTopic}
                dark={document.documentElement.classList.contains("dark")}
              />
            </Suspense>
          ) : device && (chat || agent) ? (
            <Conversation
              key={[device.id, chat, agent, parts[6], parts[7]].join("/")}
              ws={ws}
              device={device}
              chat={chat}
              privateChat={privateChat}
              agent={agent}
              session={activeTopic}
              target={
                ["requests", "runs"].includes(parts.at(-2) ?? "")
                  ? parts.at(-1)
                  : undefined
              }
              index={index[device.id] ?? []}
              otherUnreadCount={Math.max(0, totalUnread - currentAgentUnread)}
            />
          ) : (
            <div className="flex h-full flex-col">
              <div className="node-ws-strip">
                <div className="tab-leading" aria-hidden="true" />
                <span className="px-2 text-xs text-muted-foreground">
                  {space.name}
                </span>
              </div>
              <div className="flex flex-1 items-center justify-center p-6">
                <Empty>
                  <EmptyHeader>
                    <div className="mb-2 flex justify-center">
                      <LeverMark size={48} />
                    </div>
                    <EmptyTitle>Lever Hub</EmptyTitle>
                    <EmptyDescription>
                      {agentRows.length
                        ? "在左侧选择一个智能体或历史对话，继续你的工作。"
                        : "配对执行设备并在桌面端开放智能体后，即可在这里随时对话与协作。"}
                    </EmptyDescription>
                  </EmptyHeader>
                  {list.length === 0 && (
                    <Button
                      type="button"
                      variant="outline"
                      size="sm"
                      onClick={() => {
                        setPairDialogOpen(true);
                        go("devices/pair");
                      }}
                    >
                      <QrCode data-icon="inline-start" />
                      配对第一台设备
                    </Button>
                  )}
                </Empty>
              </div>
            </div>
          )}
        </main>
      </div>
    </motion.div>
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
