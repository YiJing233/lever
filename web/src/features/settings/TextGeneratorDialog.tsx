import { useEffect, useId, useMemo, useState } from "react";
import { Loader2, RefreshCw } from "lucide-react";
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
import { Label } from "@/components/ui/label";
import { ToggleGroup, ToggleGroupItem } from "@/components/ui/toggle-group";
import { cn } from "@/lib/utils";
import {
  findPreset,
  isInsecureRemoteHttpUrl,
  isValidTextGeneratorBaseUrl,
  normalizeBaseUrl,
  TEXT_GENERATOR_PRESETS,
  type TextGeneratorPresetId,
} from "./textGenerationPresets";
import {
  createTextGenerator,
  fetchTextGeneratorModels,
  testTextGenerator,
  updateTextGenerator,
} from "./textGenerationQuery";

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
  onSaved: (saved: TextGenerator, isNew: boolean) => void;
}) {
  const { t } = useTranslation();
  const isNew = !editing;
  const datalistId = useId();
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
  const [testing, setTesting] = useState(false);
  const [saving, setSaving] = useState(false);
  const [probe, setProbe] = useState<TextGeneratorProbe | null>(null);
  const [submitError, setSubmitError] = useState<string | null>(null);

  useEffect(() => {
    if (!open) return;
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
      setFetchedModels(cachedModels ? [...cachedModels] : []);
      setProbe(editing.probe ?? null);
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
      setProbe(null);
    }
    setSubmitError(null);
    setTesting(false);
    setSaving(false);
    setFetchingModels(false);
  }, [open, editing, initialPreset, cachedModels]);

  const activePreset = useMemo(() => findPreset(preset), [preset]);
  const trimmedUrl = baseUrl.trim();
  const urlInvalid =
    trimmedUrl.length > 0 && !isValidTextGeneratorBaseUrl(trimmedUrl);
  const insecureHttp = !urlInvalid && isInsecureRemoteHttpUrl(trimmedUrl);
  const baseUrlChanged =
    Boolean(editing) &&
    normalizeBaseUrl(trimmedUrl) !== normalizeBaseUrl(editing?.baseUrl ?? "");
  const keyBlockedByUrlChange =
    Boolean(editing?.hasApiKey) &&
    baseUrlChanged &&
    !apiKey.trim() &&
    !clearApiKey;

  const modelSuggestions = useMemo(() => {
    const out = new Set<string>();
    for (const item of fetchedModels) out.add(item.id);
    if (fetchedModels.length === 0) {
      for (const item of activePreset.suggestedModels) out.add(item);
    }
    return Array.from(out);
  }, [fetchedModels, activePreset]);

  function applyPreset(nextId: TextGeneratorPresetId) {
    const next = findPreset(nextId);
    setPreset(next.id);
    setName(next.id === "custom" ? "" : next.label);
    setProtocol(next.protocol);
    setBaseUrl(next.baseUrl);
    setDefaultModel(next.defaultModel);
    setFetchedModels([]);
    setProbe(null);
    setSubmitError(null);
  }

  function buildPayload(): TextGeneratorInput {
    return {
      name: name.trim(),
      preset,
      protocol,
      baseUrl: trimmedUrl,
      apiKey: apiKey.trim() || undefined,
      clearApiKey: clearApiKey || undefined,
      defaultModel: defaultModel.trim() || undefined,
      enabled,
    };
  }

  async function handleFetchModels() {
    if (!editing) return;
    if (baseUrlChanged || apiKey.trim() || clearApiKey || protocol !== editing.protocol) {
      toast.info(t("textModels.dialog.saveBeforeFetchModels"));
      return;
    }
    setFetchingModels(true);
    try {
      const list = await fetchTextGeneratorModels(editing.id, true);
      setFetchedModels(list);
      onModelsLoaded?.(editing.id, list);
      if (list.length > 0) {
        toast.success(t("textModels.modelsLoaded", { count: list.length }));
      } else {
        toast.info(t("textModels.modelsEmptyHint"));
      }
    } catch (err) {
      toast.error(err instanceof Error ? err.message : String(err));
    } finally {
      setFetchingModels(false);
    }
  }

  async function handleTest() {
    setSubmitError(null);
    if (!isValidTextGeneratorBaseUrl(trimmedUrl)) {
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
    if (!isValidTextGeneratorBaseUrl(trimmedUrl)) {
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
      onSaved(saved, isNew);
      onOpenChange(false);
    } catch (err) {
      setSubmitError(err instanceof Error ? err.message : String(err));
    } finally {
      setSaving(false);
    }
  }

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
              <span className="text-[11px] text-muted-foreground">
                {t("textModels.dialog.defaultModelNote")}
              </span>
            </div>
            <div className="flex items-center gap-2">
              <Input
                id={modelId}
                className="font-mono text-xs"
                list={datalistId}
                value={defaultModel}
                onChange={(event) => {
                  setDefaultModel(event.target.value);
                  setProbe(null);
                }}
                placeholder={
                  activePreset.defaultModel || "e.g. anthropic/claude-haiku-4.5"
                }
                autoComplete="off"
                spellCheck={false}
              />
              <datalist id={datalistId}>
                {modelSuggestions.map((item) => (
                  <option key={item} value={item} />
                ))}
              </datalist>
              {editing && (
                <Button
                  type="button"
                  variant="outline"
                  size="sm"
                  disabled={fetchingModels}
                  onClick={() => void handleFetchModels()}
                >
                  <RefreshCw
                    data-icon="inline-start"
                    className={cn(fetchingModels && "animate-spin")}
                  />
                  {t("textModels.dialog.fetchModels")}
                </Button>
              )}
            </div>
            <p className="text-xs text-muted-foreground">
              {t("textModels.dialog.modelsOptionalHint")}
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
