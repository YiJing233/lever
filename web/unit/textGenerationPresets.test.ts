import assert from "node:assert/strict";
import test from "node:test";
import {
  hostLabel,
  isAutoFetchableBaseUrl,
  isInsecureRemoteHttpUrl,
  isValidTextGeneratorBaseUrl,
  normalizeBaseUrl,
  pickPreferredTextModel,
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

test("isAutoFetchableBaseUrl skips incomplete typing fragments and accepts complete hosts", () => {
  assert.equal(isAutoFetchableBaseUrl("http://127.0.0.1:3425/v1"), true);
  assert.equal(isAutoFetchableBaseUrl("http://127.0.0.1/v1"), true);
  assert.equal(isAutoFetchableBaseUrl("http://localhost:11434/v1"), true);
  assert.equal(isAutoFetchableBaseUrl("http://[::1]:11434/v1"), true);
  assert.equal(isAutoFetchableBaseUrl("http://ollama:11434/v1"), true);
  assert.equal(isAutoFetchableBaseUrl("https://api.openai.com/v1"), true);
  assert.equal(isAutoFetchableBaseUrl("https://openrouter.ai/api/v1"), true);

  assert.equal(isAutoFetchableBaseUrl(""), false);
  assert.equal(isAutoFetchableBaseUrl("http://1"), false);
  assert.equal(isAutoFetchableBaseUrl("http://127"), false);
  assert.equal(isAutoFetchableBaseUrl("http://127.0"), false);
  assert.equal(isAutoFetchableBaseUrl("http://127.0.0"), false);
  assert.equal(isAutoFetchableBaseUrl("http://loc"), false);
  assert.equal(isAutoFetchableBaseUrl("https://api."), false);
  assert.equal(isAutoFetchableBaseUrl("https://api.o"), false);
  assert.equal(isAutoFetchableBaseUrl("https://api.openai.com/v1?x=1"), false);
});

test("pickPreferredTextModel prefers fast/lightweight models and falls back to first", () => {
  assert.equal(pickPreferredTextModel([]), "");
  assert.equal(
    pickPreferredTextModel([
      { id: "deepseek/deepseek-chat" },
      { id: "deepseek/deepseek-flash" },
      { id: "z-model" },
    ]),
    "deepseek/deepseek-flash",
  );
  assert.equal(
    pickPreferredTextModel([
      { id: "anthropic/claude-sonnet-4" },
      { id: "anthropic/claude-haiku-4.5" },
    ]),
    "anthropic/claude-haiku-4.5",
  );
  assert.equal(
    pickPreferredTextModel([{ id: "llama3:8b" }, { id: "qwen3:8b" }]),
    "llama3:8b",
  );
});
