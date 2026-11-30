import type { GitRootSummary } from "../../api/types.gen.ts";

export type DiffTarget = {
  key: string;
  rootId: string;
  mode: "working" | "committed";
  commit?: string;
};

export function summarizeGitRoots(roots: GitRootSummary[] | undefined) {
  let files = 0;
  let additions = 0;
  let deletions = 0;
  let truncated = false;
  for (const root of roots ?? []) {
    if (root.error) continue;
    files += root.files;
    additions += root.additions;
    deletions += root.deletions;
    if (root.truncated) truncated = true;
  }
  return { files, additions, deletions, truncated };
}

const commitFormatterCache = new Map<string, Intl.DateTimeFormat>();

function cachedCommitFormatter(
  locale: string,
  key: string,
  options: Intl.DateTimeFormatOptions,
) {
  const cacheKey = `${locale}\0${key}`;
  let formatter = commitFormatterCache.get(cacheKey);
  if (!formatter) {
    formatter = new Intl.DateTimeFormat(locale, options);
    commitFormatterCache.set(cacheKey, formatter);
  }
  return formatter;
}

export function formatCompactCommitTime(
  timestamp: string,
  locale: string,
  now = new Date(),
) {
  const date = new Date(timestamp);
  if (Number.isNaN(date.getTime())) return null;
  const full = cachedCommitFormatter(locale, "full", {
    dateStyle: "medium",
    timeStyle: "short",
  }).format(date);
  const sameDay = date.toDateString() === now.toDateString();
  const sameYear = date.getFullYear() === now.getFullYear();
  const displayed = sameDay
    ? cachedCommitFormatter(locale, "today", {
        hour: "numeric",
        minute: "2-digit",
      }).format(date)
    : cachedCommitFormatter(
        locale,
        sameYear ? "sameYear" : "otherYear",
        {
          month: "short",
          day: "numeric",
          year: sameYear ? undefined : "numeric",
        },
      ).format(date);
  return { displayed, full };
}
