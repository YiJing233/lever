import assert from "node:assert/strict";
import { createCipheriv, createHash, pbkdf2Sync, randomBytes } from "node:crypto";
import { mkdirSync, mkdtempSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import path from "node:path";
import { DatabaseSync } from "node:sqlite";
import test from "node:test";
import {
  decryptChromiumValue,
  listChromiumCookieDomains,
  readChromiumCookieDatabase,
} from "../src/main/browser-import/chromium-cookies.ts";
import {
  cookieScope,
  matchesDomainFilter,
  normalizeDomainFilters,
} from "../src/main/browser-import/cookie-db.ts";
import {
  listFirefoxCookieDomains,
  readFirefoxCookies,
} from "../src/main/browser-import/firefox-cookies.ts";
import {
  BrowserImportError,
  BrowserImportService,
  type CookieStoreSession,
} from "../src/main/browser-import/index.ts";
import {
  BROWSER_IMPORT_SOURCES,
  chromiumSingletonLockIsHeld,
  firefoxSymlinkLockIsHeld,
  parseFirefoxProfiles,
  sourceUnavailableReason,
  type BrowserImportPathContext,
} from "../src/main/browser-import/sources.ts";
import {
  isValidBrowserClearScope,
  isValidBrowserProfileId,
  normalizeBrowserProfileId,
} from "../src/shared/validation.ts";

const WEBKIT_OFFSET = 11_644_473_600;
const CBC_IV = Buffer.alloc(16, 0x20);

function encryptMacV10(
  value: string,
  secret: string,
  hostKey: string,
  schemaVersion: number,
): Uint8Array {
  const key = pbkdf2Sync(secret, "saltysalt", 1003, 16, "sha1");
  const plaintext =
    schemaVersion >= 24
      ? Buffer.concat([
          createHash("sha256").update(hostKey).digest(),
          Buffer.from(value, "utf8"),
        ])
      : Buffer.from(value, "utf8");
  const cipher = createCipheriv("aes-128-cbc", key, CBC_IV);
  const ciphertext = Buffer.concat([cipher.update(plaintext), cipher.final()]);
  return new Uint8Array(Buffer.concat([Buffer.from("v10", "latin1"), ciphertext]));
}

function encryptWinV10(
  value: string,
  key: Buffer,
  hostKey: string,
  schemaVersion: number,
): Uint8Array {
  const nonce = randomBytes(12);
  const plaintext =
    schemaVersion >= 24
      ? Buffer.concat([
          createHash("sha256").update(hostKey).digest(),
          Buffer.from(value, "utf8"),
        ])
      : Buffer.from(value, "utf8");
  const cipher = createCipheriv("aes-256-gcm", key, nonce);
  const ciphertext = Buffer.concat([cipher.update(plaintext), cipher.final()]);
  const tag = cipher.getAuthTag();
  return new Uint8Array(
    Buffer.concat([Buffer.from("v10", "latin1"), nonce, ciphertext, tag]),
  );
}

function withTempDir<T>(fn: (dir: string) => T): T {
  const dir = mkdtempSync(path.join(tmpdir(), "lever-browser-import-test-"));
  try {
    return fn(dir);
  } finally {
    rmSync(dir, { recursive: true, force: true });
  }
}

async function withTempDirAsync<T>(fn: (dir: string) => Promise<T>): Promise<T> {
  const dir = mkdtempSync(path.join(tmpdir(), "lever-browser-import-test-"));
  try {
    return await fn(dir);
  } finally {
    rmSync(dir, { recursive: true, force: true });
  }
}

function createChromiumCookieDb(
  filePath: string,
  opts: {
    schemaVersion: number;
    secret: string;
    nowSeconds: number;
  },
): void {
  mkdirSync(path.dirname(filePath), { recursive: true });
  const db = new DatabaseSync(filePath);
  try {
    db.exec(`
      PRAGMA journal_mode=WAL;
      CREATE TABLE meta (key LONGVARCHAR NOT NULL UNIQUE PRIMARY KEY, value LONGVARCHAR);
      CREATE TABLE cookies (
        host_key TEXT NOT NULL,
        name TEXT NOT NULL,
        value TEXT NOT NULL,
        encrypted_value BLOB NOT NULL,
        path TEXT NOT NULL,
        expires_utc INTEGER NOT NULL,
        is_secure INTEGER NOT NULL,
        is_httponly INTEGER NOT NULL,
        samesite INTEGER NOT NULL,
        top_frame_site_key TEXT NOT NULL
      );
    `);
    db.prepare("INSERT INTO meta (key, value) VALUES ('version', ?)").run(
      String(opts.schemaVersion),
    );
    const futureWebkitUs = (opts.nowSeconds + 3600 + WEBKIT_OFFSET) * 1_000_000;
    const pastWebkitUs = (opts.nowSeconds - 3600 + WEBKIT_OFFSET) * 1_000_000;
    const insert = db.prepare(
      `INSERT INTO cookies
       (host_key, name, value, encrypted_value, path, expires_utc, is_secure, is_httponly, samesite, top_frame_site_key)
       VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
    );
    // Active domain cookie on .example.com
    insert.run(
      ".example.com",
      "sid",
      "",
      encryptMacV10("secret-session", opts.secret, ".example.com", opts.schemaVersion),
      "/",
      futureWebkitUs,
      1,
      1,
      1,
      "",
    );
    // Active host-only __Host- cookie on app.example.com
    insert.run(
      "app.example.com",
      "__Host-token",
      "",
      encryptMacV10("host-token", opts.secret, "app.example.com", opts.schemaVersion),
      "/",
      0,
      1,
      1,
      2,
      "",
    );
    // Active cookie on another domain
    insert.run(
      ".github.com",
      "logged_in",
      "",
      encryptMacV10("yes", opts.secret, ".github.com", opts.schemaVersion),
      "/",
      futureWebkitUs,
      1,
      0,
      0,
      "",
    );
    // Expired cookie (must be filtered out)
    insert.run(
      ".example.com",
      "expired_sid",
      "",
      encryptMacV10("old", opts.secret, ".example.com", opts.schemaVersion),
      "/",
      pastWebkitUs,
      1,
      1,
      1,
      "",
    );
    // Partitioned CHIPS cookie (must be skipped & counted)
    insert.run(
      ".example.com",
      "chips",
      "",
      encryptMacV10("part", opts.secret, ".example.com", opts.schemaVersion),
      "/",
      futureWebkitUs,
      1,
      0,
      0,
      "https://embedder.test",
    );
  } finally {
    db.close();
  }
}

test("cookieScope omits domain for host-only cookies and preserves leading dot for domain cookies", () => {
  assert.deepEqual(cookieScope("app.example.com", "/", true), {
    url: "https://app.example.com/",
    domain: undefined,
  });
  assert.deepEqual(cookieScope(".example.com", "/admin", false), {
    url: "http://example.com/admin",
    domain: ".example.com",
  });
  assert.deepEqual(cookieScope("::1", "/", false), {
    url: "http://[::1]/",
    domain: undefined,
  });
});

test("domain filter normalization and matching handle wildcards, URLs, and subdomains safely", () => {
  const filters = normalizeDomainFilters([
    "https://App.Example.com/login",
    "*.github.com",
    ".localhost",
  ]);
  assert.deepEqual(filters, ["app.example.com", "github.com", "localhost"]);
  assert.equal(matchesDomainFilter(".github.com", filters), true);
  assert.equal(matchesDomainFilter("api.github.com", filters), true);
  assert.equal(matchesDomainFilter("notgithub.com", filters), false);
  assert.equal(matchesDomainFilter("app.example.com", filters), true);
  assert.equal(matchesDomainFilter("other.example.com", filters), false);
});

test("decryptChromiumValue supports macOS schema v23, Chrome 127+ schema v24 domain binding, and Windows GCM", () => {
  const macKey = pbkdf2Sync("top-secret", "saltysalt", 1003, 16, "sha1");
  const v23 = encryptMacV10("hello-v23", "top-secret", ".example.com", 23);
  assert.equal(
    decryptChromiumValue(v23, { cbcV10: macKey }, ".example.com", 23, "darwin"),
    "hello-v23",
  );

  const v24 = encryptMacV10("hello-v24", "top-secret", ".example.com", 24);
  assert.equal(
    decryptChromiumValue(v24, { cbcV10: macKey }, ".example.com", 24, "darwin"),
    "hello-v24",
  );
  // Tampered/mismatched host must fail SHA-256 domain-binding verification.
  assert.equal(
    decryptChromiumValue(v24, { cbcV10: macKey }, ".evil.com", 24, "darwin"),
    null,
  );

  const winKey = randomBytes(32);
  const winEnc = encryptWinV10("win-cookie", winKey, "site.test", 24);
  assert.equal(
    decryptChromiumValue(winEnc, { gcmV10: winKey }, "site.test", 24, "win32"),
    "win-cookie",
  );
  // App-Bound Encryption v20 cannot be decrypted.
  const v20 = Buffer.concat([Buffer.from("v20", "latin1"), randomBytes(40)]);
  assert.equal(
    decryptChromiumValue(v20, { gcmV10: winKey }, "site.test", 24, "win32"),
    null,
  );
});

test("readChromiumCookieDatabase and listChromiumCookieDomains filter expired, partitioned, and non-matching cookies", () => {
  withTempDir((dir) => {
    const nowSeconds = 1_750_000_000;
    const dbPath = path.join(dir, "Cookies");
    createChromiumCookieDb(dbPath, {
      schemaVersion: 24,
      secret: "chrome-key",
      nowSeconds,
    });

    const domains = listChromiumCookieDomains(dbPath, nowSeconds);
    assert.deepEqual(domains, [
      { domain: "app.example.com", cookieCount: 1 },
      { domain: "example.com", cookieCount: 1 },
      { domain: "github.com", cookieCount: 1 },
    ]);

    const key = pbkdf2Sync("chrome-key", "saltysalt", 1003, 16, "sha1");
    const filtered = readChromiumCookieDatabase(dbPath, { cbcV10: key }, "darwin", {
      domains: ["example.com"],
      nowSeconds,
    });
    assert.equal(filtered.cookies.length, 2);
    assert.equal(filtered.undecryptable, 1);
    assert.deepEqual(filtered.undecryptableHosts, ["example.com"]);

    const domainCookie = filtered.cookies.find((c) => c.name === "sid");
    assert.equal(domainCookie?.value, "secret-session");
    assert.equal(domainCookie?.domain, ".example.com");
    assert.equal(domainCookie?.sameSite, "lax");

    const hostCookie = filtered.cookies.find((c) => c.name === "__Host-token");
    assert.equal(hostCookie?.value, "host-token");
    assert.equal(hostCookie?.domain, undefined);
    assert.equal(hostCookie?.sameSite, "strict");
    assert.equal(hostCookie?.expirationDate, undefined);
  });
});

test("readFirefoxCookies and listFirefoxCookieDomains handle millisecond expiry, containers, and domain filters", () => {
  withTempDir((dir) => {
    const nowSeconds = 1_750_000_000;
    const dbPath = path.join(dir, "cookies.sqlite");
    const db = new DatabaseSync(dbPath);
    try {
      db.exec(`
        PRAGMA user_version = 16;
        CREATE TABLE moz_cookies (
          host TEXT,
          name TEXT,
          value TEXT,
          path TEXT,
          expiry INTEGER,
          isSecure INTEGER,
          isHttpOnly INTEGER,
          sameSite INTEGER,
          originAttributes TEXT
        );
      `);
      const insert = db.prepare(
        "INSERT INTO moz_cookies VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)",
      );
      insert.run(".feishu.cn", "session", "abc", "/", (nowSeconds + 600) * 1000, 1, 1, 1, "");
      insert.run("feishu.cn", "container_only", "xyz", "/", (nowSeconds + 600) * 1000, 1, 1, 1, "^userContextId=1");
      insert.run(".feishu.cn", "expired", "old", "/", (nowSeconds - 600) * 1000, 1, 1, 1, "");
      insert.run(".other.org", "other", "val", "/", 0, 0, 0, 2, "");
    } finally {
      db.close();
    }

    assert.deepEqual(listFirefoxCookieDomains(dbPath, nowSeconds), [
      { domain: "feishu.cn", cookieCount: 1 },
      { domain: "other.org", cookieCount: 1 },
    ]);

    const res = readFirefoxCookies("firefox", dbPath, {
      domains: ["feishu.cn"],
      nowSeconds,
    });
    assert.equal(res.cookies.length, 1);
    assert.equal(res.cookies[0]?.name, "session");
    assert.equal(res.cookies[0]?.value, "abc");
    assert.equal(res.cookies[0]?.expirationDate, nowSeconds + 600);
    assert.equal(res.cookies[0]?.sameSite, "lax");
  });
});

test("parseFirefoxProfiles and lock probes reject traversal and accurately detect active processes", () => {
  const ini = `
[Install123]
Default=Profiles/main

[Profile0]
Name=Work
IsRelative=1
Path=Profiles/work.default

[Profile1]
Name=Evil
IsRelative=1
Path=../../etc/passwd
`;
  const parsed = parseFirefoxProfiles(ini, "/var/tmp/firefox-profile-test");
  assert.deepEqual(parsed, [
    { directory: path.normalize("Profiles/work.default"), name: "Work" },
  ]);

  assert.equal(chromiumSingletonLockIsHeld("my-mac-1234", "my-mac", () => true), true);
  assert.equal(chromiumSingletonLockIsHeld("my-mac-1234", "my-mac", () => false), false);
  assert.equal(chromiumSingletonLockIsHeld("other-mac-1234", "my-mac", () => false), true);
  assert.equal(chromiumSingletonLockIsHeld("bad-format", "my-mac", () => false), true);

  const localAddrs = new Set(["127.0.0.1", "192.0.2.5"]);
  assert.equal(firefoxSymlinkLockIsHeld("127.0.0.1:+4321", localAddrs, () => true), true);
  assert.equal(firefoxSymlinkLockIsHeld("127.0.0.1:+4321", localAddrs, () => false), false);
  assert.equal(firefoxSymlinkLockIsHeld("198.51.100.9:+4321", localAddrs, () => false), true);
});

test("Windows Chromium reports unsupportedPlatform when installed and notInstalled when absent", () => {
  withTempDir((dir) => {
    const chromeDef = BROWSER_IMPORT_SOURCES.find((s) => s.id === "chrome")!;
    const context: BrowserImportPathContext = {
      platform: "win32",
      home: dir,
      linuxConfigHome: dir,
      linuxChromeConfigHome: dir,
      appData: path.join(dir, "Roaming"),
      localAppData: path.join(dir, "Local"),
      hostname: "win-box",
      localAddresses: new Set(["127.0.0.1"]),
    };
    assert.equal(sourceUnavailableReason(chromeDef, context), "notInstalled");

    const chromeLocalState = path.join(
      dir,
      "Local",
      "Google",
      "Chrome",
      "User Data",
      "Local State",
    );
    mkdirSync(path.dirname(chromeLocalState), { recursive: true });
    writeFileSync(chromeLocalState, "{}", "utf8");
    assert.equal(
      sourceUnavailableReason(chromeDef, context),
      "unsupportedPlatform",
    );
  });
});

test("BrowserImportService lists sources/domains without Keychain and imports filtered cookies into Electron session", async () => {
  await withTempDirAsync(async (dir) => {
    const nowSeconds = Math.floor(Date.now() / 1000);
    const chromeRoot = path.join(
      dir,
      "Library",
      "Application Support",
      "Google",
      "Chrome",
    );
    mkdirSync(chromeRoot, { recursive: true });
    writeFileSync(
      path.join(chromeRoot, "Local State"),
      JSON.stringify({
        profile: {
          info_cache: {
            Default: { name: "Work" },
            "../escape": { name: "Traversal" },
          },
        },
      }),
      "utf8",
    );
    createChromiumCookieDb(path.join(chromeRoot, "Default", "Network", "Cookies"), {
      schemaVersion: 24,
      secret: "mac-keychain-pass",
      nowSeconds,
    });

    let keychainCalls = 0;
    const service = new BrowserImportService({
      getContext: () => ({
        platform: "darwin",
        home: dir,
        linuxConfigHome: path.join(dir, ".config"),
        linuxChromeConfigHome: path.join(dir, ".config"),
        appData: undefined,
        localAppData: undefined,
        hostname: "dev-mac",
        localAddresses: new Set(["127.0.0.1"]),
      }),
      isProcessAlive: () => false,
      readDarwinKeychain: async (svc, acc) => {
        keychainCalls += 1;
        assert.equal(svc, "Chrome Safe Storage");
        assert.equal(acc, "Chrome");
        return "mac-keychain-pass";
      },
    });

    const sources = service.listSources();
    const chrome = sources.find((s) => s.id === "chrome");
    assert.ok(chrome);
    assert.equal(chrome.unavailable, undefined);
    assert.equal(chrome.profiles.length, 1);
    assert.equal(chrome.profiles[0]?.directory, "Default");
    assert.equal(chrome.profiles[0]?.name, "Work");
    assert.equal(chrome.profiles[0]?.cookieCount, 3);
    assert.equal(keychainCalls, 0);

    const domains = service.listDomains("chrome", "Default");
    assert.deepEqual(
      domains.map((d) => d.domain),
      ["app.example.com", "example.com", "github.com"],
    );
    assert.equal(keychainCalls, 0);

    // Path traversal must be rejected.
    assert.throws(
      () => service.listDomains("chrome", "../escape"),
      (err: unknown) =>
        err instanceof BrowserImportError &&
        err.reason === "unknownSourceProfile",
    );

    // Incognito target must be rejected.
    await assert.rejects(
      () =>
        service.importCookies(
          {
            sourceId: "chrome",
            sourceProfileDirectory: "Default",
            targetProfileId: "incognito",
          },
          () => {
            throw new Error("should not be called");
          },
        ),
      (err: unknown) =>
        err instanceof BrowserImportError && err.reason === "sessionUnavailable",
    );

    const written: Array<Record<string, unknown>> = [];
    let flushed = 0;
    const fakeSession: CookieStoreSession = {
      cookies: {
        set: async (details) => {
          if (details.name === "__Host-token") {
            throw new Error("simulated rejection");
          }
          written.push(details as unknown as Record<string, unknown>);
        },
        flushStore: async () => {
          flushed += 1;
        },
      },
    };

    const result = await service.importCookies(
      {
        sourceId: "chrome",
        sourceProfileDirectory: "Default",
        targetProfileId: "profile-work",
        domains: ["example.com"],
      },
      () => fakeSession,
    );

    assert.equal(keychainCalls, 1);
    assert.equal(flushed, 1);
    assert.equal(result.imported, 1);
    // 1 partitioned CHIPS cookie + 1 simulated write failure.
    assert.equal(result.skipped, 2);
    assert.equal(written.length, 1);
    assert.equal(written[0]?.name, "sid");
    assert.equal(written[0]?.value, "secret-session");
  });
});

test("browser profile validation helpers enforce bounds and defaults", () => {
  assert.equal(isValidBrowserProfileId("default"), true);
  assert.equal(isValidBrowserProfileId("profile-123"), true);
  assert.equal(isValidBrowserProfileId(""), false);
  assert.equal(isValidBrowserProfileId(" leading"), false);
  assert.equal(isValidBrowserProfileId("bad\nchar"), false);
  assert.equal(isValidBrowserProfileId("x".repeat(65)), false);
  assert.equal(normalizeBrowserProfileId("  profile-abc  "), "profile-abc");
  assert.equal(normalizeBrowserProfileId(""), "default");
  assert.equal(isValidBrowserClearScope("cookies"), true);
  assert.equal(isValidBrowserClearScope("cache"), true);
  assert.equal(isValidBrowserClearScope("all"), true);
  assert.equal(isValidBrowserClearScope("other"), false);
});
