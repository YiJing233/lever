import {
  useCallback,
  useEffect,
  useMemo,
  useRef,
  useState,
  type ReactNode,
} from "react";
import { useMutation, useQuery } from "@tanstack/react-query";
import { useTranslation } from "react-i18next";
import {
  ArrowLeft,
  ArrowRight,
  Bot,
  Camera,
  CornerDownLeft,
  Globe,
  Hand,
  Keyboard,
  MousePointer2,
  Play,
  Plus,
  RefreshCw,
  RotateCw,
  Smartphone,
  Square,
  X,
} from "lucide-react";
import { toast } from "sonner";
import { api, apiUrl, getPeerNode, isPeerMode, queryClient } from "@/api/client";
import type { BrowserElement } from "@/api/desktop";
import type {
  BrowserUseStatus,
  BrowserUseTab,
  DiscoveredPort,
} from "@/api/types.gen";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuLabel,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from "@/components/ui/dropdown-menu";
import {
  Empty,
  EmptyContent,
  EmptyDescription,
  EmptyHeader,
  EmptyMedia,
  EmptyTitle,
} from "@/components/ui/empty";
import { Input } from "@/components/ui/input";
import { useEventCallback } from "@/hooks/useEventCallback";
import { browserAddress } from "./browserAddress";
import type { BrowserContext } from "./BrowserPanel";
import {
  browserUseQueryKey,
  browserUseQueryOptions,
  closeBrowserUseTab,
  createBrowserUseTab,
  setBrowserUseEnabled,
  setBrowserUseOwner,
  startBrowserUse,
  stopBrowserUse,
} from "./browserUseQuery";

const DESKTOP_WIDTH = 1280;
const DESKTOP_HEIGHT = 800;
const MOBILE_WIDTH = 390;
const MOBILE_HEIGHT = 844;

function toWebSocketURL(path: string, params: Record<string, string>) {
  const raw = apiUrl(path);
  const url = new URL(raw, window.location.origin);
  url.protocol = url.protocol === "https:" ? "wss:" : "ws:";
  for (const [k, v] of Object.entries(params)) {
    if (v) url.searchParams.set(k, v);
  }
  return url.toString();
}

function decodeDataUrlToFile(dataUrl: string, filename: string): File {
  const commaIdx = dataUrl.indexOf(",");
  const b64 = commaIdx >= 0 ? dataUrl.slice(commaIdx + 1) : dataUrl;
  const bin = atob(b64);
  const bytes = new Uint8Array(bin.length);
  for (let i = 0; i < bin.length; i++) {
    bytes[i] = bin.charCodeAt(i);
  }
  return new File([bytes], filename, { type: "image/png" });
}

function tabLabel(tab: BrowserUseTab, fallback: string): string {
  const title = tab.title?.trim();
  if (title) return title;
  if (tab.url && tab.url !== "about:blank") {
    try {
      return new URL(tab.url).host || tab.url;
    } catch {
      return tab.url;
    }
  }
  return fallback;
}

function buttonName(button: number): "left" | "middle" | "right" {
  return button === 2 ? "right" : button === 1 ? "middle" : "left";
}

