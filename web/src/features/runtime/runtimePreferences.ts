import { useMemo, useSyncExternalStore } from "react";
import { api } from "../../api/client.ts";
import type { Agent, Selection } from "@/api/types.gen";
import {
  isMeaningfulEffortSource,
  type EffortSource,
} from "./effortMapping.ts";
import { selectionSpeed, withSpeed } from "./speed.ts";

export type RuntimePreferences = {
  provider?: string;
  models: Record<string, Pick<Selection, "model" | "effort" | "fast" | "speed">>;
  favoriteSelections?: Record<string, string>;
  permissions?: Record<string, string>;
  effortHabit?: EffortSource;
};

const changes = new EventTarget();
// Keep the existing key so previously saved model choices still load.
const storageKey = (agentId: string) => `lever:model-preferences:${agentId}`;
const starredModelsKey = (provider: string) =>
  `lever:starred-models:${provider}`;

const rawCache = new Map<string, string | null>();
let preferenceVersion = 0;
let storageListenerAttached = false;

function attachStorageListener() {
  if (storageListenerAttached || typeof window === "undefined") return;
  storageListenerAttached = true;
  window.addEventListener("storage", (event) => {
    if (event.storageArea && event.storageArea !== localStorage) return;
    if (event.key === null) {
      rawCache.clear();
    } else {
      rawCache.delete(event.key);
    }
    preferenceVersion += 1;
    changes.dispatchEvent(new Event("change"));
  });
}

function readStoredRaw(key: string): string | null {
  if (typeof localStorage === "undefined") return null;
  attachStorageListener();
  if (rawCache.has(key)) return rawCache.get(key) ?? null;
  const raw = localStorage.getItem(key);
  rawCache.set(key, raw);
  return raw;
}

function writeStoredRaw(key: string, serialized: string) {
  attachStorageListener();
  rawCache.set(key, serialized);
  if (typeof localStorage !== "undefined") {
    localStorage.setItem(key, serialized);
  }
  preferenceVersion += 1;
}

function parse(raw: string | null): RuntimePreferences | undefined {
  try {
    const saved = raw === null ? undefined : JSON.parse(raw);
    return saved?.models ? saved : undefined;
  } catch {
    return undefined;
  }
}

function subscribe(notify: () => void) {
  attachStorageListener();
  changes.addEventListener("change", notify);
  return () => {
    changes.removeEventListener("change", notify);
  };
}

function getPreferenceVersion() {
  return preferenceVersion;
}

function useStoredPreference(key: string) {
  return useSyncExternalStore(subscribe, () => readStoredRaw(key));
}

function savePreference(key: string, value: unknown) {
  writeStoredRaw(key, JSON.stringify(value));
  changes.dispatchEvent(new Event("change"));
}

export function readRuntimePreferences(agentId: string) {
  if (!agentId || typeof localStorage === "undefined") return undefined;
  return parse(readStoredRaw(storageKey(agentId)));
}

export function agentProfileSelection(
  profile: Pick<
    Agent["profile"],
    "provider" | "model" | "effort" | "fast" | "speed"
  >,
): Selection {
  return withSpeed(
    {
      provider: profile.provider,
      model: profile.model,
      effort: profile.effort ?? "",
      fast: false,
    },
    selectionSpeed(profile),
  );
}

export function selectionForAgentProvider(
  profile: Pick<
    Agent["profile"],
    "provider" | "model" | "effort" | "fast" | "speed"
  >,
  provider: string,
  preferences?: RuntimePreferences,
  previous?: Selection,
): Selection {
  if (previous) {
    return withSpeed(
      {
        provider: previous.provider,
        model: previous.model,
        effort: previous.effort,
        fast: false,
      },
      selectionSpeed(previous),
    );
  }
  const fallback: Selection =
    provider === profile.provider
      ? agentProfileSelection(profile)
      : { provider, model: "", effort: "", fast: false };
  const remembered = preferences?.models[provider];
  return withSpeed(
    {
      provider,
      model: remembered?.model ?? fallback.model,
      effort: remembered?.effort ?? fallback.effort,
      fast: false,
    },
    selectionSpeed(remembered ?? fallback),
  );
}

export function recentAgentSelection(
  profile: Pick<
    Agent["profile"],
    "provider" | "model" | "effort" | "fast" | "speed"
  >,
  preferences?: RuntimePreferences,
): Selection | undefined {
  if (!preferences?.provider) return undefined;
  return selectionForAgentProvider(profile, preferences.provider, preferences);
}

export function useRuntimePreferences(agentId: string) {
  const raw = useStoredPreference(storageKey(agentId));
  return useMemo(() => parse(raw), [raw]);
}

export function useAgentRuntimePreferences(agentIds: string[]) {
  const version = useSyncExternalStore(subscribe, getPreferenceVersion);
  const idsKey = agentIds.join("\0");
  return useMemo(() => {
    void version;
    return idsKey
      ? idsKey.split("\0").map((id) => parse(readStoredRaw(storageKey(id))))
      : [];
  }, [idsKey, version]);
}

