import type {
  BrowserImportFailureReason,
  BrowserImportSource,
} from "@/api/desktop";

export const BROWSER_IMPORT_FAILURE_REASONS: readonly BrowserImportFailureReason[] =
  [
    "notInstalled",
    "needsDiskAccess",
    "needsKeychainApproval",
    "keychainItemMissing",
    "browserRunning",
    "unsupportedPlatform",
    "keychainUnavailable",
    "unknownSource",
    "unknownSourceProfile",
    "sessionUnavailable",
    "importInProgress",
    "readFailed",
  ];

const FAILURE_REASON_SET = new Set<string>(BROWSER_IMPORT_FAILURE_REASONS);

export function parseBrowserImportFailureReason(
  cause: unknown,
): BrowserImportFailureReason {
  const message =
    cause instanceof Error
      ? cause.message
      : typeof cause === "string"
        ? cause
        : String(cause ?? "");
  const match = /browser_import_failed:([a-zA-Z]+)(?::|$)/.exec(message);
  if (match?.[1] && FAILURE_REASON_SET.has(match[1])) {
    return match[1] as BrowserImportFailureReason;
  }
  return "readFailed";
}

export function isRetryableImportFailure(
  reason: BrowserImportFailureReason,
): boolean {
  switch (reason) {
    case "needsDiskAccess":
    case "needsKeychainApproval":
    case "keychainItemMissing":
    case "keychainUnavailable":
    case "readFailed":
    case "sessionUnavailable":
    case "importInProgress":
      return true;
    default:
      return false;
  }
}

export function filterVisibleImportSources(
  sources: readonly BrowserImportSource[],
): BrowserImportSource[] {
  return sources.filter((source) => source.unavailable !== "notInstalled");
}

export function isSourceSelectable(source: BrowserImportSource): boolean {
  return (
    source.unavailable === undefined ||
    source.unavailable === "browserRunning"
  );
}

export type ImportScopeMode = "domains" | "all";

export type ImportTargetSelection =
  | { kind: "new" }
  | { kind: "existing"; profileId: string };

export type ImportWizardStep =
  | { step: "sources" }
  | { step: "quit" }
  | { step: "configure" }
  | { step: "checking" }
  | { step: "importing" }
  | {
      step: "done";
      imported: number;
      skipped: number;
      skippedDomains: string[];
      targetProfileId: string;
      targetProfileName: string;
    }
  | { step: "blocked"; reason: BrowserImportFailureReason };

export function stepForSelectedSource(
  source: BrowserImportSource,
): ImportWizardStep {
  if (source.unavailable === "browserRunning") return { step: "quit" };
  if (source.unavailable !== undefined) {
    return { step: "blocked", reason: source.unavailable };
  }
  if (source.profiles.length === 0) {
    return { step: "blocked", reason: "unknownSourceProfile" };
  }
  return { step: "configure" };
}

export function suggestedImportedProfileName(opts: {
  sourceName: string;
  sourceProfileName?: string;
  scopeMode: ImportScopeMode;
  selectedDomains: readonly string[];
}): string {
  if (opts.scopeMode === "domains" && opts.selectedDomains.length === 1) {
    return `${opts.sourceName} · ${opts.selectedDomains[0]}`;
  }
  const profile = opts.sourceProfileName?.trim();
  if (
    profile &&
    profile.toLowerCase() !== "default" &&
    profile.toLowerCase() !== "person 1" &&
    profile.toLowerCase() !== opts.sourceName.toLowerCase()
  ) {
    return `${opts.sourceName} (${profile})`;
  }
  return opts.sourceName;
}
