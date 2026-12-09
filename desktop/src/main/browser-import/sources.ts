import { execFileSync } from "node:child_process";
import {
  closeSync,
  existsSync,
  openSync,
  readdirSync,
  readFileSync,
  readlinkSync,
  statSync,
} from "node:fs";
import { homedir, hostname, networkInterfaces } from "node:os";
import path from "node:path";
import { DatabaseSync } from "node:sqlite";
import type {
  BrowserImportSourceId,
  BrowserImportSourceProfile,
  BrowserImportUnavailableReason,
} from "../../shared/contract";

export type BrowserImportEngine = "chromium" | "firefox";

export interface BrowserImportPathContext {
  platform: NodeJS.Platform;
  home: string;
  linuxConfigHome: string;
  linuxChromeConfigHome: string;
  appData: string | undefined;
  localAppData: string | undefined;
  hostname: string;
  localAddresses: ReadonlySet<string>;
}

export interface BrowserImportSourceDefinition {
  id: BrowserImportSourceId;
  name: string;
  engine: BrowserImportEngine;
  platforms: readonly NodeJS.Platform[];
  userDataDirectory: (context: BrowserImportPathContext) => string | undefined;
  /** Optional Windows path used only to distinguish installed-but-unsupported Chromium browsers from notInstalled. */
  windowsDetectDirectory?: (
    context: BrowserImportPathContext,
  ) => string | undefined;
  alternateLinuxRoots?: (context: BrowserImportPathContext) => readonly string[];
  keychainService?: string;
  keychainAccount?: string;
}

const WEBKIT_EPOCH_OFFSET_SECONDS = 11_644_473_600;
const FIREFOX_EXPIRY_MILLISECONDS_SCHEMA = 16;

function macApplicationSupport(
  context: BrowserImportPathContext,
  ...segments: string[]
): string {
  return path.join(context.home, "Library", "Application Support", ...segments);
}

function chromiumSource(input: {
  id: BrowserImportSourceId;
  name: string;
  keychainService: string;
  keychainAccount: string;
  macSegments: readonly string[];
  linuxSegments?: readonly string[];
  windowsSegments?: readonly string[];
  windowsDetectSegments?: readonly string[];
}): BrowserImportSourceDefinition {
  return {
    id: input.id,
    name: input.name,
    engine: "chromium",
    platforms: [
      "darwin",
      ...(input.linuxSegments ? (["linux"] as const) : []),
      ...(input.windowsSegments ? (["win32"] as const) : []),
    ],
    keychainService: input.keychainService,
    keychainAccount: input.keychainAccount,
    userDataDirectory: (context) => {
      if (context.platform === "darwin") {
        return macApplicationSupport(context, ...input.macSegments);
      }
      if (context.platform === "win32") {
        return input.windowsSegments && context.localAppData
          ? path.join(context.localAppData, ...input.windowsSegments)
          : undefined;
      }
      return input.linuxSegments
        ? path.join(
            input.id === "chrome" || input.id === "chromium"
              ? context.linuxChromeConfigHome
              : context.linuxConfigHome,
            ...input.linuxSegments,
          )
        : undefined;
    },
    windowsDetectDirectory: input.windowsDetectSegments
      ? (context) =>
          context.localAppData
            ? path.join(context.localAppData, ...input.windowsDetectSegments!)
            : undefined
      : undefined,
  };
}