function updatePreferences(
  agentId: string,
  update: (previous: RuntimePreferences) => RuntimePreferences,
) {
  const key = storageKey(agentId);
  const previous = parse(readStoredRaw(key)) ?? { models: {} };
  savePreference(key, update(previous));
}

function parseStarredModels(raw: string | null): Set<string> {
  try {
    const ids: unknown = JSON.parse(raw ?? "[]");
    return new Set(
      Array.isArray(ids) ? ids.filter((id) => typeof id === "string") : [],
    );
  } catch {
    return new Set();
  }
}

let starredSyncStarted = false;

function readAllLocalStarredModels(): Record<string, string[]> {
  const out: Record<string, string[]> = {};
  if (typeof localStorage === "undefined") return out;
  const prefix = "lever:starred-models:";
  for (let i = 0; i < localStorage.length; i++) {
    const key = localStorage.key(i);
    if (!key?.startsWith(prefix)) continue;
    const provider = key.slice(prefix.length);
    const list = [...parseStarredModels(localStorage.getItem(key))];
    if (provider && list.length) out[provider] = list;
  }
  return out;
}

function pushAllStarredModelsToServer() {
  if (typeof window === "undefined") return;
  void api("/settings/starred-models", readAllLocalStarredModels(), "PUT").catch(
    () => undefined,
  );
}

function ensureStarredModelsSynced() {
  if (starredSyncStarted || typeof window === "undefined") return;
  starredSyncStarted = true;
  void api<Record<string, string[]>>("/settings/starred-models")
    .then((remote) => {
      const local = readAllLocalStarredModels();
      let changedLocal = false;
      let needsPush = false;
      const merged: Record<string, string[]> = { ...local };
      for (const [provider, ids] of Object.entries(remote ?? {})) {
        const set = new Set(merged[provider] ?? []);
        const before = set.size;
        for (const id of ids) set.add(id);
        if (set.size > before) {
          merged[provider] = [...set];
          writeStoredRaw(
            starredModelsKey(provider),
            JSON.stringify(merged[provider]),
          );
          changedLocal = true;
        }
      }
      for (const [provider, ids] of Object.entries(merged)) {
        const remoteSet = new Set(remote?.[provider] ?? []);
        if (ids.some((id) => !remoteSet.has(id))) {
          needsPush = true;
          break;
        }
      }
      if (changedLocal) changes.dispatchEvent(new Event("change"));
      if (needsPush) pushAllStarredModelsToServer();
    })
    .catch(() => undefined);
}

export function useStarredModels(provider: string) {
  ensureStarredModelsSynced();
  const raw = useStoredPreference(starredModelsKey(provider));
  const starred = useMemo(() => parseStarredModels(raw), [raw]);
  return {
    starred,
    toggleStar: (model: string) => toggleModelStar(provider, model),
  };
}

export function useStarredModelsByProvider(providers: string[]) {
  ensureStarredModelsSynced();
  const version = useSyncExternalStore(subscribe, getPreferenceVersion);
  const providersKey = providers.join("\0");
  return useMemo(() => {
    void version;
    const result = new Map<string, Set<string>>();
    if (!providersKey) return result;
    for (const id of providersKey.split("\0")) {
      result.set(id, parseStarredModels(readStoredRaw(starredModelsKey(id))));
    }
    return result;
  }, [providersKey, version]);
}

export function toggleModelStar(provider: string, model: string) {
  const key = starredModelsKey(provider);
  const next = parseStarredModels(readStoredRaw(key));
  if (next.has(model)) next.delete(model);
  else next.add(model);
  savePreference(key, [...next]);
  pushAllStarredModelsToServer();
}

export function rememberModel(
  agentId: string,
  { provider, model, effort, fast, speed }: Selection,
  fromFavorites?: boolean,
  modelEfforts?: readonly string[],
) {
  const effectiveSpeed = selectionSpeed({ fast, speed });
  updatePreferences(agentId, (previous) => {
    const favoriteSelections = { ...previous.favoriteSelections };
    if (fromFavorites) favoriteSelections[provider] = model;
    else if (fromFavorites === false) delete favoriteSelections[provider];
    const effortHabit =
      effort && isMeaningfulEffortSource(effort, modelEfforts)
        ? {
            effort,
            ...(modelEfforts?.length ? { efforts: [...modelEfforts] } : {}),
          }
        : previous.effortHabit;
    return {
      ...previous,
      provider,
      models: {
        ...previous.models,
        [provider]: withSpeed({ model, effort, fast: false }, effectiveSpeed),
      },
      favoriteSelections,
      effortHabit,
    };
  });
}

export function rememberPermission(
  agentId: string,
  provider: string,
  permission: string,
) {
  updatePreferences(agentId, (previous) => ({
    ...previous,
    permissions: { ...previous.permissions, [provider]: permission },
  }));
}

export function resetModelPreferences(agentId: string) {
  updatePreferences(agentId, (previous) => ({
    ...previous,
    provider: undefined,
    models: {},
    favoriteSelections: undefined,
    effortHabit: undefined,
  }));
}

export function resetPermissionPreference(agentId: string, provider: string) {
  updatePreferences(agentId, (previous) => {
    const permissions = { ...previous.permissions };
    delete permissions[provider];
    return { ...previous, permissions };
  });
}
