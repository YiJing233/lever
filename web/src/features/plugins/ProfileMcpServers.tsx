import { useMemo } from "react";
import { useQuery } from "@tanstack/react-query";
import { useTranslation } from "react-i18next";
import { Compass, Globe, Terminal } from "lucide-react";
import type { ProviderInfo } from "@/api/types.gen";
import { Badge } from "@/components/ui/badge";
import {
  Card,
  CardAction,
  CardContent,
  CardHeader,
  CardTitle,
} from "@/components/ui/card";
import { Switch } from "@/components/ui/switch";
import { browserUseQueryOptions } from "@/features/browser/browserUseQuery";
import { formatTokenCount } from "./mcpPresets";
import { mcpServersQuery } from "./mcpQuery";

function runtimeHintKey(provider?: ProviderInfo): string | null {
  if (!provider) return null;
  if (!provider.capabilities.mcp) return "mcp.profile.hintUnsupported";
  switch (provider.type) {
    case "codex":
      return "mcp.profile.hintCodex";
    case "claude":
      return "mcp.profile.hintClaude";
    case "antigravity":
      return "mcp.profile.hintAntigravity";
    case "pi":
      return "mcp.profile.hintPi";
    default:
      return "mcp.profile.hintAcp";
  }
}

export function ProfileMcpServers({
  selectedIds,
  browserUse = false,
  provider,
  disabled,
  variant = "card",
  sectionId,
  onChange,
  onBrowserUseChange,
}: {
  selectedIds: string[];
  browserUse?: boolean;
  provider?: ProviderInfo;
  disabled?: boolean;
  variant?: "card" | "sheet";
  sectionId?: string;
  onChange: (nextIds: string[]) => void;
  onBrowserUseChange?: (enabled: boolean) => void;
}) {
  const { t } = useTranslation();
  const query = useQuery(mcpServersQuery);
  const browserStatusQuery = useQuery(browserUseQueryOptions());
  const browserStatus = browserStatusQuery.data;
  const servers = query.data ?? [];
  const selectedSet = useMemo(() => new Set(selectedIds), [selectedIds]);
  const mcpSupported = !provider || provider.capabilities.mcp;

  const estimatedTotalTokens = useMemo(() => {
    let total = 0;
    for (const srv of servers) {
      if (srv.enabled && selectedSet.has(srv.id) && srv.probe?.ok) {
        total += srv.probe.estimatedTokens;
      }
    }
    return total;
  }, [servers, selectedSet]);

  const hintKey = runtimeHintKey(provider);

  if (variant === "sheet") {
    return (
      <section
        id={sectionId}
        className="profile-section"
        aria-labelledby={sectionId ? `${sectionId}-heading` : undefined}
      >
        <div className="profile-section-head">
          <div className="profile-section-title-group">
            <h3
              id={sectionId ? `${sectionId}-heading` : undefined}
              className="profile-section-title"
            >
              {t("profile.toolsAndMcp")}
            </h3>
            <span className="profile-section-sub">
              {t("profile.mcpSheetSub")}
            </span>
          </div>
          {estimatedTotalTokens > 0 && (
            <span className="font-mono text-[11.5px] text-muted-foreground tabular-nums">
              {t("profile.mcpTokensEstimate", {
                tokens: formatTokenCount(estimatedTotalTokens),
              })}
            </span>
          )}
        </div>
        <div className="profile-panel panel-surface">
          {onBrowserUseChange && (
            <div className="profile-mcp-row">
              <div className="profile-mcp-left">
                <span className="profile-mcp-icon">
                  <Compass className="size-3.5" />
                </span>
                <div className="min-w-0 flex-1">
                  <div className="flex flex-wrap items-center gap-1.5">
                    <span className="text-[13px] font-medium">
                      {t("browserUse.title")}
                    </span>
                    <Badge variant="secondary" className="h-[18px] px-1.5 text-[10px]">
                      {t("browserUse.builtinBadge")}
                    </Badge>
                    {browserStatus && !browserStatus.available && (
                      <Badge
                        variant="outline"
                        className="h-[18px] px-1.5 text-[10px] text-muted-foreground"
                      >
                        {t("browserUse.chromeMissing")}
                      </Badge>
                    )}
                    {browserStatus?.available && !browserStatus.enabled && (
                      <Badge
                        variant="outline"
                        className="h-[18px] px-1.5 text-[10px] text-muted-foreground"
                      >
                        {t("browserUse.hostOff")}
                      </Badge>
                    )}
                    {browserStatus?.available && browserStatus.enabled && (
                      <span className="profile-status-pill is-positive">
                        {t("browserUse.standby")}
                      </span>
                    )}
                  </div>
                  <p className="mt-0.5 truncate text-[11.5px] text-muted-foreground">
                    <span className="font-mono text-[11px]">
                      browser_look · browser_act
                    </span>
                    {" · "}
                    {t("browserUse.profileDesc")}
                  </p>
                </div>
              </div>
              <Switch
                size="sm"
                aria-label={t("browserUse.toggleAgent")}
                checked={browserUse}
                disabled={disabled || !mcpSupported}
                onCheckedChange={onBrowserUseChange}
              />
            </div>
          )}
          {query.isPending ? (
            <div className="profile-panel-block">
              <p className="text-xs text-muted-foreground">
                {t("common.loading")}
              </p>
            </div>
          ) : servers.length === 0 ? (
            <div className="profile-panel-block">
              <p className="text-xs text-muted-foreground">
                {t("mcp.profile.empty")}
              </p>
            </div>
          ) : (
            servers.map((srv) => {
              const checked = selectedSet.has(srv.id);
              const endpoint =
                srv.transport === "http"
                  ? srv.url
                  : [srv.command, ...(srv.args ?? [])].join(" ");
              return (
                <div key={srv.id} className="profile-mcp-row">
                  <div className="profile-mcp-left">
                    <span className="profile-mcp-icon">
                      {srv.transport === "http" ? (
                        <Globe className="size-3.5" />
                      ) : (
                        <Terminal className="size-3.5" />
                      )}
                    </span>
                    <div className="min-w-0 flex-1">
                      <div className="flex flex-wrap items-center gap-1.5">
                        <span className="text-[13px] font-medium">
                          {srv.name}
                        </span>
                        <Badge
                          variant="secondary"
                          className="h-[18px] px-1.5 text-[10px]"
                        >
                          {srv.transport === "http" ? "HTTP" : "Stdio"}
                        </Badge>
                        {!srv.enabled && (
                          <Badge
                            variant="outline"
                            className="h-[18px] px-1.5 text-[10px] text-muted-foreground"
                          >
                            {t("mcp.profile.globallyOff")}
                          </Badge>
                        )}
                      </div>
                      <p className="mt-0.5 truncate font-mono text-[11px] text-muted-foreground">
                        {endpoint}
                      </p>
                    </div>
                  </div>
                  <div className="flex shrink-0 items-center gap-3">
                    {srv.probe?.ok && (
                      <span className="font-mono text-[11px] text-muted-foreground tabular-nums">
                        {t("mcp.toolCountTokens", {
                          count: srv.probe.toolCount,
                          tokens: formatTokenCount(srv.probe.estimatedTokens),
                        })}
                      </span>
                    )}
                    <Switch
                      size="sm"
                      aria-label={t("mcp.toggleServer", { name: srv.name })}
                      checked={checked}
                      disabled={disabled || !mcpSupported}
                      onCheckedChange={(enabled) => {
                        const next = enabled
                          ? selectedSet.has(srv.id)
                            ? selectedIds
                            : [...selectedIds, srv.id]
                          : selectedIds.filter((item) => item !== srv.id);
                        onChange(next);
                      }}
                    />
                  </div>
                </div>
              );
            })
          )}
          {hintKey && (
            <div className="profile-panel-foot">
              <p className="profile-note">{t(hintKey)}</p>
            </div>
          )}
        </div>
      </section>
    );
  }

  return (
    <Card className="profile-card profile-wide">
      <CardHeader>
        <CardTitle>{t("mcp.profile.title")}</CardTitle>
        {estimatedTotalTokens > 0 && (
          <CardAction>
            <span className="font-mono text-xs text-muted-foreground tabular-nums">
              {t("mcp.profile.totalTokens", {
                tokens: formatTokenCount(estimatedTotalTokens),
              })}
            </span>
          </CardAction>
        )}
      </CardHeader>
      <CardContent className="flex flex-col gap-3">
        {onBrowserUseChange && (
          <div className="overflow-hidden rounded-lg border border-border/70">
            <div className="flex items-center justify-between gap-3 px-3 py-2.5">
              <div className="flex min-w-0 flex-1 items-start gap-2.5">
                <span className="mt-0.5 shrink-0 text-muted-foreground">
                  <Compass className="size-3.5" />
                </span>
                <div className="min-w-0 flex-1">
                  <div className="flex flex-wrap items-center gap-1.5">
                    <span className="text-[13px] font-medium">
                      {t("browserUse.title")}
                    </span>
                    <Badge variant="secondary" className="text-[10px]">
                      {t("browserUse.builtinBadge")}
                    </Badge>
                    {browserStatus && !browserStatus.available && (
                      <Badge
                        variant="outline"
                        className="text-[10px] text-muted-foreground"
                      >
                        {t("browserUse.chromeMissing")}
                      </Badge>
                    )}
                    {browserStatus?.available && !browserStatus.enabled && (
                      <Badge
                        variant="outline"
                        className="text-[10px] text-muted-foreground"
                      >
                        {t("browserUse.hostOff")}
                      </Badge>
                    )}
                    <span className="font-mono text-[11px] text-muted-foreground tabular-nums">
                      browser_look · browser_act
                    </span>
                  </div>
                  <p className="mt-0.5 text-xs text-muted-foreground">
                    {t("browserUse.profileDesc")}
                  </p>
                </div>
              </div>
              <Switch
                size="sm"
                aria-label={t("browserUse.toggleAgent")}
                checked={browserUse}
                disabled={disabled || !mcpSupported}
                onCheckedChange={onBrowserUseChange}
              />
            </div>
          </div>
        )}
        {query.isPending ? (
          <p className="text-xs text-muted-foreground">{t("common.loading")}</p>
        ) : servers.length === 0 ? (
          <p className="text-xs text-muted-foreground">
            {t("mcp.profile.empty")}
          </p>
        ) : (
          <div className="divide-y divide-border overflow-hidden rounded-lg border border-border/70">
            {servers.map((srv) => {
              const checked = selectedSet.has(srv.id);
              const endpoint =
                srv.transport === "http"
                  ? srv.url
                  : [srv.command, ...(srv.args ?? [])].join(" ");
              return (
                <div
                  key={srv.id}
                  className="flex items-center justify-between gap-3 px-3 py-2.5"
                >
                  <div className="flex min-w-0 flex-1 items-start gap-2.5">
                    <span className="mt-0.5 shrink-0 text-muted-foreground">
                      {srv.transport === "http" ? (
                        <Globe className="size-3.5" />
                      ) : (
                        <Terminal className="size-3.5" />
                      )}
                    </span>
                    <div className="min-w-0 flex-1">
                      <div className="flex flex-wrap items-center gap-1.5">
                        <span className="text-[13px] font-medium">
                          {srv.name}
                        </span>
                        <Badge variant="secondary" className="text-[10px]">
                          {srv.transport === "http" ? "HTTP" : "Stdio"}
                        </Badge>
                        {!srv.enabled && (
                          <Badge
                            variant="outline"
                            className="text-[10px] text-muted-foreground"
                          >
                            {t("mcp.profile.globallyOff")}
                          </Badge>
                        )}
                        {srv.probe?.ok && (
                          <span className="font-mono text-[11px] text-muted-foreground tabular-nums">
                            {t("mcp.toolCountTokens", {
                              count: srv.probe.toolCount,
                              tokens: formatTokenCount(srv.probe.estimatedTokens),
                            })}
                          </span>
                        )}
                      </div>
                      <p className="mt-0.5 truncate font-mono text-[11px] text-muted-foreground">
                        {endpoint}
                      </p>
                    </div>
                  </div>
                  <Switch
                    size="sm"
                    aria-label={t("mcp.toggleServer", { name: srv.name })}
                    checked={checked}
                    disabled={disabled || !mcpSupported}
                    onCheckedChange={(enabled) => {
                      const next = enabled
                        ? selectedSet.has(srv.id)
                          ? selectedIds
                          : [...selectedIds, srv.id]
                        : selectedIds.filter((item) => item !== srv.id);
                      onChange(next);
                    }}
                  />
                </div>
              );
            })}
          </div>
        )}
        {hintKey && (
          <p className="text-xs text-muted-foreground">{t(hintKey)}</p>
        )}
      </CardContent>
    </Card>
  );
}
