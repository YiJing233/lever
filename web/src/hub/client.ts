import type { Identity, Space } from "@/api/hub.gen";
import i18n from "@/i18n";

export interface Account {
  hub: Identity;
  origin?: string;
  tlsPin?: string;
  spaces: Space[];
  userId: string;
  deviceId: string;
  sessionId: string;
}
export interface Transport {
  kind: "web" | "host";
  request<T>(path: string, method?: string, body?: unknown): Promise<T>;
}
export const browserTransport: Transport = {
  kind: "web",
  async request<T>(path: string, method = "GET", body?: unknown) {
    const r = await fetch(path, {
      method,
      credentials: "same-origin",
      headers: {
        "Accept-Language": i18n.resolvedLanguage ?? i18n.language ?? "en-US",
        ...(body === undefined ? {} : { "Content-Type": "application/json" }),
      },
      body: body === undefined ? undefined : JSON.stringify(body),
    });
    if (!r.ok)
      throw new Error(
        r.status === 401
          ? i18n.t("hub.login.required")
          : (await r.text()).trim(),
      );
    return (await r.json()) as T;
  },
};
export function deviceLink(origin: string, code: string, tlsPin?: string) {
  const q = new URLSearchParams({ hub: origin, code });
  if (tlsPin) q.set("tls", tlsPin);
  return "leverdevice://pair?" + q;
}
export function readLocal<T>(key: string, initial: T): T {
  try {
    const raw = localStorage.getItem(key);
    return raw ? (JSON.parse(raw) as T) : initial;
  } catch {
    return initial;
  }
}
export function saveLocal(key: string, value: unknown) {
  try {
    localStorage.setItem(key, JSON.stringify(value));
  } catch {
    /* Storage can be full or unavailable in private mode. */
  }
}
export function clearSaved(hub: string, user: string) {
  const prefix = `lever:hub:${hub}:${user}:`;
  for (const key of Object.keys(localStorage))
    if (key.startsWith(prefix)) localStorage.removeItem(key);
}
