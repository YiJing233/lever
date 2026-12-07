import { useEffect, useId, useMemo, useState } from "react";
import { useMutation } from "@tanstack/react-query";
import { useTranslation } from "react-i18next";
import {
  AlertCircle,
  Check,
  Globe,
  KeyRound,
  Loader2,
  Plus,
  Terminal,
  Trash2,
} from "lucide-react";
import { toast } from "sonner";
import type {
  Agent,
  MCPServer,
  MCPServerInput,
  Overview,
  ProviderInfo,
} from "@/api/types.gen";
import { api, queryClient } from "@/api/client";
import { ErrorNotice } from "@/components/common";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Checkbox } from "@/components/ui/checkbox";
import {
  Dialog,
  DialogClose,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { Switch } from "@/components/ui/switch";
import { Textarea } from "@/components/ui/textarea";
import { ToggleGroup, ToggleGroupItem } from "@/components/ui/toggle-group";
import { AgentAvatar } from "@/features/agents/AgentAvatar";
import {
  formatArgsLine,
  formatTokenCount,
  looksLikeSecretKey,
  parseMcpServersJson,
  sanitizeMcpId,
  splitArgsLine,
} from "./mcpPresets";
import {
  createMcpServer,
  mcpServersQuery,
  probeMcpServer,
  updateMcpServer,
} from "./mcpQuery";

type AddMode = "json" | "form";

type KvRow = {
  id: number;
  key: string;
  value: string;
  secret: boolean;
  savedSecret?: boolean;
};

let nextKvId = 1;
const makeRow = (partial?: Partial<Omit<KvRow, "id">>): KvRow => ({
  id: nextKvId++,
  key: "",
  value: "",
  secret: false,
  ...partial,
});

function rowsFromServer(server?: MCPServer): KvRow[] {
  if (!server) return [];
  const rows: KvRow[] = [];
  const plain = server.transport === "http" ? server.headers : server.env;
  const secretKeys =
    server.transport === "http"
      ? server.secretHeaderKeys
      : server.secretEnvKeys;
  for (const [key, value] of Object.entries(plain ?? {})) {
    rows.push(makeRow({ key, value, secret: false }));
  }
  for (const key of secretKeys ?? []) {
    rows.push(makeRow({ key, value: "", secret: true, savedSecret: true }));
  }
  rows.sort((a, b) => a.key.localeCompare(b.key));
  return rows;
}

export function McpServerDialog({
  open,
  onOpenChange,
  editing,
  initialAssignServer,
  existingIds,
  agents = [],
  providers = [],
  onSaved,
}: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  editing?: MCPServer;
  /** When set, opens directly on Step 2 (auto-probe + select Agents) for a newly imported server. */
  initialAssignServer?: MCPServer;
  existingIds: ReadonlySet<string>;
  agents?: Agent[];
  providers?: ProviderInfo[];
  onSaved?: (server: MCPServer) => void;
}) {
  const { t } = useTranslation();
  const baseId = useId();
  const isEditing = !!editing;

  const [step, setStep] = useState<"config" | "assign">("config");
  const [assignedServers, setAssignedServers] = useState<MCPServer[]>([]);
  const [selectedAgentIds, setSelectedAgentIds] = useState<Set<string>>(
    () => new Set(),
  );
  const [probingAssign, setProbingAssign] = useState(false);

  const [mode, setMode] = useState<AddMode>(isEditing ? "form" : "json");
  const [jsonText, setJsonText] = useState("");
  const [name, setName] = useState("");
  const [description, setDescription] = useState("");
  const [serverId, setServerId] = useState("");
  const [idTouched, setIdTouched] = useState(false);
  const [transport, setTransport] = useState<"stdio" | "http">("http");
  const [command, setCommand] = useState("");
  const [argsLine, setArgsLine] = useState("");
  const [url, setUrl] = useState("");
  const [rows, setRows] = useState<KvRow[]>([]);
  const [initialSecretKeys, setInitialSecretKeys] = useState<string[]>([]);
  const [validationError, setValidationError] = useState<string | null>(null);

  const activeAgents = useMemo(
    () => agents.filter((item) => !item.archived),
    [agents],
  );
  const providerById = useMemo(
    () => new Map(providers.map((item) => [item.id, item])),
    [providers],
  );

  function startAssignStep(created: MCPServer[]) {
    setAssignedServers(created);
    setSelectedAgentIds(new Set());
    setStep("assign");
    if (created.length === 1) {
      const target = created[0];
      setProbingAssign(true);
      void probeMcpServer(target.id)
        .then((probed) => {
          setAssignedServers([probed]);
          queryClient.setQueryData<MCPServer[]>(
            mcpServersQuery.queryKey,
            (prev) =>
              prev?.map((item) => (item.id === probed.id ? probed : item)),
          );
        })
        .catch(() => {})
        .finally(() => setProbingAssign(false));
    }
  }

  useEffect(() => {
    if (!open) return;
    setValidationError(null);
    setProbingAssign(false);
    if (initialAssignServer) {
      startAssignStep([initialAssignServer]);
      return;
    }
    setStep("config");
    setAssignedServers([]);
    setSelectedAgentIds(new Set());
    if (editing) {
      setMode("form");
      setName(editing.name);
      setDescription(editing.description ?? "");
      setServerId(editing.id);
      setIdTouched(true);
      setTransport(editing.transport);
      setCommand(editing.command ?? "");
      setArgsLine(formatArgsLine(editing.args));
      setUrl(editing.url ?? "");
      setRows(rowsFromServer(editing));
      setInitialSecretKeys(
        editing.transport === "http"
          ? [...(editing.secretHeaderKeys ?? [])]
          : [...(editing.secretEnvKeys ?? [])],
      );
    } else {
      setMode("json");
      setJsonText("");
      setName("");
      setDescription("");
      setServerId("");
      setIdTouched(false);
      setTransport("http");
      setCommand("");
      setArgsLine("");
      setUrl("");
      setRows([]);
      setInitialSecretKeys([]);
    }
  }, [open, editing, initialAssignServer]);

  const parsedJson = useMemo(() => parseMcpServersJson(jsonText), [jsonText]);

  const saveFormMutation = useMutation({
    mutationFn: (input: MCPServerInput) =>
      editing ? updateMcpServer(editing.id, input) : createMcpServer(input),
    onSuccess: (saved) => {
      void queryClient.invalidateQueries({ queryKey: mcpServersQuery.queryKey });
      if (editing) {
        toast.success(t("mcp.toast.updated", { name: saved.name }));
        onSaved?.(saved);
        onOpenChange(false);
        return;
      }
      toast.success(t("mcp.toast.created", { name: saved.name }));
      if (activeAgents.length > 0) {
        startAssignStep([saved]);
      } else {
        onSaved?.(saved);
        onOpenChange(false);
      }
    },
  });

  const saveJsonMutation = useMutation({
    mutationFn: async (inputs: MCPServerInput[]) => {
      const created: MCPServer[] = [];
      for (const item of inputs) {
        created.push(await createMcpServer(item));
      }
      return created;
    },
    onSuccess: (created) => {
      void queryClient.invalidateQueries({ queryKey: mcpServersQuery.queryKey });
      toast.success(t("mcp.toast.imported", { count: created.length }));
      if (activeAgents.length > 0 && created.length > 0) {
        startAssignStep(created);
      } else {
        if (created.length === 1) onSaved?.(created[0]);
        onOpenChange(false);
      }
    },
  });

  const assignAgentsMutation = useMutation({
    mutationFn: async () => {
      const serverIds = assignedServers.map((s) => s.id);
      const targets = activeAgents.filter((a) => selectedAgentIds.has(a.id));
      const updated: Agent[] = [];
      for (const agent of targets) {
        const current = agent.profile.mcpServers ?? [];
        const next = [...current];
        for (const sid of serverIds) {
          if (!next.includes(sid)) next.push(sid);
        }
        const saved = await api<Agent>(
          `/agents/${encodeURIComponent(agent.id)}`,
          {
            ...agent,
            profile: { ...agent.profile, mcpServers: next },
          },
          "PUT",
        );
        updated.push(saved);
      }
      return updated;
    },
    onSuccess: async (savedAgents) => {
      if (savedAgents.length > 0) {
        const byId = new Map(savedAgents.map((a) => [a.id, a]));
        await queryClient.cancelQueries({ queryKey: ["overview"] });
        queryClient.setQueryData<Overview>(
          ["overview"],
          (data) =>
            data && {
              ...data,
              agents: data.agents.map((item) => byId.get(item.id) ?? item),
            },
        );
        void queryClient.invalidateQueries({ queryKey: ["overview"] });
        toast.success(
          t("mcp.toast.assignedAgents", { count: savedAgents.length }),
        );
      }
      if (assignedServers.length === 1) onSaved?.(assignedServers[0]);
      onOpenChange(false);
    },
    onError: (err) => {
      toast.error(err instanceof Error ? err.message : t("common.error"));
    },
  });

  const busy =
    saveFormMutation.isPending ||
    saveJsonMutation.isPending ||
    assignAgentsMutation.isPending;
  const activeError = saveFormMutation.error ?? saveJsonMutation.error;

  function submitForm() {
    setValidationError(null);
    const trimmedName = name.trim();
    const trimmedDesc = description.replace(/[\r\n]+/g, " ").trim();
    const id = (editing ? editing.id : sanitizeMcpId(serverId || name)).trim();
    if (!trimmedName) {
      setValidationError(t("mcp.error.nameRequired"));
      return;
    }
    if (!id || id === "lever") {
      setValidationError(
        t(id === "lever" ? "mcp.error.reservedId" : "mcp.error.invalidId"),
      );
      return;
    }
    if (!editing && existingIds.has(id)) {
      setValidationError(t("mcp.error.duplicateId", { id }));
      return;
    }

    const plain: Record<string, string> = {};
    const secrets: Record<string, string> = {};
    const keptSecrets = new Set<string>();
    const seenKeys = new Set<string>();

    for (const row of rows) {
      const k = row.key.trim();
      if (!k && !row.value) continue;
      if (!k) {
        setValidationError(t("mcp.error.keyRequired"));
        return;
      }
      const normKey = transport === "http" ? k.toLowerCase() : k;
      if (seenKeys.has(normKey)) {
        setValidationError(t("mcp.error.duplicateKey", { key: k }));
        return;
      }
      seenKeys.add(normKey);
      if (row.secret) {
        if (row.value) {
          secrets[k] = row.value;
          keptSecrets.add(k);
        } else if (row.savedSecret) {
          keptSecrets.add(k);
        }
      } else {
        plain[k] = row.value;
      }
    }

    const clearSecrets = editing
      ? initialSecretKeys.filter((k) => !keptSecrets.has(k))
      : [];

    if (transport === "stdio") {
      const cmd = command.trim();
      if (!cmd) {
        setValidationError(t("mcp.error.commandRequired"));
        return;
      }
      saveFormMutation.mutate({
        id,
        name: trimmedName,
        description: trimmedDesc || undefined,
        transport: "stdio",
        enabled: editing ? editing.enabled : true,
        command: cmd,
        args: splitArgsLine(argsLine),
        env: Object.keys(plain).length ? plain : undefined,
        secretEnv: Object.keys(secrets).length ? secrets : undefined,
        clearSecrets: clearSecrets.length ? clearSecrets : undefined,
      });
    } else {
      const endpoint = url.trim();
      if (!/^https?:\/\/\S+$/i.test(endpoint)) {
        setValidationError(t("mcp.error.invalidUrl"));
        return;
      }
      saveFormMutation.mutate({
        id,
        name: trimmedName,
        description: trimmedDesc || undefined,
        transport: "http",
        enabled: editing ? editing.enabled : true,
        url: endpoint,
        headers: Object.keys(plain).length ? plain : undefined,
        secretHeaders: Object.keys(secrets).length ? secrets : undefined,
        clearSecrets: clearSecrets.length ? clearSecrets : undefined,
      });
    }
  }

  function submitJson() {
    if (!parsedJson.entries?.length) return;
    const conflict = parsedJson.entries.find((e) =>
      existingIds.has(e.input.id),
    );
    if (conflict) {
      setValidationError(t("mcp.error.duplicateId", { id: conflict.input.id }));
      return;
    }
    setValidationError(null);
    saveJsonMutation.mutate(parsedJson.entries.map((e) => e.input));
  }

  const singleAssigned =
    assignedServers.length === 1 ? assignedServers[0] : undefined;

  return (
    <Dialog open={open} onOpenChange={(next) => !busy && onOpenChange(next)}>
      <DialogContent className="max-h-[85vh] max-w-xl overflow-y-auto">
        {step === "assign" ? (
          <>
            <DialogHeader>
              <DialogTitle>{t("mcp.assign.title")}</DialogTitle>
              <DialogDescription>
                {singleAssigned
                  ? t("mcp.assign.descSingle", { name: singleAssigned.name })
                  : t("mcp.assign.descMulti", {
                      count: assignedServers.length,
                    })}
              </DialogDescription>
            </DialogHeader>

            {singleAssigned && (
              <div
                className={
                  singleAssigned.probe?.ok
                    ? "flex items-center gap-2 rounded-lg border border-[color-mix(in_srgb,var(--status-positive)_28%,transparent)] bg-[color-mix(in_srgb,var(--status-positive)_10%,transparent)] px-3 py-2 text-xs text-foreground"
                    : singleAssigned.probe && !singleAssigned.probe.ok
                      ? "flex items-start gap-2 rounded-lg border border-border bg-muted/40 px-3 py-2 text-xs text-destructive"
                      : "flex items-center gap-2 rounded-lg border border-border bg-muted/40 px-3 py-2 text-xs text-muted-foreground"
                }
              >
                {probingAssign ? (
                  <>
                    <Loader2 className="size-3.5 shrink-0 animate-spin" />
                    <span>{t("mcp.assign.probing")}</span>
                  </>
                ) : singleAssigned.probe?.ok ? (
                  <>
                    <Check className="size-3.5 shrink-0 text-[var(--status-positive)]" />
                    <span className="tabular-nums">
                      {t("mcp.assign.probePassed", {
                        count: singleAssigned.probe.toolCount,
                        tokens: formatTokenCount(
                          singleAssigned.probe.estimatedTokens,
                        ),
                      })}
                    </span>
                  </>
                ) : singleAssigned.probe?.error ? (
                  <>
                    <AlertCircle className="mt-0.5 size-3.5 shrink-0" />
                    <span className="break-all">
                      {t("mcp.assign.probeWarn", {
                        error: singleAssigned.probe.error,
                      })}
                    </span>
                  </>
                ) : null}
              </div>
            )}

            <div className="panel-surface divide-y divide-border overflow-hidden rounded-lg">
              {activeAgents.map((agent) => {
                const runtime = providerById.get(agent.profile.provider);
                const mcpSupported = !runtime || runtime.capabilities.mcp;
                const checked = selectedAgentIds.has(agent.id);
                return (
                  <div
                    key={agent.id}
                    className="flex items-center justify-between gap-3 px-3.5 py-2.5"
                  >
                    <div className="flex min-w-0 flex-1 items-center gap-2.5">
                      <AgentAvatar agent={agent} size="sm" />
                      <div className="min-w-0 flex-1">
                        <div className="truncate text-[13px] font-medium">
                          {agent.name}
                        </div>
                        <div className="truncate text-xs text-muted-foreground">
                          {runtime?.name ?? agent.profile.provider}
                          {!mcpSupported && ` · ${t("mcp.runtimeUnsupported")}`}
                        </div>
                      </div>
                    </div>
                    <Switch
                      size="sm"
                      checked={checked}
                      disabled={busy || !mcpSupported}
                      aria-label={t("mcp.toggleAgent", {
                        agent: agent.name,
                        server: singleAssigned?.name ?? "MCP",
                      })}
                      onCheckedChange={(on) =>
                        setSelectedAgentIds((prev) => {
                          const next = new Set(prev);
                          if (on) next.add(agent.id);
                          else next.delete(agent.id);
                          return next;
                        })
                      }
                    />
                  </div>
                );
              })}
            </div>

            {singleAssigned?.probe?.ok &&
              singleAssigned.probe.estimatedTokens >= 4000 && (
                <p className="text-xs text-muted-foreground">
                  {t("mcp.detail.tokenBudgetHint")}
                </p>
              )}

            <DialogFooter>
              <Button
                type="button"
                variant="ghost"
                disabled={busy}
                onClick={() => {
                  if (singleAssigned) onSaved?.(singleAssigned);
                  onOpenChange(false);
                }}
              >
                {t("mcp.assign.skip")}
              </Button>
              <Button
                type="button"
                disabled={busy}
                onClick={() => assignAgentsMutation.mutate()}
              >
                {selectedAgentIds.size > 0
                  ? t("mcp.assign.finishWithCount", {
                      count: selectedAgentIds.size,
                    })
                  : t("mcp.assign.finish")}
              </Button>
            </DialogFooter>
          </>
        ) : (
          <>
            <DialogHeader>
              <DialogTitle>
                {t(isEditing ? "mcp.dialog.editTitle" : "mcp.dialog.addTitle")}
              </DialogTitle>
              <DialogDescription>
                {t(isEditing ? "mcp.dialog.editDesc" : "mcp.dialog.addDesc")}
              </DialogDescription>
            </DialogHeader>

            {!isEditing && (
              <ToggleGroup
                type="single"
                variant="outline"
                size="sm"
                spacing={0}
                aria-label={t("mcp.dialog.mode")}
                value={mode}
                onValueChange={(value) => {
                  if (value === "json" || value === "form") {
                    setMode(value);
                    setValidationError(null);
                    saveFormMutation.reset();
                    saveJsonMutation.reset();
                  }
                }}
              >
                <ToggleGroupItem value="json">
                  {t("mcp.dialog.modeJson")}
                </ToggleGroupItem>
                <ToggleGroupItem value="form">
                  {t("mcp.dialog.modeForm")}
                </ToggleGroupItem>
              </ToggleGroup>
            )}

            {mode === "json" && !isEditing && (
              <div className="flex flex-col gap-3">
                <Label
                  htmlFor={`${baseId}-json`}
                  className="text-xs font-medium"
                >
                  {t("mcp.json.label")}
                </Label>
                <Textarea
                  id={`${baseId}-json`}
                  rows={8}
                  spellCheck={false}
                  className="font-mono text-xs"
                  value={jsonText}
                  onChange={(e) => {
                    setJsonText(e.target.value);
                    setValidationError(null);
                  }}
                  placeholder={`{\n  "mcpServers": {\n    "my-server": {\n      "url": "https://mcp.example.com/mcp",\n      "headers": { "Authorization": "Bearer <token>" }\n    }\n  }\n}`}
                />
                {jsonText.trim() !== "" && parsedJson.error && (
                  <div className="flex items-center gap-2 rounded-md border border-border px-3 py-2 text-xs text-muted-foreground">
                    <AlertCircle className="size-3.5 shrink-0" />
                    <span>{t(`mcp.json.err.${parsedJson.error}`)}</span>
                  </div>
                )}
                {parsedJson.entries && parsedJson.entries.length > 0 && (
                  <div className="panel-surface divide-y divide-border overflow-hidden rounded-lg">
                    <div className="px-3 py-2 text-xs font-medium text-muted-foreground">
                      {t("mcp.json.preview", {
                        count: parsedJson.entries.length,
                      })}
                    </div>
                    {parsedJson.entries.map(({ input, secretKeys }) => {
                      const exists = existingIds.has(input.id);
                      return (
                        <div
                          key={input.id}
                          className="flex flex-col gap-0.5 px-3 py-2"
                        >
                          <div className="flex flex-wrap items-center gap-1.5">
                            <span className="text-[13px] font-medium">
                              {input.name}
                            </span>
                            <Badge
                              variant="outline"
                              className="font-mono text-[10px]"
                            >
                              {input.id}
                            </Badge>
                            <Badge variant="secondary" className="text-[10px]">
                              {input.transport === "http" ? "HTTP" : "Stdio"}
                            </Badge>
                            {exists && (
                              <Badge
                                variant="destructive"
                                className="text-[10px]"
                              >
                                {t("mcp.json.exists")}
                              </Badge>
                            )}
                          </div>
                          <span className="truncate font-mono text-[11px] text-muted-foreground">
                            {input.transport === "http"
                              ? input.url
                              : [input.command, ...(input.args ?? [])].join(
                                  " ",
                                )}
                          </span>
                          {secretKeys.length > 0 && (
                            <span className="flex flex-wrap items-center gap-1 text-[11px] text-muted-foreground">
                              <KeyRound className="size-3 shrink-0" />
                              {t("mcp.json.detectedSecrets", {
                                keys: secretKeys.join(", "),
                              })}
                            </span>
                          )}
                        </div>
                      );
                    })}
                  </div>
                )}
              </div>
            )}

            {mode === "form" && (
              <form
                id={`${baseId}-form`}
                className="flex flex-col gap-3.5"
                onSubmit={(e) => {
                  e.preventDefault();
                  submitForm();
                }}
              >
                <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
                  <div className="flex flex-col gap-1.5">
                    <Label htmlFor={`${baseId}-name`} className="text-xs">
                      {t("mcp.form.name")}
                    </Label>
                    <Input
                      id={`${baseId}-name`}
                      value={name}
                      maxLength={100}
                      disabled={busy}
                      placeholder={t("mcp.form.namePlaceholder")}
                      onChange={(e) => {
                        const next = e.target.value;
                        setName(next);
                        if (!idTouched && !isEditing) {
                          setServerId(sanitizeMcpId(next));
                        }
                      }}
                    />
                  </div>
                  <div className="flex flex-col gap-1.5">
                    <Label htmlFor={`${baseId}-id`} className="text-xs">
                      {t("mcp.form.id")}
                    </Label>
                    <Input
                      id={`${baseId}-id`}
                      className="font-mono text-xs"
                      value={serverId}
                      maxLength={64}
                      disabled={busy || isEditing}
                      spellCheck={false}
                      placeholder="my-server"
                      onChange={(e) => {
                        setIdTouched(true);
                        setServerId(e.target.value.toLowerCase());
                      }}
                    />
                  </div>
                </div>

                <div className="flex flex-col gap-1.5">
                  <Label htmlFor={`${baseId}-desc`} className="text-xs">
                    {t("mcp.form.description")}
                  </Label>
                  <Input
                    id={`${baseId}-desc`}
                    value={description}
                    maxLength={240}
                    disabled={busy}
                    placeholder={t("mcp.form.descriptionPlaceholder")}
                    onChange={(e) => setDescription(e.target.value)}
                  />
                </div>

                <div className="flex flex-col gap-1.5">
                  <Label className="text-xs">{t("mcp.form.transport")}</Label>
                  <ToggleGroup
                    type="single"
                    variant="outline"
                    size="sm"
                    spacing={0}
                    value={transport}
                    disabled={busy}
                    onValueChange={(value) => {
                      if (value === "stdio" || value === "http") {
                        setTransport(value);
                        setRows([]);
                      }
                    }}
                  >
                    <ToggleGroupItem value="http">
                      <Globe className="size-3.5" data-icon="inline-start" />
                      {t("mcp.transport.http")}
                    </ToggleGroupItem>
                    <ToggleGroupItem value="stdio">
                      <Terminal
                        className="size-3.5"
                        data-icon="inline-start"
                      />
                      {t("mcp.transport.stdio")}
                    </ToggleGroupItem>
                  </ToggleGroup>
                </div>

                {transport === "stdio" ? (
                  <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
                    <div className="flex flex-col gap-1.5">
                      <Label htmlFor={`${baseId}-cmd`} className="text-xs">
                        {t("mcp.form.command")}
                      </Label>
                      <Input
                        id={`${baseId}-cmd`}
                        className="font-mono text-xs"
                        value={command}
                        disabled={busy}
                        spellCheck={false}
                        placeholder="npx / uvx / node"
                        onChange={(e) => setCommand(e.target.value)}
                      />
                    </div>
                    <div className="flex flex-col gap-1.5">
                      <Label htmlFor={`${baseId}-args`} className="text-xs">
                        {t("mcp.form.args")}
                      </Label>
                      <Input
                        id={`${baseId}-args`}
                        className="font-mono text-xs"
                        value={argsLine}
                        disabled={busy}
                        spellCheck={false}
                        placeholder="-y @example/mcp-server"
                        onChange={(e) => setArgsLine(e.target.value)}
                      />
                    </div>
                  </div>
                ) : (
                  <div className="flex flex-col gap-1.5">
                    <Label htmlFor={`${baseId}-url`} className="text-xs">
                      {t("mcp.form.url")}
                    </Label>
                    <Input
                      id={`${baseId}-url`}
                      className="font-mono text-xs"
                      value={url}
                      disabled={busy}
                      spellCheck={false}
                      placeholder="https://mcp.example.com/mcp"
                      onChange={(e) => setUrl(e.target.value)}
                    />
                  </div>
                )}

                <div className="flex flex-col gap-2">
                  <div className="flex items-center justify-between gap-2">
                    <Label className="text-xs">
                      {t(
                        transport === "http"
                          ? "mcp.form.headers"
                          : "mcp.form.env",
                      )}
                    </Label>
                    <Button
                      type="button"
                      size="xs"
                      variant="ghost"
                      disabled={busy}
                      onClick={() => setRows((prev) => [...prev, makeRow()])}
                    >
                      <Plus data-icon="inline-start" />
                      {t("mcp.form.addPair")}
                    </Button>
                  </div>
                  {rows.length === 0 ? (
                    <p className="text-xs text-muted-foreground">
                      {t("mcp.form.noPairs")}
                    </p>
                  ) : (
                    <div className="flex flex-col gap-2">
                      {rows.map((row) => (
                        <div
                          key={row.id}
                          className="flex flex-wrap items-center gap-2 sm:flex-nowrap"
                        >
                          <Input
                            className="font-mono text-xs sm:w-40"
                            value={row.key}
                            disabled={busy}
                            spellCheck={false}
                            aria-label={t("mcp.form.key")}
                            placeholder={
                              transport === "http" ? "Authorization" : "API_KEY"
                            }
                            onChange={(e) => {
                              const nextKey = e.target.value;
                              setRows((prev) =>
                                prev.map((item) =>
                                  item.id === row.id
                                    ? {
                                        ...item,
                                        key: nextKey,
                                        secret:
                                          item.savedSecret ||
                                          item.secret ||
                                          looksLikeSecretKey(nextKey),
                                      }
                                    : item,
                                ),
                              );
                            }}
                          />
                          <Input
                            className="min-w-0 flex-1 font-mono text-xs"
                            type={row.secret ? "password" : "text"}
                            value={row.value}
                            disabled={busy}
                            autoComplete="new-password"
                            spellCheck={false}
                            aria-label={t("mcp.form.value")}
                            placeholder={
                              row.savedSecret
                                ? t("mcp.form.secretSavedPlaceholder")
                                : row.secret
                                  ? t("mcp.form.secretPlaceholder")
                                  : t("mcp.form.valuePlaceholder")
                            }
                            onChange={(e) => {
                              const nextVal = e.target.value;
                              setRows((prev) =>
                                prev.map((item) =>
                                  item.id === row.id
                                    ? { ...item, value: nextVal }
                                    : item,
                                ),
                              );
                            }}
                          />
                          <label className="flex shrink-0 items-center gap-1.5 text-xs text-muted-foreground">
                            <Checkbox
                              checked={row.secret}
                              disabled={busy}
                              onCheckedChange={(checked) => {
                                const isSecret = checked === true;
                                setRows((prev) =>
                                  prev.map((item) =>
                                    item.id === row.id
                                      ? {
                                          ...item,
                                          secret: isSecret,
                                          savedSecret: isSecret
                                            ? item.savedSecret
                                            : false,
                                        }
                                      : item,
                                  ),
                                );
                              }}
                            />
                            {t("mcp.form.secret")}
                          </label>
                          <Button
                            type="button"
                            size="icon-xs"
                            variant="ghost"
                            disabled={busy}
                            aria-label={t("common.delete")}
                            onClick={() =>
                              setRows((prev) =>
                                prev.filter((item) => item.id !== row.id),
                              )
                            }
                          >
                            <Trash2 />
                          </Button>
                        </div>
                      ))}
                    </div>
                  )}
                  <p className="text-[11px] text-muted-foreground">
                    {t("mcp.form.secretStorageHint")}
                  </p>
                </div>
              </form>
            )}

            {validationError && (
              <div className="flex items-center gap-2 rounded-md border border-destructive/30 bg-destructive/5 px-3 py-2 text-xs text-destructive">
                <AlertCircle className="size-3.5 shrink-0" />
                <span>{validationError}</span>
              </div>
            )}
            {activeError && <ErrorNotice error={activeError} />}

            <DialogFooter>
              <DialogClose asChild>
                <Button type="button" variant="ghost" disabled={busy}>
                  {t("common.cancel")}
                </Button>
              </DialogClose>
              {mode === "json" && !isEditing ? (
                <Button
                  type="button"
                  disabled={busy || !parsedJson.entries?.length}
                  onClick={submitJson}
                >
                  {t("mcp.json.import", {
                    count: parsedJson.entries?.length ?? 0,
                  })}
                </Button>
              ) : (
                <Button
                  type="submit"
                  form={`${baseId}-form`}
                  disabled={busy}
                >
                  {t(isEditing ? "common.save" : "mcp.form.create")}
                </Button>
              )}
            </DialogFooter>
          </>
        )}
      </DialogContent>
    </Dialog>
  );
}
