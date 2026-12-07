import type {
  ChangeAction,
  ChangeActionMode,
  ChangeActionSettings,
  Run,
} from "../../api/types.gen.ts";

export interface ChangeActionPromptContext {
  multiRoot?: boolean;
  repoName?: string;
  rootPath?: string;
  branch?: string;
}

export interface ResolvedChangeAction extends ChangeAction {
  key: string;
  scope: "scoped" | "global";
  mode: ChangeActionMode;
}

export const defaultChangeActionSettings: ChangeActionSettings = {
  customized: false,
  actions: [],
};

export const changeActionModes: readonly ChangeActionMode[] = [
  "fill",
  "send",
  "topic",
  "silent_topic",
];

export function effectiveChangeActionMode(
  mode?: ChangeAction["mode"],
): ChangeActionMode {
  switch (mode) {
    case "send":
    case "topic":
    case "silent_topic":
      return mode;
    default:
      return "fill";
  }
}

export function isBackgroundTopicMode(mode: ChangeActionMode): boolean {
  return mode === "topic" || mode === "silent_topic";
}

export function resolveGlobalChangeActions(
  settings: ChangeActionSettings | undefined,
  defaults: readonly ChangeAction[],
): ChangeAction[] {
  const source = settings?.customized ? (settings.actions ?? []) : defaults;
  return source.map((item) => ({
    ...item,
    mode: effectiveChangeActionMode(item.mode),
  }));
}

export function resolveEffectiveChangeActions(
  settings: ChangeActionSettings | undefined,
  scopedActions: readonly ChangeAction[] | undefined,
  defaults: readonly ChangeAction[],
): ResolvedChangeAction[] {
  const scoped: ResolvedChangeAction[] = (scopedActions ?? [])
    .filter((item) => item.enabled)
    .map((item) => ({
      ...item,
      mode: effectiveChangeActionMode(item.mode),
      scope: "scoped",
      key: `scoped:${item.id}`,
    }));
  const global: ResolvedChangeAction[] = resolveGlobalChangeActions(
    settings,
    defaults,
  )
    .filter((item) => item.enabled)
    .map((item) => ({
      ...item,
      mode: effectiveChangeActionMode(item.mode),
      scope: "global",
      key: `global:${item.id}`,
    }));
  return [...scoped, ...global];
}

export function formatChangeActionPrompt(
  rawPrompt: string,
  context?: ChangeActionPromptContext,
): string {
  const trimmed = rawPrompt.trim();
  if (!trimmed) return "";
  const repoName = context?.repoName?.trim();
  const rootPath = context?.rootPath?.trim();
  const branch = context?.branch?.trim();
  const usedRepoToken =
    trimmed.includes("{{repo}}") || trimmed.includes("{{path}}");

  let text = trimmed;
  if (repoName) text = text.replaceAll("{{repo}}", repoName);
  if (rootPath) text = text.replaceAll("{{path}}", rootPath);
  if (branch) text = text.replaceAll("{{branch}}", branch);

  if (
    context?.multiRoot &&
    repoName &&
    !usedRepoToken &&
    !text.includes(repoName)
  ) {
    return `[${repoName}] ${text}`;
  }
  return text;
}

export function runHasVisibleChanges(
  run: Pick<Run, "finishedAt" | "status" | "turnDiff" | "changes">,
): boolean {
  if (!run.finishedAt && run.status !== "paused") return false;
  const native = run.turnDiff;
  if (native && !native.reported && !native.error) return false;
  const changes = native ? [native] : run.changes;
  return Boolean(
    changes?.some((change) => !change.error && change.files.length > 0),
  );
}

export function findLatestChangeRunId(
  runs: readonly Pick<
    Run,
    "id" | "finishedAt" | "status" | "turnDiff" | "changes"
  >[],
): string | undefined {
  for (let i = runs.length - 1; i >= 0; i -= 1) {
    if (runHasVisibleChanges(runs[i])) return runs[i].id;
  }
  return undefined;
}
