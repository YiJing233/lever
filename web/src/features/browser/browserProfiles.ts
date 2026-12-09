import type {
  BrowserImportDomainSummary,
  BrowserProfile,
} from "@/api/desktop";

export const DEFAULT_BROWSER_PROFILE_ID = "default";
export const INCOGNITO_BROWSER_PROFILE_ID = "incognito";
export const BROWSER_PROFILE_MAX_COUNT = 24;
export const BROWSER_PROFILE_NAME_MAX_LENGTH = 48;

export const BUILT_IN_BROWSER_PROFILES: readonly BrowserProfile[] = [
  { id: DEFAULT_BROWSER_PROFILE_ID, name: "Default", kind: "persistent" },
  { id: INCOGNITO_BROWSER_PROFILE_ID, name: "Incognito", kind: "incognito" },
];

const PROFILE_ID_RE = /^[^\p{Cc}]+$/u;

export function isValidBrowserProfileId(id: unknown): id is string {
  return (
    typeof id === "string" &&
    id.length > 0 &&
    id.length <= 64 &&
    id === id.trim() &&
    PROFILE_ID_RE.test(id)
  );
}

export function isBuiltInBrowserProfileId(id: string): boolean {
  return (
    id === DEFAULT_BROWSER_PROFILE_ID || id === INCOGNITO_BROWSER_PROFILE_ID
  );
}

export function sanitizeUserBrowserProfiles(raw: unknown): BrowserProfile[] {
  if (!Array.isArray(raw)) return [];
  const seen = new Set<string>([
    DEFAULT_BROWSER_PROFILE_ID,
    INCOGNITO_BROWSER_PROFILE_ID,
  ]);
  const result: BrowserProfile[] = [];
  for (const item of raw) {
    if (!item || typeof item !== "object") continue;
    const rec = item as { id?: unknown; name?: unknown };
    if (!isValidBrowserProfileId(rec.id) || seen.has(rec.id)) continue;
    const rawName = typeof rec.name === "string" ? rec.name.trim() : "";
    if (!rawName) continue;
    seen.add(rec.id);
    result.push({
      id: rec.id,
      name: rawName.slice(0, BROWSER_PROFILE_NAME_MAX_LENGTH),
      kind: "persistent",
    });
    if (result.length >= BROWSER_PROFILE_MAX_COUNT) break;
  }
  return result;
}

export function resolveBrowserProfiles(
  userProfiles: readonly BrowserProfile[],
): BrowserProfile[] {
  const seen = new Set<string>(BUILT_IN_BROWSER_PROFILES.map((p) => p.id));
  const resolved: BrowserProfile[] = [...BUILT_IN_BROWSER_PROFILES];
  for (const profile of userProfiles) {
    if (seen.has(profile.id)) continue;
    seen.add(profile.id);
    resolved.push({ ...profile, kind: "persistent" });
  }
  return resolved;
}

export function resolvePersistentBrowserProfiles(
  userProfiles: readonly BrowserProfile[],
): BrowserProfile[] {
  return resolveBrowserProfiles(userProfiles).filter(
    (profile) => profile.kind === "persistent",
  );
}

export function resolveDefaultBrowserProfileId(
  userProfiles: readonly BrowserProfile[],
  preferredId: string | undefined,
): string {
  const persistent = resolvePersistentBrowserProfiles(userProfiles);
  if (preferredId && persistent.some((profile) => profile.id === preferredId)) {
    return preferredId;
  }
  return DEFAULT_BROWSER_PROFILE_ID;
}

export function findBrowserProfile(
  profiles: readonly BrowserProfile[],
  id: string | undefined,
): BrowserProfile | undefined {
  if (!id) return undefined;
  return profiles.find((profile) => profile.id === id);
}

export function uniqueBrowserProfileName(
  baseName: string,
  existingProfiles: readonly BrowserProfile[],
): string {
  const trimmed =
    baseName.trim().slice(0, BROWSER_PROFILE_NAME_MAX_LENGTH) || "Profile";
  const taken = new Set(existingProfiles.map((p) => p.name.toLowerCase()));
  if (!taken.has(trimmed.toLowerCase())) return trimmed;
  for (let index = 2; index < 1000; index += 1) {
    const suffix = ` ${index}`;
    const candidate = `${trimmed.slice(0, BROWSER_PROFILE_NAME_MAX_LENGTH - suffix.length)}${suffix}`;
    if (!taken.has(candidate.toLowerCase())) return candidate;
  }
  return trimmed;
}

export function createBrowserProfileId(): string {
  if (
    typeof crypto !== "undefined" &&
    typeof crypto.randomUUID === "function"
  ) {
    return `profile-${crypto.randomUUID()}`;
  }
  return `profile-${Date.now().toString(36)}-${Math.random().toString(36).slice(2, 10)}`;
}

export function extractHostFromUrl(rawUrl: string | undefined): string | null {
  if (!rawUrl) return null;
  try {
    const parsed = new URL(rawUrl);
    if (parsed.protocol !== "http:" && parsed.protocol !== "https:") {
      return null;
    }
    return parsed.hostname.toLowerCase() || null;
  } catch {
    return null;
  }
}

export function parseCustomDomainInput(raw: string): string | null {
  let cleaned = raw.trim().toLowerCase();
  if (!cleaned) return null;
  if (cleaned.startsWith("http://") || cleaned.startsWith("https://")) {
    try {
      cleaned = new URL(cleaned).hostname.toLowerCase();
    } catch {
      return null;
    }
  } else {
    // Strip path/query/port if user pasted "example.com:3000/login".
    cleaned = cleaned.split(/[/?#]/, 1)[0] ?? "";
    if (!cleaned.startsWith("[")) {
      cleaned = cleaned.replace(/:\d+$/, "");
    }
  }
  cleaned = cleaned
    .replace(/^\*+\./, "")
    .replace(/^\.+/, "")
    .replace(/\.+$/, "");
  if (!cleaned || /\s/.test(cleaned)) return null;
  return cleaned;
}

/**
 * Selects source cookie domains that apply to the currently open URL per RFC 6265:
 * visiting `app.example.com` uses cookies stored on `app.example.com` and `.example.com`.
 */
export function defaultDomainsForUrl(
  rawUrl: string | undefined,
  availableDomains: readonly BrowserImportDomainSummary[],
): string[] {
  const currentHost = extractHostFromUrl(rawUrl);
  if (!currentHost) return [];
  const matched: string[] = [];
  for (const entry of availableDomains) {
    const domain = entry.domain.toLowerCase();
    if (currentHost === domain || currentHost.endsWith(`.${domain}`)) {
      matched.push(entry.domain);
    }
  }
  return matched;
}