// Chrome 127+ App-Bound Encryption prevents other processes from reading Windows Chromium cookies.
export const BROWSER_IMPORT_SOURCES: readonly BrowserImportSourceDefinition[] = [
  chromiumSource({
    id: "chrome",
    name: "Chrome",
    keychainService: "Chrome Safe Storage",
    keychainAccount: "Chrome",
    macSegments: ["Google", "Chrome"],
    linuxSegments: ["google-chrome"],
    windowsDetectSegments: ["Google", "Chrome", "User Data"],
  }),
  chromiumSource({
    id: "edge",
    name: "Microsoft Edge",
    keychainService: "Microsoft Edge Safe Storage",
    keychainAccount: "Microsoft Edge",
    macSegments: ["Microsoft Edge"],
    linuxSegments: ["microsoft-edge"],
    windowsDetectSegments: ["Microsoft", "Edge", "User Data"],
  }),
  chromiumSource({
    id: "brave",
    name: "Brave",
    keychainService: "Brave Safe Storage",
    keychainAccount: "Brave",
    macSegments: ["BraveSoftware", "Brave-Browser"],
    linuxSegments: ["BraveSoftware", "Brave-Browser"],
    windowsDetectSegments: ["BraveSoftware", "Brave-Browser", "User Data"],
  }),
  chromiumSource({
    id: "arc",
    name: "Arc",
    keychainService: "Arc Safe Storage",
    keychainAccount: "Arc",
    macSegments: ["Arc", "User Data"],
  }),
  chromiumSource({
    id: "chromium",
    name: "Chromium",
    keychainService: "Chromium Safe Storage",
    keychainAccount: "Chromium",
    macSegments: ["Chromium"],
    linuxSegments: ["chromium"],
    windowsDetectSegments: ["Chromium", "User Data"],
  }),
  chromiumSource({
    id: "vivaldi",
    name: "Vivaldi",
    keychainService: "Vivaldi Safe Storage",
    keychainAccount: "Vivaldi",
    macSegments: ["Vivaldi"],
    linuxSegments: ["vivaldi"],
    windowsDetectSegments: ["Vivaldi", "User Data"],
  }),
  chromiumSource({
    id: "opera",
    name: "Opera",
    keychainService: "Opera Safe Storage",
    keychainAccount: "Opera",
    macSegments: ["com.operasoftware.Opera"],
    linuxSegments: ["opera"],
  }),
  chromiumSource({
    id: "helium",
    name: "Helium",
    keychainService: "Helium Storage Key",
    keychainAccount: "Helium",
    macSegments: ["net.imput.helium"],
    linuxSegments: ["net.imput.helium"],
    windowsSegments: ["imput", "Helium", "User Data"],
  }),
  {
    id: "firefox",
    name: "Firefox",
    engine: "firefox",
    platforms: ["darwin", "win32", "linux"],
    userDataDirectory: (context) => {
      if (context.platform === "darwin") {
        return macApplicationSupport(context, "Firefox");
      }
      if (context.platform === "win32") {
        return context.appData
          ? path.join(context.appData, "Mozilla", "Firefox")
          : undefined;
      }
      return path.join(context.home, ".mozilla", "firefox");
    },
    alternateLinuxRoots: (context) => [
      path.join(
        context.home,
        "snap",
        "firefox",
        "common",
        ".mozilla",
        "firefox",
      ),
    ],
  },
  {
    id: "zen",
    name: "Zen",
    engine: "firefox",
    platforms: ["darwin", "win32", "linux"],
    userDataDirectory: (context) => {
      if (context.platform === "darwin") {
        return macApplicationSupport(context, "zen");
      }
      if (context.platform === "win32") {
        return context.appData ? path.join(context.appData, "zen") : undefined;
      }
      return path.join(context.linuxConfigHome, "zen");
    },
    alternateLinuxRoots: (context) => [
      path.join(context.home, ".zen"),
      path.join(context.home, ".var", "app", "app.zen_browser.zen", "zen"),
    ],
  },
];

export function defaultSourcePathContext(): BrowserImportPathContext {
  const env = process.env;
  const home = env.HOME ?? env.USERPROFILE ?? homedir();
  const xdgConfigHome = env.XDG_CONFIG_HOME;
  const linuxConfigHome =
    xdgConfigHome && path.isAbsolute(xdgConfigHome)
      ? xdgConfigHome
      : path.join(home, ".config");
  const chromeConfigHome = env.CHROME_CONFIG_HOME;
  const addresses = new Set<string>(["127.0.0.1", "::1", "localhost"]);
  try {
    for (const entries of Object.values(networkInterfaces())) {
      for (const entry of entries ?? []) {
        if (entry.address) addresses.add(entry.address);
      }
    }
  } catch {
    // Ignore network interface enumeration errors.
  }
  return {
    platform: process.platform,
    home,
    linuxConfigHome,
    linuxChromeConfigHome:
      chromeConfigHome && path.isAbsolute(chromeConfigHome)
        ? chromeConfigHome
        : linuxConfigHome,
    appData: env.APPDATA,
    localAppData: env.LOCALAPPDATA,
    hostname: hostname(),
    localAddresses: addresses,
  };
}

export function isSafeProfileDirectory(directory: string): boolean {
  return (
    directory.length > 0 &&
    directory !== "." &&
    directory !== ".." &&
    !/[\\/]/.test(directory) &&
    !directory.includes("\u0000")
  );
}

