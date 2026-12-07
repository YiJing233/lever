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
  Globe,
  Hand,
  Play,
  Plus,
  RotateCw,
  Square,
  X,
} from "lucide-react";
import { toast } from "sonner";
import { apiUrl, getPeerNode, isPeerMode, queryClient } from "@/api/client";
import type { BrowserUseStatus, BrowserUseTab } from "@/api/types.gen";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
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

const VIEWPORT_WIDTH = 1280;
const VIEWPORT_HEIGHT = 800;

function toWebSocketURL(path: string, params: Record<string, string>) {
  const raw = apiUrl(path);
  const url = new URL(raw, window.location.origin);
  url.protocol = url.protocol === "https:" ? "wss:" : "ws:";
  for (const [k, v] of Object.entries(params)) {
    if (v) url.searchParams.set(k, v);
  }
  return url.toString();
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
  headerStart,
  onLocation,
  onFocus,
}: {
  visible?: boolean;
  headerStart?: ReactNode;
  onLocation?: (url: string, title: string) => void;
  onFocus?: () => void;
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

  const [selectedTabId, setSelectedTabId] = useState("");
  const [url, setUrl] = useState("");
  const [draft, setDraft] = useState<string | null>(null);
  const [connected, setConnected] = useState(false);
  const [connecting, setConnecting] = useState(false);
  const [errorMsg, setErrorMsg] = useState("");
  const [streamKey, setStreamKey] = useState(0);

  const canvasRef = useRef<HTMLCanvasElement>(null);
  const wsRef = useRef<WebSocket | null>(null);
  const viewportRef = useRef({ width: VIEWPORT_WIDTH, height: VIEWPORT_HEIGHT });
  const composingRef = useRef(false);
  const isHumanRef = useRef(false);

  const notifyLocation = useEventCallback((nextUrl: string, nextTitle: string) => {
    onLocation?.(nextUrl, nextTitle);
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

  useEffect(() => {
    if (activeTab && activeTab.url && draft === null) {
      setUrl(activeTab.url);
    }
  }, [activeTab, draft]);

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
    mutationFn: () => createBrowserUseTab(),
    onSuccess: (tab) => {
      setSelectedTabId(tab.id);
      setUrl(tab.url || "about:blank");
      setDraft(null);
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
      return;
    }

    let active = true;
    setConnecting(true);
    setConnected(false);
    setErrorMsg("");
    viewportRef.current = { width: VIEWPORT_WIDTH, height: VIEWPORT_HEIGHT };

    const ws = new WebSocket(
      toWebSocketURL("/browser-use/stream", {
        tabId: activeTabId,
        width: String(VIEWPORT_WIDTH),
        height: String(VIEWPORT_HEIGHT),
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
            owner?: "agent" | "human";
            epoch?: number;
            error?: string;
          };
          if (msg.type === "ready" || msg.type === "location") {
            if (msg.width && msg.height) {
              viewportRef.current = { width: msg.width, height: msg.height };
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
    t,
  ]);

  function mapCoords(e: React.MouseEvent<HTMLCanvasElement>) {
    const canvas = canvasRef.current;
    if (!canvas) return { x: 0, y: 0 };
    const rect = canvas.getBoundingClientRect();
    const scaleX = viewportRef.current.width / Math.max(1, rect.width);
    const scaleY = viewportRef.current.height / Math.max(1, rect.height);
    return {
      x: Math.round((e.clientX - rect.left) * scaleX),
      y: Math.round((e.clientY - rect.top) * scaleY),
    };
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
          className="flex min-w-0 flex-1 items-center gap-1"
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
          onClick={() => newTabMutation.mutate()}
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

      <div className="relative flex min-h-0 flex-1 items-center justify-center overflow-hidden bg-neutral-950/90 p-2">
        <canvas
          ref={canvasRef}
          tabIndex={0}
          width={VIEWPORT_WIDTH}
          height={VIEWPORT_HEIGHT}
          className={`max-h-full max-w-full rounded border border-border/40 bg-white shadow-sm outline-none ${
            isHuman ? "cursor-default" : "cursor-not-allowed"
          }`}
          style={{ aspectRatio: `${VIEWPORT_WIDTH} / ${VIEWPORT_HEIGHT}` }}
          onContextMenu={(e) => {
            if (isHumanRef.current) e.preventDefault();
          }}
          onMouseMove={(e) => {
            if (!isHumanRef.current) return;
            const { x, y } = mapCoords(e);
            send({ type: "mouse", action: "move", x, y });
          }}
          onMouseDown={(e) => {
            onFocus?.();
            if (!isHumanRef.current) return;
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
            if (!isHumanRef.current) return;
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
    </section>
  );
}
