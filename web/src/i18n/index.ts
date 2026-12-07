import i18n from "i18next";
import { initReactI18next } from "react-i18next";
import { isDesktopApp, desktopLocale } from "@/api/desktop";
import { Appearance } from "@/api/desktop";
import { enUS } from "./en-US";
import { zhCN } from "./zh-CN";

export const languages = [
  { value: "zh-CN", label: "简体中文" },
  { value: "en-US", label: "English" },
] as const;

const saved = localStorage.getItem("lever:language");
const preferred = isDesktopApp() ? desktopLocale() : navigator.language;
const language = languages.some((entry) => entry.value === saved)
  ? saved!
  : preferred.startsWith("zh")
    ? "zh-CN"
    : "en-US";

void i18n.use(initReactI18next).init({
  resources: { "en-US": { translation: enUS }, "zh-CN": { translation: zhCN } },
  lng: language,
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
document.documentElement.lang = language;
i18n.on("languageChanged", (value) => {
  document.documentElement.lang = value;
  localStorage.setItem("lever:language", value);
});

export async function changeLanguage(value: string) {
  if (isDesktopApp()) await Appearance.setLanguage(value);
  await i18n.changeLanguage(value);
}

if (isDesktopApp()) {
  // A browser preference may predate the native shell's language setting.
  void Appearance.setLanguage(language).catch((error) =>
    console.error("Desktop language sync failed", error),
  );
}

export default i18n;
