import type {
  TextGenerator,
  TextGeneratorModel,
  TextGenerationSettings,
} from "@/api/types.gen";

export type TextGeneratorPresetId =
  | "openrouter"
  | "openai"
  | "anthropic"
  | "deepseek"
  | "ollama"
  | "custom";

export interface TextGeneratorPreset {
  id: TextGeneratorPresetId;
  short: string;
  labelKey?: string;
  label: string;
  hintKey: string;
  protocol: "openai_compatible" | "anthropic";
  baseUrl: string;
  needsKey: boolean;
  defaultModel: string;
  suggestedModels: readonly string[];
}

export const TEXT_GENERATOR_PRESETS: readonly TextGeneratorPreset[] = [
  {
    id: "openrouter",
    short: "OR",
    label: "OpenRouter",
    hintKey: "textModels.preset.openrouter.hint",
    protocol: "openai_compatible",
    baseUrl: "https://openrouter.ai/api/v1",
    needsKey: true,
    defaultModel: "anthropic/claude-haiku-4.5",
    suggestedModels: [
      "anthropic/claude-haiku-4.5",
      "openai/gpt-4.1-mini",
      "openai/gpt-4.1-nano",
      "google/gemini-2.5-flash",
      "deepseek/deepseek-chat-v3",
    ],
  },
  {
    id: "openai",
    short: "OA",
    label: "OpenAI",
    hintKey: "textModels.preset.openai.hint",
    protocol: "openai_compatible",
    baseUrl: "https://api.openai.com/v1",
    needsKey: true,
    defaultModel: "gpt-4.1-mini",
    suggestedModels: ["gpt-4.1-nano", "gpt-4.1-mini", "gpt-4o-mini"],
  },
  {
    id: "anthropic",
    short: "AN",
    label: "Anthropic",
    hintKey: "textModels.preset.anthropic.hint",
    protocol: "anthropic",
    baseUrl: "https://api.anthropic.com/v1",
    needsKey: true,
    defaultModel: "claude-haiku-4-5-20251001",
    suggestedModels: [
      "claude-haiku-4-5-20251001",
      "claude-3-5-haiku-20241022",
    ],
  },
  {
    id: "deepseek",
    short: "DS",
    label: "DeepSeek",
    hintKey: "textModels.preset.deepseek.hint",
    protocol: "openai_compatible",
    baseUrl: "https://api.deepseek.com/v1",
    needsKey: true,
    defaultModel: "deepseek-chat",
    suggestedModels: ["deepseek-chat"],
  },
  {
    id: "ollama",
    short: "OL",
    label: "Ollama",
    hintKey: "textModels.preset.ollama.hint",
    protocol: "openai_compatible",
    baseUrl: "http://localhost:11434/v1",
    needsKey: false,
    defaultModel: "qwen2.5:7b-instruct",
    suggestedModels: [
      "qwen2.5:7b-instruct",
      "qwen3:4b",
      "llama3.2:3b",
      "gemma3:4b",
    ],
  },
  {
    id: "custom",
    short: "API",
    label: "Custom",
    labelKey: "textModels.preset.custom",
    hintKey: "textModels.preset.custom.hint",
    protocol: "openai_compatible",
    baseUrl: "",
    needsKey: false,
    defaultModel: "",
    suggestedModels: [],
  },
];

export const DEFAULT_TEXT_GENERATION_SETTINGS: TextGenerationSettings = {
  default: { mode: "auto" },
  nativeTitlePriority: "generator_first",
  fallbackToRuntime: false,
};

export function findPreset(id?: string): TextGeneratorPreset {
  return (
    TEXT_GENERATOR_PRESETS.find((item) => item.id === id) ??
    TEXT_GENERATOR_PRESETS[TEXT_GENERATOR_PRESETS.length - 1]
  );
}

export function normalizeBaseUrl(raw: string): string {
  const trimmed = raw.trim();
  if (!trimmed) return "";
  try {
    const parsed = new URL(trimmed);
    parsed.pathname = parsed.pathname.replace(/\/+$/, "");
    return parsed.toString();
  } catch {
    return trimmed.replace(/\/+$/, "");
  }
}

export function isValidTextGeneratorBaseUrl(raw: string): boolean {
  const trimmed = raw.trim();
  if (!trimmed || trimmed.length > 2048 || /[\x00\r\n?#]/.test(trimmed)) {
    return false;
  }
  try {
    const parsed = new URL(trimmed);
    return (
      (parsed.protocol === "http:" || parsed.protocol === "https:") &&
      Boolean(parsed.host) &&
      !parsed.username &&
      !parsed.password &&
      !parsed.search &&
      !parsed.hash
    );
  } catch {
    return false;
  }
}

export function isLoopbackHostname(hostname: string): boolean {
  const normalized = hostname.replace(/^\[|\]$/g, "").toLowerCase();
  return (
    normalized === "localhost" ||
    normalized === "127.0.0.1" ||
    normalized === "::1"
  );
}

export function isInsecureRemoteHttpUrl(raw: string): boolean {
  if (!isValidTextGeneratorBaseUrl(raw)) return false;
  try {
    const parsed = new URL(raw.trim());
    return parsed.protocol === "http:" && !isLoopbackHostname(parsed.hostname);
  } catch {
    return false;
  }
}

export function hostLabel(raw: string): string {
  try {
    return new URL(raw.trim()).host || raw;
  } catch {
    return raw;
  }
}

export function referencedRouteKeys(
  settings: TextGenerationSettings,
  generatorId: string,
): Array<"default" | "title"> {
  const refs: Array<"default" | "title"> = [];
  if (
    settings.default.mode === "generator" &&
    settings.default.generatorId === generatorId
  ) {
    refs.push("default");
  }
  if (
    settings.title?.mode === "generator" &&
    settings.title.generatorId === generatorId
  ) {
    refs.push("title");
  }
  return refs;
}

export function isAutoFetchableBaseUrl(raw: string): boolean {
  if (!isValidTextGeneratorBaseUrl(raw)) return false;
  const trimmed = raw.trim();
  const afterScheme = trimmed.replace(/^https?:\/\//i, "");
  const authority = afterScheme.split("/")[0] ?? "";
  if (!authority) return false;
  if (authority.startsWith("[")) return true;
  const colonIdx = authority.lastIndexOf(":");
  const rawHost = (
    colonIdx >= 0 ? authority.slice(0, colonIdx) : authority
  ).toLowerCase();
  const rawPort = colonIdx >= 0 ? authority.slice(colonIdx + 1) : "";
  if (!rawHost || rawHost.endsWith(".")) return false;
  if (rawHost === "localhost") return true;
  if (/^[\d.]+$/.test(rawHost)) {
    return /^\d{1,3}(\.\d{1,3}){3}$/.test(rawHost);
  }
  if (rawHost.includes(".")) {
    const labels = rawHost.split(".");
    const lastLabel = labels[labels.length - 1] ?? "";
    return lastLabel.length >= 2;
  }
  return rawPort.length > 0;
}

const FAST_MODEL_NAME_RE = /haiku|mini|flash|nano|small/i;

export function pickPreferredTextModel(
  models: readonly Pick<TextGeneratorModel, "id">[],
): string {
  const fast = models.find((item) => FAST_MODEL_NAME_RE.test(item.id));
  return fast?.id ?? models[0]?.id ?? "";
}

export function generatorBadgeShort(generator: Pick<TextGenerator, "preset">): string {
  return findPreset(generator.preset).short;
}