function databaseFileExists(filePath: string): boolean {
  try {
    return statSync(filePath).isFile();
  } catch {
    return false;
  }
}

export function cookieDatabaseCandidatePaths(
  definition: BrowserImportSourceDefinition,
  context: BrowserImportPathContext,
  profileDirectory: string,
): string[] {
  const root = definition.userDataDirectory(context);
  if (root === undefined) return [];
  const profilePath = path.isAbsolute(profileDirectory)
    ? profileDirectory
    : path.join(root, profileDirectory);
  if (definition.engine === "firefox") {
    return [path.join(profilePath, "cookies.sqlite")];
  }
  // Prefer Chromium 96+'s Network/Cookies; upgrades leave the pre-96 Cookies file behind.
  return [
    path.join(profilePath, "Network", "Cookies"),
    path.join(profilePath, "Cookies"),
  ];
}

export function resolveCookieDatabase(
  definition: BrowserImportSourceDefinition,
  context: BrowserImportPathContext,
  profileDirectory: string,
): string | undefined {
  for (const candidate of cookieDatabaseCandidatePaths(
    definition,
    context,
    profileDirectory,
  )) {
    if (databaseFileExists(candidate)) return candidate;
  }
  return undefined;
}

/** Only [ProfileN] sections describe profiles; Install* sections only choose defaults. */
export function parseFirefoxProfiles(
  ini: string,
  root: string,
): BrowserImportSourceProfile[] {
  const profiles: BrowserImportSourceProfile[] = [];
  let current: { name?: string; path?: string; isRelative?: string } | null =
    null;

  const flush = () => {
    if (current?.path) {
      const candidate = current.path;
      const isRelative =
        current.isRelative === undefined || current.isRelative === "1";
      const validIsRelative =
        current.isRelative === undefined || /^[01]$/.test(current.isRelative);
      if (!validIsRelative || candidate.includes("\u0000")) {
        current = null;
        return;
      }

      let directory: string | undefined;
      if (isRelative) {
        if (!path.isAbsolute(candidate)) {
          const resolved = path.resolve(root, candidate);
          const relative = path.relative(root, resolved);
          const escapesRoot =
            relative === ".." ||
            relative.startsWith(`..${path.sep}`) ||
            path.isAbsolute(relative);
          if (!escapesRoot) directory = path.normalize(candidate);
        }
      } else if (path.isAbsolute(candidate)) {
        directory = path.normalize(candidate);
      }

      if (directory !== undefined) {
        profiles.push({ directory, name: current.name?.trim() || directory });
      }
    }
    current = null;
  };

  for (const rawLine of ini.split(/\r?\n/)) {
    const line = rawLine.trim();
    if (line.startsWith("[")) {
      flush();
      current = /^\[Profile\d+\]$/i.test(line) ? {} : null;
      continue;
    }
    if (!current) continue;
    const separator = line.indexOf("=");
    if (separator === -1) continue;
    const key = line.slice(0, separator).trim().toLowerCase();
    const value = line.slice(separator + 1).trim();
    if (key === "name") current.name = value;
    if (key === "path") current.path = value;
    if (key === "isrelative") current.isRelative = value;
  }
  flush();
  return profiles;
}

function countActiveCookiesInDatabase(
  definition: BrowserImportSourceDefinition,
  databasePath: string,
  nowSeconds: number,
): number | undefined {
  let db: DatabaseSync | null = null;
  try {
    db = new DatabaseSync(databasePath, { readOnly: true });
    if (definition.engine === "firefox") {
      const versionRow = db
        .prepare("pragma user_version")
        .get() as { user_version?: number } | undefined;
      const schemaVersion = Number(versionRow?.user_version ?? 0);
      const nowThreshold =
        schemaVersion >= FIREFOX_EXPIRY_MILLISECONDS_SCHEMA
          ? nowSeconds * 1000
          : nowSeconds;
      const row = db
        .prepare(
          "select count(*) as count from moz_cookies where originAttributes = '' and (expiry <= 0 or expiry > ?)",
        )
        .get(nowThreshold) as { count?: number } | undefined;
      return typeof row?.count === "number" ? row.count : undefined;
    }

    const table = db
      .prepare(
        "select 1 as ok from sqlite_master where type = 'table' and name = 'cookies'",
      )
      .get();
    if (!table) return 0;

    const metaRow = db
      .prepare("select value from meta where key = 'version' limit 1")
      .get() as { value?: string | number } | undefined;
    const schemaVersion = Number(metaRow?.value ?? 0);
    const minWebkitSeconds = nowSeconds + WEBKIT_EPOCH_OFFSET_SECONDS;
    const row =
      schemaVersion >= 15
        ? (db
            .prepare(
              "select count(*) as count from cookies where top_frame_site_key = '' and (expires_utc <= 0 or (expires_utc / 1000000) > ?)",
            )
            .get(minWebkitSeconds) as { count?: number } | undefined)
        : (db
            .prepare(
              "select count(*) as count from cookies where expires_utc <= 0 or (expires_utc / 1000000) > ?",
            )
            .get(minWebkitSeconds) as { count?: number } | undefined);
    return typeof row?.count === "number" ? row.count : undefined;
  } catch {
    return undefined;
  } finally {
    try {
      db?.close();
    } catch {
      // Ignore close errors.
    }
  }
}

