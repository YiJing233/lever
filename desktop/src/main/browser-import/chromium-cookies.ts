import { execFile } from "node:child_process";
import { createDecipheriv, createHash, pbkdf2Sync } from "node:crypto";
import { readFileSync } from "node:fs";
import { join } from "node:path";
import { DatabaseSync } from "node:sqlite";
import type {
  BrowserImportDomainSummary,
  BrowserImportFailureReason,
} from "../../shared/contract";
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

const KEY_SALT = "saltysalt";
const KEY_LENGTH = 16;
const MAC_KEY_ITERATIONS = 1003;
const LINUX_KEY_ITERATIONS = 1;
const LINUX_FALLBACK_PASSPHRASE = "peanuts";

/** OSCrypt's CBC mode uses a fixed IV of 16 ASCII spaces rather than a per-record IV. */
const AES_CBC_IV = Buffer.alloc(16, 0x20);
const AES_GCM_NONCE_LENGTH = 12;
const AES_GCM_TAG_LENGTH = 16;
const WEBKIT_EPOCH_OFFSET_SECONDS = 11_644_473_600;
const DPAPI_PREFIX = Buffer.from("DPAPI");
const WINDOWS_KEY_LENGTH = 32;

const WINDOWS_DPAPI_SCRIPT =
  "Add-Type -AssemblyName System.Security;" +
  "$value=[Console]::In.ReadToEnd();" +
  "$encrypted=[Convert]::FromBase64String($value);" +
  "$plain=[Security.Cryptography.ProtectedData]::Unprotect($encrypted,$null,[Security.Cryptography.DataProtectionScope]::CurrentUser);" +
  "[Console]::Out.Write([Convert]::ToBase64String($plain))";

export interface ChromiumKeyMaterial {
  cbcV10?: Buffer;
  cbcEmpty?: Buffer;
  gcmV10?: Buffer;
}

export type DarwinKeychainReader = (
  service: string,
  account: string,
) => Promise<string>;

interface DarwinKeychainAddon {
  getGenericPassword(service: string, account: string): Promise<string>;
}

let cachedDarwinAddon: DarwinKeychainAddon | null | undefined;

function loadDarwinKeychainAddon(): DarwinKeychainAddon | null {
  if (cachedDarwinAddon !== undefined) return cachedDarwinAddon;
  if (process.platform !== "darwin") {
    cachedDarwinAddon = null;
    return null;
  }
  try {
    const addonPath = join(__dirname, "keychain_darwin.node");
    // eslint-disable-next-line @typescript-eslint/no-require-imports
    const loaded = require(addonPath) as DarwinKeychainAddon;
    cachedDarwinAddon =
      typeof loaded?.getGenericPassword === "function" ? loaded : null;
  } catch {
    cachedDarwinAddon = null;
  }
  return cachedDarwinAddon;
}

function classifyKeychainError(err: unknown): BrowserImportFailureReason {
  const code = (err as { code?: unknown } | undefined)?.code;
  if (
    code === "keychainItemMissing" ||
    code === "needsKeychainApproval" ||
    code === "keychainUnavailable"
  ) {
    return code;
  }
  const message = String((err as { message?: unknown } | undefined)?.message ?? "");
  if (/not found|itemMissing/i.test(message)) return "keychainItemMissing";
  if (/denied|cancel|approval|auth/i.test(message)) return "needsKeychainApproval";
  return "keychainUnavailable";
}

async function defaultReadDarwinKeychain(
  service: string,
  account: string,
): Promise<string> {
  const addon = loadDarwinKeychainAddon();
  if (!addon) {
    const err = new Error("macOS keychain addon unavailable") as Error & {
      code?: string;
    };
    err.code = "keychainUnavailable";
    throw err;
  }
  return addon.getGenericPassword(service, account);
}

function deriveCbcKey(passphrase: string, iterations: number): Buffer {
  return pbkdf2Sync(passphrase, KEY_SALT, iterations, KEY_LENGTH, "sha1");
}

