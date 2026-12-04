import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { api, isPeerMode, queryClient } from "@/api/client";
import type { Conversation, SharedConversation } from "@/api/types.gen";
import { sharedConversationKey } from "@/features/chat/sharedConversations";
import { loadSessionCursors } from "./useConversationReadState";

type PinEntry = string | SharedConversation;
type RecentState = {
  pins: PinEntry[];
  cleared: Record<string, number>;
  touched: Record<string, number>;
  clearedMigrated?: boolean;
};
type PendingClearedEntry = {
  sequence: number;
  baseServer: number;
  inFlight: boolean;
  settledAt: number;
  failed: boolean;
};
const storageKey = "lever:recent-conversations";
const legacyClearedKey = "lever:dismissed-agent-activity";
const maxTouchedEntries = 500;
const pendingSettledGraceMs = 2500;
export const pinId = (pin: PinEntry) =>
  typeof pin === "string" ? pin : sharedConversationKey(pin);

function readRecentState(): RecentState {
  const hadLegacyCleared = localStorage.getItem(legacyClearedKey) !== null;
  const cleared = loadSessionCursors(legacyClearedKey);
  const touched: Record<string, number> = {};
  try {
    const saved = JSON.parse(
      localStorage.getItem(storageKey) ?? "null",
    ) as Partial<RecentState> | null;
    for (const [id, sequence] of Object.entries(saved?.cleared ?? {})) {
      if (Number.isSafeInteger(sequence) && sequence >= 0)
        cleared[id] = Math.max(cleared[id] ?? 0, sequence);
    }
    for (const [id, ts] of Object.entries(saved?.touched ?? {})) {
      if (typeof ts === "number" && Number.isFinite(ts) && ts > 0) {
        touched[id] = ts;
      }
    }
    return {
      pins: saved?.pins ?? [],
      cleared,
      touched,
      clearedMigrated: Boolean(saved?.clearedMigrated) && !hadLegacyCleared,
    };
  } catch {
    return { pins: [], cleared, touched, clearedMigrated: false };
  }
}

