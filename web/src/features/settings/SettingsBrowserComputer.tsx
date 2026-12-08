import { useEffect, useMemo, useRef, useState } from "react";
import { useMutation, useQuery } from "@tanstack/react-query";
import type { TFunction } from "i18next";
import { useTranslation } from "react-i18next";
import {
  AlertCircle,
  ArrowUpRight,
  Camera,
  Check,
  ChevronDown,
  ChevronRight,
  Compass,
  Copy,
  Download,
  ExternalLink,
  Eye,
  Hand,
  Lock,
  Monitor,
  RefreshCw,
  Square,
  Wrench,
} from "lucide-react";
import { toast } from "sonner";
import { api, getPeerNode, isPeerMode, queryClient } from "@/api/client";
import type {
  Agent,
  AutomationEnvironment,
  BrowserUseStatus,
  CuaDriverSetup,
  MCPServer,
  Overview,
  ProviderInfo,
} from "@/api/types.gen";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import {
  Collapsible,
  CollapsibleContent,
  CollapsibleTrigger,
} from "@/components/ui/collapsible";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import { Switch } from "@/components/ui/switch";
import { ToggleGroup, ToggleGroupItem } from "@/components/ui/toggle-group";
import { AgentAvatar } from "@/features/agents/AgentAvatar";
import HostedBrowserPanel from "@/features/browser/HostedBrowserPanel";
import {
  browserUseQueryOptions,
  saveBrowserUseSettings,
  setBrowserUseEnabled,
  stopBrowserUse,
} from "@/features/browser/browserUseQuery";
import {
  CHROME_DEVTOOLS_MCP_ID,
  CHROME_DEVTOOLS_MCP_INPUT,
  CHROME_REMOTE_DEBUGGING_URL,
  CUA_DRIVER_MCP_ID,
  CUA_DRIVER_MCP_INPUT,
  CUA_DRIVER_RELEASES_URL,
  CUA_SPACES_DOWNLOAD_URL,
  cuaInstallDestinationSummary,
  cuaManualInstallCommand,
  formatTokenCount,
} from "@/features/plugins/mcpPresets";
import {
  automationEnvironmentQuery,
  createMcpServer,
  cuaDriverSetupQuery,
  isCuaSetupBusy,
  mcpServersQuery,
  openMacPrivacySettings,
  probeMcpServer,
  runCuaDriverSetup,
  setMcpServerAgentScope,
  setMcpServerEnabled,
} from "@/features/plugins/mcpQuery";
import { cn } from "@/lib/utils";

export type CapabilityTone = "muted" | "positive" | "attention" | "error";
export type BrowserControlMode = "shared" | "chrome-devtools";

export const browserComputerSearchFields = [
  "browserComputerDescription",
  "browserComputerBrowser",
  "browserComputerChrome",
  "browserComputerDesktop",
  "browserComputerPermissions",
] as const;

export function browserCapabilityStatus(
  browserStatus: BrowserUseStatus | undefined,
  chromeDevtools: MCPServer | undefined,
  env: AutomationEnvironment | undefined,
  t: TFunction,
): {
  enabled: boolean;
  mode: BrowserControlMode;
  tone: CapabilityTone;
  label: string;
} {
  const sharedOn = browserStatus?.enabled === true;
  const devtoolsOn = chromeDevtools?.enabled === true;
  const mode: BrowserControlMode =
    !sharedOn && devtoolsOn ? "chrome-devtools" : "shared";

  if (!sharedOn && !devtoolsOn) {
    return { enabled: false, mode, tone: "muted", label: t("automation.status.off") };
  }
  if (mode === "shared") {
    if (browserStatus && !browserStatus.available) {
      return {
        enabled: true,
        mode,
        tone: "error",
        label: t("browserUse.chromeMissing"),
      };
    }
    if (browserStatus?.running) {
      return browserStatus.owner === "human"
        ? {
            enabled: true,
            mode,
            tone: "attention",
            label: t("browserUse.ownerHuman"),
          }
        : {
            enabled: true,
            mode,
            tone: "positive",
            label: t("browserUse.runningTabs", {
              count: browserStatus.tabs.length,
            }),
          };
    }
    return {
      enabled: true,
      mode,
      tone: "positive",
      label: t("browserUse.standby"),
    };
  }
  if (env && !env.npxAvailable) {
    return {
      enabled: true,
      mode,
      tone: "attention",
      label: t("automation.browser.npxMissing"),
    };
  }
  if (chromeDevtools?.probe?.ok) {
    return {
      enabled: true,
      mode,
      tone: "positive",
      label: t("automation.browser.chromeConnected"),
    };
  }
  if (chromeDevtools?.probe && !chromeDevtools.probe.ok) {
    return {
      enabled: true,
      mode,
      tone: "attention",
      label: t("automation.status.needsCheck"),
    };
  }
  return {
    enabled: true,
    mode,
    tone: "attention",
    label: t("automation.browser.pendingVerify"),
  };
}

export function computerCapabilityStatus(
  cuaServer: MCPServer | undefined,
  env: AutomationEnvironment | undefined,
  t: TFunction,
): {
  enabled: boolean;
  tone: CapabilityTone;
  label: string;
  doneSteps: number;
  totalSteps: number;
} {
  const enabled = cuaServer?.enabled === true;
  const isMac = env?.os === "darwin";
  const driverReady = env?.cuaDriverAvailable === true;
  const probeOk = cuaServer?.probe?.ok === true;
  const totalSteps = isMac ? 2 : 1;
  const doneSteps = (driverReady ? 1 : 0) + (isMac && probeOk ? 1 : 0);

  if (!enabled) {
    return {
      enabled: false,
      tone: "muted",
      label: t("automation.status.off"),
      doneSteps: 0,
      totalSteps,
    };
  }
  if (env && !driverReady) {
    return {
      enabled: true,
      tone: "attention",
      label: t("automation.computer.driverMissing"),
      doneSteps,
      totalSteps,
    };
  }
  if (probeOk) {
    return {
      enabled: true,
      tone: "positive",
      label: t("automation.status.ready"),
      doneSteps: totalSteps,
      totalSteps,
    };
  }
  if (cuaServer?.probe && !cuaServer.probe.ok) {
    return {
      enabled: true,
      tone: "attention",
      label: t("automation.status.needsCheck"),
      doneSteps,
      totalSteps,
    };
  }
  return {
    enabled: true,
    tone: "attention",
    label: t("automation.computer.pendingProbe"),
    doneSteps,
    totalSteps,
  };
}

export function browserComputerNeedsAttention(
  browserStatus: BrowserUseStatus | undefined,
  servers: readonly MCPServer[] | undefined,
  env: AutomationEnvironment | undefined,
): boolean {
  const chromeDevtools = servers?.find((s) => s.id === CHROME_DEVTOOLS_MCP_ID);
  const cua = servers?.find((s) => s.id === CUA_DRIVER_MCP_ID);
  if (browserStatus?.enabled && !browserStatus.available) return true;
  if (chromeDevtools?.enabled) {
    if (env && !env.npxAvailable) return true;
    if (!chromeDevtools.probe?.ok) return true;
  }
  if (cua?.enabled) {
    if (env && !env.cuaDriverAvailable) return true;
    if (!cua.probe?.ok) return true;
  }
  return false;
}

function dotClass(tone: CapabilityTone): string {
  switch (tone) {
    case "positive":
      return "bg-[var(--status-positive)]";
    case "attention":
      return "bg-[var(--status-attention)]";
    case "error":
      return "bg-destructive";
    default:
      return "bg-muted-foreground/50";
  }
}

function pillClass(tone: CapabilityTone): string {
  switch (tone) {
    case "positive":
      return "border-transparent bg-[color-mix(in_srgb,var(--status-positive)_12%,transparent)] text-[var(--status-positive)]";
    case "attention":
      return "border-transparent bg-[color-mix(in_srgb,var(--status-attention)_14%,transparent)] text-[var(--status-attention)]";
    case "error":
      return "border-transparent bg-[color-mix(in_srgb,var(--destructive)_12%,transparent)] text-destructive";
    default:
      return "border-border bg-muted/60 text-muted-foreground";
  }
}

function StatusPill({ tone, label }: { tone: CapabilityTone; label: string }) {
  return (
    <span
      className={cn(
        "inline-flex h-5 items-center gap-1.5 rounded-full border px-2 text-[11px] font-medium tabular-nums",
        pillClass(tone),
      )}
    >
      <span className={cn("size-1.5 shrink-0 rounded-full", dotClass(tone))} />
      <span>{label}</span>
    </span>
  );
}

function updateServerInCache(updated: MCPServer) {
  queryClient.setQueryData<MCPServer[]>(mcpServersQuery.queryKey, (prev) => {
    if (!prev) return [updated];
    return prev.some((item) => item.id === updated.id)
      ? prev.map((item) => (item.id === updated.id ? updated : item))
      : [...prev, updated];
  });
}

function updateAgentInOverviewCache(saved: Agent) {
  queryClient.setQueryData<Overview>(
    ["overview"],
    (data) =>
      data && {
        ...data,
        agents: data.agents.map((item) => (item.id === saved.id ? saved : item)),
      },
  );
}

