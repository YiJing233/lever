import { useMemo } from "react";
import { useMutation, useQuery } from "@tanstack/react-query";
import { api, queryClient } from "@/api/client";
import type {
  TaskExecution,
  TaskWorkflow,
  TaskWorkflowBatchResult,
  TaskWorkflowBatchTarget,
  TaskWorkflowBatchUpdate,
  TaskWorkflowUpdate,
} from "@/api/types.gen";
import type { TaskTarget } from "./useTaskDispatch";

export type TaskWorkflowActionOptions = {
  queueId?: string;
  snoozedUntil?: number;
};

async function invalidateTaskWorkflowQueries(
  action: TaskWorkflowUpdate["action"],
) {
  await Promise.all(
    [
      ["issues"],
      ["task-workflows"],
      ["task-executions"],
      ...(action === "todo" || action === "delete"
        ? [["work-items"], ["external-tasks"], ["automation-runs"]]
        : []),
    ].map((queryKey) => queryClient.invalidateQueries({ queryKey })),
  );
}

export async function changeTaskWorkflow(
  target: TaskTarget,
  action: TaskWorkflowUpdate["action"],
  queueOrOptions?: string | TaskWorkflowActionOptions,
) {
  const options: TaskWorkflowActionOptions =
    typeof queueOrOptions === "string"
      ? { queueId: queueOrOptions }
      : (queueOrOptions ?? {});
  await api(
    "/tasks/workflows/" + target.id,
    {
      record: target.record,
      noteId: target.noteId,
      action,
      queueId: options.queueId,
      snoozedUntil: options.snoozedUntil,
    },
    "PATCH",
  );
  await invalidateTaskWorkflowQueries(action);
}

export async function batchChangeTaskWorkflow(
  targets: (TaskTarget & { queueId?: string })[],
  action: TaskWorkflowBatchUpdate["action"],
  options?: { snoozedUntil?: number },
): Promise<TaskWorkflowBatchResult> {
  const items: TaskWorkflowBatchTarget[] = targets.map((target) => ({
    id: target.id,
    record: target.record,
    noteId: target.noteId,
    queueId: target.queueId,
  }));
  const result = await api<TaskWorkflowBatchResult>(
    "/tasks/workflows/batch",
    {
      items,
      action,
      snoozedUntil: options?.snoozedUntil,
    } satisfies TaskWorkflowBatchUpdate,
    "POST",
  );
  if (result.updated > 0) {
    await invalidateTaskWorkflowQueries(action);
  }
  return result;
}

export type TaskWorkflowMutationInput =
  | TaskWorkflowUpdate["action"]
  | {
      action: TaskWorkflowUpdate["action"];
      snoozedUntil?: number;
      queueId?: string;
    };

export function useTaskWorkflowUpdate(
  target: TaskTarget | undefined,
  queueId?: string,
) {
  return useMutation({
    mutationFn: (input: TaskWorkflowMutationInput) => {
      if (typeof input === "string") {
        return changeTaskWorkflow(target!, input, { queueId });
      }
      return changeTaskWorkflow(target!, input.action, {
        queueId: input.queueId ?? queueId,
        snoozedUntil: input.snoozedUntil,
      });
    },
  });
}

export function useTaskActivity(visible: boolean) {
  const runQuery = useQuery({
    queryKey: ["task-executions"],
    queryFn: ({ signal }) =>
      api<TaskExecution[]>("/tasks/executions", undefined, "GET", signal),
    enabled: visible,
    refetchOnWindowFocus: true,
  });
  const executions = useMemo(
    () => new Map(runQuery.data?.map((run) => [run.taskId, run])),
    [runQuery.data],
  );
  const workflowQuery = useQuery({
    queryKey: ["task-workflows"],
    queryFn: ({ signal }) =>
      api<TaskWorkflow[]>("/tasks/workflows", undefined, "GET", signal),
    enabled: visible,
    refetchOnWindowFocus: true,
  });
  const workflows = useMemo(
    () => new Map(workflowQuery.data?.map((item) => [item.taskId, item])),
    [workflowQuery.data],
  );
  return { runQuery, workflowQuery, executions, workflows };
}
