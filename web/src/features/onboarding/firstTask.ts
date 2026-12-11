import type { Run } from "@/api/types.gen";

const storageKey = "lever.onboarding.firstTask";
const changeEvent = "lever:onboarding-first-task";

export type FirstTask = { agentId: string; runId?: string };
let fallback: FirstTask | null = null;

export function readFirstTask(): FirstTask | null {
  try {
    const value: unknown = JSON.parse(
      sessionStorage.getItem(storageKey) ?? "null",
    );
    if (
      value &&
      typeof value === "object" &&
      "agentId" in value &&
      typeof value.agentId === "string" &&
      (!("runId" in value) || typeof value.runId === "string")
    )
      return value as FirstTask;
  } catch {
    return fallback;
  }
  return null;
}

function writeFirstTask(value: FirstTask | null) {
  fallback = value;
  try {
    if (value) sessionStorage.setItem(storageKey, JSON.stringify(value));
    else sessionStorage.removeItem(storageKey);
  } catch {
    // The guide remains usable for this page even if browser storage is disabled.
  }
  window.dispatchEvent(new Event(changeEvent));
}

export function beginFirstTask(agentId: string) {
  writeFirstTask({ agentId });
}

export function trackFirstTaskRun(run: Run) {
  const task = readFirstTask();
  if (task && !task.runId && task.agentId === run.agentId) {
    writeFirstTask({ ...task, runId: run.id });
  }
}

export function dismissFirstTask() {
  writeFirstTask(null);
}

export function subscribeFirstTask(listener: () => void) {
  window.addEventListener(changeEvent, listener);
  return () => window.removeEventListener(changeEvent, listener);
}
