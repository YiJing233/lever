import { useMutation } from "@tanstack/react-query";
import { ArrowUpRight, LayoutGrid, RefreshCw, Trash2 } from "lucide-react";
import { useTranslation } from "react-i18next";
import { toast } from "sonner";
import { api } from "@/api/client";
import type { Plugin } from "@/api/types.gen";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Switch } from "@/components/ui/switch";
import { usePreferences } from "@/features/settings/Preferences";
import { PluginViewIcon } from "./views/PluginViewIcon";
import { pluginViewKey } from "./views/pluginViewsModel";

export function PluginViewsPanel({
  plugin,
  onOpenPrimaryView,
  onOpenWorkspaceTab,
  onReloadView,
}: {
  plugin: Plugin;
  onOpenPrimaryView?: (pluginId: string, viewId: string) => void;
  onOpenWorkspaceTab?: (pluginId: string, viewId: string) => void;
  onReloadView?: (pluginId: string, viewId: string) => void;
}) {
  const { t } = useTranslation();
  const {
    preferences: { unpinnedPluginViews },
    updatePreferences,
  } = usePreferences();
  const views = plugin.manifest.contributes.views ?? [];

  const clearStorage = useMutation({
    mutationFn: () =>
      api<{ cleared: boolean }>(
        `/plugins/${encodeURIComponent(plugin.id)}/storage?all=true`,
        undefined,
        "DELETE",
      ),
    onSuccess: () => toast.success(t("plugins.views.storageCleared")),
    onError: (error) => toast.error(error.message),
  });

  function setPinned(viewId: string, pinned: boolean) {
    const key = pluginViewKey(plugin.id, viewId);
    const next = pinned
      ? unpinnedPluginViews.filter((item) => item !== key)
      : [...new Set([...unpinnedPluginViews, key])];
    updatePreferences({ unpinnedPluginViews: next });
  }

  return (
    <div className="flex flex-col gap-4">
      <div className="plugins-info-banner">
        <div className="plugins-info-banner-copy">
          <LayoutGrid className="size-3.5 shrink-0 text-muted-foreground" />
          <span>{t("plugins.views.hint")}</span>
        </div>
        <Button
          type="button"
          variant="ghost"
          size="sm"
          disabled={clearStorage.isPending}
          onClick={() => clearStorage.mutate()}
        >
          <Trash2 data-icon="inline-start" />
          {t("plugins.views.clearStorage")}
        </Button>
      </div>

      {!plugin.enabled && (
        <p className="plugins-disabled-note" role="status">
          {t("plugins.disabledHint")}
        </p>
      )}

      <section className="plugins-panel panel-surface">
        <div className="plugins-panel-head">
          <div className="flex items-center gap-2">
            <h3>{t("plugins.views.heading")}</h3>
            <span className="text-xs text-muted-foreground tabular-nums">
              {t("plugins.views.count", { count: views.length })}
            </span>
          </div>
        </div>

        <div className="divide-y divide-border/60">
          {views.map((view) => {
            const key = pluginViewKey(plugin.id, view.id);
            const isPrimary = view.surface === "primary";
            const pinned = !unpinnedPluginViews.includes(key);
            return (
              <div
                key={view.id}
                className="flex flex-col gap-3 px-4 py-3.5"
              >
                <div className="flex flex-wrap items-center justify-between gap-3">
                  <div className="flex min-w-0 items-center gap-2.5">
                    <span className="flex size-8 shrink-0 items-center justify-center rounded-md border border-border/70 bg-background text-foreground">
                      <PluginViewIcon
                        pluginId={plugin.id}
                        viewId={view.id}
                        revision={plugin.revision}
                        icon={view.icon}
                        size={16}
                      />
                    </span>
                    <div className="min-w-0">
                      <div className="flex flex-wrap items-center gap-2">
                        <span className="text-sm font-medium text-foreground">
                          {view.title}
                        </span>
                        <Badge variant="secondary" className="text-[11px]">
                          {t(
                            isPrimary
                              ? "plugins.views.surface.primary"
                              : "plugins.views.surface.workspaceTab",
                          )}
                        </Badge>
                      </div>
                      <div className="truncate text-xs text-muted-foreground">
                        <code>{view.entry}</code>
                        {view.backend && (
                          <>
                            {" · "}
                            <code>
                              {view.backend.driver}: {view.backend.command}
                            </code>
                          </>
                        )}
                      </div>
                    </div>
                  </div>

                  <div className="flex flex-wrap items-center gap-2">
                    {isPrimary && (
                      <label className="flex items-center gap-2 text-xs text-muted-foreground">
                        <span>{t("plugins.views.pinInNav")}</span>
                        <Switch
                          size="sm"
                          checked={pinned}
                          aria-label={t("plugins.views.pinInNavFor", {
                            title: view.title,
                          })}
                          onCheckedChange={(checked) =>
                            setPinned(view.id, checked)
                          }
                        />
                      </label>
                    )}
                    {isPrimary && onReloadView && (
                      <Button
                        type="button"
                        variant="ghost"
                        size="icon-sm"
                        disabled={!plugin.enabled}
                        aria-label={t("plugins.views.reload")}
                        title={t("plugins.views.reload")}
                        onClick={() => onReloadView(plugin.id, view.id)}
                      >
                        <RefreshCw />
                      </Button>
                    )}
                    {isPrimary && onOpenPrimaryView && (
                      <Button
                        type="button"
                        variant="outline"
                        size="sm"
                        disabled={!plugin.enabled}
                        onClick={() => onOpenPrimaryView(plugin.id, view.id)}
                      >
                        {t("plugins.views.open")}
                        <ArrowUpRight data-icon="inline-end" />
                      </Button>
                    )}
                    {!isPrimary && onOpenWorkspaceTab && (
                      <Button
                        type="button"
                        variant="outline"
                        size="sm"
                        disabled={!plugin.enabled}
                        onClick={() => onOpenWorkspaceTab(plugin.id, view.id)}
                      >
                        {t("plugins.views.openTab")}
                        <ArrowUpRight data-icon="inline-end" />
                      </Button>
                    )}
                  </div>
                </div>

                {((view.permissions?.length ?? 0) > 0 ||
                  (view.connectOrigins?.length ?? 0) > 0) && (
                  <div className="flex flex-wrap items-center gap-1.5 text-xs">
                    {(view.permissions ?? []).map((perm) => (
                      <Badge
                        key={perm}
                        variant={perm === "chat:send" ? "destructive" : "outline"}
                        className="font-mono text-[11px]"
                      >
                        {perm}
                      </Badge>
                    ))}
                    {(view.connectOrigins ?? []).map((origin) => (
                      <Badge
                        key={origin}
                        variant="outline"
                        className="font-mono text-[11px] text-muted-foreground"
                      >
                        {t("plugins.views.connectOrigin", { origin })}
                      </Badge>
                    ))}
                  </div>
                )}
              </div>
            );
          })}
        </div>
      </section>
    </div>
  );
}
