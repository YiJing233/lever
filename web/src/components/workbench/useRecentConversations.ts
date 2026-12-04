import { useCallback, useLayoutEffect, useMemo, useRef, useState } from "react";
import type { WorkspaceTab } from "./useWorkspaces";

export const retainedConversationCount = 12;
type ConversationTab = WorkspaceTab & { kind: "chats" | "chat" | "topic" };
type ConversationPanel = { agentId: string; tab: ConversationTab };

export function isConversationTab(tab?: WorkspaceTab): tab is ConversationTab {
  return (
    tab?.kind === "chats" || tab?.kind === "chat" || tab?.kind === "topic"
  );
}

export function useRecentConversations(
  agentId: string,
  main?: WorkspaceTab,
  side?: WorkspaceTab,
) {
  const mainConversation = isConversationTab(main) ? main : undefined;
  const sideConversation = isConversationTab(side) ? side : undefined;
  const recentRef = useRef<ConversationPanel[]>([]);
  const [version, setVersion] = useState(0);
  const recent = useMemo(() => {
    void version;
    const visible = [mainConversation, sideConversation].flatMap((tab) =>
      tab ? [{ agentId, tab }] : [],
    );
    return [
      ...visible,
      ...recentRef.current.filter(({ tab }) =>
        visible.every((entry) => entry.tab.id !== tab.id),
      ),
    ].slice(0, retainedConversationCount);
  }, [agentId, mainConversation, sideConversation, version]);

  useLayoutEffect(() => {
    recentRef.current = recent;
  }, [recent]);

  const forgetClosed = useCallback(
    (
      targetAgentId: string,
      ids: ReadonlySet<string>,
      tabs: WorkspaceTab[],
    ) => {
      const hasConversation = tabs.some(
        (tab) => isConversationTab(tab) && !ids.has(tab.id),
      );
      const next = recentRef.current.filter(
        (entry) =>
          entry.agentId !== targetAgentId ||
          (hasConversation && !ids.has(entry.tab.id)),
      );
      if (next.length !== recentRef.current.length) {
        recentRef.current = next;
        setVersion((current) => current + 1);
      }
    },
    [],
  );

  return { recent, forgetClosed };
}