function withCookieCounts(
  definition: BrowserImportSourceDefinition,
  context: BrowserImportPathContext,
  profiles: BrowserImportSourceProfile[],
  includeCounts: boolean,
  nowSeconds: number,
): BrowserImportSourceProfile[] {
  if (!includeCounts) return profiles;
  return profiles.map((profile) => {
    const database = resolveCookieDatabase(
      definition,
      context,
      profile.directory,
    );
    if (!database) return profile;
    const cookieCount = countActiveCookiesInDatabase(
      definition,
      database,
      nowSeconds,
    );
    return cookieCount === undefined ? profile : { ...profile, cookieCount };
  });
}

function listSourceProfilesInDirectory(
  definition: BrowserImportSourceDefinition,
  context: BrowserImportPathContext,
  includeCounts: boolean,
  nowSeconds: number,
): BrowserImportSourceProfile[] {
  const root = definition.userDataDirectory(context);
  if (root === undefined) return [];

  if (definition.engine === "firefox") {
    let declared: BrowserImportSourceProfile[] = [];
    try {
      const ini = readFileSync(path.join(root, "profiles.ini"), "utf8");
      declared = parseFirefoxProfiles(ini, root);
    } catch {
      declared = [];
    }
    if (declared.length > 0) {
      const withDb = declared.filter(
        (profile) =>
          resolveCookieDatabase(definition, context, profile.directory) !==
          undefined,
      );
      if (withDb.length > 0) {
        return withCookieCounts(
          definition,
          context,
          withDb,
          includeCounts,
          nowSeconds,
        );
      }
    }

    const fallbackDirectory =
      context.platform === "linux" ? root : path.join(root, "Profiles");
    let scanned: string[] = [];
    try {
      scanned = readdirSync(fallbackDirectory);
    } catch {
      scanned = [];
    }
    const found: BrowserImportSourceProfile[] = [];
    for (const entry of scanned) {
      const directory =
        context.platform === "linux" ? entry : path.join("Profiles", entry);
      if (resolveCookieDatabase(definition, context, directory) !== undefined) {
        found.push({ directory, name: entry });
      }
    }
    return withCookieCounts(
      definition,
      context,
      found,
      includeCounts,
      nowSeconds,
    );
  }

  let declared: BrowserImportSourceProfile[] = [];
  try {
    const raw = readFileSync(path.join(root, "Local State"), "utf8");
    const parsed = JSON.parse(raw) as {
      profile?: { info_cache?: Record<string, { name?: unknown }> };
    };
    const infoCache = parsed?.profile?.info_cache;
    if (infoCache && typeof infoCache === "object") {
      for (const [directory, info] of Object.entries(infoCache)) {
        if (!isSafeProfileDirectory(directory)) continue;
        if (resolveCookieDatabase(definition, context, directory) === undefined) {
          continue;
        }
        const name =
          typeof info?.name === "string" && info.name.trim()
            ? info.name.trim()
            : directory;
        declared.push({ directory, name });
      }
    }
  } catch {
    declared = [];
  }
  if (declared.length > 0) {
    return withCookieCounts(
      definition,
      context,
      declared,
      includeCounts,
      nowSeconds,
    );
  }

  let entries: string[] = [];
  try {
    entries = readdirSync(root);
  } catch {
    entries = [];
  }
  const found: BrowserImportSourceProfile[] = [];
  for (const directory of entries) {
    if (!isSafeProfileDirectory(directory)) continue;
    if (resolveCookieDatabase(definition, context, directory) !== undefined) {
      found.push({ directory, name: directory });
    }
  }
  return withCookieCounts(
    definition,
    context,
    found,
    includeCounts,
    nowSeconds,
  );
}

