import type { Session } from "electron";
import path from "node:path";
import {
  INCOGNITO_BROWSER_PROFILE_ID,
  type BrowserImportDomainSummary,
  type BrowserImportInput,
  type BrowserImportResult,
  type BrowserImportSource,
  type BrowserImportSourceId,
} from "../../shared/contract.ts";
import {
  isValidBrowserImportSourceId,
  isValidBrowserProfileId,
} from "../../shared/validation.ts";
import {
  listChromiumCookieDomains,
  readChromiumCookies,
  type DarwinKeychainReader,
} from "./chromium-cookies.ts";
import { BrowserImportError, type CookieReadResult } from "./cookie-db.ts";
import { listFirefoxCookieDomains, readFirefoxCookies } from "./firefox-cookies.ts";
import {
  BROWSER_IMPORT_SOURCES,
  defaultSourcePathContext,
  listSourceProfiles,
  resolveCookieDatabase,
  sourceUnavailableReason,
  type BrowserImportPathContext,
  type BrowserImportSourceDefinition,
  type ProcessLivenessProbe,
} from "./sources.ts";

export { BrowserImportError };

export interface CookieStoreSession {
  cookies: Pick<Session["cookies"], "set" | "flushStore">;
}

function cookieHost(url: string): string {
  try {
    return new URL(url).hostname;
  } catch {
    return url;
  }
}

export async function writeImportedCookies(
  session: CookieStoreSession,
  read: CookieReadResult,
): Promise<BrowserImportResult> {
  let imported = 0;
  let skipped = read.undecryptable;
  const skippedDomains = new Set<string>(read.undecryptableHosts);

  for (const cookie of read.cookies) {
    try {
      await session.cookies.set({
        url: cookie.url,
        name: cookie.name,
        value: cookie.value,
        ...(cookie.domain === undefined ? {} : { domain: cookie.domain }),
        path: cookie.path,
        secure: cookie.secure,
        httpOnly: cookie.httpOnly,
        sameSite: cookie.sameSite,
        ...(cookie.expirationDate === undefined
          ? {}
          : { expirationDate: cookie.expirationDate }),
      });
      imported += 1;
    } catch {
      skipped += 1;
      skippedDomains.add(cookieHost(cookie.url));
    }
  }

  if (imported > 0) {
    try {
      await session.cookies.flushStore();
    } catch {
      // Best-effort flush; cookies are already set in Electron session.
    }
  }

  return {
    imported,
    skipped,
    skippedDomains: Array.from(skippedDomains).slice(0, 20),
  };
}

export class BrowserImportService {
  private inFlight = false;
  private readonly getContext: () => BrowserImportPathContext;
  private readonly isProcessAlive?: ProcessLivenessProbe;
  private readonly readDarwinKeychain?: DarwinKeychainReader;

  constructor(opts?: {
    getContext?: () => BrowserImportPathContext;
    isProcessAlive?: ProcessLivenessProbe;
    readDarwinKeychain?: DarwinKeychainReader;
  }) {
    this.getContext = opts?.getContext ?? defaultSourcePathContext;
    this.isProcessAlive = opts?.isProcessAlive;
    this.readDarwinKeychain = opts?.readDarwinKeychain;
  }

  private findDefinition(sourceId: string): BrowserImportSourceDefinition {
    if (!isValidBrowserImportSourceId(sourceId)) {
      throw new BrowserImportError(sourceId, "unknownSource");
    }
    const definition = BROWSER_IMPORT_SOURCES.find(
      (candidate) => candidate.id === sourceId,
    );
    if (!definition) {
      throw new BrowserImportError(sourceId, "unknownSource");
    }
    return definition;
  }

  private resolveValidatedDatabase(
    definition: BrowserImportSourceDefinition,
    context: BrowserImportPathContext,
    sourceProfileDirectory: string,
  ): string {
    const blocked = sourceUnavailableReason(
      definition,
      context,
      this.isProcessAlive,
    );
    if (blocked !== undefined) {
      throw new BrowserImportError(definition.id, blocked);
    }
    // Match against freshly listed profiles to prevent directory traversal outside browser user-data.
    const profiles = listSourceProfiles(definition, context, {
      includeCounts: false,
    });
    const matched = profiles.find(
      (profile) => profile.directory === sourceProfileDirectory,
    );
    if (!matched) {
      throw new BrowserImportError(definition.id, "unknownSourceProfile");
    }
    const databasePath = resolveCookieDatabase(
      definition,
      context,
      matched.directory,
    );
    if (!databasePath) {
      throw new BrowserImportError(definition.id, "readFailed");
    }
    return databasePath;
  }

  listSources(): BrowserImportSource[] {
    const context = this.getContext();
    return BROWSER_IMPORT_SOURCES.map((definition) => {
      const unavailable = sourceUnavailableReason(
        definition,
        context,
        this.isProcessAlive,
      );
      return {
        id: definition.id,
        name: definition.name,
        profiles:
          unavailable === undefined
            ? listSourceProfiles(definition, context)
            : [],
        ...(unavailable === undefined ? {} : { unavailable }),
      };
    });
  }

  listDomains(
    sourceId: BrowserImportSourceId,
    sourceProfileDirectory: string,
  ): BrowserImportDomainSummary[] {
    const context = this.getContext();
    const definition = this.findDefinition(sourceId);
    const databasePath = this.resolveValidatedDatabase(
      definition,
      context,
      sourceProfileDirectory,
    );
    try {
      return definition.engine === "firefox"
        ? listFirefoxCookieDomains(databasePath)
        : listChromiumCookieDomains(databasePath);
    } catch (err) {
      if (err instanceof BrowserImportError) throw err;
      throw new BrowserImportError(definition.id, "readFailed", { cause: err });
    }
  }

  async importCookies(
    input: BrowserImportInput,
    getSession: (profileId: string) => CookieStoreSession,
  ): Promise<BrowserImportResult> {
    if (this.inFlight) {
      throw new BrowserImportError(input.sourceId, "importInProgress");
    }
    if (
      !isValidBrowserProfileId(input.targetProfileId) ||
      input.targetProfileId === INCOGNITO_BROWSER_PROFILE_ID
    ) {
      throw new BrowserImportError(input.sourceId, "sessionUnavailable");
    }

    this.inFlight = true;
    try {
      const context = this.getContext();
      const definition = this.findDefinition(input.sourceId);
      const databasePath = this.resolveValidatedDatabase(
        definition,
        context,
        input.sourceProfileDirectory,
      );

      let readResult: CookieReadResult;
      if (definition.engine === "firefox") {
        readResult = readFirefoxCookies(definition.id, databasePath, {
          domains: input.domains,
        });
      } else {
        const userDataDir = definition.userDataDirectory(context);
        readResult = await readChromiumCookies({
          sourceId: definition.id,
          cookieDatabasePath: databasePath,
          keychainService: definition.keychainService,
          keychainAccount: definition.keychainAccount,
          windowsLocalStatePath:
            context.platform === "win32" && userDataDir
              ? path.join(userDataDir, "Local State")
              : undefined,
          platform: context.platform,
          domains: input.domains,
          readDarwinKeychain: this.readDarwinKeychain,
        });
      }

      let targetSession: CookieStoreSession;
      try {
        targetSession = getSession(input.targetProfileId);
      } catch (err) {
        throw new BrowserImportError(definition.id, "sessionUnavailable", {
          cause: err,
        });
      }

      return await writeImportedCookies(targetSession, readResult);
    } finally {
      this.inFlight = false;
    }
  }
}
