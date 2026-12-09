import {
  copyFileSync,
  existsSync,
  mkdtempSync,
  rmSync,
  chmodSync,
} from "node:fs";
import { tmpdir } from "node:os";
import { basename, join } from "node:path";
import { DatabaseSync } from "node:sqlite";
import type { BrowserImportFailureReason } from "../../shared/contract";

export type CookieSameSite = "unspecified" | "no_restriction" | "lax" | "strict";

export interface ImportedCookie {
  url: string;
  name: string;
  value: string;
  /** Omit for host-only cookies: Electron widens any supplied domain and rejects __Host- cookies with one. */
  domain: string | undefined;
  path: string;
  secure: boolean;
  httpOnly: boolean;
  expirationDate: number | undefined;
  sameSite: CookieSameSite;
}

export interface CookieReadResult {
  cookies: ImportedCookie[];
  undecryptable: number;
  undecryptableHosts: string[];
}

export class BrowserImportError extends Error {
  readonly sourceId: string;
  readonly reason: BrowserImportFailureReason;

  constructor(
    sourceId: string,
    reason: BrowserImportFailureReason,
    options?: { cause?: unknown },
  ) {
    super(`browser_import_failed:${reason}:${sourceId}`, options);
    this.name = "BrowserImportError";
    this.sourceId = sourceId;
    this.reason = reason;
  }
}

export function bareHost(host: string): string {
  return host.startsWith(".") ? host.slice(1) : host;
}

export function cookieScope(
  host: string,
  path: string,
  secure: boolean,
): { url: string; domain: string | undefined } {
  const isDomainCookie = host.startsWith(".");
  const unwrappedHost = bareHost(host);
  const authority =
    unwrappedHost.includes(":") &&
    !(unwrappedHost.startsWith("[") && unwrappedHost.endsWith("]"))
      ? `[${unwrappedHost}]`
      : unwrappedHost;
  const normalizedPath = path && path.startsWith("/") ? path : "/";
  return {
    url: `${secure ? "https" : "http"}://${authority}${normalizedPath}`,
    domain: isDomainCookie ? host : undefined,
  };
}

export function normalizeDomainFilters(
  domains: readonly string[] | undefined,
): string[] | undefined {
  if (!domains || domains.length === 0) return undefined;
  const normalized = new Set<string>();
  for (const raw of domains) {
    let cleaned = raw.trim().toLowerCase();
    if (!cleaned) continue;
    if (cleaned.startsWith("http://") || cleaned.startsWith("https://")) {
      try {
        cleaned = new URL(cleaned).hostname.toLowerCase();
      } catch {
        continue;
      }
    }
    cleaned = cleaned.replace(/^\*+\./, "").replace(/^\.+/, "").replace(/\.+$/, "");
    if (!cleaned || cleaned.includes("/") || cleaned.includes(" ")) continue;
    normalized.add(cleaned);
  }
  return normalized.size > 0 ? Array.from(normalized) : undefined;
}

/**
 * Matches a cookie host_key against normalized domain filters.
 * A filter "example.com" matches "example.com", ".example.com", and any subdomain like "app.example.com".
 */
export function matchesDomainFilter(
  hostKey: string,
  normalizedFilters: readonly string[] | undefined,
): boolean {
  if (!normalizedFilters || normalizedFilters.length === 0) return true;
  const host = bareHost(hostKey).toLowerCase();
  for (const filter of normalizedFilters) {
    if (host === filter || host.endsWith(`.${filter}`)) {
      return true;
    }
  }
  return false;
}

/**
 * Takes an isolated read-only snapshot of a browser SQLite cookie database
 * inside a 0700 temp directory so we never write to or lock the source browser DB.
 */
export function withDatabaseSnapshot<T>(
  cookiePath: string,
  fn: (snapshotPath: string) => T,
): T {
  const dir = mkdtempSync(join(tmpdir(), "lever-cookie-import-"));
  try {
    try {
      chmodSync(dir, 0o700);
    } catch {
      // Best-effort on Windows.
    }
    const target = join(dir, basename(cookiePath));
    let snapshotted = false;
    try {
      const db = new DatabaseSync(cookiePath, { readOnly: true });
      try {
        db.prepare("VACUUM INTO ?").run(target);
        snapshotted = true;
      } finally {
        db.close();
      }
    } catch {
      snapshotted = false;
    }
    if (!snapshotted) {
      copyFileSync(cookiePath, target);
      for (const suffix of ["-wal", "-shm"]) {
        const sibling = `${cookiePath}${suffix}`;
        if (existsSync(sibling)) {
          try {
            copyFileSync(sibling, `${target}${suffix}`);
          } catch {
            // Ignore transient journal absence.
          }
        }
      }
    }
    return fn(target);
  } finally {
    try {
      rmSync(dir, { recursive: true, force: true });
    } catch {
      // Ignore cleanup errors.
    }
  }
}