export function listSourceProfiles(
  definition: BrowserImportSourceDefinition,
  context: BrowserImportPathContext,
  opts?: { includeCounts?: boolean; nowSeconds?: number },
): BrowserImportSourceProfile[] {
  const includeCounts = opts?.includeCounts ?? true;
  const nowSeconds = opts?.nowSeconds ?? Math.floor(Date.now() / 1000);
  if (definition.engine !== "firefox" || context.platform !== "linux") {
    return listSourceProfilesInDirectory(
      definition,
      context,
      includeCounts,
      nowSeconds,
    );
  }

  const root = definition.userDataDirectory(context);
  if (root === undefined) return [];
  const roots = [root, ...(definition.alternateLinuxRoots?.(context) ?? [])];
  const profiles = new Map<string, BrowserImportSourceProfile>();
  for (const directory of roots) {
    const found = listSourceProfilesInDirectory(
      { ...definition, userDataDirectory: () => directory },
      context,
      includeCounts,
      nowSeconds,
    );
    for (const profile of found) {
      const absolute = path.resolve(directory, profile.directory);
      if (!profiles.has(absolute)) {
        profiles.set(
          absolute,
          directory === root ? profile : { ...profile, directory: absolute },
        );
      }
    }
  }
  return Array.from(profiles.values());
}

export type ProcessLivenessProbe = (pid: number) => boolean;

export function defaultProcessIsAlive(pid: number): boolean {
  try {
    process.kill(pid, 0);
    return true;
  } catch (err) {
    const code = (err as { code?: unknown } | undefined)?.code;
    // Only ESRCH proves a stale lock; EPERM or other errors may hide an active browser.
    return code !== "ESRCH";
  }
}

export function chromiumSingletonLockIsHeld(
  target: string,
  currentHost: string,
  isProcessAlive: ProcessLivenessProbe = defaultProcessIsAlive,
): boolean {
  const separator = target.lastIndexOf("-");
  if (separator <= 0) return true;
  const host = target.slice(0, separator);
  const pidText = target.slice(separator + 1);
  if (!/^\d+$/.test(pidText)) return true;
  const pid = Number(pidText);
  if (!Number.isSafeInteger(pid) || pid <= 0) return true;
  if (host !== currentHost) return true;
  return isProcessAlive(pid);
}

function windowsLockIsHeld(lockPath: string): boolean {
  try {
    const fd = openSync(lockPath, "r+");
    closeSync(fd);
    return false;
  } catch (err) {
    const code = (err as { code?: unknown } | undefined)?.code;
    return code === "EBUSY";
  }
}

export function firefoxSymlinkLockIsHeld(
  target: string,
  localAddresses: ReadonlySet<string>,
  isProcessAlive: ProcessLivenessProbe = defaultProcessIsAlive,
): boolean {
  const separator = target.lastIndexOf(":");
  if (separator < 0) return true;
  const owner = target.slice(0, separator);
  if (!localAddresses.has(owner)) return true;
  const pidText = target.slice(separator + 1).replace(/^\+/, "");
  if (!/^\d+$/.test(pidText)) return true;
  const pid = Number(pidText);
  if (!Number.isSafeInteger(pid) || pid <= 0) return true;
  return isProcessAlive(pid);
}

const FCNTL_PROBE_INTERPRETERS = ["/usr/bin/python3", "python3"] as const;
const FCNTL_PROBE_SCRIPT =
  "import fcntl,os,sys\n" +
  "fd=os.open(sys.argv[1],os.O_WRONLY)\n" +
  "try:\n" +
  "  fcntl.lockf(fd,fcntl.LOCK_EX|fcntl.LOCK_NB)\n" +
  "except BlockingIOError:\n" +
  "  print('held')\n" +
  "else:\n" +
  "  print('free')";