export function SettingsBrowserComputer({
  visible,
  deviceName,
  headingId,
  agents,
  providers,
  onOpenProviders,
  onOpenMcpServers,
}: {
  visible: boolean;
  deviceName?: string;
  headingId?: string;
  agents: Agent[];
  providers: ProviderInfo[];
  onOpenProviders: (pluginId?: string) => void;
  onOpenMcpServers: (serverId?: string) => void;
}) {
  const { t } = useTranslation();
  const peer = isPeerMode();
  const peerNode = getPeerNode();
  const canEditHost = !peer;
  const canEditAgents = !peer || peerNode?.node.accessLevel === "admin";

  const browserQuery = useQuery({
    ...browserUseQueryOptions(),
    enabled: visible,
  });
  const serversQuery = useQuery({
    ...mcpServersQuery,
    enabled: visible,
  });
  const envQuery = useQuery({
    ...automationEnvironmentQuery(visible),
  });
  const cuaSetupQuery = useQuery({
    ...cuaDriverSetupQuery(visible && canEditHost),
  });

  const browserStatus = browserQuery.data;
  const servers = serversQuery.data ?? [];
  const env = envQuery.data;
  const cuaSetup = cuaSetupQuery.data;
  const cuaSetupPhase = cuaSetup?.phase ?? "idle";
  const cuaInstallBusy = isCuaSetupBusy(cuaSetupPhase);

  const chromeDevtools = useMemo(
    () => servers.find((item) => item.id === CHROME_DEVTOOLS_MCP_ID),
    [servers],
  );
  const cuaServer = useMemo(
    () => servers.find((item) => item.id === CUA_DRIVER_MCP_ID),
    [servers],
  );
  const activeAgents = useMemo(
    () => agents.filter((item) => !item.archived),
    [agents],
  );
  const providerById = useMemo(
    () => new Map(providers.map((item) => [item.id, item])),
    [providers],
  );
  const claudeNativeChromeProviders = useMemo(
    () =>
      providers.filter(
        (item) => item.enabled && item.type === "claude" && item.chrome === true,
      ),
    [providers],
  );

  const [browserModeDraft, setBrowserModeDraft] =
    useState<BrowserControlMode | null>(null);
  const [browserGuideOpen, setBrowserGuideOpen] = useState(false);
  const [cuaGuideOpen, setCuaGuideOpen] = useState(false);
  const [browserAgentsOpen, setBrowserAgentsOpen] = useState(false);
  const [cuaAgentsOpen, setCuaAgentsOpen] = useState(false);
  const [browserViewOpen, setBrowserViewOpen] = useState(false);
  const [cuaInstallConfirmOpen, setCuaInstallConfirmOpen] = useState(false);
  const [cuaManualOpen, setCuaManualOpen] = useState<boolean | null>(null);
  const [cuaLogOpen, setCuaLogOpen] = useState<boolean | null>(null);
  const [openingPrivacy, setOpeningPrivacy] = useState<
    "accessibility" | "screenRecording" | null
  >(null);
  const pendingFocusRecheckRef = useRef(false);
  const prevCuaSetupPhaseRef = useRef<CuaDriverSetup["phase"] | undefined>(
    undefined,
  );
  const syncedCuaInstalledRef = useRef(false);

  const sharedOn = browserStatus?.enabled === true;
  const devtoolsOn = chromeDevtools?.enabled === true;
  const effectiveBrowserMode: BrowserControlMode =
    browserModeDraft ?? (!sharedOn && devtoolsOn ? "chrome-devtools" : "shared");
  const browserSwitchOn = sharedOn || devtoolsOn || browserGuideOpen;
  const cuaSwitchOn =
    cuaServer?.enabled === true || cuaGuideOpen || cuaInstallBusy;

  const bSummary = browserCapabilityStatus(
    browserStatus,
    chromeDevtools,
    env,
    t,
  );
  const cSummary = computerCapabilityStatus(cuaServer, env, t);
  const effectiveBrowserSummary =
    !bSummary.enabled && browserGuideOpen
      ? {
          tone: "attention" as const,
          label:
            effectiveBrowserMode === "chrome-devtools"
              ? t("automation.browser.pendingVerify")
              : t("browserUse.chromeMissing"),
        }
      : bSummary;
  const effectiveComputerSummary = cuaInstallBusy
    ? {
        tone: "attention" as const,
        label: t("automation.computer.installingShort"),
      }
    : !cSummary.enabled && cuaGuideOpen
      ? {
          tone: "attention" as const,
          label:
            env && !env.cuaDriverAvailable
              ? t("automation.computer.driverMissing")
              : t("automation.computer.pendingProbe"),
        }
      : cSummary;

  const sharedAgentCount = useMemo(
    () => activeAgents.filter((a) => a.profile.browserUse === true).length,
    [activeAgents],
  );
  const devtoolsAgentCount = useMemo(
    () =>
      activeAgents.filter((a) =>
        (a.profile.mcpServers ?? []).includes(CHROME_DEVTOOLS_MCP_ID),
      ).length,
    [activeAgents],
  );
  const cuaAgentCount = useMemo(
    () =>
      activeAgents.filter((a) =>
        (a.profile.mcpServers ?? []).includes(CUA_DRIVER_MCP_ID),
      ).length,
    [activeAgents],
  );

  const toggleBrowserMutation = useMutation({
    mutationFn: async (nextEnabled: boolean) => {
      if (!nextEnabled) {
        setBrowserGuideOpen(false);
        if (browserStatus?.enabled) {
          const next = await setBrowserUseEnabled(false);
          queryClient.setQueryData(browserUseQueryOptions().queryKey, next);
        }
        if (chromeDevtools?.enabled) {
          const updated = await setMcpServerEnabled(
            CHROME_DEVTOOLS_MCP_ID,
            false,
          );
          updateServerInCache(updated);
        }
        return;
      }
      if (effectiveBrowserMode === "shared") {
        if (chromeDevtools?.enabled) {
          const paused = await setMcpServerEnabled(
            CHROME_DEVTOOLS_MCP_ID,
            false,
          );
          updateServerInCache(paused);
        }
        if (browserStatus?.available === false) {
          setBrowserGuideOpen(true);
          return;
        }
        const next = await setBrowserUseEnabled(true);
        queryClient.setQueryData(browserUseQueryOptions().queryKey, next);
        setBrowserGuideOpen(false);
        if (next.agentScope === "selected" && sharedAgentCount === 0) {
          setBrowserAgentsOpen(true);
        }
      } else {
        if (browserStatus?.enabled) {
          const next = await setBrowserUseEnabled(false);
          queryClient.setQueryData(browserUseQueryOptions().queryKey, next);
        }
        if (chromeDevtools) {
          if (!chromeDevtools.enabled) {
            const updated = await setMcpServerEnabled(
              CHROME_DEVTOOLS_MCP_ID,
              true,
            );
            updateServerInCache(updated);
          }
          setBrowserGuideOpen(false);
        } else {
          setBrowserGuideOpen(true);
        }
      }
    },
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: ["browser-use"] });
      void queryClient.invalidateQueries({ queryKey: mcpServersQuery.queryKey });
    },
    onError: (err) => {
      toast.error(err instanceof Error ? err.message : t("common.error"));
    },
  });

  const switchBrowserModeMutation = useMutation({
    mutationFn: async (nextMode: BrowserControlMode) => {
      setBrowserModeDraft(nextMode);
      if (nextMode === "shared") {
        if (chromeDevtools?.enabled) {
          const paused = await setMcpServerEnabled(
            CHROME_DEVTOOLS_MCP_ID,
            false,
          );
          updateServerInCache(paused);
        }
        if (browserStatus?.available !== false) {
          const next = await setBrowserUseEnabled(true);
          queryClient.setQueryData(browserUseQueryOptions().queryKey, next);
          setBrowserGuideOpen(false);
        } else {
          setBrowserGuideOpen(true);
        }
      } else {
        if (browserStatus?.enabled) {
          const next = await setBrowserUseEnabled(false);
          queryClient.setQueryData(browserUseQueryOptions().queryKey, next);
        }
        if (chromeDevtools) {
          const updated = await setMcpServerEnabled(
            CHROME_DEVTOOLS_MCP_ID,
            true,
          );
          updateServerInCache(updated);
          setBrowserGuideOpen(false);
        } else {
          setBrowserGuideOpen(true);
        }
      }
    },
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: ["browser-use"] });
      void queryClient.invalidateQueries({ queryKey: mcpServersQuery.queryKey });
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
      toast.success(t("automation.browser.stoppedToast"));
    },
    onError: (err) => {
      toast.error(err instanceof Error ? err.message : t("common.error"));
    },
  });

  const connectDevtoolsMutation = useMutation({
    mutationFn: async () => {
      let target = chromeDevtools;
      if (!target) {
        target = await createMcpServer({
          ...CHROME_DEVTOOLS_MCP_INPUT,
          description: t("automation.browser.chromeDevtoolsDesc"),
        });
        updateServerInCache(target);
      } else if (!target.enabled) {
        target = await setMcpServerEnabled(CHROME_DEVTOOLS_MCP_ID, true);
        updateServerInCache(target);
      }
      if (browserStatus?.enabled) {
        const next = await setBrowserUseEnabled(false);
        queryClient.setQueryData(browserUseQueryOptions().queryKey, next);
      }
      setBrowserGuideOpen(false);
      const probed = await probeMcpServer(CHROME_DEVTOOLS_MCP_ID);
      updateServerInCache(probed);
      return probed;
    },
    onSuccess: (probed) => {
      void queryClient.invalidateQueries({ queryKey: mcpServersQuery.queryKey });
      if (probed.probe?.ok) {
        toast.success(
          t("mcp.toast.probeOk", {
            name: probed.name,
            count: probed.probe.toolCount,
          }),
        );
        if (probed.agentScope !== "all" && devtoolsAgentCount === 0) {
          setBrowserAgentsOpen(true);
        }
      } else if (probed.probe?.error) {
        toast.error(probed.probe.error);
      }
    },
    onError: (err) => {
      toast.error(err instanceof Error ? err.message : t("common.error"));
    },
  });

  const toggleComputerMutation = useMutation({
    mutationFn: async (nextEnabled: boolean) => {
      if (!nextEnabled) {
        setCuaGuideOpen(false);
        if (cuaServer?.enabled) {
          const updated = await setMcpServerEnabled(CUA_DRIVER_MCP_ID, false);
          updateServerInCache(updated);
        }
        return;
      }
      setCuaGuideOpen(true);
      if (cuaServer) {
        if (!cuaServer.enabled) {
          const updated = await setMcpServerEnabled(CUA_DRIVER_MCP_ID, true);
          updateServerInCache(updated);
        }
      } else if (env?.cuaDriverAvailable) {
        const created = await createMcpServer({
          ...CUA_DRIVER_MCP_INPUT,
          description: t("automation.computer.cuaDriverDesc"),
        });
        updateServerInCache(created);
      }
    },
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: mcpServersQuery.queryKey });
    },
    onError: (err) => {
      toast.error(err instanceof Error ? err.message : t("common.error"));
    },
  });

  const probeCuaMutation = useMutation({
    mutationFn: async () => {
      const latestEnv = (await envQuery.refetch()).data ?? env;
      if (latestEnv && !latestEnv.cuaDriverAvailable) {
        return null;
      }
      let target = cuaServer;
      if (!target) {
        target = await createMcpServer({
          ...CUA_DRIVER_MCP_INPUT,
          description: t("automation.computer.cuaDriverDesc"),
        });
        updateServerInCache(target);
      } else if (!target.enabled) {
        target = await setMcpServerEnabled(CUA_DRIVER_MCP_ID, true);
        updateServerInCache(target);
      }
      const probed = await probeMcpServer(CUA_DRIVER_MCP_ID);
      updateServerInCache(probed);
      return probed;
    },
    onSuccess: (probed) => {
      void queryClient.invalidateQueries({ queryKey: mcpServersQuery.queryKey });
      if (!probed) {
        toast.info(t("automation.computer.driverStillMissing"));
        return;
      }
      if (probed.probe?.ok) {
        toast.success(
          t("mcp.toast.probeOk", {
            name: probed.name,
            count: probed.probe.toolCount,
          }),
        );
        if (probed.agentScope !== "all" && cuaAgentCount === 0) {
          setCuaAgentsOpen(true);
        }
      } else if (probed.probe?.error) {
        toast.error(probed.probe.error);
      }
    },
    onError: (err) => {
      toast.error(err instanceof Error ? err.message : t("common.error"));
    },
  });

  const cuaSetupMutation = useMutation({
    mutationFn: (action: "install" | "cancel") => runCuaDriverSetup(action),
    onSuccess: (next, action) => {
      queryClient.setQueryData(cuaDriverSetupQuery().queryKey, next);
      if (action === "install") {
        setCuaGuideOpen(true);
        setCuaInstallConfirmOpen(false);
        setCuaLogOpen(null);
      }
    },
    onError: (err) => {
      toast.error(err instanceof Error ? err.message : t("common.error"));
    },
  });

  // Refresh environment & MCP server state once a host Cua Driver install ends.
  const cuaSetupVersion = cuaSetup?.version;
  const refetchEnvForInstall = envQuery.refetch;
  const refetchServersForInstall = serversQuery.refetch;
  useEffect(() => {
    const prev = prevCuaSetupPhaseRef.current;
    prevCuaSetupPhaseRef.current = cuaSetupPhase;
    if (!canEditHost) return;
    if (cuaSetupPhase === "installed") {
      if (isCuaSetupBusy(prev)) {
        syncedCuaInstalledRef.current = true;
        toast.success(
          t("automation.computer.installSuccessToast", {
            version: cuaSetupVersion ? ` (v${cuaSetupVersion})` : "",
          }),
        );
        void Promise.all([
          refetchEnvForInstall(),
          refetchServersForInstall(),
        ]).then(([, serversRes]) => {
          const updatedCua = serversRes.data?.find(
            (item) => item.id === CUA_DRIVER_MCP_ID,
          );
          if (
            updatedCua?.probe?.ok &&
            updatedCua.agentScope !== "all" &&
            cuaAgentCount === 0
          ) {
            setCuaAgentsOpen(true);
          }
        });
      } else if (
        !syncedCuaInstalledRef.current &&
        env &&
        !env.cuaDriverAvailable
      ) {
        syncedCuaInstalledRef.current = true;
        void refetchEnvForInstall();
        void refetchServersForInstall();
      }
    } else {
      syncedCuaInstalledRef.current = false;
      if (cuaSetupPhase === "cancelled" && isCuaSetupBusy(prev)) {
        toast.info(t("automation.computer.installCancelledToast"));
      }
    }
  }, [
    canEditHost,
    cuaAgentCount,
    cuaSetupPhase,
    cuaSetupVersion,
    env,
    refetchEnvForInstall,
    refetchServersForInstall,
    t,
  ]);

  const setBrowserScopeMutation = useMutation({
    mutationFn: async (nextScope: "all" | "selected") => {
      if (effectiveBrowserMode === "shared") {
        const next = await saveBrowserUseSettings({
          enabled: browserStatus?.enabled ?? true,
          agentScope: nextScope,
        });
        queryClient.setQueryData(browserUseQueryOptions().queryKey, next);
        return nextScope;
      }
      const updated = await setMcpServerAgentScope(
        CHROME_DEVTOOLS_MCP_ID,
        nextScope,
      );
      updateServerInCache(updated);
      return nextScope;
    },
    onSuccess: (nextScope) => {
      if (nextScope === "selected") {
        setBrowserAgentsOpen(true);
      }
      void queryClient.invalidateQueries({ queryKey: ["browser-use"] });
      void queryClient.invalidateQueries({ queryKey: mcpServersQuery.queryKey });
    },
    onError: (err) => {
      toast.error(err instanceof Error ? err.message : t("common.error"));
    },
  });

  const setCuaScopeMutation = useMutation({
    mutationFn: async (nextScope: "all" | "selected") => {
      const updated = await setMcpServerAgentScope(CUA_DRIVER_MCP_ID, nextScope);
      updateServerInCache(updated);
      return nextScope;
    },
    onSuccess: (nextScope) => {
      if (nextScope === "selected") {
        setCuaAgentsOpen(true);
      }
      void queryClient.invalidateQueries({ queryKey: mcpServersQuery.queryKey });
    },
    onError: (err) => {
      toast.error(err instanceof Error ? err.message : t("common.error"));
    },
  });

  const batchAgentsMutation = useMutation({
    mutationFn: async ({
      target,
      enabled,
      serverId,
    }: {
      target: "shared-browser" | "mcp";
      enabled: boolean;
      serverId?: string;
    }) => {
      const eligible = activeAgents.filter((agent) => {
        const runtime = providerById.get(agent.profile.provider);
        const mcpSupported = !runtime || runtime.capabilities.mcp;
        if (!mcpSupported) return false;
        if (target === "shared-browser") {
          return (agent.profile.browserUse === true) !== enabled;
        }
        const has = (agent.profile.mcpServers ?? []).includes(serverId ?? "");
        return has !== enabled;
      });
      const updated: Agent[] = [];
      for (const agent of eligible) {
        const profile =
          target === "shared-browser"
            ? {
                ...agent.profile,
                browserUse: enabled ? true : undefined,
              }
            : (() => {
                const current = agent.profile.mcpServers ?? [];
                const next = enabled
                  ? [...current, serverId!]
                  : current.filter((item) => item !== serverId);
                return {
                  ...agent.profile,
                  mcpServers: next.length ? next : undefined,
                };
              })();
        const saved = await api<Agent>(
          `/agents/${encodeURIComponent(agent.id)}`,
          { ...agent, profile },
          "PUT",
        );
        updated.push(saved);
      }
      return updated;
    },
    onSuccess: async (savedList) => {
      if (savedList.length === 0) return;
      await queryClient.cancelQueries({ queryKey: ["overview"] });
      for (const saved of savedList) {
        updateAgentInOverviewCache(saved);
      }
      void queryClient.invalidateQueries({ queryKey: ["overview"] });
    },
    onError: (err) => {
      toast.error(err instanceof Error ? err.message : t("common.error"));
    },
  });

  // Automatically re-check when returning from macOS System Settings.
  const refetchEnv = envQuery.refetch;
  const mutateProbeCua = probeCuaMutation.mutate;
  const probeCuaPending = probeCuaMutation.isPending;
  useEffect(() => {
    if (!visible || peer) return;
    const onFocus = () => {
      if (!pendingFocusRecheckRef.current) return;
      pendingFocusRecheckRef.current = false;
      void refetchEnv();
      if (cuaServer?.enabled && !probeCuaPending) {
        mutateProbeCua();
      }
    };
    window.addEventListener("focus", onFocus);
    return () => window.removeEventListener("focus", onFocus);
  }, [visible, peer, cuaServer?.enabled, probeCuaPending, refetchEnv, mutateProbeCua]);

  const toggleAgentSharedBrowserMutation = useMutation({
    mutationFn: ({ agent, enabled }: { agent: Agent; enabled: boolean }) =>
      api<Agent>(
        `/agents/${encodeURIComponent(agent.id)}`,
        {
          ...agent,
          profile: {
            ...agent.profile,
            browserUse: enabled ? true : undefined,
          },
        },
        "PUT",
      ),
    onSuccess: async (saved) => {
      await queryClient.cancelQueries({ queryKey: ["overview"] });
      updateAgentInOverviewCache(saved);
      void queryClient.invalidateQueries({ queryKey: ["overview"] });
    },
    onError: (err) => {
      toast.error(err instanceof Error ? err.message : t("common.error"));
    },
  });

  const toggleAgentMcpMutation = useMutation({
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
            mcpServers: next.length ? next : undefined,
          },
        },
        "PUT",
      );
    },
    onSuccess: async (saved) => {
      await queryClient.cancelQueries({ queryKey: ["overview"] });
      updateAgentInOverviewCache(saved);
      void queryClient.invalidateQueries({ queryKey: ["overview"] });
    },
    onError: (err) => {
      toast.error(err instanceof Error ? err.message : t("common.error"));
    },
  });

  async function handleOpenPrivacy(pane: "accessibility" | "screenRecording") {
    setOpeningPrivacy(pane);
    try {
      await openMacPrivacySettings(pane);
      pendingFocusRecheckRef.current = true;
      toast.info(t("automation.computer.openedPrivacyToast"));
    } catch (err) {
      toast.error(err instanceof Error ? err.message : t("common.error"));
    } finally {
      setOpeningPrivacy(null);
    }
  }

  function copyText(text: string) {
    void navigator.clipboard
      ?.writeText(text)
      .then(() => toast.success(t("common.copied")))
      .catch(() => {});
  }

  const cuaManualCommand = cuaManualInstallCommand(env?.os);
  const cuaInstallDestination = cuaInstallDestinationSummary(env?.os);
  const showCuaManual =
    cuaManualOpen ??
    (env?.cuaDriverInstallable === false || cuaSetupPhase === "failed");
  const showCuaLog = cuaLogOpen ?? cuaSetupPhase === "failed";
  const cuaVersionLabel = cuaSetup?.version ? ` (v${cuaSetup.version})` : "";

  const hostName =
    (peer ? peerNode?.node.name : deviceName)?.trim() ||
    t("textModels.host.unnamed");
  const hostDisplay = t(
    peer ? "textModels.host.remote" : "textModels.host.local",
    { name: hostName },
  );
  const isMac = env?.os === "darwin";
  const browserAssignedAgents = useMemo(
    () =>
      activeAgents.filter((a) =>
        effectiveBrowserMode === "shared"
          ? a.profile.browserUse === true
          : (a.profile.mcpServers ?? []).includes(CHROME_DEVTOOLS_MCP_ID),
      ),
    [activeAgents, effectiveBrowserMode],
  );
  const cuaAssignedAgents = useMemo(
    () =>
      activeAgents.filter((a) =>
        (a.profile.mcpServers ?? []).includes(CUA_DRIVER_MCP_ID),
      ),
    [activeAgents],
  );
  const browserBusy =
    toggleBrowserMutation.isPending || switchBrowserModeMutation.isPending;
  const effectiveBrowserScope: "all" | "selected" =
    effectiveBrowserMode === "shared"
      ? browserStatus?.agentScope === "selected"
        ? "selected"
        : "all"
      : chromeDevtools
        ? chromeDevtools.agentScope === "all"
          ? "all"
          : "selected"
        : "all";
  const cuaScope: "all" | "selected" = cuaServer
    ? cuaServer.agentScope === "all"
      ? "all"
      : "selected"
    : "all";

  return (
    <div className="flex flex-col gap-6">
      <header className="flex flex-col gap-2">
        <div className="flex flex-wrap items-center justify-between gap-3">
          <h2 id={headingId}>{t("settings.browserComputer")}</h2>
          <span className="inline-flex h-[26px] items-center gap-1.5 rounded-full border border-[var(--surface-border)] bg-[var(--panel-background)] px-2.5 text-xs text-muted-foreground">
            <Monitor className="size-3.5 shrink-0" aria-hidden="true" />
            <span className="truncate">{hostDisplay}</span>
          </span>
        </div>
        <p className="text-[13px] leading-relaxed text-muted-foreground">
          {t("settings.browserComputerDescription")}
        </p>
      </header>

      {peer && (
        <div className="flex items-start gap-2.5 rounded-lg border border-[color-mix(in_srgb,var(--status-attention)_28%,transparent)] bg-[color-mix(in_srgb,var(--status-attention)_10%,transparent)] px-3.5 py-2.5 text-xs leading-relaxed text-foreground">
          <Lock
            className="mt-0.5 size-3.5 shrink-0 text-[var(--status-attention)]"
            aria-hidden="true"
          />
          <span>{t("automation.peerReadOnlyBanner")}</span>
        </div>
      )}

      {/* Browser Control Card */}
      <section
        className="flex flex-col gap-2"
        aria-labelledby="automation-browser-heading"
      >
        <div className="flex flex-wrap items-center justify-between gap-2 px-0.5">
          <h3 id="automation-browser-heading" className="text-sm font-semibold">
            {t("automation.browser.sectionTitle")}
          </h3>
          <StatusPill
            tone={effectiveBrowserSummary.tone}
            label={effectiveBrowserSummary.label}
          />
        </div>

        <div className="panel-surface divide-y divide-border overflow-hidden rounded-[10px]">
          <div className="flex flex-wrap items-center justify-between gap-3 px-4 py-3.5">
            <div className="flex min-w-0 flex-1 items-start gap-3">
              <span className="mt-0.5 flex size-8 shrink-0 items-center justify-center rounded-lg border border-border bg-background text-foreground">
                <Compass className="size-4" aria-hidden="true" />
              </span>
              <div className="min-w-0 flex-1">
                <div className="text-sm font-medium leading-snug">
                  {t("automation.browser.enableTitle")}
                </div>
                <p className="mt-0.5 text-xs leading-relaxed text-muted-foreground">
                  {t("automation.browser.enableDesc")}
                </p>
              </div>
            </div>
            <Switch
              aria-label={t("automation.browser.enableTitle")}
              checked={browserSwitchOn}
              disabled={!canEditHost || browserBusy || browserQuery.isPending}
              onCheckedChange={(checked) =>
                toggleBrowserMutation.mutate(checked)
              }
            />
          </div>

          {browserSwitchOn && (
            <>
              <div className="flex flex-wrap items-center justify-between gap-3 px-4 py-3">
                <div className="min-w-0 flex-1">
                  <div className="text-[13.5px] font-medium">
                    {t("automation.browser.modeTitle")}
                  </div>
                  <p className="mt-0.5 text-xs leading-relaxed text-muted-foreground">
                    {effectiveBrowserMode === "shared"
                      ? t("automation.browser.sharedModeDesc")
                      : t("automation.browser.chromeModeDesc")}
                  </p>
                </div>
                <ToggleGroup
                  type="single"
                  variant="outline"
                  size="sm"
                  spacing={0}
                  aria-label={t("automation.browser.modeTitle")}
                  value={effectiveBrowserMode}
                  disabled={!canEditHost || browserBusy}
                  onValueChange={(value) => {
                    if (
                      (value === "shared" || value === "chrome-devtools") &&
                      value !== effectiveBrowserMode
                    ) {
                      switchBrowserModeMutation.mutate(value);
                    }
                  }}
                >
                  <ToggleGroupItem value="shared">
                    {t("automation.browser.modeShared")}
                  </ToggleGroupItem>
                  <ToggleGroupItem value="chrome-devtools">
                    {t("automation.browser.modeChrome")}
                  </ToggleGroupItem>
                </ToggleGroup>
              </div>

              {effectiveBrowserMode === "shared" ? (
                <div className="flex flex-wrap items-center justify-between gap-3 px-4 py-3">
                  <div className="min-w-0 flex-1">
                    <div className="flex flex-wrap items-center gap-1.5 text-[13px] font-medium">
                      <span>{t("automation.browser.sharedEnvTitle")}</span>
                      {browserStatus && !browserStatus.available && (
                        <Badge
                          variant="outline"
                          className="text-[10px] text-destructive"
                        >
                          {t("browserUse.chromeMissing")}
                        </Badge>
                      )}
                    </div>
                    <p className="mt-0.5 text-xs leading-relaxed text-muted-foreground">
                      {browserStatus && !browserStatus.available ? (
                        t("browserUse.unavailableDesc")
                      ) : (
                        <>
                          <span className="font-mono text-[11px]">
                            browser_look · browser_act
                          </span>
                          {" · "}
                          {browserStatus?.running
                            ? t("automation.browser.sharedRunningHint", {
                                count: browserStatus.tabs.length,
                              })
                            : t("automation.browser.sharedStandbyHint")}
                        </>
                      )}
                    </p>
                  </div>
                  <div className="flex shrink-0 flex-wrap items-center gap-2">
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
                    {browserStatus?.running && canEditHost && (
                      <Button
                        type="button"
                        size="sm"
                        variant="ghost"
                        disabled={stopBrowserMutation.isPending}
                        onClick={() => stopBrowserMutation.mutate()}
                      >
                        <Square data-icon="inline-start" className="size-3" />
                        {t("automation.browser.stopShort")}
                      </Button>
                    )}
                  </div>
                </div>
              ) : (
                <div className="flex flex-col gap-2.5 px-4 py-3">
                  {env && !env.npxAvailable && (
                    <div className="flex items-start gap-2 rounded-lg border border-border bg-background px-3 py-2 text-xs text-[var(--status-attention)]">
                      <AlertCircle className="mt-0.5 size-3.5 shrink-0" />
                      <span>{t("automation.browser.npxMissingHint")}</span>
                    </div>
                  )}

                  <div className="flex flex-wrap items-start justify-between gap-3 rounded-lg border border-border/70 bg-background px-3 py-2.5">
                    <div className="flex min-w-0 flex-1 items-start gap-2.5">
                      <span
                        className={cn(
                          "mt-0.5 flex size-5 shrink-0 items-center justify-center rounded-full text-[11px] font-semibold tabular-nums",
                          chromeDevtools?.probe?.ok
                            ? "bg-[color-mix(in_srgb,var(--status-positive)_14%,transparent)] text-[var(--status-positive)]"
                            : "bg-muted text-muted-foreground",
                        )}
                      >
                        {chromeDevtools?.probe?.ok ? (
                          <Check className="size-3" strokeWidth={2.5} />
                        ) : (
                          "1"
                        )}
                      </span>
                      <div className="min-w-0 flex-1">
                        <div className="text-[13px] font-medium">
                          {t("automation.browser.chromeStep1Title")}
                        </div>
                        <p className="mt-0.5 text-xs leading-relaxed text-muted-foreground">
                          {t("automation.browser.chromeStep1Desc")}
                        </p>
                        <div className="mt-1.5 inline-flex max-w-full items-center gap-1.5 rounded-md border border-border bg-[var(--panel-background)] px-2 py-0.5 font-mono text-[11px] text-foreground/85">
                          <span className="truncate">
                            {CHROME_REMOTE_DEBUGGING_URL}
                          </span>
                          <Button
                            type="button"
                            size="icon-xs"
                            variant="ghost"
                            className="size-5 shrink-0"
                            aria-label={t("common.copy")}
                            title={t("common.copy")}
                            onClick={() => copyText(CHROME_REMOTE_DEBUGGING_URL)}
                          >
                            <Copy className="size-3" />
                          </Button>
                        </div>
                      </div>
                    </div>
                  </div>

                  <div className="flex flex-wrap items-start justify-between gap-3 rounded-lg border border-border/70 bg-background px-3 py-2.5">
                    <div className="flex min-w-0 flex-1 items-start gap-2.5">
                      <span
                        className={cn(
                          "mt-0.5 flex size-5 shrink-0 items-center justify-center rounded-full text-[11px] font-semibold tabular-nums",
                          chromeDevtools?.probe?.ok
                            ? "bg-[color-mix(in_srgb,var(--status-positive)_14%,transparent)] text-[var(--status-positive)]"
                            : "bg-muted text-muted-foreground",
                        )}
                      >
                        {chromeDevtools?.probe?.ok ? (
                          <Check className="size-3" strokeWidth={2.5} />
                        ) : (
                          "2"
                        )}
                      </span>
                      <div className="min-w-0 flex-1">
                        <div className="flex flex-wrap items-center gap-1.5 text-[13px] font-medium">
                          <span>{t("automation.browser.chromeStep2Title")}</span>
                          {chromeDevtools?.probe?.ok && (
                            <span className="font-mono text-[11px] font-normal text-muted-foreground tabular-nums">
                              {t("mcp.toolCountTokens", {
                                count: chromeDevtools.probe.toolCount,
                                tokens: formatTokenCount(
                                  chromeDevtools.probe.estimatedTokens,
                                ),
                              })}
                            </span>
                          )}
                        </div>
                        <p className="mt-0.5 text-xs leading-relaxed text-muted-foreground">
                          {t("automation.browser.chromeStep2Desc")}
                        </p>
                        {chromeDevtools?.probe && !chromeDevtools.probe.ok && (
                          <p className="mt-1.5 flex items-start gap-1.5 break-all text-xs text-destructive">
                            <AlertCircle className="mt-0.5 size-3.5 shrink-0" />
                            <span>{chromeDevtools.probe.error}</span>
                          </p>
                        )}
                      </div>
                    </div>
                    <div className="flex shrink-0 flex-wrap items-center gap-1.5">
                      {chromeDevtools && (
                        <Button
                          type="button"
                          size="xs"
                          variant="ghost"
                          onClick={() =>
                            onOpenMcpServers(CHROME_DEVTOOLS_MCP_ID)
                          }
                        >
                          <Wrench data-icon="inline-start" />
                          {t("automation.inspectTools")}
                        </Button>
                      )}
                      {canEditHost && (
                        <Button
                          type="button"
                          size="xs"
                          variant={
                            chromeDevtools?.probe?.ok ? "outline" : "default"
                          }
                          disabled={
                            connectDevtoolsMutation.isPending ||
                            env?.npxAvailable === false
                          }
                          onClick={() => connectDevtoolsMutation.mutate()}
                        >
                          <RefreshCw
                            data-icon="inline-start"
                            className={
                              connectDevtoolsMutation.isPending
                                ? "animate-spin"
                                : undefined
                            }
                          />
                          {connectDevtoolsMutation.isPending
                            ? t("mcp.probing")
                            : chromeDevtools
                              ? t("automation.recheck")
                              : t("automation.browser.verifyAndConnect")}
                        </Button>
                      )}
                    </div>
                  </div>

                  <p className="text-[11.5px] leading-relaxed text-muted-foreground">
                    {t("automation.browser.chromeBudgetNote")}
                  </p>
                </div>
              )}

              {/* Per-Agent Assignment & Scope */}
              <AgentAssignmentDisclosure
                scope={effectiveBrowserScope}
                scopeDisabled={
                  !canEditHost ||
                  setBrowserScopeMutation.isPending ||
                  (effectiveBrowserMode === "chrome-devtools" &&
                    !chromeDevtools)
                }
                onScopeChange={(nextScope) =>
                  setBrowserScopeMutation.mutate(nextScope)
                }
                open={browserAgentsOpen}
                onOpenChange={setBrowserAgentsOpen}
                activeAgents={activeAgents}
                assignedAgents={browserAssignedAgents}
                providerById={providerById}
                disabled={
                  !canEditAgents ||
                  batchAgentsMutation.isPending ||
                  (effectiveBrowserMode === "chrome-devtools" &&
                    !chromeDevtools)
                }
                disabledHint={
                  effectiveBrowserMode === "chrome-devtools" && !chromeDevtools
                    ? t("automation.browser.connectFirstForAgents")
                    : undefined
                }
                batchPending={batchAgentsMutation.isPending}
                onBatchToggle={(enabled) =>
                  batchAgentsMutation.mutate(
                    effectiveBrowserMode === "shared"
                      ? { target: "shared-browser", enabled }
                      : {
                          target: "mcp",
                          serverId: CHROME_DEVTOOLS_MCP_ID,
                          enabled,
                        },
                  )
                }
                agentNote={(_agent, runtime) => {
                  if (
                    runtime?.type === "claude" &&
                    runtime.chrome === true
                  ) {
                    return t("automation.browser.agentNativeChromeHint");
                  }
                  if (
                    runtime?.type === "antigravity" &&
                    effectiveBrowserMode === "chrome-devtools"
                  ) {
                    return t("automation.browser.agentBudgetHint");
                  }
                  return undefined;
                }}
                isChecked={(agent) =>
                  effectiveBrowserMode === "shared"
                    ? agent.profile.browserUse === true
                    : (agent.profile.mcpServers ?? []).includes(
                        CHROME_DEVTOOLS_MCP_ID,
                      )
                }
                isPending={(agentId) =>
                  (toggleAgentSharedBrowserMutation.isPending &&
                    toggleAgentSharedBrowserMutation.variables?.agent.id ===
                      agentId) ||
                  (toggleAgentMcpMutation.isPending &&
                    toggleAgentMcpMutation.variables?.agent.id === agentId &&
                    toggleAgentMcpMutation.variables?.serverId ===
                      CHROME_DEVTOOLS_MCP_ID)
                }
                onToggle={(agent, enabled) => {
                  if (effectiveBrowserMode === "shared") {
                    toggleAgentSharedBrowserMutation.mutate({ agent, enabled });
                  } else {
                    toggleAgentMcpMutation.mutate({
                      agent,
                      serverId: CHROME_DEVTOOLS_MCP_ID,
                      enabled,
                    });
                  }
                }}
              />

              {claudeNativeChromeProviders.length > 0 && (
                <div className="flex flex-wrap items-center justify-between gap-2 bg-muted/30 px-4 py-2 text-[11.5px] text-muted-foreground">
                  <span>{t("automation.browser.claudeNativeChromeNotice")}</span>
                  <Button
                    type="button"
                    size="xs"
                    variant="ghost"
                    className="h-6 px-1.5 text-[11.5px] text-foreground/80 hover:text-foreground"
                    onClick={() => onOpenProviders("lever.claude")}
                  >
                    {t("automation.viewRuntimeConnections")}
                    <ArrowUpRight data-icon="inline-end" className="size-3" />
                  </Button>
                </div>
              )}
            </>
          )}
        </div>
        {!browserSwitchOn && (
          <p className="px-0.5 text-xs text-muted-foreground">
            {t("automation.browser.offHint")}
          </p>
        )}
      </section>

      {/* Computer Use Card */}
      <section
        className="flex flex-col gap-2"
        aria-labelledby="automation-computer-heading"
      >
        <div className="flex flex-wrap items-center justify-between gap-2 px-0.5">
          <h3 id="automation-computer-heading" className="text-sm font-semibold">
            {t("automation.computer.sectionTitle")}
          </h3>
          <div className="flex items-center gap-1.5">
            {cuaSwitchOn && cSummary.doneSteps < cSummary.totalSteps && (
              <Badge
                variant="outline"
                className="h-5 px-2 text-[10.5px] font-medium tabular-nums text-muted-foreground"
              >
                {t("automation.stepProgress", {
                  done: cSummary.doneSteps,
                  total: cSummary.totalSteps,
                })}
              </Badge>
            )}
            <StatusPill
              tone={effectiveComputerSummary.tone}
              label={effectiveComputerSummary.label}
            />
          </div>
        </div>

        <div className="panel-surface divide-y divide-border overflow-hidden rounded-[10px]">
          <div className="flex flex-wrap items-center justify-between gap-3 px-4 py-3.5">
            <div className="flex min-w-0 flex-1 items-start gap-3">
              <span className="mt-0.5 flex size-8 shrink-0 items-center justify-center rounded-lg border border-border bg-background text-foreground">
                <Monitor className="size-4" aria-hidden="true" />
              </span>
              <div className="min-w-0 flex-1">
                <div className="text-sm font-medium leading-snug">
                  {t("automation.computer.enableTitle")}
                </div>
                <p className="mt-0.5 text-xs leading-relaxed text-muted-foreground">
                  {t("automation.computer.enableDesc")}
                </p>
              </div>
            </div>
            <Switch
              aria-label={t("automation.computer.enableTitle")}
              checked={cuaSwitchOn}
              disabled={
                !canEditHost ||
                cuaInstallBusy ||
                toggleComputerMutation.isPending ||
                serversQuery.isPending
              }
              onCheckedChange={(checked) =>
                toggleComputerMutation.mutate(checked)
              }
            />
          </div>

          {cuaSwitchOn && (
            <>
              <div className="flex flex-col gap-2.5 px-4 py-3">
                {/* Step 1: cua-driver detection & probe */}
                <div className="flex flex-wrap items-start justify-between gap-3 rounded-lg border border-border/70 bg-background px-3 py-2.5">
                  <div className="flex min-w-0 flex-1 items-start gap-2.5">
                    <span
                      className={cn(
                        "mt-0.5 flex size-5 shrink-0 items-center justify-center rounded-full text-[11px] font-semibold tabular-nums",
                        env?.cuaDriverAvailable
                          ? "bg-[color-mix(in_srgb,var(--status-positive)_14%,transparent)] text-[var(--status-positive)]"
                          : "bg-muted text-muted-foreground",
                      )}
                    >
                      {env?.cuaDriverAvailable ? (
                        <Check className="size-3" strokeWidth={2.5} />
                      ) : (
                        "1"
                      )}
                    </span>
                    <div className="min-w-0 flex-1">
                      <div className="flex flex-wrap items-center gap-1.5 text-[13px] font-medium">
                        <span>{t("automation.computer.step1Title")}</span>
                        {env?.cuaDriverAvailable && (
                          <StatusPill
                            tone="positive"
                            label={t("automation.computer.driverInstalled")}
                          />
                        )}
                        {cuaServer?.probe?.ok && (
                          <span className="font-mono text-[11px] font-normal text-muted-foreground tabular-nums">
                            {t("mcp.toolCountTokens", {
                              count: cuaServer.probe.toolCount,
                              tokens: formatTokenCount(
                                cuaServer.probe.estimatedTokens,
                              ),
                            })}
                          </span>
                        )}
                      </div>
                      <p className="mt-0.5 text-xs leading-relaxed text-muted-foreground">
                        {env?.cuaDriverAvailable
                          ? t("automation.computer.step1InstalledDesc")
                          : env?.cuaDriverInstallable && canEditHost
                            ? t("automation.computer.step1MissingInstallableDesc")
                            : t("automation.computer.step1MissingDesc")}
                      </p>
                      {!env?.cuaDriverAvailable &&
                        canEditHost &&
                        env &&
                        !env.cuaDriverInstallable &&
                        env.cuaDriverInstallReason && (
                          <div className="mt-2 flex items-start gap-1.5 rounded-md border border-border bg-[var(--panel-background)] px-2.5 py-2 text-[11.5px] leading-relaxed text-muted-foreground">
                            <AlertCircle className="mt-0.5 size-3.5 shrink-0 text-[var(--status-attention)]" />
                            <span>
                              {t(
                                `automation.computer.installUnavailable.${env.cuaDriverInstallReason}`,
                              )}
                            </span>
                          </div>
                        )}
                      {canEditHost && cuaSetupPhase !== "idle" && (
                        <div
                          role="status"
                          className={cn(
                            "mt-2 flex items-start gap-1.5 text-xs leading-relaxed",
                            cuaSetupPhase === "failed"
                              ? "text-destructive"
                              : "text-muted-foreground",
                          )}
                        >
                          {cuaInstallBusy ? (
                            <RefreshCw
                              className="mt-0.5 size-3.5 shrink-0 animate-spin"
                              aria-hidden="true"
                            />
                          ) : cuaSetupPhase === "failed" ? (
                            <AlertCircle
                              className="mt-0.5 size-3.5 shrink-0"
                              aria-hidden="true"
                            />
                          ) : null}
                          <span className="break-all">
                            {cuaSetupPhase === "failed" && cuaSetup?.error
                              ? cuaSetup.error
                              : t(
                                  `automation.computer.setupPhase.${cuaSetupPhase}`,
                                  { version: cuaVersionLabel },
                                )}
                          </span>
                        </div>
                      )}
                      {canEditHost && cuaSetup?.log && (
                        <Collapsible
                          open={showCuaLog}
                          onOpenChange={setCuaLogOpen}
                          className="mt-1.5"
                        >
                          <CollapsibleTrigger asChild>
                            <button
                              type="button"
                              className="inline-flex items-center gap-1 rounded px-1 py-0.5 text-[11.5px] text-muted-foreground transition-colors outline-none hover:bg-[var(--control-hover)] hover:text-foreground focus-visible:bg-[var(--control-focus)] focus-visible:text-foreground"
                            >
                              {showCuaLog ? (
                                <ChevronDown className="size-3" aria-hidden="true" />
                              ) : (
                                <ChevronRight className="size-3" aria-hidden="true" />
                              )}
                              <span>
                                {t(
                                  showCuaLog
                                    ? "automation.computer.hideInstallLog"
                                    : "automation.computer.showInstallLog",
                                )}
                              </span>
                            </button>
                          </CollapsibleTrigger>
                          <CollapsibleContent>
                            <pre className="mt-1.5 max-h-40 overflow-auto rounded-md border border-border bg-[var(--panel-background)] p-2.5 font-mono text-[11px] leading-relaxed whitespace-pre-wrap break-all text-foreground/85">
                              {cuaSetup.log}
                            </pre>
                          </CollapsibleContent>
                        </Collapsible>
                      )}
                      {(!env?.cuaDriverAvailable || cuaSetupPhase === "failed") &&
                        canEditHost && (
                        <Collapsible
                          open={showCuaManual}
                          onOpenChange={setCuaManualOpen}
                          className="mt-2"
                        >
                          <CollapsibleTrigger asChild>
                            <button
                              type="button"
                              className="inline-flex items-center gap-1 rounded px-1 py-0.5 text-[11.5px] text-muted-foreground transition-colors outline-none hover:bg-[var(--control-hover)] hover:text-foreground focus-visible:bg-[var(--control-focus)] focus-visible:text-foreground"
                            >
                              {showCuaManual ? (
                                <ChevronDown className="size-3" aria-hidden="true" />
                              ) : (
                                <ChevronRight className="size-3" aria-hidden="true" />
                              )}
                              <span>
                                {t("automation.computer.manualCommandToggle")}
                              </span>
                            </button>
                          </CollapsibleTrigger>
                          <CollapsibleContent>
                            <div className="mt-1.5 flex flex-col gap-1.5">
                              <p className="text-[11.5px] leading-relaxed text-muted-foreground">
                                {t("automation.computer.manualCommandHint")}
                              </p>
                              <div className="flex max-w-full items-center gap-1.5 rounded-md border border-border bg-[var(--panel-background)] px-2 py-1 font-mono text-[11px] text-foreground/85">
                                <span className="min-w-0 flex-1 overflow-x-auto whitespace-nowrap">
                                  {cuaManualCommand}
                                </span>
                                <Button
                                  type="button"
                                  size="icon-xs"
                                  variant="ghost"
                                  className="size-5 shrink-0"
                                  aria-label={t("common.copy")}
                                  title={t("common.copy")}
                                  onClick={() => copyText(cuaManualCommand)}
                                >
                                  <Copy className="size-3" />
                                </Button>
                              </div>
                              <div className="flex flex-wrap items-center gap-3 text-[11.5px] text-muted-foreground">
                                <a
                                  href={CUA_DRIVER_RELEASES_URL}
                                  target="_blank"
                                  rel="noreferrer"
                                  className="inline-flex items-center gap-1 rounded px-0.5 underline-offset-2 transition-colors outline-none hover:text-foreground hover:underline focus-visible:bg-[var(--control-focus)] focus-visible:text-foreground"
                                >
                                  <span>
                                    {t("automation.computer.openReleases")}
                                  </span>
                                  <ExternalLink className="size-3" aria-hidden="true" />
                                </a>
                                {isMac && (
                                  <a
                                    href={CUA_SPACES_DOWNLOAD_URL}
                                    target="_blank"
                                    rel="noreferrer"
                                    className="inline-flex items-center gap-1 rounded px-0.5 underline-offset-2 transition-colors outline-none hover:text-foreground hover:underline focus-visible:bg-[var(--control-focus)] focus-visible:text-foreground"
                                  >
                                    <span>
                                      {t("automation.computer.openCuaSpaces")}
                                    </span>
                                    <ExternalLink className="size-3" aria-hidden="true" />
                                  </a>
                                )}
                              </div>
                            </div>
                          </CollapsibleContent>
                        </Collapsible>
                      )}
                      {!cuaInstallBusy && cuaServer?.probe && !cuaServer.probe.ok && (
                        <p className="mt-1.5 flex items-start gap-1.5 break-all text-xs text-destructive">
                          <AlertCircle className="mt-0.5 size-3.5 shrink-0" />
                          <span>{cuaServer.probe.error}</span>
                        </p>
                      )}
                    </div>
                  </div>
                  <div className="flex shrink-0 flex-wrap items-center gap-1.5">
                    {cuaInstallBusy ? (
                      canEditHost && (
                        <Button
                          type="button"
                          size="xs"
                          variant="ghost"
                          disabled={
                            cuaSetupMutation.isPending ||
                            cuaSetupPhase === "cancelling"
                          }
                          onClick={() => cuaSetupMutation.mutate("cancel")}
                        >
                          {t("common.cancel")}
                        </Button>
                      )
                    ) : !env?.cuaDriverAvailable ? (
                      canEditHost && (
                        <>
                          <Button
                            type="button"
                            size="xs"
                            variant="outline"
                            disabled={envQuery.isFetching}
                            onClick={() => void envQuery.refetch()}
                          >
                            <RefreshCw
                              data-icon="inline-start"
                              className={
                                envQuery.isFetching ? "animate-spin" : undefined
                              }
                            />
                            {t("automation.recheck")}
                          </Button>
                          <Button
                            type="button"
                            size="xs"
                            variant="default"
                            disabled={
                              envQuery.isPending ||
                              env?.cuaDriverInstallable === false ||
                              cuaSetupMutation.isPending
                            }
                            onClick={() => setCuaInstallConfirmOpen(true)}
                          >
                            <Download data-icon="inline-start" />
                            {t("automation.computer.installDriver")}
                          </Button>
                        </>
                      )
                    ) : (
                      <>
                        {cuaServer && (
                          <Button
                            type="button"
                            size="xs"
                            variant="ghost"
                            onClick={() => onOpenMcpServers(CUA_DRIVER_MCP_ID)}
                          >
                            <Wrench data-icon="inline-start" />
                            {t("automation.inspectTools")}
                          </Button>
                        )}
                        {canEditHost && env.cuaDriverInstallable && (
                          <Button
                            type="button"
                            size="xs"
                            variant="ghost"
                            disabled={
                              probeCuaMutation.isPending ||
                              cuaSetupMutation.isPending
                            }
                            onClick={() => setCuaInstallConfirmOpen(true)}
                          >
                            <Download data-icon="inline-start" />
                            {t("automation.computer.updateDriver")}
                          </Button>
                        )}
                        {canEditHost && (
                          <Button
                            type="button"
                            size="xs"
                            variant={
                              cuaServer?.probe?.ok ? "outline" : "default"
                            }
                            disabled={
                              probeCuaMutation.isPending || envQuery.isFetching
                            }
                            onClick={() => probeCuaMutation.mutate()}
                          >
                            <RefreshCw
                              data-icon="inline-start"
                              className={
                                probeCuaMutation.isPending || envQuery.isFetching
                                  ? "animate-spin"
                                  : undefined
                              }
                            />
                            {probeCuaMutation.isPending
                              ? t("mcp.probing")
                              : cuaServer?.probe?.ok
                                ? t("automation.recheck")
                                : t("automation.computer.probeDriver")}
                          </Button>
                        )}
                      </>
                    )}
                  </div>
                </div>

                {/* Step 2: macOS privacy shortcuts (honest copy, no fake TCC state) */}
                {isMac && (
                  <div
                    className={cn(
                      "flex flex-col gap-2.5 rounded-lg border border-border/70 bg-background px-3 py-2.5 transition-opacity",
                      !env?.cuaDriverAvailable && "opacity-60",
                    )}
                  >
                    <div className="flex flex-wrap items-start justify-between gap-2">
                      <div className="flex min-w-0 flex-1 items-start gap-2.5">
                        <span
                          className={cn(
                            "mt-0.5 flex size-5 shrink-0 items-center justify-center rounded-full text-[11px] font-semibold tabular-nums",
                            cuaServer?.probe?.ok
                              ? "bg-[color-mix(in_srgb,var(--status-positive)_14%,transparent)] text-[var(--status-positive)]"
                              : "bg-muted text-muted-foreground",
                          )}
                        >
                          {cuaServer?.probe?.ok ? (
                            <Check className="size-3" strokeWidth={2.5} />
                          ) : (
                            "2"
                          )}
                        </span>
                        <div className="min-w-0 flex-1">
                          <div className="text-[13px] font-medium">
                            {t("automation.computer.step2Title")}
                          </div>
                          <p className="mt-0.5 text-xs leading-relaxed text-muted-foreground">
                            {t("automation.computer.step2Desc")}
                          </p>
                        </div>
                      </div>
                    </div>
                    <div className="grid grid-cols-1 gap-2 sm:grid-cols-2">
                      <div className="flex items-center justify-between gap-2.5 rounded-lg border border-border/70 bg-[var(--panel-background)] px-3 py-2">
                        <div className="flex min-w-0 items-center gap-2.5">
                          <span className="flex size-7 shrink-0 items-center justify-center rounded-md border border-border bg-background text-muted-foreground">
                            <Hand className="size-3.5" aria-hidden="true" />
                          </span>
                          <div className="min-w-0">
                            <div className="truncate text-[12.5px] font-medium">
                              {t("automation.computer.permAccessibility")}
                            </div>
                            <div className="truncate text-[11px] text-muted-foreground">
                              {t("automation.computer.permAccessibilityDesc")}
                            </div>
                          </div>
                        </div>
                        <Button
                          type="button"
                          size="xs"
                          variant="outline"
                          disabled={
                            !canEditHost ||
                            !env?.cuaDriverAvailable ||
                            openingPrivacy === "accessibility"
                          }
                          onClick={() => void handleOpenPrivacy("accessibility")}
                        >
                          {t("automation.computer.openSettings")}
                        </Button>
                      </div>
                      <div className="flex items-center justify-between gap-2.5 rounded-lg border border-border/70 bg-[var(--panel-background)] px-3 py-2">
                        <div className="flex min-w-0 items-center gap-2.5">
                          <span className="flex size-7 shrink-0 items-center justify-center rounded-md border border-border bg-background text-muted-foreground">
                            <Camera className="size-3.5" aria-hidden="true" />
                          </span>
                          <div className="min-w-0">
                            <div className="truncate text-[12.5px] font-medium">
                              {t("automation.computer.permScreen")}
                            </div>
                            <div className="truncate text-[11px] text-muted-foreground">
                              {t("automation.computer.permScreenDesc")}
                            </div>
                          </div>
                        </div>
                        <Button
                          type="button"
                          size="xs"
                          variant="outline"
                          disabled={
                            !canEditHost ||
                            !env?.cuaDriverAvailable ||
                            openingPrivacy === "screenRecording"
                          }
                          onClick={() =>
                            void handleOpenPrivacy("screenRecording")
                          }
                        >
                          {t("automation.computer.openSettings")}
                        </Button>
                      </div>
                    </div>
                  </div>
                )}
              </div>

              <AgentAssignmentDisclosure
                scope={cuaScope}
                scopeDisabled={
                  !canEditHost ||
                  setCuaScopeMutation.isPending ||
                  !cuaServer
                }
                onScopeChange={(nextScope) =>
                  setCuaScopeMutation.mutate(nextScope)
                }
                allScopeNote={t("automation.computer.allAgentsNote")}
                open={cuaAgentsOpen}
                onOpenChange={setCuaAgentsOpen}
                activeAgents={activeAgents}
                assignedAgents={cuaAssignedAgents}
                providerById={providerById}
                disabled={
                  !canEditAgents ||
                  batchAgentsMutation.isPending ||
                  !cuaServer
                }
                disabledHint={
                  !cuaServer
                    ? t("automation.computer.installFirstForAgents")
                    : undefined
                }
                batchPending={batchAgentsMutation.isPending}
                onBatchToggle={(enabled) =>
                  batchAgentsMutation.mutate({
                    target: "mcp",
                    serverId: CUA_DRIVER_MCP_ID,
                    enabled,
                  })
                }
                agentNote={(_agent, runtime) =>
                  runtime?.type === "codex"
                    ? t("automation.computer.agentNativeCodexHint")
                    : undefined
                }
                isChecked={(agent) =>
                  (agent.profile.mcpServers ?? []).includes(CUA_DRIVER_MCP_ID)
                }
                isPending={(agentId) =>
                  toggleAgentMcpMutation.isPending &&
                  toggleAgentMcpMutation.variables?.agent.id === agentId &&
                  toggleAgentMcpMutation.variables?.serverId === CUA_DRIVER_MCP_ID
                }
                onToggle={(agent, enabled) =>
                  toggleAgentMcpMutation.mutate({
                    agent,
                    serverId: CUA_DRIVER_MCP_ID,
                    enabled,
                  })
                }
              />
            </>
          )}
        </div>
        {!cuaSwitchOn && (
          <p className="px-0.5 text-xs text-muted-foreground">
            {t("automation.computer.offHint")}
          </p>
        )}
      </section>

      <div className="panel-surface flex flex-wrap items-center justify-between gap-2 rounded-[10px] px-4 py-2.5 text-xs text-muted-foreground">
        <span>{t("automation.externalMcpHint")}</span>
        <Button
          type="button"
          size="xs"
          variant="ghost"
          className="h-6 px-1.5 text-xs text-foreground/85 hover:text-foreground"
          onClick={() => onOpenMcpServers()}
        >
          {t("automation.openMcpServers")}
          <ArrowUpRight data-icon="inline-end" className="size-3" />
        </Button>
      </div>

      <Dialog
        open={cuaInstallConfirmOpen}
        onOpenChange={setCuaInstallConfirmOpen}
      >
        <DialogContent className="max-w-md">
          <DialogHeader>
            <DialogTitle>
              {t(
                env?.cuaDriverAvailable
                  ? "automation.computer.confirmUpdateTitle"
                  : "automation.computer.confirmInstallTitle",
              )}
            </DialogTitle>
            <DialogDescription className="text-xs leading-relaxed">
              {t("automation.computer.confirmDesc")}
            </DialogDescription>
          </DialogHeader>
          <dl className="flex flex-col gap-2.5 rounded-lg border border-border bg-[var(--panel-background)] px-3.5 py-3 text-xs">
            <div className="flex flex-col gap-0.5">
              <dt className="font-medium text-foreground">
                {t("automation.computer.confirmSourceLabel")}
              </dt>
              <dd className="leading-relaxed text-muted-foreground">
                {t("automation.computer.confirmSourceValue")}
              </dd>
            </div>
            <div className="flex flex-col gap-0.5">
              <dt className="font-medium text-foreground">
                {t("automation.computer.confirmTargetLabel")}
              </dt>
              <dd className="break-all font-mono text-[11px] text-foreground/85">
                {cuaInstallDestination}
              </dd>
            </div>
            <div className="flex flex-col gap-0.5">
              <dt className="font-medium text-foreground">
                {t("automation.computer.confirmIsolationLabel")}
              </dt>
              <dd className="leading-relaxed text-muted-foreground">
                {t("automation.computer.confirmIsolationValue")}
              </dd>
            </div>
          </dl>
          {isMac && (
            <p className="text-xs leading-relaxed text-muted-foreground">
              {t("automation.computer.confirmMacNote")}
            </p>
          )}
          <DialogFooter>
            <Button
              type="button"
              size="sm"
              variant="outline"
              disabled={cuaSetupMutation.isPending}
              onClick={() => setCuaInstallConfirmOpen(false)}
            >
              {t("common.cancel")}
            </Button>
            <Button
              type="button"
              size="sm"
              variant="default"
              disabled={cuaSetupMutation.isPending || cuaInstallBusy}
              onClick={() => cuaSetupMutation.mutate("install")}
            >
              <Download data-icon="inline-start" />
              {t(
                env?.cuaDriverAvailable
                  ? "automation.computer.confirmUpdateAction"
                  : "automation.computer.confirmInstallAction",
              )}
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>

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
    </div>
  );
}