function unwrapWindowsDpapiKey(
  wrapped: Buffer,
  sourceId: string,
): Promise<Buffer> {
  return new Promise((resolveKey, rejectKey) => {
    const windowsRoot = process.env.SystemRoot ?? process.env.WINDIR;
    const powershell = windowsRoot
      ? `${windowsRoot}\\System32\\WindowsPowerShell\\v1.0\\powershell.exe`
      : "powershell.exe";
    const child = execFile(
      powershell,
      [
        "-NoLogo",
        "-NoProfile",
        "-NonInteractive",
        "-WindowStyle",
        "Hidden",
        "-Command",
        WINDOWS_DPAPI_SCRIPT,
      ],
      { encoding: "utf8", timeout: 10_000, windowsHide: true },
      (err, stdout) => {
        if (err) {
          rejectKey(new BrowserImportError(sourceId, "readFailed", { cause: err }));
          return;
        }
        try {
          const plain = Buffer.from(stdout.trim(), "base64");
          if (plain.length !== WINDOWS_KEY_LENGTH) {
            rejectKey(new BrowserImportError(sourceId, "readFailed"));
            return;
          }
          resolveKey(plain);
        } catch (decodeErr) {
          rejectKey(
            new BrowserImportError(sourceId, "readFailed", { cause: decodeErr }),
          );
        }
      },
    );
    child.stdin?.end(wrapped.toString("base64"));
  });
}

async function readWindowsChromiumKey(
  localStatePath: string,
  sourceId: string,
): Promise<Buffer> {
  let parsed: {
    os_crypt?: {
      encrypted_key?: unknown;
      app_bound_encrypted_key?: unknown;
    };
  };
  try {
    parsed = JSON.parse(readFileSync(localStatePath, "utf8")) as typeof parsed;
  } catch (err) {
    throw new BrowserImportError(sourceId, "readFailed", { cause: err });
  }
  if (parsed?.os_crypt?.app_bound_encrypted_key !== undefined) {
    throw new BrowserImportError(sourceId, "unsupportedPlatform");
  }
  const encryptedKey = parsed?.os_crypt?.encrypted_key;
  if (typeof encryptedKey !== "string" || !encryptedKey) {
    throw new BrowserImportError(sourceId, "readFailed");
  }
  const wrapped = Buffer.from(encryptedKey, "base64");
  if (!wrapped.subarray(0, DPAPI_PREFIX.length).equals(DPAPI_PREFIX)) {
    throw new BrowserImportError(sourceId, "readFailed");
  }
  return unwrapWindowsDpapiKey(wrapped.subarray(DPAPI_PREFIX.length), sourceId);
}

export async function resolveChromiumKeys(opts: {
  sourceId: string;
  platform: NodeJS.Platform;
  keychainService?: string;
  keychainAccount?: string;
  windowsLocalStatePath?: string;
  readDarwinKeychain?: DarwinKeychainReader;
}): Promise<ChromiumKeyMaterial> {
  if (opts.platform === "darwin") {
    if (!opts.keychainService || !opts.keychainAccount) {
      throw new BrowserImportError(opts.sourceId, "unsupportedPlatform");
    }
    const reader = opts.readDarwinKeychain ?? defaultReadDarwinKeychain;
    let secret: string;
    try {
      secret = await reader(opts.keychainService, opts.keychainAccount);
    } catch (err) {
      throw new BrowserImportError(opts.sourceId, classifyKeychainError(err), {
        cause: err,
      });
    }
    if (!secret) {
      throw new BrowserImportError(opts.sourceId, "keychainItemMissing");
    }
    return { cbcV10: deriveCbcKey(secret, MAC_KEY_ITERATIONS) };
  }

  if (opts.platform === "win32") {
    if (!opts.windowsLocalStatePath) {
      throw new BrowserImportError(opts.sourceId, "unsupportedPlatform");
    }
    const gcmV10 = await readWindowsChromiumKey(
      opts.windowsLocalStatePath,
      opts.sourceId,
    );
    return { gcmV10 };
  }

  if (opts.platform === "linux") {
    return {
      cbcV10: deriveCbcKey(LINUX_FALLBACK_PASSPHRASE, LINUX_KEY_ITERATIONS),
      cbcEmpty: deriveCbcKey("", LINUX_KEY_ITERATIONS),
    };
  }

  throw new BrowserImportError(opts.sourceId, "unsupportedPlatform");
}

/** Chromium 127+ (schema >= 24) prefixes plaintext with SHA-256(host_key) to bind its domain. */
function stripDomainBinding(
  plaintext: Buffer,
  domain: string,
  schemaVersion: number,
): Buffer | null {
  if (schemaVersion < 24) return plaintext;
  const domainHash = createHash("sha256").update(domain).digest();
  return plaintext.length >= 32 && plaintext.subarray(0, 32).equals(domainHash)
    ? plaintext.subarray(32)
    : null;
}

function decryptCbc(
  payload: Buffer,
  key: Buffer,
  domain: string,
  schemaVersion: number,
): string | null {
  try {
    const decipher = createDecipheriv("aes-128-cbc", key, AES_CBC_IV);
    decipher.setAutoPadding(true);
    const plaintext = Buffer.concat([decipher.update(payload), decipher.final()]);
    return stripDomainBinding(plaintext, domain, schemaVersion)?.toString("utf8") ?? null;
  } catch {
    return null;
  }
}

