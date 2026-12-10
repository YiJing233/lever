import { useMutation, useQuery } from "@tanstack/react-query";
import { api, queryClient } from "@/api/client";
import type {
  Issue,
  IssueUpdate,
  TaskDeadlineInput,
  TaskReminderSettings,
} from "@/api/types.gen";

export * from "./taskDeadlineLogic";

export function taskReminderSettingsQuery(enabled = true) {
  return {
    queryKey: ["task-reminder-settings"] as const,
    queryFn: ({ signal }: { signal: AbortSignal }) =>
      api<TaskReminderSettings>(
        "/settings/task-reminders",
        undefined,
        "GET",
        signal,
      ),
    enabled,
    staleTime: 60_000,
  };
}

export function useTaskReminderSettings(enabled = true) {
  return useQuery(taskReminderSettingsQuery(enabled));
}

export function useSaveTaskDeadline() {
  return useMutation({
    mutationFn: ({
      taskId,
      input,
    }: {
      taskId: string;
      input: TaskDeadlineInput;
    }) =>
      api<Issue>(
        `/tasks/issues/${taskId}`,
        { deadline: input } satisfies IssueUpdate,
        "PATCH",
      ),
    onSuccess: (_saved, { taskId }) => {
      void queryClient.invalidateQueries({ queryKey: ["issues"] });
      void queryClient.invalidateQueries({ queryKey: ["issues", taskId] });
    },
  });
}

export function useClearTaskDeadline() {
  return useMutation({
    mutationFn: (taskId: string) =>
      api<Issue>(
        `/tasks/issues/${taskId}`,
        { clearDeadline: true } satisfies IssueUpdate,
        "PATCH",
      ),
    onSuccess: (_saved, taskId) => {
      void queryClient.invalidateQueries({ queryKey: ["issues"] });
      void queryClient.invalidateQueries({ queryKey: ["issues", taskId] });
    },
  });
}

export function useSnoozeTaskDeadline() {
  return useMutation({
    mutationFn: ({ taskId, minutes }: { taskId: string; minutes: number }) =>
      api<Issue>(
        `/tasks/issues/${taskId}/remind-snooze`,
        { minutes },
        "POST",
      ),
    onSuccess: (_saved, { taskId }) => {
      void queryClient.invalidateQueries({ queryKey: ["issues"] });
      void queryClient.invalidateQueries({ queryKey: ["issues", taskId] });
    },
  });
}

export function useSaveTaskReminderSettings() {
  return useMutation({
    mutationFn: (settings: TaskReminderSettings) =>
      api<TaskReminderSettings>("/settings/task-reminders", settings, "PUT"),
    onSuccess: (saved) => {
      queryClient.setQueryData(["task-reminder-settings"], saved);
    },
  });
}
