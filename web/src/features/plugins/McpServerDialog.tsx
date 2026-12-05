import { useEffect, useId, useMemo, useState } from "react";
import { useMutation } from "@tanstack/react-query";
import { useTranslation } from "react-i18next";
import {
  AlertCircle,
  Globe,
  KeyRound,
  Monitor,
  Plus,
  Terminal,
  Trash2,
  Wrench,
} from "lucide-react";
import { toast } from "sonner";
import type { MCPServer, MCPServerInput } from "@/api/types.gen";
import { queryClient } from "@/api/client";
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
import { Textarea } from "@/components/ui/textarea";
import { ToggleGroup, ToggleGroupItem } from "@/components/ui/toggle-group";
import {
  MCP_PRESETS,
  formatArgsLine,
  looksLikeSecretKey,
  parseMcpServersJson,
  sanitizeMcpId,
  splitArgsLine,
  type McpPreset,
} from "./mcpPresets";
import {
  createMcpServer,
  mcpServersQuery,
  updateMcpServer,
} from "./mcpQuery";

type AddMode = "presets" | "json" | "form";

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

function presetIcon(category: McpPreset["category"]) {
  switch (category) {
    case "browser":
      return <Globe className="size-4 text-muted-foreground" />;
    case "computer":
      return <Monitor className="size-4 text-muted-foreground" />;
    default:
      return <Wrench className="size-4 text-muted-foreground" />;
  }
}

