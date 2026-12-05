import assert from "node:assert/strict";
import test from "node:test";
import {
  hostLabel,
  isInsecureRemoteHttpUrl,
  isValidTextGeneratorBaseUrl,
  normalizeBaseUrl,
  referencedRouteKeys,
} from "../src/features/settings/textGenerationPresets.ts";

test("isValidTextGeneratorBaseUrl validates http/https and rejects credentials, query, and fragments", () => {
  assert.equal(isValidTextGeneratorBaseUrl("https://api.openai.com/v1"), true);
  assert.equal(isValidTextGeneratorBaseUrl("http://localhost:11434/v1/"), true);
  assert.equal(isValidTextGeneratorBaseUrl("http://127.0.0.1:1234/v1"), true);
  assert.equal(isValidTextGeneratorBaseUrl("http://[::1]:11434/v1"), true);

  assert.equal(isValidTextGeneratorBaseUrl(""), false);
  assert.equal(isValidTextGeneratorBaseUrl("ftp://example.com/v1"), false);
  assert.equal(
    isValidTextGeneratorBaseUrl("https://user:pass@example.com/v1"),
    false,
  );
  assert.equal(
    isValidTextGeneratorBaseUrl("https://api.openai.com/v1?x=1"),
    false,
  );
  assert.equal(
    isValidTextGeneratorBaseUrl("https://api.openai.com/v1#frag"),
    false,
  );
});

test("isInsecureRemoteHttpUrl warns on non-loopback http only", () => {
  assert.equal(isInsecureRemoteHttpUrl("http://localhost:11434/v1"), false);
  assert.equal(isInsecureRemoteHttpUrl("http://127.0.0.1:11434/v1"), false);
  assert.equal(isInsecureRemoteHttpUrl("http://[::1]:11434/v1"), false);
  assert.equal(isInsecureRemoteHttpUrl("https://api.example.com/v1"), false);
  assert.equal(isInsecureRemoteHttpUrl("http://api.example.com/v1"), true);
});

test("normalizeBaseUrl, hostLabel, and referencedRouteKeys work as expected", () => {
  assert.equal(
    normalizeBaseUrl("https://openrouter.ai/api/v1///"),
    "https://openrouter.ai/api/v1",
  );
  assert.equal(hostLabel("http://localhost:11434/v1"), "localhost:11434");
  assert.deepEqual(
    referencedRouteKeys(
      {
        default: { mode: "generator", generatorId: "or", model: "m1" },
        title: { mode: "generator", generatorId: "or", model: "m2" },
      },
      "or",
    ),
    ["default", "title"],
  );
  assert.deepEqual(
    referencedRouteKeys({ default: { mode: "auto" } }, "or"),
    [],
  );
});
