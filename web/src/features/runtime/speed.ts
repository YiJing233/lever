import type { TFunction } from "i18next";
import type { ModelInfo, Selection } from "@/api/types.gen";

export type SpeedTier = "" | "fast" | "ultrafast";
export type NonStandardSpeed = "fast" | "ultrafast";

export function selectionSpeed(
  selection?: { speed?: string; fast?: boolean } | null,
): SpeedTier {
  const raw = selection?.speed?.trim().toLowerCase();
  if (raw === "ultrafast") return "ultrafast";
  if (raw === "fast") return "fast";
  if (raw === "standard" || raw === "default") return "";
  return selection?.fast ? "fast" : "";
}

export function withSpeed<T extends { fast?: boolean; speed?: SpeedTier }>(
  selection: T,
  speed: SpeedTier,
): T {
  const { speed: _ignored, ...rest } = selection;
  return {
    ...rest,
    fast: speed === "fast",
    ...(speed ? { speed } : {}),
  } as T;
}

export function modelSpeeds(model?: ModelInfo | null): NonStandardSpeed[] {
  if (!model || model.requiresVersion) return [];
  const raw = model.speeds?.length ? model.speeds : model.fast ? ["fast"] : [];
  const out: NonStandardSpeed[] = [];
  if (raw.includes("fast") || raw.includes("priority")) out.push("fast");
  if (raw.includes("ultrafast")) out.push("ultrafast");
  return out;
}

export function resolveModelSpeed(
  choice: Pick<Selection, "fast" | "speed">,
  model?: ModelInfo | null,
): SpeedTier {
  const speed = selectionSpeed(choice);
  if (!speed || !model) return "";
  return modelSpeeds(model).includes(speed) ? speed : "";
}

export function speedDisplayLabel(t: TFunction, speed: SpeedTier): string {
  if (speed === "ultrafast") return t("models.ultrafast");
  if (speed === "fast") return t("models.fast");
  return "";
}