export function McpServerDialog({
  open,
  onOpenChange,
  editing,
  existingIds,
  onSaved,
}: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  editing?: MCPServer;
  existingIds: ReadonlySet<string>;
  onSaved?: (server: MCPServer) => void;
}) {
  const { t } = useTranslation();
  const baseId = useId();
  const isEditing = !!editing;

  const [mode, setMode] = useState<AddMode>(isEditing ? "form" : "presets");
  const [jsonText, setJsonText] = useState("");
  const [name, setName] = useState("");
  const [serverId, setServerId] = useState("");
  const [idTouched, setIdTouched] = useState(false);
  const [transport, setTransport] = useState<"stdio" | "http">("stdio");
  const [command, setCommand] = useState("");
  const [argsLine, setArgsLine] = useState("");
  const [url, setUrl] = useState("");
  const [rows, setRows] = useState<KvRow[]>([]);
  const [initialSecretKeys, setInitialSecretKeys] = useState<string[]>([]);
  const [validationError, setValidationError] = useState<string | null>(null);

  useEffect(() => {
    if (!open) return;
    setValidationError(null);
    if (editing) {
      setMode("form");
      setName(editing.name);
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
      setMode("presets");
      setJsonText("");
      setName("");
      setServerId("");
      setIdTouched(false);
      setTransport("stdio");
      setCommand("");
      setArgsLine("");
      setUrl("");
      setRows([]);
      setInitialSecretKeys([]);
    }
  }, [open, editing]);

  const parsedJson = useMemo(() => parseMcpServersJson(jsonText), [jsonText]);

  const saveFormMutation = useMutation({
    mutationFn: (input: MCPServerInput) =>
      editing ? updateMcpServer(editing.id, input) : createMcpServer(input),
    onSuccess: (saved) => {
      void queryClient.invalidateQueries({ queryKey: mcpServersQuery.queryKey });
      toast.success(
        t(editing ? "mcp.toast.updated" : "mcp.toast.created", {
          name: saved.name,
        }),
      );
      onSaved?.(saved);
      onOpenChange(false);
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
      if (created.length === 1) onSaved?.(created[0]);
      onOpenChange(false);
    },
  });

  const busy = saveFormMutation.isPending || saveJsonMutation.isPending;
  const activeError = saveFormMutation.error ?? saveJsonMutation.error;

  function applyPresetToForm(preset: McpPreset) {
    setMode("form");
    setName(preset.name);
    let candidate = preset.id;
    let suffix = 2;
    while (existingIds.has(candidate)) {
      candidate = `${preset.id}-${suffix++}`;
    }
    setServerId(candidate);
    setIdTouched(true);
    setTransport(preset.transport);
    setCommand(preset.command ?? "");
    setArgsLine(formatArgsLine(preset.args));
    setUrl(preset.url ?? "");
    const presetRows: KvRow[] = [];
    for (const [key, value] of Object.entries(preset.headers ?? {})) {
      presetRows.push(makeRow({ key, value, secret: false }));
    }
    for (const key of preset.secretHeaderKeys ?? []) {
      presetRows.push(makeRow({ key, value: "", secret: true }));
    }
    setRows(presetRows);
    setValidationError(null);
    saveFormMutation.reset();
  }

  function quickAddPreset(preset: McpPreset) {
    if (preset.secretHeaderKeys?.length || existingIds.has(preset.id)) {
      applyPresetToForm(preset);
      return;
    }
    saveFormMutation.reset();
    saveFormMutation.mutate({
      id: preset.id,
      name: preset.name,
      transport: preset.transport,
      enabled: true,
      command: preset.command,
      args: preset.args,
      url: preset.url,
      headers: preset.headers,
    });
  }

  function submitForm() {
    setValidationError(null);
    const trimmedName = name.trim();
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

  function fillJsonExample(preset: McpPreset) {
    const entry =
      preset.transport === "http"
        ? {
            url: preset.url,
            headers: { Authorization: "Bearer <your-token>" },
          }
        : {
            command: preset.command,
            args: preset.args ?? [],
          };
    setJsonText(JSON.stringify({ mcpServers: { [preset.id]: entry } }, null, 2));
    setValidationError(null);
  }

  return (
    <Dialog open={open} onOpenChange={(next) => !busy && onOpenChange(next)}>
      <DialogContent className="max-h-[85vh] max-w-xl overflow-y-auto">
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
              if (value === "presets" || value === "json" || value === "form") {
                setMode(value);
                setValidationError(null);
                saveFormMutation.reset();
                saveJsonMutation.reset();
              }
            }}
          >
            <ToggleGroupItem value="presets">
              {t("mcp.dialog.modePresets")}
            </ToggleGroupItem>
            <ToggleGroupItem value="json">
              {t("mcp.dialog.modeJson")}
            </ToggleGroupItem>
            <ToggleGroupItem value="form">
              {t("mcp.dialog.modeForm")}
            </ToggleGroupItem>
          </ToggleGroup>
        )}

        {mode === "presets" && !isEditing && (
          <div className="panel-surface divide-y divide-border overflow-hidden rounded-lg">
            {MCP_PRESETS.map((preset) => {
              const added = existingIds.has(preset.id);
              const cmdLine =
                preset.transport === "http"
                  ? preset.url
                  : [preset.command, ...(preset.args ?? [])].join(" ");
              return (
                <div
                  key={preset.id}
                  className="flex flex-wrap items-start justify-between gap-3 px-3.5 py-3"
                >
                  <div className="flex min-w-0 flex-1 items-start gap-2.5">
                    <span className="mt-0.5 shrink-0">
                      {presetIcon(preset.category)}
                    </span>
                    <div className="min-w-0 flex-1">
                      <div className="flex flex-wrap items-center gap-1.5">
                        <span className="text-[13px] font-medium">
                          {preset.name}
                        </span>
                        <Badge variant="outline" className="text-[10px]">
                          {t(`mcp.category.${preset.category}`)}
                        </Badge>
                        <Badge variant="secondary" className="text-[10px]">
                          {preset.transport === "http" ? "HTTP" : "Stdio"}
                        </Badge>
                        {added && (
                          <Badge variant="outline" className="text-[10px] text-muted-foreground">
                            {t("mcp.preset.added")}
                          </Badge>
                        )}
                      </div>
                      <p className="mt-0.5 text-xs text-muted-foreground">
                        {t(preset.descriptionKey)}
                      </p>
                      <p className="mt-1 truncate font-mono text-[11px] text-muted-foreground">
                        {cmdLine}
                      </p>
                      {preset.hintKey && (
                        <p className="mt-0.5 text-[11px] text-muted-foreground/90">
                          {t(preset.hintKey)}
                        </p>
                      )}
                    </div>
                  </div>
                  <div className="flex shrink-0 items-center gap-1.5">
                    <Button
                      type="button"
                      size="xs"
                      variant="ghost"
                      disabled={busy}
                      onClick={() => applyPresetToForm(preset)}
                    >
                      {t("mcp.preset.customize")}
                    </Button>
                    <Button
                      type="button"
                      size="xs"
                      variant={added ? "outline" : "default"}
                      disabled={busy}
                      onClick={() => quickAddPreset(preset)}
                    >
                      {preset.secretHeaderKeys?.length
                        ? t("mcp.preset.configure")
                        : added
                          ? t("mcp.preset.addCopy")
                          : t("mcp.preset.add")}
                    </Button>
                  </div>
                </div>
              );
            })}
          </div>
        )}

        {mode === "json" && !isEditing && (
          <div className="flex flex-col gap-3">
            <div className="flex flex-wrap items-center justify-between gap-2">
              <Label htmlFor={`${baseId}-json`} className="text-xs font-medium">
                {t("mcp.json.label")}
              </Label>
              <div className="flex flex-wrap gap-1.5">
                {MCP_PRESETS.slice(0, 3).map((preset) => (
                  <Button
                    key={preset.id}
                    type="button"
                    size="xs"
                    variant="outline"
                    onClick={() => fillJsonExample(preset)}
                  >
                    {preset.name}
                  </Button>
                ))}
              </div>
            </div>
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
              placeholder={`{\n  "mcpServers": {\n    "chrome-devtools": {\n      "command": "npx",\n      "args": ["-y", "chrome-devtools-mcp@latest", "--autoConnect"]\n    }\n  }\n}`}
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
                  {t("mcp.json.preview", { count: parsedJson.entries.length })}
                </div>
                {parsedJson.entries.map(({ input, secretKeys }) => {
                  const exists = existingIds.has(input.id);
                  return (
                    <div key={input.id} className="flex flex-col gap-0.5 px-3 py-2">
                      <div className="flex flex-wrap items-center gap-1.5">
                        <span className="text-[13px] font-medium">
                          {input.name}
                        </span>
                        <Badge variant="outline" className="font-mono text-[10px]">
                          {input.id}
                        </Badge>
                        <Badge variant="secondary" className="text-[10px]">
                          {input.transport === "http" ? "HTTP" : "Stdio"}
                        </Badge>
                        {exists && (
                          <Badge variant="destructive" className="text-[10px]">
                            {t("mcp.json.exists")}
                          </Badge>
                        )}
                      </div>
                      <span className="truncate font-mono text-[11px] text-muted-foreground">
                        {input.transport === "http"
                          ? input.url
                          : [input.command, ...(input.args ?? [])].join(" ")}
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
                  placeholder="Chrome DevTools"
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
                  placeholder="chrome-devtools"
                  onChange={(e) => {
                    setIdTouched(true);
                    setServerId(e.target.value.toLowerCase());
                  }}
                />
              </div>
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
                <ToggleGroupItem value="stdio">
                  <Terminal className="size-3.5" data-icon="inline-start" />
                  {t("mcp.transport.stdio")}
                </ToggleGroupItem>
                <ToggleGroupItem value="http">
                  <Globe className="size-3.5" data-icon="inline-start" />
                  {t("mcp.transport.http")}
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
                    placeholder="npx / agent-browser / cua-driver"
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
                    placeholder="-y chrome-devtools-mcp@latest --autoConnect"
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
                    transport === "http" ? "mcp.form.headers" : "mcp.form.env",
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
          <p className="text-xs text-destructive" role="alert">
            {validationError}
          </p>
        )}
        {activeError && <ErrorNotice error={activeError} />}

        <DialogFooter>
          <DialogClose asChild>
            <Button type="button" variant="ghost" disabled={busy}>
              {t("common.cancel")}
            </Button>
          </DialogClose>
          {mode === "json" && !isEditing && (
            <Button
              type="button"
              disabled={busy || !parsedJson.entries?.length}
              onClick={submitJson}
            >
              {t("mcp.json.import", {
                count: parsedJson.entries?.length ?? 0,
              })}
            </Button>
          )}
          {mode === "form" && (
            <Button type="submit" form={`${baseId}-form`} disabled={busy}>
              {t(isEditing ? "common.save" : "mcp.form.create")}
            </Button>
          )}
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
