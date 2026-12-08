export type CaptureErrorKey =
  | "diff.captureFailed"
  | "diff.captureTimedOut"
  | "diff.captureCloudIndex";

export function formatCaptureError(
  error: string,
  t: (key: CaptureErrorKey) => string,
): string {
  const lower = error.toLowerCase();
  if (lower.includes("context deadline exceeded")) {
    return t("diff.captureTimedOut");
  }
  if (lower.includes("git index is stored only in the cloud")) {
    return t("diff.captureCloudIndex");
  }
  return `${t("diff.captureFailed")}: ${error}`;
}
