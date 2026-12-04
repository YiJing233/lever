import { useQuery } from "@tanstack/react-query";
import { active, api, queryClient } from "@/api/client";
import type {
  TaskQueueBatchInput,
  TaskQueueBatchResult,
  TaskQueueInput,
  TaskTriageAgentCapability,
  TaskTriageInput,
  TaskTriageSnapshot,
} from "@/api/types.gen";
import type { BoardTask } from "./taskBoardModel";
import {
  taskBlocks,
  taskImages,
  taskNoteSchema,
  taskPrompt,
} from "./taskDocument";
import { batchChangeTaskWorkflow } from "./taskWorkflow";
import { saveTaskNote } from "./useTaskNote";

export const LAST_TRIAGE_AGENT_STORAGE_KEY = "lever:works-last-triage-agent";

export function isTriageSnapshotActive(
  snapshot: TaskTriageSnapshot | null | undefined,
): boolean {
  if (!snapshot) return false;
  return (
    active(snapshot.status) ||
    snapshot.status === "queued" ||
    snapshot.status === "paused"
  );
}

export function useTaskTriageSnapshot(visible: boolean) {
  return useQuery({
    queryKey: ["task-triage-latest"] as const,
    queryFn: ({ signal }) =>
      api<TaskTriageSnapshot | null>(
        "/tasks/triage/latest",
        undefined,
        "GET",
        signal,
      ),
    enabled: visible,
    refetchOnWindowFocus: true,
    refetchInterval: (query) =>
      isTriageSnapshotActive(query.state.data) ? 2000 : false,
  });
}

export function useTaskTriageCapabilities(enabled: boolean) {
  return useQuery({
    queryKey: ["task-triage-capabilities"] as const,
    queryFn: ({ signal }) =>
      api<TaskTriageAgentCapability[]>(
        "/tasks/triage/capabilities",
        undefined,
        "GET",
        signal,
      ),
    enabled,
    staleTime: 30_000,
  });
}

export async function startTaskTriage(
  input: TaskTriageInput,
): Promise<TaskTriageSnapshot> {
  const snap = await api<TaskTriageSnapshot>("/tasks/triage", input, "POST");
  queryClient.setQueryData(["task-triage-latest"], snap);
  void queryClient.invalidateQueries({ queryKey: ["overview"] });
  return snap;
}

export async function clearTaskTriage(): Promise<void> {
  await api("/tasks/triage/latest", undefined, "DELETE");
  queryClient.setQueryData(["task-triage-latest"], null);
}

export async function stopTaskTriageRun(runId: string): Promise<void> {
  await api(`/runs/${runId}/stop`, undefined, "POST");
  void queryClient.invalidateQueries({ queryKey: ["task-triage-latest"] });
}

export type AppliedBatchEnqueue = {
  task: BoardTask;
  queueId: string;
  agentId: string;
  wasUnconfirmed: boolean;
};

export type BatchEnqueueOutcome = {
  result: TaskQueueBatchResult;
  applied: AppliedBatchEnqueue[];
  skipped: Array<{ task: BoardTask; message: string }>;
};

