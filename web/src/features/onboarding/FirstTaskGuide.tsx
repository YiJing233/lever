import { useEffect, useState } from "react";
import { useQuery } from "@tanstack/react-query";
import { useTranslation } from "react-i18next";
import { api } from "@/api/client";
import type { Run } from "@/api/types.gen";
import { Button } from "@/components/ui/button";
import {
  dismissFirstTask,
  readFirstTask,
  subscribeFirstTask,
} from "./firstTask";

const terminal = new Set(["completed", "failed", "interrupted"]);

export function FirstTaskGuide({
  onOpenRun,
}: {
  onOpenRun: (run: Run) => void;
}) {
  const { t } = useTranslation();
  const [task, setTask] = useState(readFirstTask);
  useEffect(() => subscribeFirstTask(() => setTask(readFirstTask())), []);
  const run = useQuery({
    queryKey: ["onboarding-first-run", task?.runId],
    queryFn: ({ signal }) =>
      api<Run>(
        `/runs/${encodeURIComponent(task!.runId!)}`,
        undefined,
        "GET",
        signal,
      ),
    enabled: Boolean(task?.runId),
    refetchInterval: (query) =>
      query.state.data && terminal.has(query.state.data.status) ? false : 2000,
    retry: false,
  });
  if (!task) return null;
  const status = run.data?.status;
  const message = !task.runId
    ? "onboarding.guideSend"
    : run.isError
      ? "onboarding.guideUnavailable"
      : status === "completed"
        ? "onboarding.guideCompleted"
        : status === "failed" || status === "interrupted"
          ? "onboarding.guideFailed"
          : status === "waiting_user"
            ? "onboarding.guideWaiting"
            : status === "paused"
              ? "onboarding.guidePaused"
              : status === "queued"
                ? "onboarding.guideQueued"
              : status === "unknown"
                ? "onboarding.guideUnknown"
                : status === "cancelling"
                  ? "onboarding.guideCancelling"
                : "onboarding.guideRunning";
  return (
    <aside
      aria-label={t("onboarding.progressTitle")}
      className="fixed top-14 right-4 z-30 w-[min(19rem,calc(100vw-2rem))] rounded-xl border bg-background p-3 shadow-lg"
    >
      <div className="flex items-center justify-between gap-2">
        <p className="font-semibold">{t("onboarding.progressTitle")}</p>
        <Button variant="ghost" size="sm" onClick={dismissFirstTask}>
          {t("onboarding.progressDismiss")}
        </Button>
      </div>
      <p
        role="status"
        className="mt-1 text-sm leading-relaxed text-muted-foreground"
      >
        {t(message)}
      </p>
      {run.data && (
        <Button
          size="sm"
          variant="outline"
          className="mt-2"
          onClick={() => {
            onOpenRun(run.data);
            if (terminal.has(run.data.status)) dismissFirstTask();
          }}
        >
          {t("onboarding.openResult")}
        </Button>
      )}
    </aside>
  );
}
