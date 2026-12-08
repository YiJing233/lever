import { useRef } from "react";
import { useTranslation } from "react-i18next";
import { api, queryClient } from "@/api/client";
import type {
  Agent,
  ExternalTaskDispatch,
  NoteHandover,
  Selection,
  TaskLocation,
  TaskQueueInput,
} from "@/api/types.gen";
import type { NoteAsset } from "./noteAsset";
import {
  taskBlocks,
  taskImages,
  taskNoteSchema,
  taskPrompt,
} from "./taskDocument";
import { saveTaskNote } from "./useTaskNote";

export type TaskTarget = TaskLocation & { id: string };

export type TaskDispatchTarget = TaskTarget & {
  title: string;
  agentId?: string;
  sourceId?: string;
  defaultAgentId?: string;
  images?: NoteAsset[];
};

export type TaskDispatchOptions = Omit<ExternalTaskDispatch, "commandId">;

function stripPermission({
  provider,
  model,
  effort,
  fast,
  speed,
}: Selection): Selection {
  return { provider, model, effort, fast, ...(speed ? { speed } : {}) };
}

export async function resolveTaskSelection(
  _agent: Agent | undefined,
  _cwd: string,
  explicit?: Selection,
): Promise<Selection | undefined> {
  if (explicit) return stripPermission(explicit);
  return undefined;
}

import { taskDispatchAgent } from "./noteDocumentCore";
export { taskDispatchAgent };

export function noteHandoverQuery(id: string) {
  return {
    queryKey: ["note-handover", id] as const,
    queryFn: ({ signal }: { signal: AbortSignal }) =>
      api<NoteHandover>(
        `/tasks/notes/${id}/handover`,
        undefined,
        "GET",
        signal,
      ),
  };
}

export function useTaskDispatch() {
  const { t } = useTranslation();
  const submissions = useRef(
    new Map<string, { payload: string; commandId: string }>(),
  );

  return async function dispatch(
    {
      id,
      noteId,
      record,
      images = [],
    }: TaskTarget & Pick<TaskDispatchTarget, "images">,
    options: TaskDispatchOptions,
  ) {
    if (record === "automation") throw new Error(t("tasks.sourceRemoved"));

    let notePayload:
      | Pick<TaskQueueInput, "noteId" | "version" | "title" | "text">
      | undefined;

    if (record === "note") {
      if (!noteId) throw new Error(t("tasks.sourceRemoved"));
      const saved = await saveTaskNote(noteId);
      const task = taskBlocks(taskNoteSchema.nodeFromJSON(saved.content)).find(
        (block) => block.id === id,
      );
      if (!task?.title || task.done) throw new Error(t("tasks.sourceRemoved"));
      if (images.length > 0) {
        const savedImages = taskImages(task);
        if (
          savedImages.length !== images.length ||
          savedImages.some(
            ({ path, name }, i) =>
              path !== images[i].path || name !== images[i].name,
          )
        ) {
          throw new Error(t("tasks.dispatchImagesChanged"));
        }
      }
      notePayload = {
        noteId,
        version: saved.version,
        title: Array.from(task.title.trim()).slice(0, 80).join(""),
        text: taskPrompt(task),
      };
    }

    const selection = options.selection
      ? stripPermission(options.selection)
      : undefined;
    const { selection: _ignored, ...rest } = options;
    const input: Omit<TaskQueueInput, "commandId"> = {
      record,
      taskId: id,
      title: notePayload?.title ?? "",
      text: notePayload?.text ?? "",
      ...(notePayload
        ? { noteId: notePayload.noteId, version: notePayload.version }
        : {}),
      ...rest,
      ...(selection ? { selection } : {}),
    };

    const payload = JSON.stringify(input);
    let submission = submissions.current.get(id);
    if (submission?.payload !== payload) {
      submission = { payload, commandId: crypto.randomUUID() };
      submissions.current.set(id, submission);
    }

    try {
      await api("/tasks/queue", {
        ...input,
        commandId: submission.commandId,
      } satisfies TaskQueueInput);
      if (submissions.current.get(id) === submission) {
        submissions.current.delete(id);
      }
    } finally {
      await Promise.all([
        queryClient.invalidateQueries({ queryKey: ["issues"] }),
        queryClient.invalidateQueries({ queryKey: ["task-workflows"] }),
        queryClient.invalidateQueries({ queryKey: ["task-executions"] }),
      ]);
    }
  };
}