function AgentAssignmentDisclosure({
  scope,
  scopeDisabled,
  onScopeChange,
  allScopeNote,
  open,
  onOpenChange,
  activeAgents,
  assignedAgents,
  providerById,
  disabled,
  disabledHint,
  agentNote,
  batchPending,
  onBatchToggle,
  isChecked,
  isPending,
  onToggle,
}: {
  scope: "all" | "selected";
  scopeDisabled: boolean;
  onScopeChange: (nextScope: "all" | "selected") => void;
  allScopeNote?: string;
  open: boolean;
  onOpenChange: (open: boolean) => void;
  activeAgents: Agent[];
  assignedAgents: Agent[];
  providerById: ReadonlyMap<string, ProviderInfo>;
  disabled: boolean;
  disabledHint?: string;
  agentNote?: (agent: Agent, runtime?: ProviderInfo) => string | undefined;
  batchPending?: boolean;
  onBatchToggle?: (enabled: boolean) => void;
  isChecked: (agent: Agent) => boolean;
  isPending: (agentId: string) => boolean;
  onToggle: (agent: Agent, enabled: boolean) => void;
}) {
  const { t } = useTranslation();
  const eligibleCount = activeAgents.filter((agent) => {
    const runtime = providerById.get(agent.profile.provider);
    return !runtime || runtime.capabilities.mcp;
  }).length;
  const allEligibleChecked =
    eligibleCount > 0 && assignedAgents.length >= eligibleCount;

  return (
    <div className="flex flex-col">
      <div className="flex flex-wrap items-center justify-between gap-3 px-4 py-3">
        <div className="min-w-0 flex-1">
          <div className="text-[13.5px] font-medium">
            {t("automation.agentScope.title")}
          </div>
          <p className="mt-0.5 text-xs leading-relaxed text-muted-foreground">
            {disabledHint
              ? disabledHint
              : scope === "all"
                ? (allScopeNote ?? t("automation.agentScope.allDesc"))
                : t("automation.agentScope.selectedDesc")}
          </p>
        </div>
        <ToggleGroup
          type="single"
          variant="outline"
          size="sm"
          spacing={0}
          aria-label={t("automation.agentScope.title")}
          value={scope}
          disabled={scopeDisabled}
          onValueChange={(value) => {
            if ((value === "all" || value === "selected") && value !== scope) {
              onScopeChange(value);
            }
          }}
        >
          <ToggleGroupItem value="all">
            {t("automation.agentScope.all")}
          </ToggleGroupItem>
          <ToggleGroupItem value="selected">
            {t("automation.agentScope.selected")}
          </ToggleGroupItem>
        </ToggleGroup>
      </div>

      {scope === "selected" && (
        <Collapsible open={open} onOpenChange={onOpenChange}>
          <CollapsibleTrigger asChild>
            <button
              type="button"
              className="flex w-full items-center justify-between gap-3 border-t border-border/70 px-4 py-2 text-left text-[12.5px] transition-colors outline-none hover:bg-[var(--control-hover)] focus-visible:bg-[var(--control-focus)]"
            >
              <span className="flex min-w-0 items-center gap-2">
                {assignedAgents.length > 0 ? (
                  <>
                    <span className="flex items-center -space-x-1">
                      {assignedAgents.slice(0, 4).map((agent) => (
                        <span
                          key={agent.id}
                          className="rounded-full ring-1 ring-background"
                        >
                          <AgentAvatar agent={agent} size="xs" />
                        </span>
                      ))}
                    </span>
                    <span className="truncate text-foreground/85 tabular-nums">
                      {t("automation.assignedAgents", {
                        count: assignedAgents.length,
                      })}
                    </span>
                  </>
                ) : (
                  <span className="truncate text-muted-foreground">
                    {t("automation.noAssignedAgents")}
                  </span>
                )}
              </span>
              <span className="inline-flex shrink-0 items-center gap-1 text-xs text-muted-foreground">
                {t(
                  open
                    ? "automation.collapseAgents"
                    : "automation.manageAgents",
                )}
                {open ? (
                  <ChevronDown className="size-3.5" aria-hidden="true" />
                ) : (
                  <ChevronRight className="size-3.5" aria-hidden="true" />
                )}
              </span>
            </button>
          </CollapsibleTrigger>
          <CollapsibleContent>
            <div className="divide-y divide-border/70 border-t border-border/70 bg-background">
              {activeAgents.length > 1 && onBatchToggle && !disabled && (
                <div className="flex items-center justify-end gap-1 bg-muted/25 px-3 py-1.5">
                  <Button
                    type="button"
                    size="xs"
                    variant="ghost"
                    className="h-6 px-2 text-[11.5px]"
                    disabled={batchPending || allEligibleChecked}
                    onClick={() => onBatchToggle(true)}
                  >
                    {t("automation.agentScope.selectAll")}
                  </Button>
                  <Button
                    type="button"
                    size="xs"
                    variant="ghost"
                    className="h-6 px-2 text-[11.5px]"
                    disabled={batchPending || assignedAgents.length === 0}
                    onClick={() => onBatchToggle(false)}
                  >
                    {t("automation.agentScope.clearAll")}
                  </Button>
                </div>
              )}
              {activeAgents.length === 0 ? (
                <p className="px-4 py-3 text-xs text-muted-foreground">
                  {t("mcp.detail.noAgents")}
                </p>
              ) : (
                activeAgents.map((agent) => {
                  const runtime = providerById.get(agent.profile.provider);
                  const mcpSupported = !runtime || runtime.capabilities.mcp;
                  const note = agentNote?.(agent, runtime);
                  return (
                    <div
                      key={agent.id}
                      className="flex items-center justify-between gap-3 px-4 py-2.5"
                    >
                      <div className="flex min-w-0 flex-1 items-center gap-2.5">
                        <AgentAvatar agent={agent} size="sm" />
                        <div className="min-w-0 flex-1">
                          <div className="truncate text-[13px] font-medium">
                            {agent.name}
                          </div>
                          <div className="truncate text-xs text-muted-foreground">
                            {runtime?.name ?? agent.profile.provider}
                            {!mcpSupported &&
                              ` · ${t("mcp.runtimeUnsupported")}`}
                            {mcpSupported && note ? ` · ${note}` : ""}
                          </div>
                        </div>
                      </div>
                      <Switch
                        size="sm"
                        aria-label={t("automation.toggleAgent", {
                          agent: agent.name,
                        })}
                        checked={isChecked(agent)}
                        disabled={
                          disabled || !mcpSupported || isPending(agent.id)
                        }
                        onCheckedChange={(enabled) => onToggle(agent, enabled)}
                      />
                    </div>
                  );
                })
              )}
            </div>
          </CollapsibleContent>
        </Collapsible>
      )}
    </div>
  );
}
