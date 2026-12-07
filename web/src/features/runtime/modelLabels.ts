import type { TFunction } from "i18next";
import type { ModelInfo } from "@/api/types.gen";

const KNOWN_MODEL_VENDORS = new Set([
  "openai",
  "anthropic",
  "google",
  "deepseek",
  "xai",
  "x-ai",
  "meta",
  "meta-llama",
  "mistral",
  "mistralai",
  "qwen",
  "zhipu",
  "moonshot",
  "moonshotai",
]);

const MODEL_FAMILY_PREFIXES = [
  "chatgpt",
  "deepseek",
  "claude",
  "gemini",
  "gpt",
] as const;

const MODEL_ACRONYMS = new Set(["ai", "api", "oss", "vl", "hd", "xl", "llm"]);
const LOWER_SLUG_RE = /^[a-z0-9][a-z0-9._[\]-]*$/;
const DIGITS_RE = /^\d+$/;
const SINGLE_DIGIT_RE = /^\d$/;
const O_SERIES_RE = /^o\d+$/;
const LETTER_VERSION_RE = /^\p{L}\d[\d.]*$/u;

/**
 * Formats model names compactly to match iOS/Android by removing redundant
 * vendor/family prefixes (e.g. `openai/`, `GPT-`, `Claude `, `Gemini `,
 * `DeepSeek `) and humanizing hyphenated slugs (`gpt-6.2-sol` -> `6.2 Sol`,
 * `Gemini 4 Neon` -> `4 Neon`, `Claude Opus 5.5` -> `Opus 5.5`).
 */
export function compactModelDisplayName(raw: string): string {
  let working = raw.trim();
  if (!working) return working;

  // 1. Strip optional known vendor namespace (e.g. "openai/gpt-6.2-sol").
  const slash = working.lastIndexOf("/");
  if (slash > 0) {
    const vendor = working.slice(0, slash).toLowerCase();
    const tail = working.slice(slash + 1).trim();
    if (tail && KNOWN_MODEL_VENDORS.has(vendor)) {
      working = tail;
    }
  }

  // 2. Strip redundant family prefix when followed by separator and non-empty remainder.
  const lower = working.toLowerCase();
  let strippedPrefix = false;
  for (const prefix of MODEL_FAMILY_PREFIXES) {
    if (lower.startsWith(prefix) && working.length > prefix.length) {
      const sep = working[prefix.length];
      if (sep === "-" || sep === "_" || sep === " ") {
        const remainder = working.slice(prefix.length).replace(/^[-_ ]+/, "");
        if (remainder) {
          working = remainder;
          strippedPrefix = true;
          break;
        }
      }
    }
  }

  // 3. Humanize hyphenated slugs (or single-token lowercase remainders after stripping a prefix)
  //    into spaced display labels.
  const isSlug = !working.includes(" ") && working.includes("-");
  const isLowerSlug = isSlug && working === working.toLowerCase();
  const isLowerSingleAfterStrip =
    strippedPrefix &&
    !working.includes(" ") &&
    working === working.toLowerCase();
  if (
    (strippedPrefix && isSlug) ||
    isLowerSingleAfterStrip ||
    (isLowerSlug && LOWER_SLUG_RE.test(working))
  ) {
    const rawTokens = working.split("-").filter(Boolean);
    const merged: string[] = [];
    for (let i = 0; i < rawTokens.length; ) {
      const cur = rawTokens[i];
      const prev = merged[merged.length - 1];
      const prevIsNumber = prev !== undefined && DIGITS_RE.test(prev);
      if (
        i + 1 < rawTokens.length &&
        !prevIsNumber &&
        SINGLE_DIGIT_RE.test(cur)
      ) {
        const next = rawTokens[i + 1];
        const bracket = next.indexOf("[");
        if (
          SINGLE_DIGIT_RE.test(next) ||
          (bracket === 1 && SINGLE_DIGIT_RE.test(next[0]))
        ) {
          merged.push(`${cur}.${next}`);
          i += 2;
          continue;
        }
      }
      merged.push(cur);
      i += 1;
    }

    const formatted = merged.map((token) => {
      const lowerToken = token.toLowerCase();
      if (MODEL_ACRONYMS.has(lowerToken)) return lowerToken.toUpperCase();
      // Preserve OpenAI o-series lowercase (e.g. o1, o3, o4).
      if (O_SERIES_RE.test(lowerToken)) return lowerToken;
      // Short letter+version markers like v4, v3.5, r1, k2 -> V4, V3.5, R1, K2.
      if (token === lowerToken && LETTER_VERSION_RE.test(token)) {
        return token.slice(0, 1).toUpperCase() + token.slice(1);
      }
      // Preserve tokens starting with a digit (e.g. 6.2, 4, 4o, 5.5[1m]).
      if (SINGLE_DIGIT_RE.test(token[0])) return token;
      // Preserve already-capitalized/mixed-case words; Title-Case all-lowercase words.
      if (token === lowerToken) {
        return token.slice(0, 1).toUpperCase() + token.slice(1);
      }
      return token;
    });
    const joined = formatted.join(" ");
    if (joined) return joined;
  }

  return working;
}

export function modelSearchAliases(model: ModelInfo) {
  const aliases = model.resolvedModel
    ? [model.id, model.resolvedModel]
    : [model.id];
  const compact = compactModelDisplayName(model.name || model.id);
  if (compact && compact !== model.name && !aliases.includes(compact)) {
    aliases.push(compact);
  }
  return aliases;
}

export function modelDescription(
  t: TFunction,
  model: ModelInfo,
  runtime: string,
) {
  if (model.requiresVersion) {
    return t("models.requiresVersion", {
      runtime,
      version: model.requiresVersion,
    });
  }
  return model.resolvedModel && model.resolvedModel !== model.id
    ? `${model.id} → ${model.resolvedModel}`
    : model.id;
}
