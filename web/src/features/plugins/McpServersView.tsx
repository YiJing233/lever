import { useMemo, useState } from "react";
import { useMutation, useQuery } from "@tanstack/react-query";
import { useTranslation } from "react-i18next";
import {
  AlertCircle,
  ArrowLeft,
  ChevronRight,
  Compass,
  Eye,
  Globe,
  KeyRound,
  Pencil,
  Plug,
  Plus,
  RefreshCw,
  Search,
  Square,
  Terminal,
  Trash2,
  Wrench,
  X,
} from "lucide-react";
import { toast } from "sonner";
import { api, isPeerMode, queryClient } from "@/api/client";
import type { Agent, MCPServer, Overview, ProviderInfo } from "@/api/types.gen";
import { ErrorNotice, Loading } from "@/components/common";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import {
  Dialog,
  DialogClose,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import {
  Empty,
  EmptyDescription,
  EmptyHeader,
  EmptyMedia,
  EmptyTitle,
} from "@/components/ui/empty";
import {
  InputGroup,
  InputGroupAddon,
  InputGroupButton,
  InputGroupInput,
} from "@/components/ui/input-group";
import { Switch } from "@/components/ui/switch";
import { ToggleGroup, ToggleGroupItem } from "@/components/ui/toggle-group";
import { AgentAvatar } from "@/features/agents/AgentAvatar";
import HostedBrowserPanel from "@/features/browser/HostedBrowserPanel";
import {
  browserUseQueryOptions,
  setBrowserUseEnabled,
  stopBrowserUse,
} from "@/features/browser/browserUseQuery";
import { McpServerDialog } from "./McpServerDialog";
import { formatTokenCount } from "./mcpPresets";
import {
  deleteMcpServer,
  mcpServersQuery,
  probeMcpServer,
  setMcpServerEnabled,
} from "./mcpQuery";

type StatusFilter = "all" | "enabled" | "off";

function formatProbeTime(raw: string): string {
  const date = new Date(raw);
  if (Number.isNaN(date.getTime())) return raw;
  return date.toLocaleString(undefined, {
    month: "numeric",
    day: "numeric",
    hour: "2-digit",
    minute: "2-digit",
  });
}

function mcpEndpointSummary(server: MCPServer): string {
  if (server.transport === "http") return server.url ?? "";
  return [server.command, ...(server.args ?? [])].filter(Boolean).join(" ");
}

export function McpServersView({
  agents,
  providers,
  onBack,
}: {
  agents: Agent[];
  providers: ProviderInfo[];
  onBack: () => void;
}) {
  const { t } = useTranslation();
  const serversQuery = useQuery(mcpServersQuery);
  const servers = serversQuery.data ?? [];
  const browserUseQuery = useQuery(browserUseQueryOptions());
  const browserStatus = browserUseQuery.data;
  const peer = isPeerMode();

  const [selectedId, setSelectedId] = useState<string | null>(null);
  const [search, setSearch] = useState("");
  const [statusFilter, setStatusFilter] = useState<StatusFilter>("all");
  const [toolSearch, setToolSearch] = useState("");
  const [dialogOpen, setDialogOpen] = useState(false);
  const [browserViewOpen, setBrowserViewOpen] = useState(false);
  const [editing, setEditing] = useState<MCPServer | undefined>(undefined);
  const [deleting, setDeleting] = useState<MCPServer | null>(null);
  const [probingIds, setProbingIds] = useState<Set<string>>(() => new Set());

  const existingIds = useMemo(
    () => new Set(servers.map((s) => s.id)),
    [servers],
  );
  const activeAgents = useMemo(
    () => agents.filter((a) => !a.archived),
    [agents],
  );
  const providerById = useMemo(
    () => new Map(providers.map((p) => [p.id, p])),
    [providers],
  );

  const selected = useMemo(
    () =>
      selectedId ? servers.find((item) => item.id === selectedId) : undefined,
    [selectedId, servers],
  );

  const agentCountByServer = useMemo(() => {
    const counts = new Map<string, number>();
    for (const agent of activeAgents) {
      for (const id of agent.profile.mcpServers ?? []) {
        counts.set(id, (counts.get(id) ?? 0) + 1);
      }
    }
    return counts;
  }, [activeAgents]);

  const filteredServers = useMemo(() => {
    const q = search.trim().toLowerCase();
    return servers.filter((srv) => {
      if (statusFilter === "enabled" && !srv.enabled) return false;
      if (statusFilter === "off" && srv.enabled) return false;
      if (!q) return true;
      const hay = [srv.name, srv.id, srv.transport, mcpEndpointSummary(srv)]
        .join(" ")
        .toLowerCase();
      return q.split(/\s+/).every((part) => hay.includes(part));
    });
  }, [servers, search, statusFilter]);

  const browserAgentCount = useMemo(
    () => activeAgents.filter((a) => a.profile.browserUse).length,
    [activeAgents],
  );

  const toggleBrowserMutation = useMutation({
    mutationFn: (enabled: boolean) => setBrowserUseEnabled(enabled),
    onSuccess: (next) => {
      queryClient.setQueryData(browserUseQueryOptions().queryKey, next);
      void queryClient.invalidateQueries({ queryKey: ["browser-use"] });
    },
    onError: (err) => {
      toast.error(err instanceof Error ? err.message : t("common.error"));
    },
  });

  const stopBrowserMutation = useMutation({
    mutationFn: () => stopBrowserUse(),
    onSuccess: (next) => {
      queryClient.setQueryData(browserUseQueryOptions().queryKey, next);
      void queryClient.invalidateQueries({ queryKey: ["browser-use"] });
    },
    onError: (err) => {
      toast.error(err instanceof Error ? err.message : t("common.error"));
    },
  });

  const toggleMutation = useMutation({
    mutationFn: ({ id, enabled }: { id: string; enabled: boolean }) =>
      setMcpServerEnabled(id, enabled),
    onSuccess: (updated) => {
      queryClient.setQueryData<MCPServer[]>(
        mcpServersQuery.queryKey,
        (prev) =>
          prev?.map((item) => (item.id === updated.id ? updated : item)),
      );
      void queryClient.invalidateQueries({ queryKey: mcpServersQuery.queryKey });
    },
    onError: (err) => {
      toast.error(err instanceof Error ? err.message : t("common.error"));
    },
  });

  const deleteMutation = useMutation({
    mutationFn: (id: string) => deleteMcpServer(id),
    onSuccess: (_, id) => {
      queryClient.setQueryData<MCPServer[]>(mcpServersQuery.queryKey, (prev) =>
        prev?.filter((item) => item.id !== id),
      );
      void queryClient.invalidateQueries({ queryKey: mcpServersQuery.queryKey });
      void queryClient.invalidateQueries({ queryKey: ["overview"] });
      if (selectedId === id) setSelectedId(null);
      setDeleting(null);
      toast.success(t("mcp.toast.deleted"));
    },
    onError: (err) => {
      toast.error(err instanceof Error ? err.message : t("common.error"));
    },
  });

  const probeMutation = useMutation({
    mutationFn: (id: string) => probeMcpServer(id),
    onMutate: (id) => {
      setProbingIds((prev) => new Set(prev).add(id));
    },
    onSuccess: (updated) => {
      queryClient.setQueryData<MCPServer[]>(
        mcpServersQuery.queryKey,
        (prev) =>
          prev?.map((item) => (item.id === updated.id ? updated : item)),
      );
      if (updated.probe?.ok) {
        toast.success(
          t("mcp.toast.probeOk", {
            name: updated.name,
            count: updated.probe.toolCount,
          }),
        );
      } else if (updated.probe?.error) {
        toast.error(updated.probe.error);
      }
    },
    onError: (err) => {
      toast.error(err instanceof Error ? err.message : t("common.error"));
    },
    onSettled: (_, __, id) => {
      setProbingIds((prev) => {
        const next = new Set(prev);
        next.delete(id);
        return next;
      });
    },
  });

  const toggleAgentMutation = useMutation({
    mutationFn: ({
      agent,
      serverId,
      enabled,
    }: {
      agent: Agent;
      serverId: string;
      enabled: boolean;
    }) => {
      const current = agent.profile.mcpServers ?? [];
      const next = enabled
        ? current.includes(serverId)
          ? current
          : [...current, serverId]
        : current.filter((item) => item !== serverId);
      return api<Agent>(
        `/agents/${encodeURIComponent(agent.id)}`,
        {
          ...agent,
          profile: {
            ...agent.profile,
            mcpServers: next,
          },
        },
        "PUT",
      );
    },
    onSuccess: async (saved) => {
      await queryClient.cancelQueries({ queryKey: ["overview"] });
      queryClient.setQueryData<Overview>(
        ["overview"],
        (data) =>
          data && {
            ...data,
            agents: data.agents.map((item) =>
              item.id === saved.id ? saved : item,
            ),
          },
      );
      void queryClient.invalidateQueries({ queryKey: ["overview"] });
    },
    onError: (err) => {
      toast.error(err instanceof Error ? err.message : t("common.error"));
    },
  });

  function openAddDialog() {
    setEditing(undefined);
    setDialogOpen(true);
  }

  function openEditDialog(server: MCPServer) {
    setEditing(server);
    setDialogOpen(true);
  }

  if (selected) {
    const isProbing = probingIds.has(selected.id);
    const plainEntries = Object.entries(
      (selected.transport === "http" ? selected.headers : selected.env) ?? {},
    ).sort(([a], [b]) => a.localeCompare(b));
    const secretKeys = (
      (selected.transport === "http"
        ? selected.secretHeaderKeys
        : selected.secretEnvKeys) ?? []
    )
      .slice()
      .sort();
    const probe = selected.probe;
    const tq = toolSearch.trim().toLowerCase();
    const visibleTools = (probe?.tools ?? []).filter(
      (tool) =>
        !tq ||
        tool.name.toLowerCase().includes(tq) ||
        (tool.description ?? "").toLowerCase().includes(tq),
    );

    return (
      <>
        <article className="plugins-detail">
          <div className="plugins-detail-topline">
            <Button
              variant="ghost"
              size="sm"
              className="plugins-back"
              onClick={() => {
                setSelectedId(null);
                setToolSearch("");
              }}
            >
              <ArrowLeft data-icon="inline-start" />
              {t("mcp.title")}
            </Button>
            <span className="plugin-origin-pill">
              {selected.transport === "http"
                ? t("mcp.transport.http")
                : t("mcp.transport.stdio")}
            </span>
          </div>

          <div className="plugins-title">
            <div className="plugins-detail-identity">
              <span className="plugin-icon">
                {selected.transport === "http" ? (
                  <Globe className="size-6 text-muted-foreground" />
                ) : (
                  <Terminal className="size-6 text-muted-foreground" />
                )}
              </span>
              <div className="min-w-0">
                <div className="plugins-detail-name">
                  <h2>{selected.name}</h2>
                  <Badge variant="outline" className="font-mono text-xs">
                    {selected.id}
                  </Badge>
                </div>
                <p className="mt-0.5 truncate font-mono text-xs text-muted-foreground">
                  {mcpEndpointSummary(selected)}
                </p>
              </div>
            </div>
            <div className="flex shrink-0 flex-wrap items-center gap-2">
              <Button
                size="sm"
                variant="outline"
                disabled={isProbing}
                onClick={() => probeMutation.mutate(selected.id)}
              >
                <RefreshCw
                  data-icon="inline-start"
                  className={isProbing ? "animate-spin" : undefined}
                />
                {t(isProbing ? "mcp.probing" : "mcp.probe")}
              </Button>
              <Button
                size="sm"
                variant="outline"
                onClick={() => openEditDialog(selected)}
              >
                <Pencil data-icon="inline-start" />
                {t("common.edit")}
              </Button>
              <Button
                size="icon-sm"
                variant="ghost"
                aria-label={t("common.delete")}
                title={t("common.delete")}
                onClick={() => setDeleting(selected)}
              >
                <Trash2 />
              </Button>
              <Switch
                aria-label={t("mcp.toggleServer", { name: selected.name })}
                checked={selected.enabled}
                disabled={toggleMutation.isPending}
                onCheckedChange={(enabled) =>
                  toggleMutation.mutate({ id: selected.id, enabled })
                }
              />
            </div>
          </div>

          <div className="mt-6 flex flex-col gap-6">
            <section className="flex flex-col gap-2">
              <h3 className="text-sm font-semibold">{t("mcp.detail.connection")}</h3>
              <div className="panel-surface divide-y divide-border overflow-hidden rounded-lg text-[13px]">
                <div className="flex flex-wrap items-center justify-between gap-2 px-4 py-2.5">
                  <span className="text-muted-foreground">
                    {t("mcp.form.transport")}
                  </span>
                  <span>
                    {selected.transport === "http"
                      ? t("mcp.transport.http")
                      : t("mcp.transport.stdio")}
                  </span>
                </div>
                <div className="flex flex-wrap items-start justify-between gap-2 px-4 py-2.5">
                  <span className="text-muted-foreground">
                    {t(
                      selected.transport === "http"
                        ? "mcp.form.url"
                        : "mcp.form.command",
                    )}
                  </span>
                  <span className="max-w-full break-all text-end font-mono text-xs">
                    {mcpEndpointSummary(selected)}
                  </span>
                </div>
                {plainEntries.map(([key, value]) => (
                  <div
                    key={`plain:${key}`}
                    className="flex flex-wrap items-center justify-between gap-2 px-4 py-2.5"
                  >
                    <span className="font-mono text-xs text-muted-foreground">
                      {key}
                    </span>
                    <span className="max-w-full break-all font-mono text-xs">
                      {value}
                    </span>
                  </div>
                ))}
                {secretKeys.map((key) => (
                  <div
                    key={`secret:${key}`}
                    className="flex flex-wrap items-center justify-between gap-2 px-4 py-2.5"
                  >
                    <span className="flex items-center gap-1.5 font-mono text-xs text-muted-foreground">
                      <KeyRound className="size-3" />
                      {key}
                    </span>
                    <span className="text-xs text-muted-foreground">
                      {t("mcp.detail.secretStored")}
                    </span>
                  </div>
                ))}
              </div>
              <p className="text-xs text-muted-foreground">
                {t("mcp.detail.bridgeNote")}
              </p>
            </section>

            <section className="flex flex-col gap-2">
              <div className="flex flex-wrap items-center justify-between gap-2">
                <h3 className="text-sm font-semibold">{t("mcp.detail.tools")}</h3>
                {probe && (
                  <span className="text-xs text-muted-foreground tabular-nums">
                    {probe.ok
                      ? t("mcp.probeSummary", {
                          count: probe.toolCount,
                          tokens: formatTokenCount(probe.estimatedTokens),
                          time: formatProbeTime(probe.probedAt),
                        })
                      : t("mcp.probeFailedAt", {
                          time: formatProbeTime(probe.probedAt),
                        })}
                  </span>
                )}
              </div>
              <div className="panel-surface overflow-hidden rounded-lg">
                {!probe ? (
                  <div className="flex flex-wrap items-center justify-between gap-3 px-4 py-3 text-xs text-muted-foreground">
                    <span>{t("mcp.detail.notProbed")}</span>
                    <Button
                      size="xs"
                      variant="outline"
                      disabled={isProbing}
                      onClick={() => probeMutation.mutate(selected.id)}
                    >
                      <RefreshCw
                        data-icon="inline-start"
                        className={isProbing ? "animate-spin" : undefined}
                      />
                      {t("mcp.probeNow")}
                    </Button>
                  </div>
                ) : !probe.ok ? (
                  <div className="flex items-start gap-2 px-4 py-3 text-xs text-destructive">
                    <AlertCircle className="mt-0.5 size-3.5 shrink-0" />
                    <span className="break-all">{probe.error}</span>
                  </div>
                ) : (
                  <>
                    {(probe.tools?.length ?? 0) > 6 && (
                      <div className="border-b border-border px-3 py-2">
                        <InputGroup className="h-8">
                          <InputGroupAddon>
                            <Search />
                          </InputGroupAddon>
                          <InputGroupInput
                            type="search"
                            value={toolSearch}
                            placeholder={t("mcp.detail.searchTools")}
                            onChange={(e) => setToolSearch(e.target.value)}
                          />
                          {toolSearch && (
                            <InputGroupAddon align="inline-end">
                              <InputGroupButton
                                size="icon-xs"
                                aria-label={t("plugins.clearSearch")}
                                onClick={() => setToolSearch("")}
                              >
                                <X />
                              </InputGroupButton>
                            </InputGroupAddon>
                          )}
                        </InputGroup>
                      </div>
                    )}
                    {visibleTools.length === 0 ? (
                      <p className="px-4 py-3 text-xs text-muted-foreground">
                        {t("mcp.detail.noTools")}
                      </p>
                    ) : (
                      <div className="max-h-72 divide-y divide-border overflow-y-auto">
                        {visibleTools.map((tool) => (
                          <div
                            key={tool.name}
                            className="flex items-start justify-between gap-3 px-4 py-2.5"
                          >
                            <div className="min-w-0 flex-1">
                              <div className="flex items-center gap-1.5 font-mono text-xs font-medium">
                                <Wrench className="size-3 shrink-0 text-muted-foreground" />
                                <span className="truncate">{tool.name}</span>
                              </div>
                              {tool.description && (
                                <p className="mt-0.5 text-xs text-muted-foreground">
                                  {tool.description}
                                </p>
                              )}
                            </div>
                            {tool.tokens ? (
                              <span className="shrink-0 font-mono text-[11px] text-muted-foreground tabular-nums">
                                {formatTokenCount(tool.tokens)}
                              </span>
                            ) : null}
                          </div>
                        ))}
                      </div>
                    )}
                  </>
                )}
              </div>
              {probe?.ok && probe.estimatedTokens >= 4000 && (
                <p className="text-xs text-muted-foreground">
                  {t("mcp.detail.tokenBudgetHint")}
                </p>
              )}
            </section>

            <section className="flex flex-col gap-2">
              <div className="flex items-center justify-between gap-2">
                <h3 className="text-sm font-semibold">
                  {t("mcp.detail.agents")}
                </h3>
                <span className="text-xs text-muted-foreground tabular-nums">
                  {t("mcp.agentCount", {
                    count: agentCountByServer.get(selected.id) ?? 0,
                  })}
                </span>
              </div>
              {activeAgents.length === 0 ? (
                <p className="text-xs text-muted-foreground">
                  {t("mcp.detail.noAgents")}
                </p>
              ) : (
                <div className="panel-surface divide-y divide-border overflow-hidden rounded-lg">
                  {activeAgents.map((agent) => {
                    const checked = (agent.profile.mcpServers ?? []).includes(
                      selected.id,
                    );
                    const runtime = providerById.get(agent.profile.provider);
                    const mcpSupported = !runtime || runtime.capabilities.mcp;
                    const rowPending =
                      toggleAgentMutation.isPending &&
                      toggleAgentMutation.variables?.agent.id === agent.id;
                    return (
                      <div
                        key={agent.id}
                        className="flex items-center justify-between gap-3 px-4 py-2.5"
                      >
                        <div className="flex min-w-0 flex-1 items-center gap-2.5">
                          <AgentAvatar agent={agent} />
                          <div className="min-w-0 flex-1">
                            <div className="truncate text-[13px] font-medium">
                              {agent.name}
                            </div>
                            <div className="truncate text-xs text-muted-foreground">
                              {runtime?.name ?? agent.profile.provider}
                              {!mcpSupported &&
                                ` · ${t("mcp.runtimeUnsupported")}`}
                            </div>
                          </div>
                        </div>
                        <Switch
                          size="sm"
                          aria-label={t("mcp.toggleAgent", {
                            agent: agent.name,
                            server: selected.name,
                          })}
                          checked={checked}
                          disabled={rowPending || !mcpSupported}
                          onCheckedChange={(enabled) =>
                            toggleAgentMutation.mutate({
                              agent,
                              serverId: selected.id,
                              enabled,
                            })
                          }
                        />
                      </div>
                    );
                  })}
                </div>
              )}
              <p className="text-xs text-muted-foreground">
                {t("mcp.detail.nextTurnHint")}
              </p>
            </section>
          </div>
        </article>

        <McpServerDialog
          open={dialogOpen}
          onOpenChange={setDialogOpen}
          editing={editing}
          existingIds={existingIds}
        />

        <DeleteMcpDialog
          server={deleting}
          agentCount={deleting ? (agentCountByServer.get(deleting.id) ?? 0) : 0}
          pending={deleteMutation.isPending}
          onOpenChange={(open) => !open && setDeleting(null)}
          onConfirm={() => deleting && deleteMutation.mutate(deleting.id)}
        />
      </>
    );
  }

  return (
    <>
      <section className="plugins-library" aria-labelledby="mcp-servers-title">
        <div className="plugins-detail-topline mb-2">
          <Button
            variant="ghost"
            size="sm"
            className="plugins-back"
            onClick={onBack}
          >
            <ArrowLeft data-icon="inline-start" />
            {t("plugins.back")}
          </Button>
        </div>

        <header className="plugins-library-heading">
          <div className="min-w-0 flex-1">
            <div className="flex min-w-0 flex-wrap items-baseline gap-x-3 gap-y-1">
              <h2 id="mcp-servers-title">{t("mcp.title")}</h2>
              <div className="plugins-results tabular-nums" role="status">
                {t("mcp.count", { count: filteredServers.length })}
              </div>
            </div>
            <p className="plugins-library-subtitle">{t("mcp.subtitle")}</p>
          </div>

          <div className="plugins-overview-actions">
            <ToggleGroup
              type="single"
              size="sm"
              spacing={0}
              className="catalog-segments"
              aria-label={t("plugins.filterStatus")}
              value={statusFilter}
              onValueChange={(value) => {
                if (value === "all" || value === "enabled" || value === "off") {
                  setStatusFilter(value);
                }
              }}
            >
              <ToggleGroupItem value="all">
                {t("plugins.filter.all")}
              </ToggleGroupItem>
              <ToggleGroupItem value="enabled">
                {t("plugins.filter.enabled")}
              </ToggleGroupItem>
              <ToggleGroupItem value="off">
                {t("plugins.filter.off")}
              </ToggleGroupItem>
            </ToggleGroup>
            <Button size="sm" onClick={openAddDialog}>
              <Plus data-icon="inline-start" />
              {t("mcp.add")}
            </Button>
          </div>
        </header>

        <div className="panel-surface mb-5 flex flex-wrap items-center justify-between gap-3 rounded-lg px-4 py-3">
          <div className="flex min-w-0 flex-1 items-start gap-3">
            <span className="mt-0.5 flex size-8 shrink-0 items-center justify-center rounded-md border border-border/70 bg-muted/40 text-foreground">
              <Compass className="size-4" />
            </span>
            <div className="min-w-0 flex-1">
              <div className="flex flex-wrap items-center gap-1.5">
                <span className="text-[13px] font-semibold">
                  {t("browserUse.title")}
                </span>
                <Badge variant="secondary" className="text-[10px]">
                  {t("browserUse.builtinBadge")}
                </Badge>
                {browserStatus && !browserStatus.available ? (
                  <Badge
                    variant="outline"
                    className="text-[10px] text-muted-foreground"
                  >
                    {t("browserUse.chromeMissing")}
                  </Badge>
                ) : browserStatus?.running ? (
                  <Badge variant="outline" className="gap-1 text-[10px] tabular-nums">
                    <span
                      className={`size-1.5 rounded-full ${
                        browserStatus.owner === "human"
                          ? "bg-amber-500"
                          : "bg-emerald-500"
                      }`}
                    />
                    {browserStatus.owner === "human"
                      ? t("browserUse.ownerHuman")
                      : t("browserUse.runningTabs", {
                          count: browserStatus.tabs.length,
                        })}
                  </Badge>
                ) : browserStatus?.enabled ? (
                  <Badge
                    variant="outline"
                    className="text-[10px] text-muted-foreground"
                  >
                    {t("browserUse.standby")}
                  </Badge>
                ) : null}
                {browserAgentCount > 0 && (
                  <span className="text-xs text-muted-foreground tabular-nums">
                    {t("mcp.agentCount", { count: browserAgentCount })}
                  </span>
                )}
              </div>
              <p className="mt-0.5 text-xs text-muted-foreground">
                {t("browserUse.cardDesc")}
              </p>
            </div>
          </div>
          <div className="flex shrink-0 items-center gap-2">
            {browserStatus?.enabled && browserStatus.available && (
              <Button
                type="button"
                size="sm"
                variant="outline"
                onClick={() => setBrowserViewOpen(true)}
              >
                <Eye data-icon="inline-start" />
                {t("browserUse.openLiveView")}
              </Button>
            )}
            {browserStatus?.running && (
              <Button
                type="button"
                size="icon-sm"
                variant="ghost"
                title={t("browserUse.stop")}
                aria-label={t("browserUse.stop")}
                disabled={stopBrowserMutation.isPending}
                onClick={() => stopBrowserMutation.mutate()}
              >
                <Square className="size-3.5" />
              </Button>
            )}
            <Switch
              aria-label={t("browserUse.toggleHost")}
              checked={browserStatus?.enabled === true}
              disabled={
                peer ||
                browserUseQuery.isPending ||
                toggleBrowserMutation.isPending ||
                browserStatus?.available === false
              }
              onCheckedChange={(enabled) =>
                toggleBrowserMutation.mutate(enabled)
              }
            />
          </div>
        </div>

        {servers.length > 0 && (
          <div className="mb-4 max-w-xs">
            <InputGroup className="h-8">
              <InputGroupAddon>
                <Search />
              </InputGroupAddon>
              <InputGroupInput
                type="search"
                value={search}
                placeholder={t("mcp.searchPlaceholder")}
                onChange={(e) => setSearch(e.target.value)}
              />
              {search && (
                <InputGroupAddon align="inline-end">
                  <InputGroupButton
                    size="icon-xs"
                    aria-label={t("plugins.clearSearch")}
                    onClick={() => setSearch("")}
                  >
                    <X />
                  </InputGroupButton>
                </InputGroupAddon>
              )}
            </InputGroup>
          </div>
        )}

        {serversQuery.error && (
          <ErrorNotice
            error={serversQuery.error}
            retry={() => void serversQuery.refetch()}
          />
        )}

        {serversQuery.isPending ? (
          <Loading />
        ) : filteredServers.length === 0 ? (
          <Empty className="py-14">
            <EmptyHeader>
              <EmptyMedia variant="icon">
                <Plug />
              </EmptyMedia>
              <EmptyTitle>
                {t(
                  servers.length === 0
                    ? "mcp.emptyTitle"
                    : "mcp.emptyFilteredTitle",
                )}
              </EmptyTitle>
              <EmptyDescription>
                {t(
                  servers.length === 0
                    ? "mcp.emptyDesc"
                    : "mcp.emptyFilteredDesc",
                )}
              </EmptyDescription>
            </EmptyHeader>
            {servers.length === 0 ? (
              <Button size="sm" onClick={openAddDialog}>
                <Plus data-icon="inline-start" />
                {t("mcp.addFirst")}
              </Button>
            ) : (
              <Button
                size="sm"
                variant="outline"
                onClick={() => {
                  setSearch("");
                  setStatusFilter("all");
                }}
              >
                {t("plugins.resetFilters")}
              </Button>
            )}
          </Empty>
        ) : (
          <div className="panel-surface divide-y divide-border overflow-hidden rounded-lg">
            {filteredServers.map((srv) => {
              const count = agentCountByServer.get(srv.id) ?? 0;
              const secretCount =
                (srv.secretEnvKeys?.length ?? 0) +
                (srv.secretHeaderKeys?.length ?? 0);
              const isProbing = probingIds.has(srv.id);
              const tone = !srv.enabled
                ? "muted"
                : srv.probe?.ok
                  ? "positive"
                  : srv.probe && !srv.probe.ok
                    ? "error"
                    : "muted";

              return (
                <div
                  key={srv.id}
                  className="flex flex-wrap items-center justify-between gap-3 px-4 py-3 transition-colors hover:bg-[var(--control-hover)]"
                >
                  <button
                    type="button"
                    className="flex min-w-0 flex-1 items-start gap-3 text-start"
                    onClick={() => setSelectedId(srv.id)}
                  >
                    <span className="mt-0.5 flex size-8 shrink-0 items-center justify-center rounded-md border border-border bg-background text-muted-foreground">
                      {srv.transport === "http" ? (
                        <Globe className="size-4" />
                      ) : (
                        <Terminal className="size-4" />
                      )}
                    </span>
                    <div className="min-w-0 flex-1">
                      <div className="flex flex-wrap items-center gap-1.5">
                        <span
                          className="plugins-status-dot"
                          data-tone={tone}
                          aria-hidden="true"
                        />
                        <span className="text-sm font-medium">{srv.name}</span>
                        <Badge variant="outline" className="font-mono text-[10px]">
                          {srv.id}
                        </Badge>
                        <Badge variant="secondary" className="text-[10px]">
                          {srv.transport === "http" ? "HTTP" : "Stdio"}
                        </Badge>
                        {secretCount > 0 && (
                          <Badge
                            variant="outline"
                            className="gap-1 text-[10px] text-muted-foreground"
                          >
                            <KeyRound className="size-2.5" />
                            {secretCount}
                          </Badge>
                        )}
                      </div>
                      <p className="mt-0.5 truncate font-mono text-xs text-muted-foreground">
                        {mcpEndpointSummary(srv)}
                      </p>
                      <div className="mt-1 flex flex-wrap items-center gap-x-3 gap-y-0.5 text-[11px] text-muted-foreground tabular-nums">
                        <span>{t("mcp.agentCount", { count })}</span>
                        {srv.probe?.ok && (
                          <span>
                            {t("mcp.toolCountTokens", {
                              count: srv.probe.toolCount,
                              tokens: formatTokenCount(srv.probe.estimatedTokens),
                            })}
                          </span>
                        )}
                        {srv.probe && !srv.probe.ok && (
                          <span className="truncate text-destructive">
                            {t("mcp.probeErrorBadge")}
                          </span>
                        )}
                      </div>
                    </div>
                  </button>

                  <div className="flex shrink-0 items-center gap-1.5">
                    <Button
                      size="icon-xs"
                      variant="ghost"
                      disabled={isProbing}
                      aria-label={t("mcp.probe")}
                      title={t("mcp.probe")}
                      onClick={() => probeMutation.mutate(srv.id)}
                    >
                      <RefreshCw
                        className={isProbing ? "animate-spin" : undefined}
                      />
                    </Button>
                    <Switch
                      size="sm"
                      aria-label={t("mcp.toggleServer", { name: srv.name })}
                      checked={srv.enabled}
                      disabled={toggleMutation.isPending}
                      onCheckedChange={(enabled) =>
                        toggleMutation.mutate({ id: srv.id, enabled })
                      }
                    />
                    <Button
                      size="icon-xs"
                      variant="ghost"
                      aria-label={t("mcp.openDetail", { name: srv.name })}
                      onClick={() => setSelectedId(srv.id)}
                    >
                      <ChevronRight />
                    </Button>
                  </div>
                </div>
              );
            })}
          </div>
        )}
      </section>

      <McpServerDialog
        open={dialogOpen}
        onOpenChange={setDialogOpen}
        editing={editing}
        existingIds={existingIds}
        onSaved={(saved) => setSelectedId(saved.id)}
      />

      <DeleteMcpDialog
        server={deleting}
        agentCount={deleting ? (agentCountByServer.get(deleting.id) ?? 0) : 0}
        pending={deleteMutation.isPending}
        onOpenChange={(open) => !open && setDeleting(null)}
        onConfirm={() => deleting && deleteMutation.mutate(deleting.id)}
      />

      <Dialog open={browserViewOpen} onOpenChange={setBrowserViewOpen}>
        <DialogContent className="flex h-[82vh] max-w-6xl flex-col gap-0 overflow-hidden p-0">
          <DialogHeader className="sr-only">
            <DialogTitle>{t("browserUse.title")}</DialogTitle>
            <DialogDescription>{t("browserUse.cardDesc")}</DialogDescription>
          </DialogHeader>
          <div className="min-h-0 flex-1">
            <HostedBrowserPanel visible={browserViewOpen} />
          </div>
        </DialogContent>
      </Dialog>
    </>
  );
}

function DeleteMcpDialog({
  server,
  agentCount,
  pending,
  onOpenChange,
  onConfirm,
}: {
  server: MCPServer | null;
  agentCount: number;
  pending: boolean;
  onOpenChange: (open: boolean) => void;
  onConfirm: () => void;
}) {
  const { t } = useTranslation();
  return (
    <Dialog open={!!server} onOpenChange={(open) => !pending && onOpenChange(open)}>
      <DialogContent className="max-w-md">
        <DialogHeader>
          <DialogTitle>
            {t("mcp.delete.title", { name: server?.name ?? "" })}
          </DialogTitle>
          <DialogDescription>
            {agentCount > 0
              ? t("mcp.delete.descWithAgents", { count: agentCount })
              : t("mcp.delete.desc")}
          </DialogDescription>
        </DialogHeader>
        <DialogFooter>
          <DialogClose asChild>
            <Button variant="ghost" disabled={pending}>
              {t("common.cancel")}
            </Button>
          </DialogClose>
          <Button variant="destructive" disabled={pending} onClick={onConfirm}>
            {t("common.delete")}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
