import { workspaceFilePath } from "../filePaths.ts";

export type HtmlPreviewNavigation = {
  src: string;
  path: string;
  hash: string;
  title: string;
  newTab?: boolean;
};

export type HtmlPreviewFrameTarget = HtmlPreviewNavigation & {
  fetchSrc: string;
  base: string;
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

function isVisualizationPreview(url: URL): boolean {
  return (
    url.pathname.endsWith("/visualizations") ||
    url.searchParams.get("kind") === "visualization"
  );
}

function resolveRelativeHtmlPath(
  currentPath: string,
  rawRef: string,
): { path: string; hash: string } | null {
  const trimmed = rawRef.trim();
  if (
    !trimmed ||
    trimmed.length > 4096 ||
    controlCharPattern.test(trimmed) ||
    trimmed.startsWith("?") ||
    trimmed.startsWith("#") ||
    trimmed.startsWith("/") ||
    trimmed.startsWith("~/") ||
    trimmed.startsWith("~\\")
  ) {
    return null;
  }
  const hashIndex = trimmed.indexOf("#");
  const hash = hashIndex >= 0 ? trimmed.slice(hashIndex) : "";
  const beforeHash = hashIndex >= 0 ? trimmed.slice(0, hashIndex) : trimmed;
  const queryIndex = beforeHash.indexOf("?");
  const rawPath = queryIndex >= 0 ? beforeHash.slice(0, queryIndex) : beforeHash;
  if (
    !rawPath ||
    rawPath.endsWith("/") ||
    rawPath.includes("\\") ||
    rawPath.includes(":")
  ) {
    return null;
  }

  const decodedSegments: string[] = [];
  for (const part of rawPath.split("/")) {
    let decoded: string;
    try {
      decoded = decodeURIComponent(part);
    } catch {
      return null;
    }
    if (
      decoded.includes("/") ||
      decoded.includes("\\") ||
      decoded.includes(":") ||
      controlCharPattern.test(decoded)
    ) {
      return null;
    }
    if (decoded === "" || decoded === ".") continue;
    decodedSegments.push(decoded);
  }
  if (decodedSegments.length === 0) return null;

  const anchor = currentPath.trim();
  if (!anchor || controlCharPattern.test(anchor)) return null;
  const slashAnchor = anchor.replaceAll("\\", "/");
  let prefix = "";
  let rest = slashAnchor;
  if (slashAnchor.startsWith("~/")) {
    prefix = "~/";
    rest = slashAnchor.slice(2);
  } else if (/^[a-z]:\//i.test(slashAnchor)) {
    prefix = slashAnchor.slice(0, 3);
    rest = slashAnchor.slice(3);
  } else if (slashAnchor.startsWith("/")) {
    prefix = "/";
    rest = slashAnchor.slice(1);
  }

  const anchorSegments = rest
    .split("/")
    .filter((segment) => segment !== "" && segment !== ".");
  if (anchorSegments.length === 0 || anchorSegments.includes("..")) {
    return null;
  }
  const dirSegments = anchorSegments.slice(0, -1);
  for (const segment of decodedSegments) {
    if (segment === "..") {
      if (dirSegments.length === 0) return null;
      dirSegments.pop();
    } else {
      dirSegments.push(segment);
    }
  }
  if (dirSegments.length === 0) return null;
  const leaf = dirSegments[dirSegments.length - 1];
  if (!/\.html?$/i.test(leaf)) return null;

  const joined = prefix + dirSegments.join("/");
  if (joined.length > 4096) return null;
  return { path: joined, hash };
}

/**
 * Validates a query-relative string or relative HTML path emitted by a sandboxed
 * HTML preview iframe and builds the next same-endpoint preview URL without
 * allowing mode/scope overrides.
 */
export function resolveHtmlPreviewNavigation(
  currentSrc: string,
  rawHref: string,
  origin: string,
  basePath?: string,
  baseHref?: string,
): HtmlPreviewNavigation | null {
  if (
    typeof rawHref !== "string" ||
    rawHref.length === 0 ||
    rawHref.length > 8192 ||
    controlCharPattern.test(rawHref)
  ) {
    return null;
  }
  let topCurrent: URL;
  try {
    topCurrent = new URL(currentSrc, origin);
  } catch {
    return null;
  }
  if (topCurrent.origin !== origin) {
    return null;
  }
  const anchorBasePath = basePath ?? (topCurrent.searchParams.get("path") ?? "");

  let current = topCurrent;
  if (baseHref !== undefined && baseHref !== "") {
    if (typeof baseHref !== "string" || !baseHref.startsWith("?")) {
      return null;
    }
    const resolvedBase = resolveHtmlPreviewNavigation(
      currentSrc,
      baseHref,
      origin,
      anchorBasePath,
    );
    if (!resolvedBase) return null;
    try {
      current = new URL(resolvedBase.src, origin);
    } catch {
      return null;
    }
  }

  let nextPath: string | null;
  let nextHash = "";
  const currentPath = current.searchParams.get("path") ?? "";
  if (rawHref.startsWith("?")) {
    let incoming: URL;
    try {
      incoming = new URL(rawHref, "https://preview.invalid");
    } catch {
      return null;
    }
    if (
      incoming.origin !== "https://preview.invalid" ||
      incoming.pathname !== "/"
    ) {
      return null;
    }
    nextPath = incoming.searchParams.get("path");
    nextHash = incoming.hash;
  } else {
    const relative = resolveRelativeHtmlPath(currentPath, rawHref);
    if (!relative) return null;
    nextPath = relative.path;
    nextHash = relative.hash;
  }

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
  if (attachmentPreviewPattern.test(pathname)) {
    if (nextPath !== (topCurrent.searchParams.get("path") ?? "")) return null;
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
      !isWithinSameDirectoryTree(anchorBasePath, nextPath)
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
  next.hash = nextHash;

  const title = htmlPreviewTitle(nextPath);
  if (!title) return null;

  return {
    src: currentSrc.startsWith("/")
      ? next.pathname + next.search + next.hash
      : next.href,
    path: nextPath,
    hash: next.hash,
    title,
  };
}

/**
 * Validates a nested relative HTML <iframe> request from a sandboxed preview.
 * Single-file attachments and CDN-enabled visualization previews are rejected.
 */
export function resolveHtmlPreviewFrameTarget(
  currentSrc: string,
  rawHref: string,
  origin: string,
  basePath?: string,
  baseHref?: string,
): HtmlPreviewFrameTarget | null {
  let current: URL;
  try {
    current = new URL(currentSrc, origin);
  } catch {
    return null;
  }
  if (
    current.origin !== origin ||
    attachmentPreviewPattern.test(current.pathname) ||
    isVisualizationPreview(current)
  ) {
    return null;
  }
  const target = resolveHtmlPreviewNavigation(
    currentSrc,
    rawHref,
    origin,
    basePath,
    baseHref,
  );
  if (!target) return null;
  const resolvedURL = new URL(target.src, origin);
  resolvedURL.hash = "";
  return {
    ...target,
    fetchSrc: currentSrc.startsWith("/")
      ? resolvedURL.pathname + resolvedURL.search
      : resolvedURL.href,
    base: resolvedURL.search,
  };
}
