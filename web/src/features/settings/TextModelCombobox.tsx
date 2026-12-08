import { useMemo, useState } from "react";
import { Command } from "cmdk";
import { Check, ChevronDown, RefreshCw, Search } from "lucide-react";
import { useTranslation } from "react-i18next";
import type { TextGenerator, TextGeneratorModel } from "@/api/types.gen";
import { Button } from "@/components/ui/button";
import {
  InputGroup,
  InputGroupAddon,
  InputGroupInput,
} from "@/components/ui/input-group";
import {
  Popover,
  PopoverContent,
  PopoverTrigger,
} from "@/components/ui/popover";
import { cn } from "@/lib/utils";
import { findPreset } from "./textGenerationPresets";

export type TextModelPick =
  | { kind: "inherit" }
  | { kind: "off" }
  | { kind: "generator"; generatorId: string; model: string };

function statusDotClass(generator?: TextGenerator): string {
  if (!generator || !generator.enabled) {
    return "border-[1.5px] border-muted-foreground/60 bg-transparent";
  }
  if (generator.probe?.ok) return "bg-[var(--status-positive)]";
  if (generator.probe && !generator.probe.ok) return "bg-destructive";
  return "bg-[var(--status-attention)]";
}

export function TextModelCombobox({
  label,
  generators,
  modelsByGenerator,
  value,
  includeInherit = false,
  inheritLabel,
  disabled = false,
  canRefresh = false,
  refreshingIds,
  onOpenChange,
  onRefreshModels,
  onChange,
  className,
}: {
  label: string;
  generators: readonly TextGenerator[];
  modelsByGenerator: Record<string, readonly TextGeneratorModel[]>;
  value: TextModelPick;
  includeInherit?: boolean;
  inheritLabel?: string;
  disabled?: boolean;
  canRefresh?: boolean;
  refreshingIds?: ReadonlySet<string>;
  onOpenChange?: (open: boolean) => void;
  onRefreshModels?: (generatorId: string) => void;
  onChange: (next: TextModelPick) => void;
  className?: string;
}) {
  const { t } = useTranslation();
  const [open, setOpen] = useState(false);
  const [query, setQuery] = useState("");

  const enabledGenerators = useMemo(
    () => generators.filter((item) => item.enabled),
    [generators],
  );
  const selectedGenerator =
    value.kind === "generator"
      ? generators.find((item) => item.id === value.generatorId)
      : undefined;
  const customTarget =
    (selectedGenerator?.enabled ? selectedGenerator : undefined) ??
    enabledGenerators[0];

  const groupedOptions = useMemo(() => {
    const q = query.trim().toLocaleLowerCase();
    return enabledGenerators
      .map((generator) => {
        const fetched = modelsByGenerator[generator.id] ?? [];
        const suggested = findPreset(generator.preset).suggestedModels;
        const ids = new Map<string, string>();
        if (generator.defaultModel) {
          ids.set(generator.defaultModel, generator.defaultModel);
        }
        if (
          value.kind === "generator" &&
          value.generatorId === generator.id &&
          value.model
        ) {
          ids.set(value.model, value.model);
        }
        for (const item of fetched) {
          ids.set(item.id, item.name || item.id);
        }
        if (fetched.length === 0) {
          for (const modelId of suggested) {
            if (!ids.has(modelId)) ids.set(modelId, modelId);
          }
        }
        const models = Array.from(ids.entries())
          .map(([id, name]) => ({ id, name }))
          .filter(
            (entry) =>
              !q ||
              entry.id.toLocaleLowerCase().includes(q) ||
              entry.name.toLocaleLowerCase().includes(q) ||
              generator.name.toLocaleLowerCase().includes(q),
          );
        return { generator, models };
      })
      .filter((group) => group.models.length > 0);
  }, [enabledGenerators, modelsByGenerator, query, value]);

  const trimmedQuery = query.trim();
  const exactExists =
    Boolean(trimmedQuery) &&
    Boolean(customTarget) &&
    groupedOptions.some(
      (group) =>
        group.generator.id === customTarget?.id &&
        group.models.some((item) => item.id === trimmedQuery),
    );

  const resolvedInheritLabel = inheritLabel ?? t("textModels.followDefault");

  const triggerContent = (() => {
    if (value.kind === "inherit") {
      return (
        <span className="truncate text-muted-foreground">
          {resolvedInheritLabel}
        </span>
      );
    }
    if (value.kind === "off") {
      return (
        <span className="truncate text-muted-foreground">
          {t("textModels.mode.off")}
        </span>
      );
    }
    const modelText = value.model || selectedGenerator?.defaultModel || "";
    return (
      <span className="flex min-w-0 items-center gap-1.5">
        <span
          className={cn(
            "size-1.5 shrink-0 rounded-full",
            statusDotClass(selectedGenerator),
          )}
          aria-hidden="true"
        />
        <span className="shrink-0 font-medium text-foreground">
          {selectedGenerator?.name ?? value.generatorId}
        </span>
        {modelText && (
          <span className="truncate font-mono text-xs text-muted-foreground">
            {modelText}
          </span>
        )}
      </span>
    );
  })();

  const qLower = trimmedQuery.toLocaleLowerCase();
  const showInherit =
    includeInherit &&
    (!qLower || resolvedInheritLabel.toLocaleLowerCase().includes(qLower));
  const showOff =
    includeInherit &&
    (!qLower ||
      t("textModels.mode.off").toLocaleLowerCase().includes(qLower) ||
      "off".includes(qLower));

  return (
    <Popover
      open={open}
      onOpenChange={(next) => {
        setOpen(next);
        if (!next) setQuery("");
        onOpenChange?.(next);
      }}
    >
      <PopoverTrigger asChild>
        <Button
          type="button"
          variant="outline"
          disabled={disabled}
          aria-label={label}
          className={cn(
            "min-w-0 max-w-full justify-between gap-2 font-normal",
            className,
          )}
        >
          {triggerContent}
          <ChevronDown
            data-icon="inline-end"
            className="shrink-0 text-muted-foreground"
          />
        </Button>
      </PopoverTrigger>
      <PopoverContent
        align="end"
        aria-label={label}
        className="flex max-h-[min(22rem,var(--radix-popover-content-available-height))] w-[min(21rem,var(--radix-popover-available-width))] p-1"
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
            <Command.Input asChild value={query} onValueChange={setQuery}>
              <InputGroupInput
                aria-label={t("textModels.searchModelPlaceholder")}
                placeholder={t("textModels.searchModelPlaceholder")}
              />
            </Command.Input>
          </InputGroup>
          <Command.List className="min-h-0 overflow-y-auto overscroll-contain py-0.5">
            {showInherit && (
              <Command.Item
                value="__inherit__"
                className="flex min-h-8 cursor-default items-center justify-between gap-2 rounded-md px-2 py-1.5 text-control data-[selected=true]:bg-control-focus"
                onSelect={() => {
                  setOpen(false);
                  setQuery("");
                  onChange({ kind: "inherit" });
                }}
              >
                <span className="truncate">{resolvedInheritLabel}</span>
                {value.kind === "inherit" && (
                  <Check className="size-3.5 shrink-0" aria-hidden="true" />
                )}
              </Command.Item>
            )}
            {showOff && (
              <Command.Item
                value="__off__"
                className="flex min-h-8 cursor-default items-center justify-between gap-2 rounded-md px-2 py-1.5 text-control data-[selected=true]:bg-control-focus"
                onSelect={() => {
                  setOpen(false);
                  setQuery("");
                  onChange({ kind: "off" });
                }}
              >
                <span className="truncate">{t("textModels.mode.off")}</span>
                {value.kind === "off" && (
                  <Check className="size-3.5 shrink-0" aria-hidden="true" />
                )}
              </Command.Item>
            )}

            {groupedOptions.map(({ generator, models }) => {
              const refreshing = refreshingIds?.has(generator.id) ?? false;
              return (
                <div key={generator.id} className="mt-1 first:mt-0">
                  <div className="flex items-center justify-between gap-2 px-2 py-1 text-[11px] font-medium text-muted-foreground">
                    <span className="truncate">{generator.name}</span>
                    <span className="flex shrink-0 items-center gap-1.5 tabular-nums">
                      {generator.probe?.ok && generator.probe.latencyMs ? (
                        <span>{generator.probe.latencyMs} ms</span>
                      ) : generator.probe && !generator.probe.ok ? (
                        <span className="text-destructive">
                          {t("textModels.status.errorShort")}
                        </span>
                      ) : null}
                      {canRefresh && onRefreshModels && (
                        <button
                          type="button"
                          disabled={refreshing}
                          aria-label={t("textModels.refreshModels")}
                          title={t("textModels.refreshModels")}
                          className="inline-flex size-5 items-center justify-center rounded text-muted-foreground hover:bg-control-hover hover:text-foreground focus-visible:bg-control-focus focus-visible:outline-none disabled:opacity-50"
                          onClick={(event) => {
                            event.preventDefault();
                            event.stopPropagation();
                            onRefreshModels(generator.id);
                          }}
                        >
                          <RefreshCw
                            className={cn("size-3", refreshing && "animate-spin")}
                          />
                        </button>
                      )}
                    </span>
                  </div>
                  {models.map((item) => {
                    const isSelected =
                      value.kind === "generator" &&
                      value.generatorId === generator.id &&
                      value.model === item.id;
                    return (
                      <Command.Item
                        key={`${generator.id}:${item.id}`}
                        value={`${generator.id}:${item.id}`}
                        className="flex min-h-8 cursor-default items-center justify-between gap-2 rounded-md px-2 py-1.5 text-control data-[selected=true]:bg-control-focus"
                        onSelect={() => {
                          setOpen(false);
                          setQuery("");
                          onChange({
                            kind: "generator",
                            generatorId: generator.id,
                            model: item.id,
                          });
                        }}
                      >
                        <span className="min-w-0 flex-1 truncate font-mono text-xs">
                          {item.id}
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
              );
            })}

            {trimmedQuery && customTarget && !exactExists && (
              <div className="mt-1 border-t border-[var(--surface-border)] pt-1">
                <div className="flex items-center justify-between px-2 py-1 text-[11px] font-medium text-muted-foreground">
                  <span>{t("textModels.manualModelGroup")}</span>
                  <span className="truncate">{customTarget.name}</span>
                </div>
                <Command.Item
                  value={`__custom__:${trimmedQuery}`}
                  className="flex min-h-8 cursor-default items-center justify-between gap-2 rounded-md px-2 py-1.5 text-control data-[selected=true]:bg-control-focus"
                  onSelect={() => {
                    setOpen(false);
                    setQuery("");
                    onChange({
                      kind: "generator",
                      generatorId: customTarget.id,
                      model: trimmedQuery,
                    });
                  }}
                >
                  <span className="min-w-0 flex-1 truncate text-xs">
                    {t("textModels.useCustomModel", { model: trimmedQuery })}
                  </span>
                </Command.Item>
              </div>
            )}

            {!showInherit &&
              !showOff &&
              groupedOptions.length === 0 &&
              !(trimmedQuery && customTarget) && (
                <div className="px-2 py-4 text-center text-xs text-muted-foreground">
                  {t("textModels.noModelsAvailable")}
                </div>
              )}
          </Command.List>
        </Command>
      </PopoverContent>
    </Popover>
  );
}
