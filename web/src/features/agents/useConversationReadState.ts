import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { api, isPeerMode } from "@/api/client";
import type { Conversation } from "@/api/types.gen";

const storageKey = "lever:read-sessions";

export function loadSessionCursors(key: string): Record<string, number> {
  try {
    const value: unknown = JSON.parse(localStorage.getItem(key) ?? "{}");
    if (!value || typeof value !== "object" || Array.isArray(value)) return {};
    return Object.fromEntries(
      Object.entries(value).filter(
        ([, cursor]) => Number.isSafeInteger(cursor) && cursor >= 0,
      ),
    );
  } catch {
    return {};
  }
}

export function useConversationReadState(
  conversations: Conversation[] | undefined,
  onSessionsRead?: (ids: string[]) => void,
) {
  const [cursors, setCursors] = useState(() => loadSessionCursors(storageKey));
  const [legacy] = useState(() => loadSessionCursors("lever:read-chats"));
  const cursorsRef = useRef(cursors);
  cursorsRef.current = cursors;
  const syncedRef = useRef<Record<string, number>>({});
  const onSessionsReadRef = useRef(onSessionsRead);
  onSessionsReadRef.current = onSessionsRead;
  const hadKnownStateRef = useRef(
    Object.keys(cursors).length > 0 || Object.keys(legacy).length > 0,
  );

  const pushReadMarks = useCallback(
    (items: { sessionId: string; sequence: number }[]) => {
      const pending: { sessionId: string; sequence: number }[] = [];
      for (const item of items) {
        if (item.sequence <= (syncedRef.current[item.sessionId] ?? 0)) continue;
        syncedRef.current[item.sessionId] = item.sequence;
        pending.push(item);
      }
      if (!pending.length) return;
      void api("/sessions/read", { items: pending }).catch(() => {
        for (const item of pending) {
          if (syncedRef.current[item.sessionId] === item.sequence) {
            delete syncedRef.current[item.sessionId];
          }
        }
      });
    },
    [],
  );

  useEffect(() => {
    if (!conversations) return;
    const newlyReadFromServer: string[] = [];
    const hadKnownState = hadKnownStateRef.current;
    for (const item of conversations) {
      const prev =
        cursors[item.id] ??
        (cursors[item.id] === undefined ? (legacy[item.chatId] ?? 0) : 0);
      const merged = Math.max(prev, item.readSequence ?? 0);
      if (
        hadKnownState &&
        item.unreadSequence > 0 &&
        prev < item.unreadSequence &&
        merged >= item.unreadSequence
      ) {
        newlyReadFromServer.push(item.id);
      }
    }
    setCursors((current) => {
      let next = current;
      for (const item of conversations) {
        const merged = Math.max(
          current[item.id] ?? 0,
          current[item.id] === undefined ? (legacy[item.chatId] ?? 0) : 0,
          item.readSequence ?? 0,
        );
        if (merged > (next[item.id] ?? 0)) {
          if (next === current) next = { ...current };
          next[item.id] = merged;
        }
      }
      return next;
    });
    if (conversations.length > 0) {
      hadKnownStateRef.current = true;
    }
    if (newlyReadFromServer.length) {
      onSessionsReadRef.current?.(newlyReadFromServer);
    }
    const toSync: { sessionId: string; sequence: number }[] = [];
    for (const item of conversations) {
      const serverSeq = item.readSequence ?? 0;
      if (serverSeq > (syncedRef.current[item.id] ?? 0)) {
        syncedRef.current[item.id] = serverSeq;
      }
      const localSeq = cursors[item.id] ?? legacy[item.chatId] ?? 0;
      const target = Math.min(localSeq, item.unreadSequence);
      if (target > serverSeq && target > (syncedRef.current[item.id] ?? 0)) {
        toSync.push({ sessionId: item.id, sequence: target });
      }
    }
    if (toSync.length) pushReadMarks(toSync);
  }, [conversations, cursors, legacy, pushReadMarks]);

  const [focused, setFocused] = useState(
    () => document.visibilityState === "visible" && document.hasFocus(),
  );
  useEffect(() => {
    const update = () =>
      setFocused(document.visibilityState === "visible" && document.hasFocus());
    document.addEventListener("visibilitychange", update);
    window.addEventListener("focus", update);
    window.addEventListener("blur", update);
    return () => {
      document.removeEventListener("visibilitychange", update);
      window.removeEventListener("focus", update);
      window.removeEventListener("blur", update);
    };
  }, []);
  useEffect(() => {
    if (isPeerMode()) return;
    const reportPresence = (active: boolean, keepalive = false) => {
      void fetch("/api/desktop/presence", {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ active }),
        keepalive,
      }).catch(() => undefined);
    };
    const syncVisibility = () =>
      reportPresence(document.visibilityState === "visible");
    const onHide = () => reportPresence(false, true);
    syncVisibility();
    const timer = window.setInterval(() => {
      if (document.visibilityState === "visible") {
        reportPresence(true);
      }
    }, 20_000);
    document.addEventListener("visibilitychange", syncVisibility);
    window.addEventListener("pagehide", onHide);
    return () => {
      window.clearInterval(timer);
      document.removeEventListener("visibilitychange", syncVisibility);
      window.removeEventListener("pagehide", onHide);
      onHide();
    };
  }, []);
  useEffect(() => {
    try {
      localStorage.setItem(storageKey, JSON.stringify(cursors));
    } catch {
      // Viewing a result still acknowledges it for this open window.
    }
  }, [cursors]);
  const markConversationsRead = useCallback(
    (items: Pick<Conversation, "id" | "unreadSequence">[]) => {
      const currentCursors = cursorsRef.current;
      const syncItems: { sessionId: string; sequence: number }[] = [];
      const newlyRead: string[] = [];
      for (const { id, unreadSequence } of items) {
        if (unreadSequence > 0) {
          syncItems.push({ sessionId: id, sequence: unreadSequence });
        }
        if (unreadSequence > (currentCursors[id] ?? 0)) {
          newlyRead.push(id);
        }
      }
      setCursors((current) => {
        let next = current;
        for (const { id, unreadSequence } of items) {
          if (unreadSequence <= (next[id] ?? 0)) continue;
          if (next === current) next = { ...current };
          next[id] = unreadSequence;
        }
        return next;
      });
      if (newlyRead.length) onSessionsReadRef.current?.(newlyRead);
      if (syncItems.length) pushReadMarks(syncItems);
    },
    [pushReadMarks],
  );
  const markRead = useCallback(
    (id: string, unreadSequence: number) =>
      markConversationsRead([{ id, unreadSequence }]),
    [markConversationsRead],
  );
  const prevCursorsRef = useRef<Record<string, number>>({});
  const mergedCursors = useMemo(() => {
    const next: Record<string, number> = {};
    const list = conversations ?? [];
    for (const item of list) {
      next[item.id] = Math.max(
        item.readSequence ?? 0,
        cursors[item.id] ?? legacy[item.chatId] ?? 0,
      );
    }
    const prev = prevCursorsRef.current;
    const prevKeys = Object.keys(prev);
    const nextKeys = Object.keys(next);
    if (
      prevKeys.length === nextKeys.length &&
      nextKeys.every((id) => prev[id] === next[id])
    ) {
      return prev;
    }
    prevCursorsRef.current = next;
    return next;
  }, [conversations, cursors, legacy]);
  return {
    cursors: mergedCursors,
    focused,
    markRead,
    markConversationsRead,
  };
}
