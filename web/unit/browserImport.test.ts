import assert from "node:assert/strict";
import test from "node:test";
import {
  defaultDomainsForUrl,
  extractHostFromUrl,
  parseCustomDomainInput,
  resolveBrowserProfiles,
  resolveDefaultBrowserProfileId,
  resolvePersistentBrowserProfiles,
  sanitizeUserBrowserProfiles,
  uniqueBrowserProfileName,
} from "../src/features/browser/browserProfiles.ts";
import {
  filterVisibleImportSources,
  isRetryableImportFailure,
  isSourceSelectable,
  parseBrowserImportFailureReason,
  stepForSelectedSource,
  suggestedImportedProfileName,
} from "../src/features/browser/browserImportLogic.ts";

test("browser profile sanitization and resolution deduplicate built-ins and fall back safely", () => {
  const sanitized = sanitizeUserBrowserProfiles([
    { id: "default", name: "Fake Default" },
    { id: "incognito", name: "Fake Incognito" },
    { id: "profile-work", name: "  Work  " },
    { id: "profile-work", name: "Duplicate" },
    { id: "bad\nid", name: "Invalid" },
    { id: "profile-empty", name: "   " },
  ]);
  assert.deepEqual(sanitized, [
    { id: "profile-work", name: "Work", kind: "persistent" },
  ]);

  const all = resolveBrowserProfiles(sanitized);
  assert.deepEqual(
    all.map((p) => p.id),
    ["default", "incognito", "profile-work"],
  );
  const persistent = resolvePersistentBrowserProfiles(sanitized);
  assert.deepEqual(
    persistent.map((p) => p.id),
    ["default", "profile-work"],
  );

  assert.equal(resolveDefaultBrowserProfileId(sanitized, "profile-work"), "profile-work");
  assert.equal(resolveDefaultBrowserProfileId(sanitized, "incognito"), "default");
  assert.equal(resolveDefaultBrowserProfileId(sanitized, "missing"), "default");
  assert.equal(uniqueBrowserProfileName("Work", persistent), "Work 2");
});

test("domain helpers extract hosts, normalize custom inputs, and match RFC 6265 parent domains", () => {
  assert.equal(extractHostFromUrl("https://App.Example.com:8443/path"), "app.example.com");
  assert.equal(extractHostFromUrl("about:blank"), null);
  assert.equal(parseCustomDomainInput("https://Sub.GitHub.com/org/repo"), "sub.github.com");
  assert.equal(parseCustomDomainInput("*.Feishu.cn/"), "feishu.cn");
  assert.equal(parseCustomDomainInput("localhost:3000/dashboard"), "localhost");
  assert.equal(parseCustomDomainInput("   "), null);

  const available = [
    { domain: "example.com", cookieCount: 12 },
    { domain: "staging.example.com", cookieCount: 4 },
    { domain: "other.example.com", cookieCount: 3 },
    { domain: "github.com", cookieCount: 8 },
  ];
  assert.deepEqual(
    defaultDomainsForUrl("https://staging.example.com/app", available),
    ["example.com", "staging.example.com"],
  );
});

test("import wizard logic parses failure tokens, filters sources, and chooses steps", () => {
  assert.equal(
    parseBrowserImportFailureReason(
      new Error("browser_import_failed:needsKeychainApproval:chrome"),
    ),
    "needsKeychainApproval",
  );
  assert.equal(
    parseBrowserImportFailureReason(new Error("something unexpected")),
    "readFailed",
  );
  assert.equal(isRetryableImportFailure("needsKeychainApproval"), true);
  assert.equal(isRetryableImportFailure("unsupportedPlatform"), false);

  const sources = [
    { id: "chrome" as const, name: "Chrome", profiles: [{ directory: "Default", name: "Work" }] },
    { id: "edge" as const, name: "Edge", profiles: [], unavailable: "browserRunning" as const },
    { id: "brave" as const, name: "Brave", profiles: [], unavailable: "notInstalled" as const },
    { id: "arc" as const, name: "Arc", profiles: [], unavailable: "unsupportedPlatform" as const },
  ];
  const visible = filterVisibleImportSources(sources);
  assert.deepEqual(
    visible.map((s) => s.id),
    ["chrome", "edge", "arc"],
  );
  assert.equal(isSourceSelectable(sources[0]!), true);
  assert.equal(isSourceSelectable(sources[1]!), true);
  assert.equal(isSourceSelectable(sources[3]!), false);

  assert.deepEqual(stepForSelectedSource(sources[0]!), { step: "configure" });
  assert.deepEqual(stepForSelectedSource(sources[1]!), { step: "quit" });
  assert.deepEqual(stepForSelectedSource(sources[3]!), {
    step: "blocked",
    reason: "unsupportedPlatform",
  });

  assert.equal(
    suggestedImportedProfileName({
      sourceName: "Chrome",
      sourceProfileName: "Work",
      scopeMode: "all",
      selectedDomains: [],
    }),
    "Chrome (Work)",
  );
  assert.equal(
    suggestedImportedProfileName({
      sourceName: "Chrome",
      sourceProfileName: "Default",
      scopeMode: "domains",
      selectedDomains: ["github.com"],
    }),
    "Chrome · github.com",
  );
});