function decryptGcm(
  payload: Buffer,
  key: Buffer,
  domain: string,
  schemaVersion: number,
): string | null {
  if (payload.length < AES_GCM_NONCE_LENGTH + AES_GCM_TAG_LENGTH) return null;
  try {
    const nonce = payload.subarray(0, AES_GCM_NONCE_LENGTH);
    const ciphertext = payload.subarray(AES_GCM_NONCE_LENGTH, -AES_GCM_TAG_LENGTH);
    const tag = payload.subarray(-AES_GCM_TAG_LENGTH);
    const decipher = createDecipheriv("aes-256-gcm", key, nonce);
    decipher.setAuthTag(tag);
    const plaintext = Buffer.concat([decipher.update(ciphertext), decipher.final()]);
    return stripDomainBinding(plaintext, domain, schemaVersion)?.toString("utf8") ?? null;
  } catch {
    return null;
  }
}

export function decryptChromiumValue(
  encrypted: Uint8Array,
  keys: ChromiumKeyMaterial,
  domain: string,
  schemaVersion = 23,
  platform: NodeJS.Platform = "darwin",
): string | null {
  const buffer = Buffer.from(encrypted);
  if (buffer.length === 0) return "";
  const prefix = buffer.subarray(0, 3).toString("latin1");
  const payload = buffer.subarray(3);

  if (platform === "win32") {
    return prefix === "v10" && keys.gcmV10
      ? decryptGcm(payload, keys.gcmV10, domain, schemaVersion)
      : null;
  }

  if (prefix === "v10") {
    if (!keys.cbcV10) return null;
    return (
      decryptCbc(payload, keys.cbcV10, domain, schemaVersion) ??
      (keys.cbcEmpty
        ? decryptCbc(payload, keys.cbcEmpty, domain, schemaVersion)
        : null)
    );
  }
  if (prefix === "v11") {
    // Without a Linux keyring secret, try empty-passphrase fallback only.
    return keys.cbcEmpty
      ? decryptCbc(payload, keys.cbcEmpty, domain, schemaVersion)
      : null;
  }
  if (platform === "darwin" || platform === "linux") {
    return stripDomainBinding(buffer, domain, schemaVersion)?.toString("utf8") ?? null;
  }
  return null;
}

function sameSiteFromColumn(value: number): CookieSameSite {
  if (value === 0) return "no_restriction";
  if (value === 1) return "lax";
  if (value === 2) return "strict";
  return "unspecified";
}

function toUnixSeconds(webkitSeconds: number): number | undefined {
  if (!Number.isFinite(webkitSeconds) || webkitSeconds <= 0) return undefined;
  return webkitSeconds - WEBKIT_EPOCH_OFFSET_SECONDS;
}

interface ChromiumCookieRow {
  host_key: string;
  name: string;
  value: string;
  encrypted_value: Uint8Array | null;
  path: string;
  expires_seconds: number;
  is_secure: number;
  is_httponly: number;
  samesite: number;
  top_frame_site_key: string;
}

