const VIDEO_MIME_BY_EXT = new Map<string, string>([
  ["avi", "video/x-msvideo"],
  ["m4v", "video/mp4"],
  ["mkv", "video/x-matroska"],
  ["mov", "video/quicktime"],
  ["mp4", "video/mp4"],
  ["ogv", "video/ogg"],
  ["webm", "video/webm"],
]);

const INLINE_VIDEO_MIME_TYPES = new Set<string>([
  "video/mp4",
  "video/webm",
  "video/quicktime",
  "video/ogg",
]);

const IMAGE_MIME_TYPES = new Set<string>([
  "image/png",
  "image/jpeg",
  "image/webp",
  "image/gif",
]);

const IMAGE_MIME_BY_EXT = new Map<string, string>([
  ["png", "image/png"],
  ["jpg", "image/jpeg"],
  ["jpeg", "image/jpeg"],
  ["webp", "image/webp"],
  ["gif", "image/gif"],
]);

const GENERIC_OR_TS_MIME_TYPES = new Set<string>([
  "",
  "application/octet-stream",
  "binary/octet-stream",
  "application/ogg",
  "video/mp2t",
  "video/vnd.dlna.mpeg-tts",
]);

function baseMime(raw?: string): string {
  return (raw ?? "").split(";", 1)[0]?.trim().toLowerCase() ?? "";
}

function fileExtension(name: string): string {
  const dot = name.lastIndexOf(".");
  if (dot <= 0 || dot === name.length - 1) return "";
  return name.slice(dot + 1).toLowerCase();
}

/**
 * Resolves a video MIME type from metadata or filename extension while
 * explicitly ignoring MPEG-TS types commonly misassigned to TypeScript files.
 */
export function videoMimeType(file: {
  readonly name: string;
  readonly mediaType?: string;
  readonly type?: string;
}): string | null {
  const mime = baseMime(file.mediaType ?? file.type);
  if (mime === "video/avi") return "video/x-msvideo";
  if (
    mime.startsWith("video/") &&
    mime !== "video/" &&
    mime !== "video/*" &&
    !GENERIC_OR_TS_MIME_TYPES.has(mime)
  ) {
    return mime;
  }
  if (!GENERIC_OR_TS_MIME_TYPES.has(mime)) return null;
  const ext = fileExtension(file.name);
  if (mime === "application/ogg" && ext !== "ogv") return null;
  return VIDEO_MIME_BY_EXT.get(ext) ?? null;
}

export function isVideoAttachment(file: {
  readonly name: string;
  readonly mediaType?: string;
  readonly type?: string;
}): boolean {
  return videoMimeType(file) !== null;
}

export function isInlineVideoAttachment(file: {
  readonly name: string;
  readonly mediaType?: string;
  readonly type?: string;
}): boolean {
  const mime = videoMimeType(file);
  return mime !== null && INLINE_VIDEO_MIME_TYPES.has(mime);
}

export function isSupportedImageAttachment(file: {
  readonly name: string;
  readonly mediaType?: string;
  readonly type?: string;
}): boolean {
  const mime = baseMime(file.mediaType ?? file.type);
  if (IMAGE_MIME_TYPES.has(mime)) return true;
  if (mime !== "" && mime !== "application/octet-stream") return false;
  return IMAGE_MIME_BY_EXT.has(fileExtension(file.name));
}

/**
 * Seeks a paused preview video slightly past 0s so thumbnails show an actual
 * frame rather than an initial black keyframe.
 */
export function prepareVideoFirstFrame(
  video: Pick<
    HTMLVideoElement,
    "autoplay" | "currentTime" | "duration" | "paused" | "played" | "seeking"
  >,
): void {
  if (
    video.autoplay ||
    !video.paused ||
    video.seeking ||
    video.currentTime !== 0 ||
    video.played.length > 0 ||
    !Number.isFinite(video.duration) ||
    video.duration <= 0
  ) {
    return;
  }
  try {
    video.currentTime = Math.min(0.1, video.duration / 2);
  } catch {
    // Ignore rejected preview seeks; fallback UI stays usable.
  }
}

export function formatAttachmentBytes(size: number): string {
  if (size < 1024) return `${size} B`;
  if (size < 1024 * 1024) return `${Math.ceil(size / 1024)} KB`;
  return `${(size / 1024 / 1024).toFixed(1)} MB`;
}
