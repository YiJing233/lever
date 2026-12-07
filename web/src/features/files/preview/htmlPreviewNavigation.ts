import { workspaceFilePath } from "../filePaths.ts";

export type HtmlPreviewNavigation = {
  src: string;
  path: string;
  hash: string;
  title: string;
};

const attachmentPreviewPattern =
  /^\/api\/(?:spaces\/[^/]+\/)?(?:nodes\/[^/]+\/)?attachments\/[^/]+\/preview$/;
const chatPreviewPattern =
  /^\/api\/(?:spaces\/[^/]+\/)?(?:nodes\/[^/]+\/)?(?:(?:runs\/[^/]+|shared-conversations\/[^/]+\/[^/]+)\/preview|visualizations)$/;
const scopedFilePattern =
  /^\/api\/(?:spaces\/[^/]+\/)?(?:nodes\/[^/]+\/)?(?:agents|skills)\/[^/]+\/file$/;
const hostFilePattern = /^\/api\/host-file$/;

const controlCharPattern = /[\u0000-\u001f\u007f]/;
const windowsDrivePattern = /^[a-z]:/i;

function isCleanRelativePath(value: string): boolean {
  if (
    !value ||
    value.startsWith("/") ||
    value.startsWith("~/") ||
    windowsDrivePattern.test(value)
  ) {
    return false;
  }
  const parts = value.split("/");
  return parts.every((part) => part !== "" && part !== "." && part !== "..");
}

function isWithinSameDirectoryTree(
  anchorPath: string,
  candidatePath: string,
): boolean {
  const anchor = workspaceFilePath(anchorPath);
  const candidate = workspaceFilePath(candidatePath);
  if (!anchor || !candidate) return false;
  const slash = anchor.lastIndexOf("/");
  if (slash < 0) return false;
  const prefix = anchor.slice(0, slash + 1);
  if (windowsDrivePattern.test(prefix)) {
    return (
      candidate.length > prefix.length &&
      candidate.toLowerCase().startsWith(prefix.toLowerCase())
    );
  }
  return candidate.length > prefix.length && candidate.startsWith(prefix);
}

export function htmlPreviewTitle(path: string): string {
  const segments = path.split(/[\\/]/).filter(Boolean);
  const base = segments.at(-1) ?? "";
  if (!base) return "";
  if (/^index\.html?$/i.test(base) && segments.length >= 2) {
    const parent = segments.at(-2)!;
    if (parent !== "." && parent !== ".." && !windowsDrivePattern.test(parent)) {
      return `${parent}/${base}`;
    }
  }
  return base;
}

/**
 * Validates a relative query string emitted by a sandboxed HTML preview iframe
 * and builds the next same-endpoint preview URL without allowing mode/scope overrides.
 */
export function resolveHtmlPreviewNavigation(
  currentSrc: string,
  rawHref: string,
  origin: string,
  basePath?: string,
): HtmlPreviewNavigation | null {
  if (
    typeof rawHref !== "string" ||
    !rawHref.startsWith("?") ||
    rawHref.length > 8192 ||
    controlCharPattern.test(rawHref)
  ) {
    return null;
  }
  let current: URL;
  let incoming: URL;
  try {
    current = new URL(currentSrc, origin);
    incoming = new URL(rawHref, "https://preview.invalid");
  } catch {
    return null;
  }
  if (
    current.origin !== origin ||
    incoming.origin !== "https://preview.invalid" ||
    incoming.pathname !== "/"
  ) {
    return null;
  }
  const nextPath = incoming.searchParams.get("path");
  if (
    !nextPath ||
    nextPath.length > 4096 ||
    controlCharPattern.test(nextPath) ||
    nextPath.includes("\\") ||
    nextPath.startsWith("//") ||
    nextPath.endsWith("/") ||
    !/\.html?$/i.test(nextPath) ||
    nextPath.split("/").some((segment) => segment === "..")
  ) {
    return null;
  }

  const pathname = current.pathname;
  const currentPath = current.searchParams.get("path") ?? "";
  if (attachmentPreviewPattern.test(pathname)) {
    if (nextPath !== currentPath) return null;
  } else if (scopedFilePattern.test(pathname)) {
    if (
      current.searchParams.get("preview") !== "html" ||
      !isCleanRelativePath(nextPath)
    ) {
      return null;
    }
  } else if (hostFilePattern.test(pathname)) {
    if (
      current.searchParams.get("preview") !== "html" ||
      !isWithinSameDirectoryTree(basePath ?? currentPath, nextPath)
    ) {
      return null;
    }
  } else if (!chatPreviewPattern.test(pathname)) {
    return null;
  }

  const next = new URL(current.pathname + current.search, current.origin);
  next.searchParams.set("path", nextPath);
  for (const key of [
    "download",
    "info",
    "raw",
    "asset",
    "revision",
    "version",
  ]) {
    next.searchParams.delete(key);
  }
  next.hash = incoming.hash;

  const title = htmlPreviewTitle(nextPath);
  if (!title) return null;

  return {
    src: currentSrc.startsWith("/")
      ? next.pathname + next.search + next.hash
      : next.href,
    path: nextPath,
    hash: incoming.hash,
    title,
  };
}
