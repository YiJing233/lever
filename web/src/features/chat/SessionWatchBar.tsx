import { useEffect, useMemo, useState } from "react";
import { useMutation, useQuery } from "@tanstack/react-query";
import { Pause, Play, Radio, Square } from "lucide-react";
import { useTranslation } from "react-i18next";
import { toast } from "sonner";
import { api, queryClient } from "@/api/client";
import type { Automation } from "@/api/types.gen";
import { Button } from "@/components/ui/button";
import {
  automationPath,
  automationsQuery,
} from "@/features/automations/automationsQuery";

function formatRemaining(targetSec: number, nowMs: number): string {
  const diffSec = Math.max(0, Math.round(targetSec - nowMs / 1000));
  if (diffSec < 60) return `${diffSec}s`;
  const mins = Math.floor(diffSec / 60);
  if (mins < 60) return `${mins}m`;
  const hours = Math.floor(mins / 60);
  const remMins = mins % 60;
  return remMins > 0 ? `${hours}h ${remMins}m` : `${hours}h`;
}

export function useSessionWatches(sessionId: string, enabled = true): Automation[] {
  const active = enabled && Boolean(sessionId);
  const query = useQuery({
    ...automationsQuery,
    enabled: active,
    subscribed: active,
    staleTime: 15_000,
  });
  return useMemo(
    () =>
      (query.data ?? []).filter(
        (plan) =>
          plan.sessionBound &&
          plan.destination.mode === "session" &&
          plan.destination.sessionId === sessionId,
      ),
    [query.data, sessionId],
  );
}

export function SessionWatchBar({
  watches,
  readOnly = false,
}: {
  watches: readonly Automation[];
  readOnly?: boolean;
}) {
  const { t } = useTranslation();
  const [nowMs, setNowMs] = useState(Date.now);
  const hasActive = watches.some((w) => w.enabled);

  useEffect(() => {
    if (!hasActive) return;
    const timer = window.setInterval(() => setNowMs(Date.now()), 10_000);
    return () => window.clearInterval(timer);
  }, [hasActive]);

  const toggleMutation = useMutation({
    mutationFn: ({ id, enabled }: { id: string; enabled: boolean }) =>
      api(`${automationPath}/${encodeURIComponent(id)}`, { enabled }, "PATCH"),
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: automationsQuery.queryKey });
    },
    onError: (err) => {
      toast.error(err instanceof Error ? err.message : t("common.error"));
    },
  });

  const stopMutation = useMutation({
    mutationFn: (id: string) =>
      api(`${automationPath}/${encodeURIComponent(id)}`, undefined, "DELETE"),
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: automationsQuery.queryKey });
    },
    onError: (err) => {
      toast.error(err instanceof Error ? err.message : t("common.error"));
    },
  });

  if (watches.length === 0) return null;

  return (
    <div className="flex flex-wrap items-center gap-1.5 border-b border-border/60 bg-muted/30 px-3 py-1.5 text-xs">
      {watches.map((watch) => {
        const interval = watch.trigger.schedule?.intervalMinutes;
        const expiresAt = watch.trigger.schedule?.expiresAt;
        const expired =
          Boolean(expiresAt) && !watch.enabled && (expiresAt ?? 0) * 1000 <= nowMs;
        const busy = toggleMutation.isPending || stopMutation.isPending;

        const hookTitle =
          watch.preRunHook?.kind === "browser_text_changed"
            ? ["browser_text_changed", watch.preRunHook.selector, watch.preRunHook.url]
                .filter(Boolean)
                .join(" · ")
            : watch.preRunHook?.command;

        return (
          <div
            key={watch.id}
            className="flex min-w-0 max-w-full items-center gap-1.5 rounded-md border border-border/70 bg-background px-2 py-0.5 text-foreground"
            title={hookTitle || watch.prompt}
          >
            <Radio
              size={12}
              className={
                watch.enabled
                  ? "shrink-0 text-emerald-500"
                  : "shrink-0 text-muted-foreground"
              }
              aria-hidden="true"
            />
            <span className="max-w-44 truncate font-medium">{watch.name}</span>
            {interval ? (
              <span className="shrink-0 tabular-nums text-muted-foreground">
                {t("chat.watch.interval", { count: interval })}
              </span>
            ) : null}
            {watch.enabled && watch.nextAt ? (
              <span className="shrink-0 tabular-nums text-muted-foreground">
                · {t("chat.watch.nextIn", { time: formatRemaining(watch.nextAt, nowMs) })}
              </span>
            ) : expired ? (
              <span className="shrink-0 text-muted-foreground">
                · {t("chat.watch.expired")}
              </span>
            ) : !watch.enabled ? (
              <span className="shrink-0 text-muted-foreground">
                · {t("chat.watch.paused")}
              </span>
            ) : null}
            {watch.enabled && expiresAt && expiresAt * 1000 > nowMs ? (
              <span className="shrink-0 tabular-nums text-muted-foreground">
                · {t("chat.watch.endsIn", { time: formatRemaining(expiresAt, nowMs) })}
              </span>
            ) : null}
            {!readOnly && (
              <div className="ml-0.5 flex shrink-0 items-center">
                {!expired && (
                  <Button
                    type="button"
                    variant="ghost"
                    size="icon-xs"
                    disabled={busy}
                    aria-label={t(
                      watch.enabled ? "chat.watch.pause" : "chat.watch.resume",
                    )}
                    title={t(
                      watch.enabled ? "chat.watch.pause" : "chat.watch.resume",
                    )}
                    onClick={() =>
                      toggleMutation.mutate({
                        id: watch.id,
                        enabled: !watch.enabled,
                      })
                    }
                  >
                    {watch.enabled ? <Pause size={11} /> : <Play size={11} />}
                  </Button>
                )}
                <Button
                  type="button"
                  variant="ghost"
                  size="icon-xs"
                  disabled={busy}
                  aria-label={t("chat.watch.stop")}
                  title={t("chat.watch.stop")}
                  onClick={() => stopMutation.mutate(watch.id)}
                >
                  <Square size={10} />
                </Button>
              </div>
            )}
          </div>
        );
      })}
    </div>
  );
}
