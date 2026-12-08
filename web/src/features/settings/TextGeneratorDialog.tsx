import { useCallback, useEffect, useId, useMemo, useRef, useState } from "react";
import { Command } from "cmdk";
import { Check, ChevronDown, Loader2, RefreshCw, Search } from "lucide-react";
import { useTranslation } from "react-i18next";
import { toast } from "sonner";
import type {
  TextGenerator,
  TextGeneratorInput,
  TextGeneratorModel,
  TextGeneratorProbe,
} from "@/api/types.gen";
import { Button } from "@/components/ui/button";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import { FieldError } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import {
  InputGroup,
  InputGroupAddon,
  InputGroupInput,
} from "@/components/ui/input-group";
import { Label } from "@/components/ui/label";
import {
  Popover,
  PopoverContent,
  PopoverTrigger,
} from "@/components/ui/popover";
import { ToggleGroup, ToggleGroupItem } from "@/components/ui/toggle-group";
import { cn } from "@/lib/utils";
import {
  findPreset,
  isAutoFetchableBaseUrl,
  isInsecureRemoteHttpUrl,
  isLoopbackHostname,
  isValidTextGeneratorBaseUrl,
  normalizeBaseUrl,
  pickPreferredTextModel,
  TEXT_GENERATOR_PRESETS,
  type TextGeneratorPresetId,
} from "./textGenerationPresets";
import {
  createTextGenerator,
  listTextGeneratorModels,
  testTextGenerator,
  updateTextGenerator,
} from "./textGenerationQuery";

type ModelsFetchStatus = "idle" | "loaded" | "empty" | "error";

function isLoopbackUrl(raw: string): boolean {
  try {
    return isLoopbackHostname(new URL(raw).hostname);
  } catch {
    return false;
  }
}

