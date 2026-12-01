import type { InfiniteData } from "@tanstack/react-query";
import type { Event, Run } from "./types.gen";

export function applyRunProgress(run: Run, event: Event): Run {
  const patch = event.progress;
  if (!patch || run.id !== event.runId || run.status !== "running") return run;
  const index = run.items?.findIndex((item) => item.id === patch.id) ?? -1;
  const item = run.items?.[index];
  if (!item || item.kind !== patch.kind || item.status !== "running")
    return run;
  const text = patch.base + patch.append;
  if (
    !item.text.startsWith(patch.base) ||
    !text.startsWith(item.text) ||
    text === item.text
  )
    return run;
  const items = run.items!.slice();
  items[index] = { ...item, text };
  return { ...run, items };
}

export function progressRuns(runs: Run[], event: Event): Run[] | undefined {
  const index = runs.findIndex((run) => run.id === event.runId);
  if (index < 0) return;
  const next = applyRunProgress(runs[index], event);
  if (next === runs[index]) return;
  const updated = runs.slice();
  updated[index] = next;
  return updated;
}

export function progressHistory<Page extends { runs: Run[] }>(
  history: InfiniteData<Page> | undefined,
  event: Event,
): InfiniteData<Page> | undefined {
  if (!history) return;
  let changed = false;
  const pages = history.pages.map((page) => {
    const runs = progressRuns(page.runs, event);
    if (!runs) return page;
    changed = true;
    return { ...page, runs };
  });
  return changed ? { ...history, pages } : undefined;
}