export default function HostedBrowserPanel({
  visible = true,
  preferredTabId,
  headerStart,
  onLocation,
  onFocus,
  onAdd,
}: {
  visible?: boolean;
  preferredTabId?: string;
  headerStart?: ReactNode;
  onLocation?: (url: string, title: string) => void;
  onFocus?: () => void;
  onAdd?: (context: BrowserContext) => void;
}) {
  const { t } = useTranslation();
  const peer = isPeerMode();
  const peerNodeId = getPeerNode()?.nodeId ?? "local";
  const qKey = useMemo(() => browserUseQueryKey(peerNodeId), [peerNodeId]);

  const statusQuery = useQuery({
    ...browserUseQueryOptions(peerNodeId),
    refetchInterval: visible ? 4000 : false,
  });
  const status = statusQuery.data;
  const tabs = status?.tabs ?? [];

  const ports = useQuery({
    queryKey: ["discovered-ports", peerNodeId],
    queryFn: () => api<DiscoveredPort[]>("/ports"),
    enabled: visible && status?.enabled === true,
    refetchInterval: visible && status?.enabled === true ? 20_000 : false,
    retry: false,
  });

  const [selectedTabId, setSelectedTabId] = useState(preferredTabId ?? "");
  const [url, setUrl] = useState("");
  const [draft, setDraft] = useState<string | null>(null);
  const [connected, setConnected] = useState(false);
  const [connecting, setConnecting] = useState(false);
  const [errorMsg, setErrorMsg] = useState("");
  const [streamKey, setStreamKey] = useState(0);
  const [viewport, setViewport] = useState({
    width: DESKTOP_WIDTH,
    height: DESKTOP_HEIGHT,
    mobile: false,
  });
  const [picking, setPicking] = useState(false);
  const [picked, setPicked] = useState<BrowserElement | null>(null);
  const [keyboardOpen, setKeyboardOpen] = useState(false);
  const [textDraft, setTextDraft] = useState("");

  useEffect(() => {
    if (preferredTabId) {
      setSelectedTabId(preferredTabId);
    }
  }, [preferredTabId]);

  const canvasRef = useRef<HTMLCanvasElement>(null);
  const wsRef = useRef<WebSocket | null>(null);
  const viewportRef = useRef({ width: DESKTOP_WIDTH, height: DESKTOP_HEIGHT });
  const composingRef = useRef(false);
  const isHumanRef = useRef(false);
  const pickingRef = useRef(false);
  const touchStateRef = useRef<{
    startX: number;
    startY: number;
    lastX: number;
    lastY: number;
    scrolled: boolean;
    lastTapAt: number;
    lastTapX: number;
    lastTapY: number;
  }>({
    startX: 0,
    startY: 0,
    lastX: 0,
    lastY: 0,
    scrolled: false,
    lastTapAt: 0,
    lastTapX: 0,
    lastTapY: 0,
  });

  const notifyLocation = useEventCallback(
    (nextUrl: string, nextTitle: string) => {
      onLocation?.(nextUrl, nextTitle);
    },
  );
  const handleAdd = useEventCallback((ctx: BrowserContext) => {
    onAdd?.(ctx);
  });

  const activeTabId = useMemo(() => {
    if (!status?.running || tabs.length === 0) return "";
    if (selectedTabId && tabs.some((item) => item.id === selectedTabId)) {
      return selectedTabId;
    }
    return tabs[0]?.id ?? "";
  }, [status?.running, tabs, selectedTabId]);

  const activeTab = useMemo(
    () => tabs.find((item) => item.id === activeTabId),
    [tabs, activeTabId],
  );
  const isHuman = activeTab?.owner
    ? activeTab.owner === "human"
    : status?.owner === "human";
  isHumanRef.current = isHuman;
  pickingRef.current = picking;

  useEffect(() => {
    if (activeTab && activeTab.url && draft === null) {
      setUrl(activeTab.url);
    }
  }, [activeTab, draft]);

  useEffect(() => {
    if (!isHuman) {
      setKeyboardOpen(false);
    }
  }, [isHuman]);

  const applyStatus = useCallback(
    (next: BrowserUseStatus) => {
      queryClient.setQueryData(qKey, next);
      void queryClient.invalidateQueries({ queryKey: ["browser-use"] });
    },
    [qKey],
  );

  const enableMutation = useMutation({
    mutationFn: () => setBrowserUseEnabled(true),
    onSuccess: (next) => applyStatus(next),
    onError: (err) => {
      toast.error(err instanceof Error ? err.message : t("common.error"));
    },
  });

  const startMutation = useMutation({
    mutationFn: () => startBrowserUse(),
    onSuccess: (next) => {
      applyStatus(next);
      if (next.tabs[0]?.id) setSelectedTabId(next.tabs[0].id);
      setStreamKey((k) => k + 1);
    },
    onError: (err) => {
      toast.error(err instanceof Error ? err.message : t("common.error"));
    },
  });

  const stopMutation = useMutation({
    mutationFn: () => stopBrowserUse(),
    onSuccess: (next) => {
      applyStatus(next);
      setSelectedTabId("");
      setUrl("");
      setDraft(null);
      setConnected(false);
      setPicking(false);
      setPicked(null);
      setErrorMsg("");
    },
    onError: (err) => {
      toast.error(err instanceof Error ? err.message : t("common.error"));
    },
  });

  const ownerMutation = useMutation({
    mutationFn: (owner: "agent" | "human") =>
      setBrowserUseOwner(owner, activeTabId || undefined),
    onSuccess: (next) => {
      applyStatus(next);
      const updated = next.tabs.find((item) => item.id === activeTabId);
      const nowHuman = updated?.owner
        ? updated.owner === "human"
        : next.owner === "human";
      if (nowHuman) {
        canvasRef.current?.focus();
      }
    },
    onError: (err) => {
      toast.error(err instanceof Error ? err.message : t("common.error"));
    },
  });

  const newTabMutation = useMutation({
    mutationFn: (targetUrl?: string) => createBrowserUseTab(targetUrl),
    onSuccess: (tab) => {
      setSelectedTabId(tab.id);
      setUrl(tab.url || "about:blank");
      setDraft(null);
      setErrorMsg("");
      void queryClient.invalidateQueries({ queryKey: qKey });
    },
    onError: (err) => {
      toast.error(err instanceof Error ? err.message : t("common.error"));
    },
  });

  const closeTabMutation = useMutation({
    mutationFn: (id: string) => closeBrowserUseTab(id),
    onSuccess: (_, id) => {
      if (selectedTabId === id) setSelectedTabId("");
      void queryClient.invalidateQueries({ queryKey: qKey });
    },
    onError: (err) => {
      toast.error(err instanceof Error ? err.message : t("common.error"));
    },
  });

  const send = useCallback((payload: Record<string, unknown>) => {
    const ws = wsRef.current;
    if (ws && ws.readyState === WebSocket.OPEN) {
      ws.send(JSON.stringify(payload));
    }
  }, []);

  useEffect(() => {
    if (!visible || !status?.enabled || !status?.running || !activeTabId) {
      setConnected(false);
      setConnecting(false);
      setPicking(false);
      return;
    }

    let active = true;
    setConnecting(true);
    setConnected(false);
    setErrorMsg("");
    setPicking(false);

    const ws = new WebSocket(
      toWebSocketURL("/browser-use/stream", {
        tabId: activeTabId,
        width: String(DESKTOP_WIDTH),
        height: String(DESKTOP_HEIGHT),
      }),
    );
    ws.binaryType = "arraybuffer";
    wsRef.current = ws;

    ws.onopen = () => {
      if (!active) return;
      setConnected(true);
      setConnecting(false);
    };

    ws.onmessage = async (event) => {
      if (!active) return;
      if (event.data instanceof ArrayBuffer) {
        const bytes = new Uint8Array(event.data);
        if (bytes.length > 1 && bytes[0] === 0x01) {
          const blob = new Blob([bytes.subarray(1)], { type: "image/jpeg" });
          try {
            const bitmap = await createImageBitmap(blob);
            const canvas = canvasRef.current;
            if (canvas && active) {
              if (
                canvas.width !== bitmap.width ||
                canvas.height !== bitmap.height
              ) {
                canvas.width = bitmap.width;
                canvas.height = bitmap.height;
              }
              const ctx = canvas.getContext("2d");
              ctx?.drawImage(bitmap, 0, 0);
            }
            bitmap.close();
          } catch {
            // Drop corrupted frame
          }
        }
        return;
      }
      if (typeof event.data === "string") {
        try {
          const msg = JSON.parse(event.data) as {
            type: string;
            tabId?: string;
            url?: string;
            title?: string;
            width?: number;
            height?: number;
            mobile?: boolean;
            owner?: "agent" | "human";
            epoch?: number;
            error?: string;
            dataUrl?: string;
            element?: BrowserElement;
          };
          if (msg.type === "ready" || msg.type === "location") {
            if (msg.width && msg.height) {
              viewportRef.current = { width: msg.width, height: msg.height };
              setViewport({
                width: msg.width,
                height: msg.height,
                mobile: Boolean(msg.mobile ?? msg.width <= 600),
              });
            }
            if (msg.url) {
              setUrl(msg.url);
              notifyLocation(msg.url, msg.title || msg.url);
            }
            if (msg.owner || msg.url) {
              queryClient.setQueryData<BrowserUseStatus>(qKey, (prev) => {
                if (!prev) return prev;
                const nextTabs = msg.tabId
                  ? prev.tabs.map((item) =>
                      item.id === msg.tabId
                        ? {
                            ...item,
                            url: msg.url ?? item.url,
                            title: msg.title ?? item.title,
                          }
                        : item,
                    )
                  : prev.tabs;
                return {
                  ...prev,
                  owner: msg.owner ?? prev.owner,
                  epoch: msg.epoch ?? prev.epoch,
                  tabs: nextTabs,
                };
              });
            }
          } else if (msg.type === "picked" && msg.element) {
            setPicking(false);
            setPicked(msg.element);
          } else if (msg.type === "screenshot" && msg.dataUrl) {
            handleAdd({
              file: decodeDataUrlToFile(
                msg.dataUrl,
                "shared-browser-screenshot.png",
              ),
            });
            toast.success(t("browser.capture"));
          } else if (msg.type === "error" && msg.error) {
            setErrorMsg(msg.error);
          }
        } catch {
          // Ignore malformed JSON
        }
      }
    };

    ws.onerror = () => {
      if (!active) return;
      setConnecting(false);
      setConnected(false);
      setErrorMsg(t("browserUse.streamDisconnected"));
    };

    ws.onclose = () => {
      if (!active) return;
      setConnecting(false);
      setConnected(false);
    };

    return () => {
      active = false;
      wsRef.current = null;
      ws.close();
    };
  }, [
    visible,
    status?.enabled,
    status?.running,
    activeTabId,
    peerNodeId,
    streamKey,
    qKey,
    notifyLocation,
    handleAdd,
    t,
  ]);

  function mapClientPoint(clientX: number, clientY: number) {
    const canvas = canvasRef.current;
    if (!canvas) return { x: 0, y: 0 };
    const rect = canvas.getBoundingClientRect();
    const scaleX = viewportRef.current.width / Math.max(1, rect.width);
    const scaleY = viewportRef.current.height / Math.max(1, rect.height);
    return {
      x: Math.round((clientX - rect.left) * scaleX),
      y: Math.round((clientY - rect.top) * scaleY),
    };
  }

  function mapCoords(e: React.MouseEvent<HTMLCanvasElement>) {
    return mapClientPoint(e.clientX, e.clientY);
  }

  function navigateDraft() {
    if (!isHuman) return;
    const raw = (draft ?? url).trim();
    if (!raw) return;
    const normalized = browserAddress(raw) ?? raw;
    setDraft(null);
    setErrorMsg("");
    setUrl(normalized);
    send({ type: "navigate", url: normalized });
  }

  function openDiscoveredPort(portUrl: string) {
    const normalized = browserAddress(portUrl) ?? portUrl;
    if (connected && isHuman) {
      setDraft(null);
      setErrorMsg("");
      setUrl(normalized);
      send({ type: "navigate", url: normalized });
      return;
    }
    newTabMutation.mutate(normalized);
  }

  function toggleMobileViewport() {
    if (!connected || !isHuman) return;
    const nextMobile = !viewport.mobile;
    const width = nextMobile ? MOBILE_WIDTH : DESKTOP_WIDTH;
    const height = nextMobile ? MOBILE_HEIGHT : DESKTOP_HEIGHT;
    viewportRef.current = { width, height };
    setViewport({ width, height, mobile: nextMobile });
    send({ type: "resize", width, height, mobile: nextMobile });
  }

  function sendQuickKey(key: string, code: string, keyCode: number, text = "") {
    if (!connected || !isHuman) return;
    send({ type: "key", action: "down", key, code, keyCode, text });
    send({ type: "key", action: "up", key, code, keyCode });
  }

  function submitMobileText() {
    if (!connected || !isHuman || !textDraft) return;
    send({ type: "key", action: "char", text: textDraft });
    setTextDraft("");
  }

  const busy =
    enableMutation.isPending ||
    startMutation.isPending ||
    stopMutation.isPending ||
    ownerMutation.isPending;

  if (statusQuery.isPending) {
    return (
      <section
        className="browser-panel flex h-full min-h-0 flex-col"
        onMouseDown={onFocus}
      >
        {headerStart && (
          <div className="browser-toolbar flex items-center gap-1 border-b border-border px-2 py-1.5">
            {headerStart}
          </div>
        )}
        <div className="flex flex-1 items-center justify-center text-xs text-muted-foreground">
          {t("common.loading")}
        </div>
      </section>
    );
  }

  if (!status?.available || !status?.enabled || !status?.running) {
    const title = !status?.available
      ? t("browserUse.unavailableTitle")
      : !status?.enabled
        ? t("browserUse.disabledTitle")
        : t("browserUse.stoppedTitle");
    const desc = !status?.available
      ? t("browserUse.unavailableDesc")
      : !status?.enabled
        ? peer
          ? t("browserUse.disabledPeerDesc")
          : t("browserUse.disabledDesc")
        : t("browserUse.stoppedDesc");

    return (
      <section
        className="browser-panel flex h-full min-h-0 flex-col"
        onMouseDown={onFocus}
      >
        {headerStart && (
          <div className="browser-toolbar flex items-center gap-1 border-b border-border px-2 py-1.5">
            {headerStart}
          </div>
        )}
        <div className="flex flex-1 items-center justify-center p-6">
          <Empty className="max-w-sm py-8">
            <EmptyHeader>
              <EmptyMedia variant="icon">
                <Globe />
              </EmptyMedia>
              <EmptyTitle>{title}</EmptyTitle>
              <EmptyDescription>{desc}</EmptyDescription>
            </EmptyHeader>
            {status?.available && !status.enabled && !peer && (
              <EmptyContent>
                <Button
                  size="sm"
                  disabled={busy}
                  onClick={() => enableMutation.mutate()}
                >
                  {t("browserUse.enableHost")}
                </Button>
              </EmptyContent>
            )}
            {status?.available && status.enabled && !status.running && (
              <EmptyContent>
                <Button
                  size="sm"
                  disabled={busy}
                  onClick={() => startMutation.mutate()}
                >
                  <Play data-icon="inline-start" />
                  {t("browserUse.start")}
                </Button>
              </EmptyContent>
            )}
          </Empty>
        </div>
      </section>
    );
  }

  const canPointerInteract = isHuman || picking;

  return (
    <section
      className="browser-panel flex h-full min-h-0 flex-col"
      onMouseDown={onFocus}
    >
      <div className="browser-toolbar flex flex-wrap items-center gap-1 border-b border-border px-2 py-1.5">
        {headerStart}
        <Button
          type="button"
          variant="ghost"
          size="icon-sm"
          title={t("browser.back")}
          aria-label={t("browser.back")}
          disabled={!connected || !isHuman}
          onClick={() => send({ type: "back" })}
        >
          <ArrowLeft size={14} />
        </Button>
        <Button
          type="button"
          variant="ghost"
          size="icon-sm"
          title={t("browser.forward")}
          aria-label={t("browser.forward")}
          disabled={!connected || !isHuman}
          onClick={() => send({ type: "forward" })}
        >
          <ArrowRight size={14} />
        </Button>
        <Button
          type="button"
          variant="ghost"
          size="icon-sm"
          title={t("browser.reload")}
          aria-label={t("browser.reload")}
          onClick={() => {
            if (connected && isHuman) {
              send({ type: "reload" });
            } else if (connected) {
              send({ type: "refresh" });
            } else {
              setStreamKey((k) => k + 1);
            }
          }}
        >
          <RotateCw size={14} />
        </Button>

        <form
          className="flex min-w-[120px] flex-1 items-center gap-1"
          onSubmit={(e) => {
            e.preventDefault();
            navigateDraft();
          }}
        >
          <Input
            className="h-7 min-w-0 flex-1 font-mono text-xs"
            value={draft ?? url}
            readOnly={!isHuman}
            spellCheck={false}
            autoComplete="off"
            aria-label={t("browser.address")}
            placeholder={
              isHuman ? t("browserUse.addressHint") : t("browserUse.watchOnly")
            }
            onChange={(e) => {
              if (isHuman) setDraft(e.target.value);
            }}
            onBlur={() => setDraft(null)}
            onKeyDown={(e) => {
              if (e.key === "Escape") {
                setDraft(null);
                e.currentTarget.blur();
              }
            }}
          />
        </form>

        <DropdownMenu>
          <DropdownMenuTrigger asChild>
            <Button
              type="button"
              variant="ghost"
              size="icon-sm"
              title={t("browser.ports")}
              aria-label={t("browser.ports")}
              onClick={() => void ports.refetch()}
            >
              <Globe size={14} />
            </Button>
          </DropdownMenuTrigger>
          <DropdownMenuContent align="end" className="w-64">
            <DropdownMenuLabel className="flex items-center justify-between text-xs">
              <span>{t("browser.discoveredPorts")}</span>
              <Button
                type="button"
                variant="ghost"
                size="icon-xs"
                aria-label={t("browser.reload")}
                onClick={(e) => {
                  e.preventDefault();
                  e.stopPropagation();
                  void ports.refetch();
                }}
              >
                <RefreshCw
                  size={12}
                  className={
                    ports.isFetching ? "motion-safe:animate-spin" : undefined
                  }
                />
              </Button>
            </DropdownMenuLabel>
            <DropdownMenuSeparator />
            {!ports.data?.length ? (
              <div className="px-2 py-3 text-center text-xs text-muted-foreground">
                {t("browser.noPorts")}
              </div>
            ) : (
              ports.data.map((p) => (
                <DropdownMenuItem
                  key={p.port}
                  onSelect={() => openDiscoveredPort(p.url)}
                  className="flex items-center justify-between gap-2 text-xs"
                >
                  <span className="truncate font-medium tabular-nums">
                    :{p.port} {p.title || p.process || "HTTP"}
                  </span>
                  <span className="shrink-0 text-[11px] text-muted-foreground">
                    {p.http ? "HTTP" : "TCP"}
                  </span>
                </DropdownMenuItem>
              ))
            )}
          </DropdownMenuContent>
        </DropdownMenu>

        <Button
          type="button"
          variant={viewport.mobile ? "secondary" : "ghost"}
          size="icon-sm"
          title={t("browser.phone")}
          aria-label={t("browser.phone")}
          aria-pressed={viewport.mobile}
          disabled={!connected || !isHuman}
          onClick={toggleMobileViewport}
        >
          <Smartphone size={14} />
        </Button>

        {isHuman && (
          <Button
            type="button"
            variant={keyboardOpen ? "secondary" : "ghost"}
            size="icon-sm"
            title={t("browserUse.keyboardInput")}
            aria-label={t("browserUse.keyboardInput")}
            aria-pressed={keyboardOpen}
            disabled={!connected}
            onClick={() => setKeyboardOpen((v) => !v)}
          >
            <Keyboard size={14} />
          </Button>
        )}

        {onAdd && (
          <>
            <Button
              type="button"
              variant={picking ? "secondary" : "ghost"}
              size="icon-sm"
              title={t(picking ? "browser.cancelPick" : "browser.pick")}
              aria-label={t(picking ? "browser.cancelPick" : "browser.pick")}
              aria-pressed={picking}
              disabled={!connected}
              onClick={() => {
                if (picking) {
                  setPicking(false);
                  send({ type: "cancelPick" });
                } else {
                  setPicking(true);
                  setPicked(null);
                  send({ type: "pick" });
                }
              }}
            >
              <MousePointer2 size={14} />
            </Button>
            <Button
              type="button"
              variant="ghost"
              size="icon-sm"
              title={t("browser.capture")}
              aria-label={t("browser.capture")}
              disabled={!connected}
              onClick={() => send({ type: "screenshot" })}
            >
              <Camera size={14} />
            </Button>
          </>
        )}

        <Button
          type="button"
          size="sm"
          variant={isHuman ? "default" : "outline"}
          className="h-7 gap-1.5 px-2.5 text-xs"
          disabled={ownerMutation.isPending}
          onClick={() => ownerMutation.mutate(isHuman ? "agent" : "human")}
        >
          {isHuman ? <Bot size={13} /> : <Hand size={13} />}
          <span>
            {isHuman ? t("browserUse.handBack") : t("browserUse.takeOver")}
          </span>
        </Button>

        <Button
          type="button"
          variant="ghost"
          size="icon-sm"
          title={t("browserUse.stop")}
          aria-label={t("browserUse.stop")}
          disabled={stopMutation.isPending}
          onClick={() => stopMutation.mutate()}
        >
          <Square size={13} />
        </Button>
      </div>

      <div className="flex items-center gap-1 overflow-x-auto border-b border-border/70 bg-muted/30 px-2 py-1">
        {tabs.map((tab) => {
          const active = tab.id === activeTabId;
          return (
            <div
              key={tab.id}
              className={`group flex max-w-[200px] shrink-0 items-center gap-1 rounded-md border px-2 py-0.5 text-xs transition-colors ${
                active
                  ? "border-border bg-background text-foreground"
                  : "border-transparent text-muted-foreground hover:bg-muted/60 hover:text-foreground"
              }`}
            >
              <button
                type="button"
                className="flex min-w-0 flex-1 items-center gap-1 text-left outline-none"
                title={tab.url || tab.title}
                onClick={() => {
                  setSelectedTabId(tab.id);
                  setDraft(null);
                  setPicked(null);
                  setErrorMsg("");
                }}
              >
                {tab.owner === "human" && (
                  <Hand
                    size={10}
                    className="shrink-0 text-[var(--status-attention)]"
                    aria-hidden="true"
                  />
                )}
                <span className="min-w-0 truncate">
                  {tabLabel(tab, t("browserUse.newTab"))}
                </span>
              </button>
              <button
                type="button"
                className="shrink-0 rounded p-0.5 text-muted-foreground opacity-60 outline-none hover:bg-muted hover:text-foreground hover:opacity-100"
                aria-label={t("browserUse.closeTab")}
                disabled={closeTabMutation.isPending}
                onClick={(e) => {
                  e.stopPropagation();
                  closeTabMutation.mutate(tab.id);
                }}
              >
                <X size={11} />
              </button>
            </div>
          );
        })}
        <Button
          type="button"
          variant="ghost"
          size="icon-xs"
          title={t("browserUse.newTab")}
          aria-label={t("browserUse.newTab")}
          disabled={newTabMutation.isPending}
          onClick={() => newTabMutation.mutate(undefined)}
        >
          <Plus size={12} />
        </Button>
      </div>

      <div className="flex items-center justify-between gap-2 border-b border-border/60 bg-muted/20 px-3 py-1 text-[11px] text-muted-foreground">
        <div className="flex min-w-0 items-center gap-2">
          <Badge
            variant="outline"
            className="h-4 gap-1 px-1.5 text-[10px] font-medium"
          >
            <span
              className={`size-1.5 rounded-full ${
                isHuman ? "bg-amber-500" : "bg-emerald-500"
              }`}
            />
            {isHuman
              ? t("browserUse.ownerHuman")
              : t("browserUse.ownerAgent")}
          </Badge>
          <span className="truncate">
            {errorMsg ||
              (isHuman
                ? t("browserUse.humanBanner")
                : t("browserUse.agentBanner"))}
          </span>
        </div>
        {errorMsg && (
          <Button
            type="button"
            variant="ghost"
            size="icon-xs"
            aria-label={t("common.close")}
            onClick={() => setErrorMsg("")}
          >
            <X size={11} />
          </Button>
        )}
      </div>

      {picked && (
        <div className="browser-selection flex items-center gap-2 border-b border-border bg-muted/40 px-3 py-1.5 text-xs">
          <MousePointer2 size={14} />
          <span className="min-w-0 flex-1 truncate" title={picked.selector}>
            {picked.tag} {picked.text}
          </span>
          <Button
            size="sm"
            disabled={!onAdd}
            onClick={() => {
              handleAdd({ element: picked });
              setPicked(null);
            }}
          >
            {t("files.addToChat")}
          </Button>
          <Button
            type="button"
            variant="ghost"
            size="icon-sm"
            title={t("common.cancel")}
            aria-label={t("common.cancel")}
            onClick={() => setPicked(null)}
          >
            <X size={14} />
          </Button>
        </div>
      )}

      <div className="relative flex min-h-0 flex-1 items-center justify-center overflow-hidden bg-neutral-950/90 p-2">
        <canvas
          ref={canvasRef}
          tabIndex={0}
          width={viewport.width}
          height={viewport.height}
          className={`max-h-full max-w-full rounded border border-border/40 bg-white shadow-sm outline-none ${
            canPointerInteract
              ? picking
                ? "cursor-crosshair touch-none"
                : "cursor-default touch-none"
              : "cursor-not-allowed"
          }`}
          style={{ aspectRatio: `${viewport.width} / ${viewport.height}` }}
          onContextMenu={(e) => {
            if (isHumanRef.current) e.preventDefault();
          }}
          onMouseMove={(e) => {
            if (!isHumanRef.current && !pickingRef.current) return;
            const { x, y } = mapCoords(e);
            send({ type: "mouse", action: "move", x, y });
          }}
          onMouseDown={(e) => {
            onFocus?.();
            if (!isHumanRef.current && !pickingRef.current) return;
            e.currentTarget.focus();
            const { x, y } = mapCoords(e);
            send({
              type: "mouse",
              action: "down",
              x,
              y,
              button: buttonName(e.button),
              clickCount: Math.max(1, e.detail),
            });
          }}
          onMouseUp={(e) => {
            if (!isHumanRef.current && !pickingRef.current) return;
            const { x, y } = mapCoords(e);
            send({
              type: "mouse",
              action: "up",
              x,
              y,
              button: buttonName(e.button),
              clickCount: Math.max(1, e.detail),
            });
          }}
          onWheel={(e) => {
            if (!isHumanRef.current) return;
            const { x, y } = mapCoords(e);
            send({
              type: "wheel",
              x,
              y,
              deltaX: Math.round(e.deltaX),
              deltaY: Math.round(e.deltaY),
            });
          }}
          onTouchStart={(e) => {
            if (!isHumanRef.current && !pickingRef.current) return;
            if (e.touches.length !== 1) return;
            onFocus?.();
            const touch = e.touches[0];
            touchStateRef.current.startX = touch.clientX;
            touchStateRef.current.startY = touch.clientY;
            touchStateRef.current.lastX = touch.clientX;
            touchStateRef.current.lastY = touch.clientY;
            touchStateRef.current.scrolled = false;
            const { x, y } = mapClientPoint(touch.clientX, touch.clientY);
            send({ type: "mouse", action: "move", x, y });
          }}
          onTouchMove={(e) => {
            if (!isHumanRef.current) return;
            if (e.touches.length !== 1) return;
            const touch = e.touches[0];
            const ts = touchStateRef.current;
            const dx = ts.lastX - touch.clientX;
            const dy = ts.lastY - touch.clientY;
            const totalMove = Math.hypot(
              touch.clientX - ts.startX,
              touch.clientY - ts.startY,
            );
            if (totalMove >= 10) {
              ts.scrolled = true;
            }
            if (ts.scrolled && (Math.abs(dx) > 0 || Math.abs(dy) > 0)) {
              const { x, y } = mapClientPoint(touch.clientX, touch.clientY);
              send({
                type: "wheel",
                x,
                y,
                deltaX: Math.round(dx * 1.4),
                deltaY: Math.round(dy * 1.4),
              });
            }
            ts.lastX = touch.clientX;
            ts.lastY = touch.clientY;
          }}
          onTouchEnd={(e) => {
            if (!isHumanRef.current && !pickingRef.current) return;
            const ts = touchStateRef.current;
            if (ts.scrolled) {
              ts.scrolled = false;
              return;
            }
            const touch = e.changedTouches[0];
            if (!touch) return;
            e.preventDefault();
            const { x, y } = mapClientPoint(touch.clientX, touch.clientY);
            const now = Date.now();
            const isDouble =
              now - ts.lastTapAt < 320 &&
              Math.hypot(x - ts.lastTapX, y - ts.lastTapY) < 28;
            ts.lastTapAt = now;
            ts.lastTapX = x;
            ts.lastTapY = y;
            const clickCount = isDouble ? 2 : 1;
            send({
              type: "mouse",
              action: "down",
              x,
              y,
              button: "left",
              clickCount,
            });
            send({
              type: "mouse",
              action: "up",
              x,
              y,
              button: "left",
              clickCount,
            });
          }}
          onCompositionStart={() => {
            composingRef.current = true;
          }}
          onCompositionEnd={(e) => {
            composingRef.current = false;
            if (!isHumanRef.current || !e.data) return;
            send({ type: "key", action: "char", text: e.data });
          }}
          onKeyDown={(e) => {
            if (!isHumanRef.current) return;
            if (composingRef.current || e.nativeEvent.isComposing) return;
            if ((e.metaKey || e.ctrlKey) && e.key.toLowerCase() === "v") {
              e.preventDefault();
              void navigator.clipboard
                ?.readText()
                .then((text) => {
                  if (text) send({ type: "key", action: "char", text });
                })
                .catch(() => {});
              return;
            }
            e.preventDefault();
            const printable =
              e.key.length === 1 && !e.ctrlKey && !e.metaKey && !e.altKey;
            send({
              type: "key",
              action: "down",
              key: e.key,
              code: e.code,
              keyCode: e.keyCode,
              text: printable ? e.key : e.key === "Enter" ? "\r" : "",
            });
          }}
          onKeyUp={(e) => {
            if (!isHumanRef.current) return;
            if (composingRef.current || e.nativeEvent.isComposing) return;
            e.preventDefault();
            send({
              type: "key",
              action: "up",
              key: e.key,
              code: e.code,
              keyCode: e.keyCode,
            });
          }}
        />
        {!connected && (
          <div className="pointer-events-none absolute inset-0 flex items-center justify-center bg-background/50 backdrop-blur-[1px]">
            <div className="pointer-events-auto flex items-center gap-2 rounded-md border border-border bg-background px-3 py-2 text-xs text-muted-foreground shadow-sm">
              <span>
                {connecting
                  ? t("browserUse.connecting")
                  : t("browserUse.streamDisconnected")}
              </span>
              {!connecting && (
                <Button
                  type="button"
                  size="sm"
                  variant="outline"
                  className="h-6 px-2 text-xs"
                  onClick={() => setStreamKey((k) => k + 1)}
                >
                  {t("browser.reload")}
                </Button>
              )}
            </div>
          </div>
        )}
      </div>

      {isHuman && keyboardOpen && (
        <div className="flex flex-wrap items-center gap-1.5 border-t border-border bg-background px-2 py-1.5">
          <form
            className="flex min-w-0 flex-1 items-center gap-1.5"
            onSubmit={(e) => {
              e.preventDefault();
              submitMobileText();
            }}
          >
            <Input
              className="h-7 min-w-0 flex-1 text-xs"
              value={textDraft}
              onChange={(e) => setTextDraft(e.target.value)}
              placeholder={t("browserUse.keyboardPlaceholder")}
              autoFocus
            />
            <Button
              type="submit"
              size="sm"
              variant="secondary"
              className="h-7 px-2.5 text-xs"
              disabled={!connected || !textDraft}
            >
              {t("browserUse.sendText")}
            </Button>
          </form>
          <div className="flex items-center gap-1">
            <Button
              type="button"
              size="xs"
              variant="outline"
              disabled={!connected}
              onClick={() => sendQuickKey("Enter", "Enter", 13, "\r")}
            >
              <CornerDownLeft size={11} />
              Enter
            </Button>
            <Button
              type="button"
              size="xs"
              variant="outline"
              disabled={!connected}
              onClick={() => sendQuickKey("Backspace", "Backspace", 8)}
            >
              ⌫
            </Button>
            <Button
              type="button"
              size="xs"
              variant="outline"
              disabled={!connected}
              onClick={() => sendQuickKey("Tab", "Tab", 9)}
            >
              Tab
            </Button>
            <Button
              type="button"
              size="xs"
              variant="outline"
              disabled={!connected}
              onClick={() => sendQuickKey("Escape", "Escape", 27)}
            >
              Esc
            </Button>
          </div>
        </div>
      )}
    </section>
  );
}