function posixParentLockIsHeld(lockPath: string): boolean {
  for (const interpreter of FCNTL_PROBE_INTERPRETERS) {
    try {
      const out = execFileSync(
        interpreter,
        ["-c", FCNTL_PROBE_SCRIPT, lockPath],
        {
          encoding: "utf8",
          stdio: ["ignore", "pipe", "ignore"],
          timeout: 1500,
        },
      ).trim();
      if (out === "held") return true;
      if (out === "free") return false;
    } catch {
      // Try next interpreter or fall through to false so missing developer tools never block Firefox import.
    }
  }
  return false;
}

function firefoxProfileIsHeld(
  profileDir: string,
  context: BrowserImportPathContext,
  isProcessAlive: ProcessLivenessProbe,
): boolean {
  if (context.platform === "win32") {
    return windowsLockIsHeld(path.join(profileDir, "parent.lock"));
  }
  try {
    const target = readlinkSync(path.join(profileDir, "lock"));
    if (firefoxSymlinkLockIsHeld(target, context.localAddresses, isProcessAlive)) {
      return true;
    }
  } catch {
    // No symlink lock.
  }
  const parentLock = path.join(profileDir, ".parentlock");
  if (!databaseFileExists(parentLock)) return false;
  return posixParentLockIsHeld(parentLock);
}

export function isSourceRunning(
  definition: BrowserImportSourceDefinition,
  context: BrowserImportPathContext,
  isProcessAlive: ProcessLivenessProbe = defaultProcessIsAlive,
): boolean {
  const root = definition.userDataDirectory(context);
  if (root === undefined) return false;

  if (definition.engine === "chromium") {
    if (context.platform === "win32") {
      const profiles = listSourceProfiles(definition, context, {
        includeCounts: false,
      });
      return profiles.some((profile) => {
        const db = resolveCookieDatabase(definition, context, profile.directory);
        return db !== undefined && windowsLockIsHeld(db);
      });
    }
    const lock = path.join(root, "SingletonLock");
    try {
      const target = readlinkSync(lock);
      return chromiumSingletonLockIsHeld(target, context.hostname, isProcessAlive);
    } catch (err) {
      const code = (err as { code?: unknown } | undefined)?.code;
      return code !== "ENOENT";
    }
  }

  const profiles = listSourceProfiles(definition, context, {
    includeCounts: false,
  });
  return profiles.some((profile) => {
    const dir = path.isAbsolute(profile.directory)
      ? profile.directory
      : path.join(root, profile.directory);
    return firefoxProfileIsHeld(dir, context, isProcessAlive);
  });
}

export function isSourceInstalled(
  definition: BrowserImportSourceDefinition,
  context: BrowserImportPathContext,
): boolean {
  const profiles = listSourceProfiles(definition, context, {
    includeCounts: false,
  });
  return profiles.length > 0;
}

function hasDetectedWindowsUnsupportedInstall(
  definition: BrowserImportSourceDefinition,
  context: BrowserImportPathContext,
): boolean {
  if (context.platform !== "win32" || !definition.windowsDetectDirectory) {
    return false;
  }
  const detectDir = definition.windowsDetectDirectory(context);
  if (!detectDir || !existsSync(detectDir)) return false;
  return (
    databaseFileExists(path.join(detectDir, "Local State")) ||
    databaseFileExists(path.join(detectDir, "Default", "Network", "Cookies")) ||
    databaseFileExists(path.join(detectDir, "Default", "Cookies"))
  );
}

export function isRootAccessDenied(
  definition: BrowserImportSourceDefinition,
  context: BrowserImportPathContext,
): boolean {
  const root = definition.userDataDirectory(context);
  if (!root) return false;
  try {
    if (!statSync(root).isDirectory()) return false;
  } catch {
    return false;
  }
  try {
    readdirSync(root);
    return false;
  } catch (err) {
    const code = (err as { code?: unknown } | undefined)?.code;
    return code === "EPERM";
  }
}

export function sourceUnavailableReason(
  definition: BrowserImportSourceDefinition,
  context: BrowserImportPathContext,
  isProcessAlive: ProcessLivenessProbe = defaultProcessIsAlive,
): BrowserImportUnavailableReason | undefined {
  if (!definition.platforms.includes(context.platform)) {
    return hasDetectedWindowsUnsupportedInstall(definition, context)
      ? "unsupportedPlatform"
      : "notInstalled";
  }
  if (isRootAccessDenied(definition, context)) return "needsDiskAccess";
  if (!isSourceInstalled(definition, context)) return "notInstalled";
  if (isSourceRunning(definition, context, isProcessAlive)) {
    return "browserRunning";
  }
  return undefined;
}