export function useRecentState() {
  const [state, setState] = useState(readRecentState);
  const stateRef = useRef(state);
  stateRef.current = state;
  const unsaved = useRef<RecentState>(undefined);
  const serverClearedRef = useRef<Record<string, number>>({});
  const pendingClearedRef = useRef<Record<string, PendingClearedEntry>>({});
  const serverPinnedRef = useRef<Record<string, number>>({});
  const pushedPinnedRef = useRef<Record<string, number>>({});
  const lastPinAtRef = useRef(0);
  useEffect(() => {
    const onStorage = (event: StorageEvent) => {
      if (
        event.key !== null &&
        event.key !== storageKey &&
        event.key !== legacyClearedKey
      )
        return;
      unsaved.current = undefined;
      const refreshed = readRecentState();
      stateRef.current = refreshed;
      setState(refreshed);
    };
    window.addEventListener("storage", onStorage);
    return () => window.removeEventListener("storage", onStorage);
  }, []);
  const nextPinTimestamp = useCallback(() => {
    const next = Math.max(Date.now(), lastPinAtRef.current + 1);
    lastPinAtRef.current = next;
    return next;
  }, []);
  const updateState = useCallback(
    (change: (current: RecentState) => RecentState) => {
      const current = unsaved.current ?? stateRef.current;
      const next = change(current);
      if (next === current) return;
      stateRef.current = next;
      try {
        localStorage.setItem(storageKey, JSON.stringify(next));
        localStorage.removeItem(legacyClearedKey);
        unsaved.current = undefined;
      } catch {
        // The current window can still organize the list.
        unsaved.current = next;
      }
      setState(next);
    },
    [],
  );
  const pushClearedMarks = useCallback(
    (items: { sessionId: string; sequence: number }[]) => {
      if (!items.length) return;
      for (const item of items) {
        const existing = pendingClearedRef.current[item.sessionId];
        pendingClearedRef.current[item.sessionId] = {
          sequence: item.sequence,
          baseServer:
            existing?.baseServer ??
            (serverClearedRef.current[item.sessionId] ?? 0),
          inFlight: true,
          settledAt: 0,
          failed: false,
        };
      }
      void api("/sessions/cleared", { items })
        .then(() => {
          const settledAt = Date.now();
          for (const item of items) {
            const cur = pendingClearedRef.current[item.sessionId];
            if (cur && cur.sequence === item.sequence) {
              cur.inFlight = false;
              cur.settledAt = settledAt;
              cur.failed = false;
            }
          }
          void queryClient.invalidateQueries({ queryKey: ["overview"] });
        })
        .catch(() => {
          for (const item of items) {
            const cur = pendingClearedRef.current[item.sessionId];
            if (cur && cur.sequence === item.sequence) {
              cur.inFlight = false;
              cur.settledAt = 0;
              cur.failed = true;
            }
          }
        });
    },
    [],
  );
  const pushPinnedMarks = useCallback(
    (items: { sessionId: string; pinnedAt: number }[]) => {
      if (!items.length) return;
      for (const item of items) {
        pushedPinnedRef.current[item.sessionId] = item.pinnedAt;
      }
      void api("/sessions/pinned", { items }).catch(() => undefined);
    },
    [],
  );
  const syncServerCleared = useCallback(
    (conversations: Conversation[] | undefined) => {
      if (!conversations) return;
      const peerMode = isPeerMode();
      const toPush: { sessionId: string; sequence: number }[] = [];
      updateState((current) => {
        let cleared = current.cleared;
        let touched = current.touched;
        let clearedMigrated = current.clearedMigrated;
        const now = Date.now();
        const activeIds =
          Object.keys(touched).length > maxTouchedEntries
            ? new Set(conversations.map((item) => item.id))
            : undefined;
        for (const item of conversations) {
          const serverSeq = item.clearedSequence ?? 0;
          const prevServer = serverClearedRef.current[item.id] ?? 0;
          serverClearedRef.current[item.id] = serverSeq;
          const hasLocal = Object.hasOwn(cleared, item.id);
          const localSeq = hasLocal ? cleared[item.id] : -1;
          const pending = pendingClearedRef.current[item.id];

          if (pending) {
            if (pending.sequence > 0) {
              if (serverSeq >= pending.sequence) {
                delete pendingClearedRef.current[item.id];
                if (localSeq !== serverSeq) {
                  if (cleared === current.cleared)
                    cleared = { ...current.cleared };
                  cleared[item.id] = serverSeq;
                }
              } else if (pending.failed) {
                if (pending.sequence >= item.unreadSequence) {
                  toPush.push({
                    sessionId: item.id,
                    sequence: pending.sequence,
                  });
                } else {
                  delete pendingClearedRef.current[item.id];
                  if (serverSeq > 0) {
                    if (localSeq !== serverSeq) {
                      if (cleared === current.cleared)
                        cleared = { ...current.cleared };
                      cleared[item.id] = serverSeq;
                    }
                  } else if (hasLocal) {
                    if (cleared === current.cleared)
                      cleared = { ...current.cleared };
                    delete cleared[item.id];
                  }
                }
              } else if (
                !pending.inFlight &&
                pending.settledAt > 0 &&
                now - pending.settledAt >= pendingSettledGraceMs
              ) {
                // Server kept a lower cleared cursor (e.g. running/pinned session).
                delete pendingClearedRef.current[item.id];
                if (serverSeq > 0) {
                  if (localSeq !== serverSeq) {
                    if (cleared === current.cleared)
                      cleared = { ...current.cleared };
                    cleared[item.id] = serverSeq;
                  }
                } else if (hasLocal) {
                  if (cleared === current.cleared)
                    cleared = { ...current.cleared };
                  delete cleared[item.id];
                }
              } else if (localSeq !== pending.sequence) {
                if (cleared === current.cleared)
                  cleared = { ...current.cleared };
                cleared[item.id] = pending.sequence;
              }
            } else {
              // Pending local restore (sequence === 0).
              if (serverSeq === 0) {
                delete pendingClearedRef.current[item.id];
                if (hasLocal) {
                  if (cleared === current.cleared)
                    cleared = { ...current.cleared };
                  delete cleared[item.id];
                }
              } else if (serverSeq > pending.baseServer) {
                // Cleared again on another device after our restore.
                delete pendingClearedRef.current[item.id];
                if (localSeq !== serverSeq) {
                  if (cleared === current.cleared)
                    cleared = { ...current.cleared };
                  cleared[item.id] = serverSeq;
                }
              } else if (pending.failed) {
                toPush.push({ sessionId: item.id, sequence: 0 });
              } else if (
                !pending.inFlight &&
                pending.settledAt > 0 &&
                now - pending.settledAt >= pendingSettledGraceMs
              ) {
                delete pendingClearedRef.current[item.id];
                if (localSeq !== serverSeq) {
                  if (cleared === current.cleared)
                    cleared = { ...current.cleared };
                  cleared[item.id] = serverSeq;
                }
              } else if (hasLocal) {
                if (cleared === current.cleared)
                  cleared = { ...current.cleared };
                delete cleared[item.id];
              }
            }
            continue;
          }

          // One-time migration for legacy localStorage-only cleared cursors in local mode.
          if (
            !peerMode &&
            !current.clearedMigrated &&
            hasLocal &&
            localSeq > serverSeq &&
            localSeq > 0 &&
            localSeq >= item.unreadSequence
          ) {
            toPush.push({ sessionId: item.id, sequence: localSeq });
            continue;
          }

          // Server clearedSequence is authoritative for all non-pending sessions.
          if (serverSeq > 0) {
            if (localSeq !== serverSeq) {
              if (cleared === current.cleared) cleared = { ...current.cleared };
              cleared[item.id] = serverSeq;
            }
          } else if (hasLocal) {
            // Restored from another device (even while Desktop was closed); reset auto-clear clock.
            if (cleared === current.cleared) cleared = { ...current.cleared };
            delete cleared[item.id];
            if (prevServer > 0) {
              if (touched === current.touched) touched = { ...current.touched };
              touched[item.id] = Math.max(touched[item.id] ?? 0, now);
            }
          }
        }
        if (
          !peerMode &&
          !clearedMigrated &&
          (conversations.length > 0 || Object.keys(current.cleared).length === 0)
        ) {
          clearedMigrated = true;
        }
        if (activeIds) {
          for (const id of Object.keys(touched)) {
            if (!activeIds.has(id)) {
              if (touched === current.touched) touched = { ...current.touched };
              delete touched[id];
            }
          }
        }
        if (
          cleared === current.cleared &&
          touched === current.touched &&
          clearedMigrated === current.clearedMigrated
        )
          return current;
        return { ...current, cleared, touched, clearedMigrated };
      });
      if (toPush.length) pushClearedMarks(toPush);
    },
    [pushClearedMarks, updateState],
  );
  const syncServerPinned = useCallback(
    (conversations: Conversation[] | undefined) => {
      if (!conversations) return;
      const toPush: { sessionId: string; pinnedAt: number }[] = [];
      updateState((current) => {
        const localIndex = new Map<string, number>();
        current.pins.forEach((pin, idx) => {
          if (typeof pin === "string") localIndex.set(pin, idx);
        });
        const remoteAdded: { id: string; pinnedAt: number }[] = [];
        const remoteRemoved = new Set<string>();
        for (const item of conversations) {
          const serverPinned = item.pinnedAt ?? 0;
          if (serverPinned > lastPinAtRef.current) {
            lastPinAtRef.current = serverPinned;
          }
          const hadPrev = Object.hasOwn(serverPinnedRef.current, item.id);
          const prevServer = hadPrev
            ? serverPinnedRef.current[item.id]
            : undefined;
          const hasLocal = localIndex.has(item.id);
          const pushed = pushedPinnedRef.current[item.id];
          serverPinnedRef.current[item.id] = serverPinned;

          if (!hadPrev) {
            if (serverPinned > 0) {
              if (!hasLocal && pushed !== 0) {
                remoteAdded.push({ id: item.id, pinnedAt: serverPinned });
              }
              if (pushed === serverPinned)
                delete pushedPinnedRef.current[item.id];
            } else if (hasLocal && pushed === undefined) {
              toPush.push({ sessionId: item.id, pinnedAt: 0 });
            }
          } else if (serverPinned !== prevServer) {
            if (serverPinned > 0) {
              delete pushedPinnedRef.current[item.id];
              if (!hasLocal) {
                remoteAdded.push({ id: item.id, pinnedAt: serverPinned });
              }
            } else {
              if (pushed === 0) {
                delete pushedPinnedRef.current[item.id];
              } else if (hasLocal && !(pushed !== undefined && pushed > 0)) {
                remoteRemoved.add(item.id);
              }
            }
          }
        }
        if (toPush.length > 0) {
          toPush.sort(
            (a, b) =>
              (localIndex.get(a.sessionId) ?? 0) -
              (localIndex.get(b.sessionId) ?? 0),
          );
          const base = Math.max(
            Date.now(),
            lastPinAtRef.current + toPush.length,
          );
          lastPinAtRef.current = base;
          toPush.forEach((entry, idx) => {
            entry.pinnedAt = base - idx;
          });
        }
        if (!remoteAdded.length && !remoteRemoved.size) return current;
        remoteAdded.sort((a, b) => b.pinnedAt - a.pinnedAt);
        const addedIds = new Set(remoteAdded.map((entry) => entry.id));
        const kept = current.pins.filter((pin) => {
          const id = pinId(pin);
          return !remoteRemoved.has(id) && !addedIds.has(id);
        });
        return {
          ...current,
          pins: [...remoteAdded.map((entry) => entry.id), ...kept],
        };
      });
      if (toPush.length) pushPinnedMarks(toPush);
    },
    [pushPinnedMarks, updateState],
  );
  const pinnedIds = useMemo(() => new Set(state.pins.map(pinId)), [state.pins]);
  const setPinned = useCallback(
    (entry: PinEntry, pinned: boolean) => {
      const id = pinId(entry);
      let changed = false;
      updateState((current) => {
        if (current.pins.some((pin) => pinId(pin) === id) === pinned)
          return current;
        changed = true;
        const pin =
          typeof entry === "string"
            ? entry
            : { ...entry, activity: undefined, preview: undefined };
        const touched =
          !pinned && typeof entry === "string"
            ? {
                ...current.touched,
                [entry]: Math.max(current.touched[entry] ?? 0, Date.now()),
              }
            : current.touched;
        return {
          ...current,
          touched,
          pins: pinned
            ? [pin, ...current.pins]
            : current.pins.filter((p) => pinId(p) !== id),
        };
      });
      if (changed && typeof entry === "string") {
        pushPinnedMarks([
          { sessionId: entry, pinnedAt: pinned ? nextPinTimestamp() : 0 },
        ]);
      }
    },
    [nextPinTimestamp, pushPinnedMarks, updateState],
  );
  const touchConversations = useCallback(
    (
      ids: readonly string[],
      { at = Date.now(), minIntervalMs = 0 }: { at?: number; minIntervalMs?: number } = {},
    ) => {
      if (!ids.length || !Number.isFinite(at) || at <= 0) return;
      updateState((current) => {
        let touched = current.touched;
        for (const id of ids) {
          if (!id) continue;
          const prev = touched[id] ?? 0;
          if (at <= prev || at - prev <= minIntervalMs) continue;
          if (touched === current.touched) touched = { ...current.touched };
          touched[id] = at;
        }
        return touched === current.touched ? current : { ...current, touched };
      });
    },
    [updateState],
  );
  const clearConversations = useCallback(
    (items: Pick<Conversation, "id" | "unreadSequence">[]) => {
      const syncItems: { sessionId: string; sequence: number }[] = [];
      updateState((current) => {
        const cleared = { ...current.cleared };
        for (const { id, unreadSequence } of items) {
          const seq = Math.max(cleared[id] ?? 0, unreadSequence, 1);
          cleared[id] = seq;
          syncItems.push({ sessionId: id, sequence: seq });
        }
        return { ...current, cleared };
      });
      if (syncItems.length) pushClearedMarks(syncItems);
    },
    [pushClearedMarks, updateState],
  );
  const restoreConversations = useCallback(
    (ids: readonly string[]) => {
      const unique = Array.from(new Set(ids.filter(Boolean)));
      if (!unique.length) return;
      const now = Date.now();
      updateState((current) => {
        let cleared = current.cleared;
        let touched = current.touched;
        for (const id of unique) {
          if (Object.hasOwn(cleared, id)) {
            if (cleared === current.cleared) cleared = { ...current.cleared };
            delete cleared[id];
          }
          const prev = touched[id] ?? 0;
          if (now > prev) {
            if (touched === current.touched) touched = { ...current.touched };
            touched[id] = now;
          }
        }
        if (cleared === current.cleared && touched === current.touched)
          return current;
        return { ...current, cleared, touched };
      });
      pushClearedMarks(unique.map((sessionId) => ({ sessionId, sequence: 0 })));
    },
    [pushClearedMarks, updateState],
  );
  const restoreConversation = useCallback(
    (id: string) => restoreConversations([id]),
    [restoreConversations],
  );
  return useMemo(
    () => ({
      ...state,
      pinnedIds,
      setPinned,
      touchConversations,
      clearConversations,
      restoreConversation,
      restoreConversations,
      syncServerCleared,
      syncServerPinned,
    }),
    [
      state,
      pinnedIds,
      setPinned,
      touchConversations,
      clearConversations,
      restoreConversation,
      restoreConversations,
      syncServerCleared,
      syncServerPinned,
    ],
  );
}
