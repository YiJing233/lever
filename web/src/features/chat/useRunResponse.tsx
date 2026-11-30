import { useMemo, useState, type ReactNode } from "react";
import { useQuery } from "@tanstack/react-query";
import { useTranslation } from "react-i18next";
import { api } from "@/api/client";
import type { Agent, Item, Request, Run, Session } from "@/api/types.gen";
import { ErrorNotice, Loading } from "@/components/common";
import { useProviders } from "@/features/runtime/queries";
import { ChatResponse, type OpenChatFile } from "./ChatResponse";
import type { MessageActionHandlers } from "./MessageActions";
import { RunActivity } from "./RunActivity";
import { RunWork } from "./RunWork";
import { isWorking } from "./RunStatus";
import { UserMessage } from "./UserMessage";

import { responseParts } from "./runActivityLogic";

export type RunResponseProps = MessageActionHandlers & {
  run: Run;
  session: Session;
  agent?: Agent;
  requests: Request[];
  onOpenFile: OpenChatFile;
  userLeadingAction?: ReactNode;
};

export function useRunResponse({
  run,
  session,
  agent,
  requests: pendingRequests,
  onOpenFile,
  onQuote,
  onForward,
  userLeadingAction,
}: RunResponseProps) {
  const { t } = useTranslation();
  const providers = useProviders();
  const provider = providers.data?.find(
    (item) => item.id === run.selection.provider,
  );
  const runtimeName = provider?.name ?? run.selection.provider;
  const autoExpandThinking = provider?.type === "antigravity";
  const [workOpen, setWorkOpen] = useState(false);

  const baseBreakdown = useMemo(() => {
    const subagents = run.items.filter((item) => item.kind === "subagent");
    const ordinaryItems = subagents.length
      ? run.items.filter((item) => item.kind !== "subagent")
      : run.items;
    return {
      subagents,
      parts: responseParts(ordinaryItems),
      hasUserItem: run.items.some((item) => item.kind === "user"),
    };
  }, [run.items]);

  const baseLastPart = baseBreakdown.parts.at(-1);
  const baseCollapseWork =
    run.status === "completed" &&
    !baseBreakdown.hasUserItem &&
    (baseBreakdown.parts.length > 1 || (run.stepCount ?? 0) > 0) &&
    !Array.isArray(baseLastPart) &&
    baseLastPart?.kind === "text";
  const baseEarlierParts = baseCollapseWork
    ? baseBreakdown.parts.slice(0, -1)
    : [];
  const baseWorkParts = run.continued
    ? baseEarlierParts.filter(Array.isArray)
    : baseEarlierParts;
  const needsLazySteps =
    baseCollapseWork && baseWorkParts.length === 0 && (run.stepCount ?? 0) > 0;

  const defaultWorkOpen = baseBreakdown.subagents.some(
    (item) =>
      item.status === "running" ||
      item.status === "waiting_user" ||
      pendingRequests.some(({ subagentId }) => subagentId === item.id),
  );
  const shouldRenderWork = workOpen || defaultWorkOpen;

  const runPath = `/runs/${encodeURIComponent(run.id)}`;
  const fullSteps = useQuery({
    queryKey: ["run-steps", run.id],
    queryFn: ({ signal }) =>
      api<Run>(`${runPath}?toolOutput=lazy`, undefined, "GET", signal),
    enabled: needsLazySteps && shouldRenderWork,
    staleTime: Infinity,
  });

  const activeItems =
    shouldRenderWork && needsLazySteps && fullSteps.data
      ? fullSteps.data.items
      : run.items;
  const { subagents, parts, hasUserItem } = useMemo(() => {
    if (activeItems === run.items) return baseBreakdown;
    const subagents = activeItems.filter((item) => item.kind === "subagent");
    const ordinaryItems = subagents.length
      ? activeItems.filter((item) => item.kind !== "subagent")
      : activeItems;
    return {
      subagents,
      parts: responseParts(ordinaryItems),
      hasUserItem: activeItems.some((item) => item.kind === "user"),
    };
  }, [activeItems, run.items, baseBreakdown]);

  const lastPart = parts.at(-1);
  const lastItem = Array.isArray(lastPart) ? lastPart.at(-1) : lastPart;
  const activityStatus =
    run.status === "running" && pendingRequests.length
      ? "waiting_user"
      : run.status;
  const runActive =
    (run.status === "starting" || run.status === "running") &&
    pendingRequests.length === 0;
  const runningSubagents = subagents.filter(
    (item) => item.status === "running",
  ).length;
  const streamingFinalText =
    lastItem?.kind === "text" &&
    lastItem.status === "running" &&
    Boolean(lastItem.text.trim());
  const trailingThinking =
    runActive && !Array.isArray(lastPart) && !streamingFinalText;
  const collapseWork =
    run.status === "completed" &&
    !hasUserItem &&
    (parts.length > 1 || (run.stepCount ?? 0) > 0) &&
    !Array.isArray(lastPart) &&
    lastPart?.kind === "text";
  const earlierParts = collapseWork ? parts.slice(0, -1) : [];
  const workParts = run.continued
    ? earlierParts.filter(Array.isArray)
    : earlierParts;
  const hasWorkParts = workParts.length > 0 || needsLazySteps;
  const visibleParts = !collapseWork
    ? parts
    : run.continued
      ? parts.filter((part) => !Array.isArray(part))
      : parts.slice(-1);
  const previewEndpoint = `/api${runPath}/preview`;
  const renderPart = (part: Item | Item[]) =>
    Array.isArray(part) ? (
      <RunActivity
        key={part[0].id}
        items={part}
        detailPath={runPath}
        runStatus={activityStatus}
        live={part === lastPart && runActive}
        autoExpandThinking={autoExpandThinking}
        runningSubagents={runningSubagents}
        previewEndpoint={previewEndpoint}
      />
    ) : part.kind === "user" && part.message ? (
      <div key={part.id}>
        <UserMessage
          sessionId={run.sessionId}
          message={part.message}
          archived={agent?.archived}
          onQuote={onQuote}
          onForward={onForward}
          leadingAction={
            part.status === "completed" ? userLeadingAction : undefined
          }
        />
        {(part.status === "unknown" || part.status === "running") && (
          <p role="status" className="text-right text-xs text-muted-foreground">
            {t(
              part.status === "running"
                ? "queue.steering"
                : "queue.unconfirmed",
            )}
          </p>
        )}
      </div>
    ) : (
      <ChatResponse
        key={part.id}
        runId={run.id}
        text={part.text}
        citations={part.citations}
        fallbackItems={activeItems}
        running={isWorking(run.status) && part.status === "running"}
        session={session}
        agentRoots={agent?.profile.roots}
        onOpenFile={onOpenFile}
      />
    );
  const renderWork = () => {
    if (!shouldRenderWork) return null;
    if (workParts.length) return workParts.map(renderPart);
    if (!needsLazySteps) return null;
    if (fullSteps.error)
      return (
        <ErrorNotice
          error={fullSteps.error}
          retry={() => void fullSteps.refetch()}
        />
      );
    return fullSteps.isPending ? <Loading /> : null;
  };
  const work = (
    <RunWork
      run={run}
      subagents={subagents}
      requests={pendingRequests}
      runtime={runtimeName}
      previewEndpoint={previewEndpoint}
      hasWork={hasWorkParts}
      onOpenChange={setWorkOpen}
    >
      {renderWork()}
    </RunWork>
  );
  const body = (parts.length > 0 || trailingThinking) && (
    <div className="message-body">
      {visibleParts.map(renderPart)}
      {trailingThinking && (
        <RunActivity
          items={[]}
          runStatus={activityStatus}
          live
          runningSubagents={runningSubagents}
          thinking
        />
      )}
    </div>
  );
  return {
    body,
    work,
    hasWorkDetails: hasWorkParts || subagents.length > 0,
    subagents,
    runtimeName,
  };
}