export async function batchEnqueueTasks(
  entries: ReadonlyArray<{ task: BoardTask; agentId: string }>,
  messages: { sourceRemoved: string; imagesChanged: string },
): Promise<BatchEnqueueOutcome> {
  const queueInputs: TaskQueueInput[] = [];
  const entryById = new Map<string, { task: BoardTask; agentId: string }>();
  const preSkipped: Array<{ task: BoardTask; message: string }> = [];
  const savedNotes = new Map<
    string,
    Awaited<ReturnType<typeof saveTaskNote>>
  >();

  for (const entry of entries) {
    const { task, agentId } = entry;
    if (!agentId || entryById.has(task.id)) continue;
    if (task.record === "automation") {
      preSkipped.push({ task, message: messages.sourceRemoved });
      continue;
    }
    const commandId = crypto.randomUUID();
    if (task.record === "note") {
      if (!task.noteId) {
        preSkipped.push({ task, message: messages.sourceRemoved });
        continue;
      }
      try {
        let saved = savedNotes.get(task.noteId);
        if (!saved) {
          saved = await saveTaskNote(task.noteId);
          savedNotes.set(task.noteId, saved);
        }
        const block = taskBlocks(
          taskNoteSchema.nodeFromJSON(saved.content),
        ).find((item) => item.id === task.id);
        if (!block?.title || block.done) {
          preSkipped.push({ task, message: messages.sourceRemoved });
          continue;
        }
        const expectedImages = task.images ?? [];
        const savedImages = taskImages(block);
        if (
          savedImages.length !== expectedImages.length ||
          savedImages.some(
            ({ path, name }, idx) =>
              path !== expectedImages[idx].path ||
              name !== expectedImages[idx].name,
          )
        ) {
          preSkipped.push({ task, message: messages.imagesChanged });
          continue;
        }
        entryById.set(task.id, entry);
        queueInputs.push({
          record: "note",
          taskId: task.id,
          noteId: task.noteId,
          version: saved.version,
          commandId,
          agentId,
          title: Array.from(block.title).slice(0, 80).join(""),
          text: taskPrompt(block),
        });
      } catch (error) {
        preSkipped.push({
          task,
          message: error instanceof Error ? error.message : String(error),
        });
      }
      continue;
    }
    entryById.set(task.id, entry);
    queueInputs.push({
      record: task.record,
      taskId: task.id,
      commandId,
      agentId,
      title: "",
      text: "",
    });
  }

  let apiResult: TaskQueueBatchResult = {
    enqueued: 0,
    skipped: 0,
    results: [],
  };
  if (queueInputs.length > 0) {
    apiResult = await api<TaskQueueBatchResult>(
      "/tasks/queue/batch",
      { items: queueInputs } satisfies TaskQueueBatchInput,
      "POST",
    );
    if (apiResult.enqueued > 0) {
      await Promise.all([
        queryClient.invalidateQueries({ queryKey: ["task-workflows"] }),
        queryClient.invalidateQueries({ queryKey: ["task-executions"] }),
      ]);
    }
  }

  const applied: AppliedBatchEnqueue[] = [];
  const skipped = [...preSkipped];
  for (const item of apiResult.results) {
    const entry = entryById.get(item.taskId);
    if (!entry) continue;
    if (item.outcome === "enqueued" && item.queueId) {
      applied.push({
        task: entry.task,
        queueId: item.queueId,
        agentId: entry.agentId,
        wasUnconfirmed: entry.task.status === "unconfirmed",
      });
    } else {
      skipped.push({
        task: entry.task,
        message: item.message || messages.sourceRemoved,
      });
    }
  }

  return {
    result: {
      enqueued: applied.length,
      skipped: skipped.length,
      results: [
        ...preSkipped.map(({ task, message }) => ({
          taskId: task.id,
          outcome: "skipped" as const,
          message,
        })),
        ...apiResult.results,
      ],
    },
    applied,
    skipped,
  };
}

/**
 * Best-effort undo for batch enqueue:
 * 1. Withdraws still-queued items via their exact queueId (= commandId).
 * 2. Restores `accepted=0` (`unaccept`) only for withdrawn items that were
 *    originally `unconfirmed`.
 * 3. Reports any items that already left the queue (started running).
 */
export async function undoBatchEnqueue(
  applied: readonly AppliedBatchEnqueue[],
): Promise<{
  withdrawn: AppliedBatchEnqueue[];
  alreadyStarted: AppliedBatchEnqueue[];
}> {
  if (applied.length === 0) return { withdrawn: [], alreadyStarted: [] };
  const withdrawResult = await batchChangeTaskWorkflow(
    applied.map(({ task, queueId }) => ({
      id: task.id,
      record: task.record,
      noteId: task.noteId,
      queueId,
    })),
    "withdraw",
  );
  const withdrawnIds = new Set(
    withdrawResult.results
      .filter((entry) => entry.outcome === "updated")
      .map((entry) => entry.id),
  );
  const withdrawn = applied.filter((entry) => withdrawnIds.has(entry.task.id));
  const alreadyStarted = applied.filter(
    (entry) => !withdrawnIds.has(entry.task.id),
  );
  const restoreUnconfirmed = withdrawn.filter(
    (entry) =>
      entry.wasUnconfirmed &&
      (entry.task.record === "workItem" || entry.task.record === "external"),
  );
  if (restoreUnconfirmed.length > 0) {
    await batchChangeTaskWorkflow(
      restoreUnconfirmed.map(({ task }) => ({
        id: task.id,
        record: task.record,
        noteId: task.noteId,
      })),
      "unaccept",
    );
  }
  return { withdrawn, alreadyStarted };
}
