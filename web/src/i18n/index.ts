import { useSyncExternalStore } from "react";
import i18n from "i18next";
import { initReactI18next } from "react-i18next";
import {
  isDesktopApp,
  desktopSystemLocale,
  Appearance,
} from "@/api/desktop";
import { enUS } from "./en-US";
import { zhCN } from "./zh-CN";

export const LANGUAGE_STORAGE_KEY = "lever:language";

export type ResolvedLanguage = "zh-CN" | "en-US";
export type LanguagePreference = "system" | ResolvedLanguage;

export const languages = [
  { value: "zh-CN", label: "简体中文" },
  { value: "en-US", label: "English" },
] as const;

export function normalizeLanguagePreference(
  raw: string | null | undefined,
): LanguagePreference {
  if (raw === "zh-CN" || raw === "en-US") return raw;
  return "system";
}

export function detectSystemLanguage(): ResolvedLanguage {
  const preferred = isDesktopApp()
    ? desktopSystemLocale()
    : typeof navigator !== "undefined"
      ? navigator.language
      : "en-US";
  return preferred.toLowerCase().startsWith("zh") ? "zh-CN" : "en-US";
}

export function resolveLanguage(pref: LanguagePreference): ResolvedLanguage {
  if (pref === "zh-CN" || pref === "en-US") return pref;
  return detectSystemLanguage();
}

function readStoredPreference(): LanguagePreference {
  try {
    return normalizeLanguagePreference(localStorage.getItem(LANGUAGE_STORAGE_KEY));
  } catch {
    return "system";
  }
}

let currentPreference: LanguagePreference = readStoredPreference();
const preferenceListeners = new Set<() => void>();

function notifyPreferenceListeners() {
  for (const listener of preferenceListeners) listener();
}

export function getLanguagePreference(): LanguagePreference {
  return currentPreference;
}

export function subscribeLanguagePreference(listener: () => void): () => void {
  preferenceListeners.add(listener);
  return () => {
    preferenceListeners.delete(listener);
  };
}

export function useLanguagePreference(): LanguagePreference {
  return useSyncExternalStore(
    subscribeLanguagePreference,
    getLanguagePreference,
    getLanguagePreference,
  );
}

const initialLanguage = resolveLanguage(currentPreference);

void i18n.use(initReactI18next).init({
  resources: { "en-US": { translation: enUS }, "zh-CN": { translation: zhCN } },
  lng: initialLanguage,
  fallbackLng: "en-US",
  supportedLngs: languages.map((entry) => entry.value),
  keySeparator: false,
  initAsync: false,
  interpolation: { escapeValue: false },
});

// Every lookup resolves the language hierarchy, and i18next canonicalizes
// each code through Intl.getCanonicalLocales. With fixed resources the result
// only depends on the code, so compute it once. Callers receive a copy
// because i18next mutates its resolved language list.
const languageUtils = i18n.services.languageUtils;
const resolveHierarchy = languageUtils.toResolveHierarchy.bind(languageUtils);
const hierarchies = new Map<string, string[]>();
languageUtils.toResolveHierarchy = (code: unknown, fallback?: unknown) => {
  if (typeof code !== "string" || fallback !== undefined)
    return resolveHierarchy(code, fallback);
  let codes = hierarchies.get(code);
  if (!codes) hierarchies.set(code, (codes = resolveHierarchy(code)));
  return codes!.slice();
};

if (typeof document !== "undefined") {
  document.documentElement.lang = initialLanguage;
}
i18n.on("languageChanged", (value) => {
  if (typeof document !== "undefined") {
    document.documentElement.lang = value;
  }
});

export async function changeLanguage(value: string) {
  const pref = normalizeLanguagePreference(value);
  const resolved = resolveLanguage(pref);
  if (isDesktopApp()) await Appearance.setLanguage(pref);
  currentPreference = pref;
  try {
    localStorage.setItem(LANGUAGE_STORAGE_KEY, pref);
  } catch {
    // Ignore storage write errors in restricted contexts.
  }
  notifyPreferenceListeners();
  if (i18n.language !== resolved) {
    await i18n.changeLanguage(resolved);
  }
}

export function syncLanguageFromStorage(raw: string | null | undefined) {
  const pref = normalizeLanguagePreference(raw);
  const resolved = resolveLanguage(pref);
  if (currentPreference !== pref) {
    currentPreference = pref;
    notifyPreferenceListeners();
  }
  if (i18n.language !== resolved) {
    void i18n.changeLanguage(resolved);
  }
}

if (typeof window !== "undefined") {
  window.addEventListener("languagechange", () => {
    if (currentPreference !== "system") return;
    const resolved = detectSystemLanguage();
    if (i18n.language !== resolved) {
      void i18n.changeLanguage(resolved);
    }
    if (isDesktopApp()) {
      void Appearance.setLanguage("system").catch((error) =>
        console.error("Desktop language sync failed", error),
      );
    }
  });

  window.addEventListener("storage", (event) => {
    if (event.key === LANGUAGE_STORAGE_KEY) {
      syncLanguageFromStorage(event.newValue);
    }
  });
}

if (isDesktopApp()) {
  // Sync stored preference (including "system") to the native desktop shell.
  void Appearance.setLanguage(currentPreference).catch((error) =>
    console.error("Desktop language sync failed", error),
  );
}

export default i18n;
