import { DatabaseSync } from "node:sqlite";
import type { BrowserImportDomainSummary } from "../../shared/contract";
import {
  bareHost,
  BrowserImportError,
  cookieScope,
  matchesDomainFilter,
  normalizeDomainFilters,
  withDatabaseSnapshot,
  type CookieReadResult,
  type CookieSameSite,
  type ImportedCookie,
} from "./cookie-db.ts";

const SAMESITE_NONE = 0;
const SAMESITE_LAX = 1;
const SAMESITE_STRICT = 2;

const FIREFOX_RAW_SAMESITE_FIRST_SCHEMA = 10;
const FIREFOX_RAW_SAMESITE_LAST_SCHEMA = 14;
const FIREFOX_EXPIRY_MILLISECONDS_SCHEMA = 16;

function sameSiteFromColumn(
  value: number | null,
  rawValue: number | null,
): CookieSameSite {
  if (value === null) return "unspecified";
  if (value === SAMESITE_LAX && rawValue === SAMESITE_NONE) return "unspecified";
  if (value === SAMESITE_NONE) return "no_restriction";
  if (value === SAMESITE_LAX) return "lax";
  if (value === SAMESITE_STRICT) return "strict";
  return "unspecified";
}

function expiryToSeconds(
  expiry: number,
  schemaVersion: number,
): number | undefined {
  if (!Number.isFinite(expiry) || expiry <= 0) return undefined;
  return schemaVersion >= FIREFOX_EXPIRY_MILLISECONDS_SCHEMA
    ? Math.floor(expiry / 1000)
    : expiry;
}

interface FirefoxCookieRow {
  host: string;
  name: string;
  value: string;
  path: string;
  expiry: number;
  isSecure: number;
  isHttpOnly: number;
  sameSite: number | null;
  rawSameSite: number | null;
}

export function readFirefoxCookies(
  sourceId: string,
  cookieDatabasePath: string,
  opts?: { domains?: readonly string[]; nowSeconds?: number },
): CookieReadResult {
  const filters = normalizeDomainFilters(opts?.domains);
  const nowSeconds = opts?.nowSeconds ?? Math.floor(Date.now() / 1000);
  try {
    return withDatabaseSnapshot(cookieDatabasePath, (snapshotPath) => {
      const db = new DatabaseSync(snapshotPath, { readOnly: true });
      let rows: FirefoxCookieRow[] = [];
      let schemaVersion = 0;
      try {
        const versionRow = db
          .prepare("pragma user_version")
          .get() as { user_version?: number } | undefined;
        schemaVersion = Number(versionRow?.user_version ?? 0);
        const hasRawSameSite =
          schemaVersion >= FIREFOX_RAW_SAMESITE_FIRST_SCHEMA &&
          schemaVersion <= FIREFOX_RAW_SAMESITE_LAST_SCHEMA;
        const sql = hasRawSameSite
          ? `select host, name, value, path, expiry, isSecure, isHttpOnly, sameSite, rawSameSite
               from moz_cookies where originAttributes = ''`
          : `select host, name, value, path, expiry, isSecure, isHttpOnly, sameSite, null as rawSameSite
               from moz_cookies where originAttributes = ''`;
        rows = db.prepare(sql).all() as unknown as FirefoxCookieRow[];
      } finally {
        db.close();
      }

      const cookies: ImportedCookie[] = [];
      for (const row of rows) {
        if (typeof row.host !== "string" || typeof row.name !== "string") continue;
        if (!matchesDomainFilter(row.host, filters)) continue;
        const expirationDate = expiryToSeconds(Number(row.expiry), schemaVersion);
        if (expirationDate !== undefined && expirationDate <= nowSeconds) continue;
        const secure = Number(row.isSecure) === 1;
        const cookiePath =
          typeof row.path === "string" && row.path ? row.path : "/";
        const scope = cookieScope(row.host, cookiePath, secure);
        cookies.push({
          url: scope.url,
          name: row.name,
          value: String(row.value ?? ""),
          domain: scope.domain,
          path: cookiePath,
          secure,
          httpOnly: Number(row.isHttpOnly) === 1,
          expirationDate,
          sameSite: sameSiteFromColumn(
            row.sameSite === null ? null : Number(row.sameSite),
            row.rawSameSite === null ? null : Number(row.rawSameSite),
          ),
        });
      }

      return { cookies, undecryptable: 0, undecryptableHosts: [] };
    });
  } catch (err) {
    if (err instanceof BrowserImportError) throw err;
    throw new BrowserImportError(sourceId, "readFailed", { cause: err });
  }
}

export function listFirefoxCookieDomains(
  cookieDatabasePath: string,
  nowSeconds: number = Math.floor(Date.now() / 1000),
): BrowserImportDomainSummary[] {
  return withDatabaseSnapshot(cookieDatabasePath, (snapshotPath) => {
    const db = new DatabaseSync(snapshotPath, { readOnly: true });
    try {
      const versionRow = db
        .prepare("pragma user_version")
        .get() as { user_version?: number } | undefined;
      const schemaVersion = Number(versionRow?.user_version ?? 0);
      const nowThreshold =
        schemaVersion >= FIREFOX_EXPIRY_MILLISECONDS_SCHEMA
          ? nowSeconds * 1000
          : nowSeconds;
      const rows = db
        .prepare(
          `select host, count(*) as count from moz_cookies
           where originAttributes = '' and (expiry <= 0 or expiry > ?)
           group by host`,
        )
        .all(nowThreshold) as Array<{ host?: unknown; count?: unknown }>;

      const counts = new Map<string, number>();
      for (const row of rows) {
        if (typeof row.host !== "string" || !row.host) continue;
        const host = bareHost(row.host).toLowerCase();
        if (!host) continue;
        counts.set(host, (counts.get(host) ?? 0) + Number(row.count ?? 0));
      }
      return Array.from(counts.entries())
        .map(([domain, cookieCount]) => ({ domain, cookieCount }))
        .sort((a, b) => b.cookieCount - a.cookieCount || a.domain.localeCompare(b.domain));
    } finally {
      db.close();
    }
  });
}