export function TextGeneratorDialog({
  open,
  editing,
  initialPreset = "openrouter",
  cachedModels,
  onOpenChange,
  onModelsLoaded,
  onSaved,
}: {
  open: boolean;
  editing?: TextGenerator;
  initialPreset?: TextGeneratorPresetId;
  cachedModels?: readonly TextGeneratorModel[];
  onOpenChange: (open: boolean) => void;
  onModelsLoaded?: (generatorId: string, models: TextGeneratorModel[]) => void;
  onSaved: (
    saved: TextGenerator,
    isNew: boolean,
    fetchedModels?: TextGeneratorModel[],
  ) => void;
}) {
  const { t } = useTranslation();
  const isNew = !editing;
  const nameId = useId();
  const baseUrlId = useId();
  const apiKeyId = useId();
  const modelId = useId();

  const [preset, setPreset] = useState<TextGeneratorPresetId>("openrouter");
  const [name, setName] = useState("");
  const [protocol, setProtocol] = useState<"openai_compatible" | "anthropic">(
    "openai_compatible",
  );
  const [baseUrl, setBaseUrl] = useState("");
  const [apiKey, setApiKey] = useState("");
  const [clearApiKey, setClearApiKey] = useState(false);
  const [defaultModel, setDefaultModel] = useState("");
  const [enabled, setEnabled] = useState(true);
  const [fetchedModels, setFetchedModels] = useState<TextGeneratorModel[]>([]);
  const [fetchingModels, setFetchingModels] = useState(false);
  const [fetchStatus, setFetchStatus] = useState<ModelsFetchStatus>("idle");
  const [fetchError, setFetchError] = useState<string | null>(null);
  const [modelPickerOpen, setModelPickerOpen] = useState(false);
  const [modelQuery, setModelQuery] = useState("");
  const [testing, setTesting] = useState(false);
  const [saving, setSaving] = useState(false);
  const [probe, setProbe] = useState<TextGeneratorProbe | null>(null);
  const [submitError, setSubmitError] = useState<string | null>(null);
  const [activeSessionKey, setActiveSessionKey] = useState("");

  const dialogSessionKey = open
    ? `${editing?.id ?? "new"}:${initialPreset}`
    : "";

  const modelTouchedRef = useRef(false);
  const defaultModelRef = useRef(defaultModel);
  defaultModelRef.current = defaultModel;
  const nameRef = useRef(name);
  nameRef.current = name;
  const cachedModelsRef = useRef(cachedModels);
  cachedModelsRef.current = cachedModels;
  const onModelsLoadedRef = useRef(onModelsLoaded);
  onModelsLoadedRef.current = onModelsLoaded;
  const fetchSeqRef = useRef(0);
  const fetchAbortRef = useRef<AbortController | null>(null);
  const lastFetchedKeyRef = useRef<string | null>(null);

  const abortInFlightFetch = useCallback(() => {
    fetchSeqRef.current += 1;
    fetchAbortRef.current?.abort();
    fetchAbortRef.current = null;
  }, []);

  useEffect(() => {
    if (!open) {
      abortInFlightFetch();
      setActiveSessionKey("");
      setModelPickerOpen(false);
      setModelQuery("");
      return;
    }
    abortInFlightFetch();
    const initialCached = cachedModelsRef.current;
    if (editing) {
      const resolvedPreset = (
        editing.preset || "custom"
      ) as TextGeneratorPresetId;
      setPreset(resolvedPreset);
      setName(editing.name);
      setProtocol(editing.protocol);
      setBaseUrl(editing.baseUrl);
      setApiKey("");
      setClearApiKey(false);
      setDefaultModel(editing.defaultModel ?? "");
      setEnabled(editing.enabled);
      const hasCached = Boolean(initialCached && initialCached.length > 0);
      setFetchedModels(hasCached ? [...initialCached!] : []);
      setFetchStatus(hasCached ? "loaded" : "idle");
      setProbe(editing.probe ?? null);
      modelTouchedRef.current = Boolean(editing.defaultModel?.trim());
      lastFetchedKeyRef.current = hasCached
        ? [
            editing.id,
            editing.protocol,
            normalizeBaseUrl(editing.baseUrl),
            editing.hasApiKey ? "saved-key" : "no-key",
          ].join("\0")
        : null;
    } else {
      const def = findPreset(initialPreset);
      setPreset(def.id);
      setName(def.id === "custom" ? "" : def.label);
      setProtocol(def.protocol);
      setBaseUrl(def.baseUrl);
      setApiKey("");
      setClearApiKey(false);
      setDefaultModel(def.defaultModel);
      setEnabled(true);
      setFetchedModels([]);
      setFetchStatus("idle");
      setProbe(null);
      modelTouchedRef.current = false;
      lastFetchedKeyRef.current = null;
    }
    setFetchError(null);
    setSubmitError(null);
    setModelPickerOpen(false);
    setModelQuery("");
    setTesting(false);
    setSaving(false);
    setFetchingModels(false);
    setActiveSessionKey(dialogSessionKey);
  }, [open, editing, initialPreset, dialogSessionKey, abortInFlightFetch]);

  useEffect(() => abortInFlightFetch, [abortInFlightFetch]);

  const activePreset = useMemo(() => findPreset(preset), [preset]);
  const trimmedUrl = baseUrl.trim();
  const normalizedUrl = useMemo(
    () => normalizeBaseUrl(trimmedUrl),
    [trimmedUrl],
  );
  const trimmedKey = apiKey.trim();
  const urlValid = isValidTextGeneratorBaseUrl(trimmedUrl);
  const urlInvalid = trimmedUrl.length > 0 && !urlValid;
  const insecureHttp = !urlInvalid && isInsecureRemoteHttpUrl(trimmedUrl);
  const baseUrlChanged =
    Boolean(editing) &&
    normalizedUrl !== normalizeBaseUrl(editing?.baseUrl ?? "");
  const keyBlockedByUrlChange =
    Boolean(editing?.hasApiKey) &&
    baseUrlChanged &&
    !trimmedKey &&
    !clearApiKey;
  const hasEffectiveKey =
    trimmedKey.length > 0 ||
    (Boolean(editing?.hasApiKey) && !clearApiKey && !baseUrlChanged);
  const isUnchangedEditing =
    Boolean(editing) &&
    !baseUrlChanged &&
    !trimmedKey &&
    !clearApiKey &&
    protocol === editing?.protocol;

  const canManualFetch = urlValid && !keyBlockedByUrlChange;
  const canAutoFetch =
    open &&
    canManualFetch &&
    isAutoFetchableBaseUrl(trimmedUrl) &&
    (hasEffectiveKey || !activePreset.needsKey || isLoopbackUrl(trimmedUrl));

  const connectionFetchKey = useMemo(
    () =>
      [
        editing?.id ?? "new",
        protocol,
        normalizedUrl,
        clearApiKey
          ? "cleared"
          : trimmedKey
            ? `key:${trimmedKey}`
            : editing?.hasApiKey && !baseUrlChanged
              ? "saved-key"
              : "no-key",
      ].join("\0"),
    [editing?.id, editing?.hasApiKey, protocol, normalizedUrl, clearApiKey, trimmedKey, baseUrlChanged],
  );

  const runFetchModels = useCallback(
    async ({
      manual,
      targetKey,
    }: {
      manual: boolean;
      targetKey: string;
    }) => {
      abortInFlightFetch();
      const seq = fetchSeqRef.current;
      const controller = new AbortController();
      fetchAbortRef.current = controller;

      setFetchingModels(true);
      setFetchError(null);
      try {
        const input =
          editing && isUnchangedEditing
            ? { id: editing.id, refresh: manual }
            : {
                id: editing?.id,
                config: {
                  name: nameRef.current.trim(),
                  preset,
                  protocol,
                  baseUrl: trimmedUrl,
                  apiKey: trimmedKey || undefined,
                  clearApiKey: clearApiKey || undefined,
                  defaultModel: defaultModelRef.current.trim() || undefined,
                  enabled,
                },
                refresh: manual,
              };
        const list = await listTextGeneratorModels(input, controller.signal);
        if (seq !== fetchSeqRef.current || controller.signal.aborted) return;

        lastFetchedKeyRef.current = targetKey;
        setFetchedModels(list);
        setFetchStatus(list.length > 0 ? "loaded" : "empty");
        setFetchError(null);
        if (editing && isUnchangedEditing) {
          onModelsLoadedRef.current?.(editing.id, list);
        }

        if (list.length > 0) {
          const curModel = defaultModelRef.current.trim();
          const curInList =
            curModel !== "" && list.some((item) => item.id === curModel);
          if (
            (!curModel && (!modelTouchedRef.current || manual)) ||
            (isNew && !modelTouchedRef.current && !curInList)
          ) {
            const picked = pickPreferredTextModel(list);
            if (picked) {
              setDefaultModel(picked);
              setProbe(null);
            }
          }
        }

        if (manual) {
          if (list.length > 0) {
            toast.success(t("textModels.modelsLoaded", { count: list.length }));
          } else {
            toast.info(t("textModels.modelsEmptyHint"));
          }
        }
      } catch (err) {
        if (
          seq !== fetchSeqRef.current ||
          controller.signal.aborted ||
          (err instanceof DOMException && err.name === "AbortError")
        ) {
          return;
        }
        lastFetchedKeyRef.current = targetKey;
        const message = err instanceof Error ? err.message : String(err);
        setFetchedModels([]);
        setFetchStatus("error");
        setFetchError(message);
        if (manual) {
          toast.error(message);
        }
      } finally {
        if (seq === fetchSeqRef.current) {
          setFetchingModels(false);
        }
      }
    },
    [
      abortInFlightFetch,
      editing,
      isUnchangedEditing,
      isNew,
      preset,
      protocol,
      trimmedUrl,
      trimmedKey,
      clearApiKey,
      enabled,
      t,
    ],
  );

  useEffect(() => {
    if (!open || activeSessionKey !== dialogSessionKey) return;
    if (lastFetchedKeyRef.current === connectionFetchKey) return;

    // Connection settings changed relative to what was last fetched: clear stale models.
    abortInFlightFetch();
    setFetchingModels(false);
    setFetchedModels([]);
    setFetchStatus("idle");
    setFetchError(null);

    if (!canAutoFetch) {
      return;
    }

    const delayMs = isUnchangedEditing ? 0 : 450;
    const timer = window.setTimeout(() => {
      void runFetchModels({ manual: false, targetKey: connectionFetchKey });
    }, delayMs);

    return () => {
      window.clearTimeout(timer);
    };
  }, [
    open,
    activeSessionKey,
    dialogSessionKey,
    connectionFetchKey,
    canAutoFetch,
    isUnchangedEditing,
    abortInFlightFetch,
    runFetchModels,
  ]);

  const baseModelOptions = useMemo<readonly TextGeneratorModel[]>(() => {
    if (fetchedModels.length > 0) return fetchedModels;
    return activePreset.suggestedModels.map((id) => ({ id }));
  }, [fetchedModels, activePreset]);

  const trimmedModelQuery = modelQuery.trim();
  const filteredModelOptions = useMemo(() => {
    const q = trimmedModelQuery.toLocaleLowerCase();
    if (!q) return baseModelOptions;
    return baseModelOptions.filter(
      (item) =>
        item.id.toLocaleLowerCase().includes(q) ||
        (item.name && item.name.toLocaleLowerCase().includes(q)),
    );
  }, [baseModelOptions, trimmedModelQuery]);

  const exactModelMatch =
    Boolean(trimmedModelQuery) &&
    baseModelOptions.some((item) => item.id === trimmedModelQuery);

  function selectModel(nextModel: string) {
    modelTouchedRef.current = true;
    setDefaultModel(nextModel);
    setProbe(null);
    setModelPickerOpen(false);
    setModelQuery("");
  }

  function applyPreset(nextId: TextGeneratorPresetId) {
    const next = findPreset(nextId);
    abortInFlightFetch();
    lastFetchedKeyRef.current = null;
    modelTouchedRef.current = false;
    setPreset(next.id);
    setName(next.id === "custom" ? "" : next.label);
    setProtocol(next.protocol);
    setBaseUrl(next.baseUrl);
    setDefaultModel(next.defaultModel);
    setFetchedModels([]);
    setFetchStatus("idle");
    setFetchError(null);
    setFetchingModels(false);
    setProbe(null);
    setSubmitError(null);
  }

  function buildPayload(): TextGeneratorInput {
    return {
      name: name.trim(),
      preset,
      protocol,
      baseUrl: trimmedUrl,
      apiKey: trimmedKey || undefined,
      clearApiKey: clearApiKey || undefined,
      defaultModel: defaultModel.trim() || undefined,
      enabled,
    };
  }

  async function handleManualFetchModels() {
    setSubmitError(null);
    if (!urlValid) {
      setSubmitError(t("textModels.error.invalidBaseUrl"));
      return;
    }
    if (keyBlockedByUrlChange) {
      setSubmitError(t("textModels.error.reenterKeyForNewUrl"));
      return;
    }
    await runFetchModels({ manual: true, targetKey: connectionFetchKey });
  }

  async function handleTest() {
    setSubmitError(null);
    if (!urlValid) {
      setSubmitError(t("textModels.error.invalidBaseUrl"));
      return;
    }
    if (keyBlockedByUrlChange) {
      setSubmitError(t("textModels.error.reenterKeyForNewUrl"));
      return;
    }
    setTesting(true);
    try {
      const result = await testTextGenerator({
        id: editing?.id,
        config: buildPayload(),
        model: defaultModel.trim() || undefined,
      });
      setProbe(result.probe);
      if (result.probe.ok) {
        if (!defaultModel.trim() && result.probe.testedModel) {
          setDefaultModel(result.probe.testedModel);
        }
        toast.success(
          t("textModels.testPassed", {
            ms: result.probe.latencyMs ?? 1,
            model: result.probe.testedModel ?? defaultModel.trim(),
          }),
        );
      } else {
        setSubmitError(result.probe.error || t("textModels.testFailed"));
      }
    } catch (err) {
      setSubmitError(err instanceof Error ? err.message : String(err));
    } finally {
      setTesting(false);
    }
  }

  async function handleSubmit(event: React.FormEvent) {
    event.preventDefault();
    setSubmitError(null);
    if (!name.trim()) {
      setSubmitError(t("textModels.error.nameRequired"));
      return;
    }
    if (!urlValid) {
      setSubmitError(t("textModels.error.invalidBaseUrl"));
      return;
    }
    if (!defaultModel.trim()) {
      setSubmitError(t("textModels.error.modelRequired"));
      return;
    }
    setSaving(true);
    try {
      const payload = buildPayload();
      const saved = editing
        ? await updateTextGenerator(editing.id, payload)
        : await createTextGenerator(payload);
      if (fetchedModels.length > 0) {
        onModelsLoadedRef.current?.(saved.id, fetchedModels);
      }
      onSaved(saved, isNew, fetchedModels.length > 0 ? fetchedModels : undefined);
      onOpenChange(false);
    } catch (err) {
      setSubmitError(err instanceof Error ? err.message : String(err));
    } finally {
      setSaving(false);
    }
  }

  const modelStatusNote = (() => {
    if (fetchingModels) {
      return (
        <span className="inline-flex items-center gap-1 text-[11px] text-muted-foreground">
          <Loader2 className="size-3 animate-spin" aria-hidden="true" />
          {t("textModels.dialog.fetchingModels")}
        </span>
      );
    }
    if (fetchStatus === "loaded" && fetchedModels.length > 0) {
      return (
        <span className="text-[11px] tabular-nums text-muted-foreground">
          {t("textModels.modelsLoaded", { count: fetchedModels.length })}
        </span>
      );
    }
    if (fetchStatus === "empty") {
      return (
        <span className="text-[11px] text-muted-foreground">
          {t("textModels.dialog.modelsEmptyShort")}
        </span>
      );
    }
    if (fetchStatus === "error") {
      return (
        <span
          className="text-[11px] text-muted-foreground"
          title={fetchError ?? undefined}
        >
          {t("textModels.dialog.fetchFailedShort")}
        </span>
      );
    }
    return (
      <span className="text-[11px] text-muted-foreground">
        {t("textModels.dialog.defaultModelNote")}
      </span>
    );
  })();

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="sm:max-w-[33rem]">
        <DialogHeader>
          <DialogTitle>
            {isNew
              ? t("textModels.dialog.addTitle")
              : t("textModels.dialog.editTitle", { name: editing.name })}
          </DialogTitle>
          <DialogDescription>
            {t("textModels.dialog.description")}
          </DialogDescription>
        </DialogHeader>

        <form className="flex flex-col gap-4" onSubmit={handleSubmit}>
          {isNew && (
            <div className="flex flex-col gap-1.5">
              <Label>{t("textModels.dialog.preset")}</Label>
              <ToggleGroup
                type="single"
                variant="outline"
                spacing={1}
                className="flex-wrap justify-start"
                value={preset}
                onValueChange={(next) => {
                  if (next) applyPreset(next as TextGeneratorPresetId);
                }}
              >
                {TEXT_GENERATOR_PRESETS.map((item) => (
                  <ToggleGroupItem key={item.id} value={item.id} size="sm">
                    {item.labelKey ? t(item.labelKey) : item.label}
                  </ToggleGroupItem>
                ))}
              </ToggleGroup>
            </div>
          )}

          <div className="grid grid-cols-1 gap-3 sm:grid-cols-[minmax(0,1fr)_auto] sm:items-end">
            <div className="flex flex-col gap-1.5">
              <Label htmlFor={nameId}>{t("textModels.dialog.name")}</Label>
              <Input
                id={nameId}
                value={name}
                onChange={(event) => setName(event.target.value)}
                placeholder={t("textModels.dialog.namePlaceholder")}
                maxLength={100}
              />
            </div>
            <div className="flex flex-col gap-1.5">
              <Label>{t("textModels.dialog.protocol")}</Label>
              <ToggleGroup
                type="single"
                variant="outline"
                spacing={1}
                value={protocol}
                onValueChange={(next) => {
                  if (
                    next === "openai_compatible" ||
                    next === "anthropic"
                  ) {
                    setProtocol(next);
                    setProbe(null);
                  }
                }}
              >
                <ToggleGroupItem value="openai_compatible" size="sm">
                  {t("textModels.protocol.openaiCompatible")}
                </ToggleGroupItem>
                <ToggleGroupItem value="anthropic" size="sm">
                  {t("textModels.protocol.anthropic")}
                </ToggleGroupItem>
              </ToggleGroup>
            </div>
          </div>

          <div className="flex flex-col gap-1.5">
            <div className="flex items-center justify-between gap-2">
              <Label htmlFor={baseUrlId}>
                {t("textModels.dialog.baseUrl")}
              </Label>
              <span className="text-[11px] text-muted-foreground">
                {t("textModels.dialog.localhostNote")}
              </span>
            </div>
            <Input
              id={baseUrlId}
              className="font-mono text-xs"
              value={baseUrl}
              onChange={(event) => {
                setBaseUrl(event.target.value);
                setProbe(null);
              }}
              placeholder="https://api.openai.com/v1"
              autoComplete="off"
              spellCheck={false}
            />
            {urlInvalid && (
              <p className="text-xs text-destructive">
                {t("textModels.error.invalidBaseUrl")}
              </p>
            )}
            {insecureHttp && (
              <p className="text-xs text-[var(--status-attention)]">
                {t("textModels.warning.insecureHttp")}
              </p>
            )}
            {!urlInvalid && keyBlockedByUrlChange && (
              <p className="text-xs text-[var(--status-attention)]">
                {t("textModels.warning.baseUrlChangedKey")}
              </p>
            )}
          </div>

          <div className="flex flex-col gap-1.5">
            <div className="flex items-center justify-between gap-2">
              <Label htmlFor={apiKeyId}>{t("textModels.dialog.apiKey")}</Label>
              <span className="text-[11px] text-muted-foreground">
                {activePreset.needsKey
                  ? t("textModels.dialog.apiKeyStoredNote")
                  : t("textModels.dialog.apiKeyOptionalNote")}
              </span>
            </div>
            <div className="flex items-center gap-2">
              <Input
                id={apiKeyId}
                type="password"
                className="font-mono text-xs"
                value={apiKey}
                onChange={(event) => {
                  setApiKey(event.target.value);
                  setClearApiKey(false);
                  setProbe(null);
                }}
                placeholder={
                  editing?.hasApiKey && !clearApiKey && !baseUrlChanged
                    ? t("textModels.dialog.apiKeyPreservedPlaceholder")
                    : "sk-..."
                }
                autoComplete="new-password"
              />
              {editing?.hasApiKey && !clearApiKey && (
                <Button
                  type="button"
                  variant="outline"
                  size="sm"
                  onClick={() => {
                    setClearApiKey(true);
                    setApiKey("");
                    setProbe(null);
                  }}
                >
                  {t("textModels.dialog.clearKey")}
                </Button>
              )}
            </div>
            {clearApiKey && (
              <p className="text-xs text-[var(--status-attention)]">
                {t("textModels.dialog.clearKeyPending")}
              </p>
            )}
          </div>

          <div className="flex flex-col gap-1.5">
            <div className="flex items-center justify-between gap-2">
              <Label htmlFor={modelId}>
                {t("textModels.dialog.defaultModel")}
              </Label>
              {modelStatusNote}
            </div>
            <div className="flex items-center gap-2">
              <Popover
                modal
                open={modelPickerOpen}
                onOpenChange={(next) => {
                  setModelPickerOpen(next);
                  if (!next) setModelQuery("");
                }}
              >
                <PopoverTrigger asChild>
                  <Button
                    id={modelId}
                    type="button"
                    variant="outline"
                    aria-label={t("textModels.dialog.defaultModel")}
                    className="min-w-0 flex-1 justify-between gap-2 font-normal"
                  >
                    {defaultModel.trim() ? (
                      <span className="truncate font-mono text-xs text-foreground">
                        {defaultModel}
                      </span>
                    ) : (
                      <span className="truncate text-xs text-muted-foreground">
                        {fetchingModels
                          ? t("textModels.dialog.fetchingModels")
                          : t("textModels.dialog.modelPlaceholder")}
                      </span>
                    )}
                    <ChevronDown
                      data-icon="inline-end"
                      className="shrink-0 text-muted-foreground"
                    />
                  </Button>
                </PopoverTrigger>
                <PopoverContent
                  align="start"
                  sideOffset={4}
                  aria-label={t("textModels.dialog.defaultModel")}
                  className="flex max-h-[min(18rem,var(--radix-popover-content-available-height))] w-(--radix-popover-trigger-width) min-w-[min(18rem,var(--radix-popover-content-available-width))] p-1"
                >
                  <Command
                    shouldFilter={false}
                    loop
                    className="flex min-h-0 w-full flex-col gap-1"
                    label={t("textModels.searchModelPlaceholder")}
                  >
                    <InputGroup className="shrink-0">
                      <InputGroupAddon>
                        <Search aria-hidden="true" />
                      </InputGroupAddon>
                      <Command.Input
                        asChild
                        value={modelQuery}
                        onValueChange={setModelQuery}
                      >
                        <InputGroupInput
                          aria-label={t("textModels.searchModelPlaceholder")}
                          placeholder={t("textModels.searchModelPlaceholder")}
                          className="font-mono text-xs"
                          spellCheck={false}
                        />
                      </Command.Input>
                    </InputGroup>
                    <Command.List className="min-h-0 overflow-y-auto overscroll-contain py-0.5">
                      {fetchingModels && fetchedModels.length === 0 && (
                        <div className="flex items-center justify-center gap-2 px-2 py-3 text-xs text-muted-foreground">
                          <Loader2
                            className="size-3.5 animate-spin"
                            aria-hidden="true"
                          />
                          <span>{t("textModels.dialog.fetchingModels")}</span>
                        </div>
                      )}

                      {filteredModelOptions.length > 0 && (
                        <div>
                          <div className="px-2 py-1 text-[11px] font-medium text-muted-foreground">
                            {fetchedModels.length > 0
                              ? t("textModels.dialog.availableModels", {
                                  count: fetchedModels.length,
                                })
                              : t("textModels.dialog.suggestedModels")}
                          </div>
                          {filteredModelOptions.map((item) => {
                            const isSelected =
                              defaultModel.trim() === item.id;
                            const showName =
                              Boolean(item.name) && item.name !== item.id;
                            return (
                              <Command.Item
                                key={item.id}
                                value={`model:${item.id}`}
                                className="flex min-h-8 cursor-default items-center justify-between gap-2 rounded-md px-2 py-1.5 text-control data-[selected=true]:bg-control-focus"
                                onSelect={() => selectModel(item.id)}
                              >
                                <span className="min-w-0 flex-1">
                                  <span className="block truncate font-mono text-xs">
                                    {item.id}
                                  </span>
                                  {showName && (
                                    <span className="block truncate text-[11px] text-muted-foreground">
                                      {item.name}
                                    </span>
                                  )}
                                </span>
                                {isSelected && (
                                  <Check
                                    className="size-3.5 shrink-0"
                                    aria-hidden="true"
                                  />
                                )}
                              </Command.Item>
                            );
                          })}
                        </div>
                      )}

                      {trimmedModelQuery && !exactModelMatch && (
                        <div
                          className={cn(
                            filteredModelOptions.length > 0 &&
                              "mt-1 border-t border-[var(--surface-border)] pt-1",
                          )}
                        >
                          <div className="px-2 py-1 text-[11px] font-medium text-muted-foreground">
                            {t("textModels.manualModelGroup")}
                          </div>
                          <Command.Item
                            value={`__custom__:${trimmedModelQuery}`}
                            className="flex min-h-8 cursor-default items-center justify-between gap-2 rounded-md px-2 py-1.5 text-control data-[selected=true]:bg-control-focus"
                            onSelect={() => selectModel(trimmedModelQuery)}
                          >
                            <span className="min-w-0 flex-1 truncate font-mono text-xs">
                              {t("textModels.useCustomModel", {
                                model: trimmedModelQuery,
                              })}
                            </span>
                            <span
                              className="shrink-0 text-[11px] text-muted-foreground"
                              aria-hidden="true"
                            >
                              ↵
                            </span>
                          </Command.Item>
                        </div>
                      )}

                      {!fetchingModels &&
                        filteredModelOptions.length === 0 &&
                        !trimmedModelQuery && (
                          <div className="px-2 py-3 text-center text-xs text-muted-foreground">
                            {fetchError
                              ? fetchError
                              : !urlValid
                                ? t("textModels.dialog.enterUrlToFetch")
                                : activePreset.needsKey && !hasEffectiveKey
                                  ? t("textModels.dialog.enterKeyToFetch")
                                  : t("textModels.noModelsAvailable")}
                          </div>
                        )}
                    </Command.List>
                  </Command>
                </PopoverContent>
              </Popover>
              <Button
                type="button"
                variant="outline"
                disabled={fetchingModels || !canManualFetch}
                title={t("textModels.refreshModels")}
                onClick={() => void handleManualFetchModels()}
              >
                <RefreshCw
                  data-icon="inline-start"
                  className={cn("size-3.5", fetchingModels && "animate-spin")}
                />
                {t("textModels.dialog.fetchModels")}
              </Button>
            </div>
            <p className="text-xs text-muted-foreground">
              {fetchError && !fetchingModels
                ? t("textModels.dialog.fetchErrorHint", { error: fetchError })
                : t("textModels.dialog.modelsOptionalHint")}
            </p>
          </div>

          {submitError && <FieldError>{submitError}</FieldError>}

          <DialogFooter className="flex-wrap items-center justify-between gap-2 sm:justify-between">
            <div className="flex flex-wrap items-center gap-2">
              <Button
                type="button"
                variant="outline"
                size="sm"
                disabled={testing || saving}
                onClick={() => void handleTest()}
              >
                {testing && (
                  <Loader2
                    data-icon="inline-start"
                    className="animate-spin"
                  />
                )}
                {testing
                  ? t("textModels.testing")
                  : t("textModels.testConnection")}
              </Button>
              {probe?.ok && (
                <span className="inline-flex items-center gap-1.5 text-xs tabular-nums text-[var(--status-positive)]">
                  <span
                    className="size-1.5 rounded-full bg-[var(--status-positive)]"
                    aria-hidden="true"
                  />
                  {probe.latencyMs ?? 1} ms · OK
                </span>
              )}
            </div>
            <div className="flex items-center gap-2">
              <Button
                type="button"
                variant="ghost"
                size="sm"
                disabled={saving}
                onClick={() => onOpenChange(false)}
              >
                {t("common.cancel")}
              </Button>
              <Button
                type="submit"
                size="sm"
                disabled={saving || urlInvalid}
              >
                {saving && (
                  <Loader2
                    data-icon="inline-start"
                    className="animate-spin"
                  />
                )}
                {isNew
                  ? t("textModels.addConnection")
                  : t("common.save")}
              </Button>
            </div>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  );
}