export function readChromiumCookieDatabase(
  snapshotPath: string,
  keys: ChromiumKeyMaterial,
  platform: NodeJS.Platform,
  opts?: { domains?: readonly string[]; nowSeconds?: number },
): CookieReadResult {
  const filters = normalizeDomainFilters(opts?.domains);
  const nowSeconds = opts?.nowSeconds ?? Math.floor(Date.now() / 1000);
  const db = new DatabaseSync(snapshotPath, { readOnly: true });
  let rows: ChromiumCookieRow[] = [];
  let schemaVersion = 0;
  try {
    const table = db
      .prepare(
        "select 1 as ok from sqlite_master where type = 'table' and name = 'cookies'",
      )
      .get();
    if (!table) {
      return { cookies: [], undecryptable: 0, undecryptableHosts: [] };
    }
    const metaRow = db
      .prepare("select value from meta where key = 'version' limit 1")
      .get() as { value?: string | number } | undefined;
    schemaVersion = Number(metaRow?.value ?? 0);
    const sql =
      schemaVersion >= 15
        ? `select host_key, name, value, encrypted_value, path,
             expires_utc / 1000000 as expires_seconds, is_secure, is_httponly,
             samesite, top_frame_site_key from cookies`
        : `select host_key, name, value, encrypted_value, path,
             expires_utc / 1000000 as expires_seconds, is_secure, is_httponly,
             samesite, '' as top_frame_site_key from cookies`;
    rows = db.prepare(sql).all() as unknown as ChromiumCookieRow[];
  } finally {
    db.close();
  }

  const cookies: ImportedCookie[] = [];
  let undecryptable = 0;
  const undecryptableHosts = new Set<string>();

  for (const row of rows) {
    if (typeof row.host_key !== "string" || typeof row.name !== "string") continue;
    if (!matchesDomainFilter(row.host_key, filters)) continue;

    const expirationDate = toUnixSeconds(Number(row.expires_seconds));
    if (expirationDate !== undefined && expirationDate <= nowSeconds) continue;

    if (row.top_frame_site_key && row.top_frame_site_key !== "") {
      undecryptable += 1;
      undecryptableHosts.add(bareHost(row.host_key));
      continue;
    }

    const encrypted = row.encrypted_value ?? new Uint8Array(0);
    const value =
      encrypted.length === 0
        ? String(row.value ?? "")
        : decryptChromiumValue(
            encrypted,
            keys,
            row.host_key,
            schemaVersion,
            platform,
          );
    if (value === null) {
      undecryptable += 1;
      undecryptableHosts.add(bareHost(row.host_key));
      continue;
    }

    const secure = Number(row.is_secure) === 1;
    const cookiePath = typeof row.path === "string" && row.path ? row.path : "/";
    const scope = cookieScope(row.host_key, cookiePath, secure);
    cookies.push({
      url: scope.url,
      name: row.name,
      value,
      domain: scope.domain,
      path: cookiePath,
      secure,
      httpOnly: Number(row.is_httponly) === 1,
      expirationDate,
      sameSite: sameSiteFromColumn(Number(row.samesite)),
    });
  }

  return {
    cookies,
    undecryptable,
    undecryptableHosts: Array.from(undecryptableHosts),
  };
}

/** Lists active non-partitioned domains without touching Keychain or decrypting values. */
export function listChromiumCookieDomains(
  cookieDatabasePath: string,
  nowSeconds: number = Math.floor(Date.now() / 1000),
): BrowserImportDomainSummary[] {
  return withDatabaseSnapshot(cookieDatabasePath, (snapshotPath) => {
    const db = new DatabaseSync(snapshotPath, { readOnly: true });
    try {
      const table = db
        .prepare(
          "select 1 as ok from sqlite_master where type = 'table' and name = 'cookies'",
        )
        .get();
      if (!table) return [];
      const metaRow = db
        .prepare("select value from meta where key = 'version' limit 1")
        .get() as { value?: string | number } | undefined;
      const schemaVersion = Number(metaRow?.value ?? 0);
      const minWebkitSeconds = nowSeconds + WEBKIT_EPOCH_OFFSET_SECONDS;
      const rows = (
        schemaVersion >= 15
          ? db
              .prepare(
                `select host_key, count(*) as count from cookies
                 where top_frame_site_key = ''
                   and (expires_utc <= 0 or (expires_utc / 1000000) > ?)
                 group by host_key`,
              )
              .all(minWebkitSeconds)
          : db
              .prepare(
                `select host_key, count(*) as count from cookies
                 where expires_utc <= 0 or (expires_utc / 1000000) > ?
                 group by host_key`,
              )
              .all(minWebkitSeconds)
      ) as Array<{ host_key?: unknown; count?: unknown }>;

      const counts = new Map<string, number>();
      for (const row of rows) {
        if (typeof row.host_key !== "string" || !row.host_key) continue;
        const host = bareHost(row.host_key).toLowerCase();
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

export async function readChromiumCookies(opts: {
  sourceId: string;
  cookieDatabasePath: string;
  keychainService?: string;
  keychainAccount?: string;
  windowsLocalStatePath?: string;
  platform: NodeJS.Platform;
  domains?: readonly string[];
  nowSeconds?: number;
  readDarwinKeychain?: DarwinKeychainReader;
}): Promise<CookieReadResult> {
  const keys = await resolveChromiumKeys({
    sourceId: opts.sourceId,
    platform: opts.platform,
    keychainService: opts.keychainService,
    keychainAccount: opts.keychainAccount,
    windowsLocalStatePath: opts.windowsLocalStatePath,
    readDarwinKeychain: opts.readDarwinKeychain,
  });

  try {
    return withDatabaseSnapshot(opts.cookieDatabasePath, (snapshotPath) =>
      readChromiumCookieDatabase(snapshotPath, keys, opts.platform, {
        domains: opts.domains,
        nowSeconds: opts.nowSeconds,
      }),
    );
  } catch (err) {
    if (err instanceof BrowserImportError) throw err;
    throw new BrowserImportError(opts.sourceId, "readFailed", { cause: err });
  }
}
