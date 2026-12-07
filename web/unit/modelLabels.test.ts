import assert from "node:assert/strict";
import test from "node:test";
import {
  compactModelDisplayName,
  modelSearchAliases,
} from "../src/features/runtime/modelLabels.ts";

test("compactModelDisplayName matches iOS and Android rules across providers", () => {
  // Display names with spaces / mixed case
  assert.equal(compactModelDisplayName("Gemini 4 Neon"), "4 Neon");
  assert.equal(compactModelDisplayName("Gemini 2.5 Flash"), "2.5 Flash");
  assert.equal(compactModelDisplayName("Claude Opus 5.5"), "Opus 5.5");
  assert.equal(compactModelDisplayName("Claude Sonnet 4.6"), "Sonnet 4.6");
  assert.equal(compactModelDisplayName("GPT-6.2 Sol"), "6.2 Sol");
  assert.equal(compactModelDisplayName("GPT-6"), "6");
  assert.equal(compactModelDisplayName("GPT-6 Pro"), "6 Pro");
  assert.equal(compactModelDisplayName("DeepSeek V3.2"), "V3.2");

  // Vendor namespaces and hyphenated slugs
  assert.equal(compactModelDisplayName("openai/gpt-6.2-sol"), "6.2 Sol");
  assert.equal(compactModelDisplayName("openai/o3"), "o3");
  assert.equal(compactModelDisplayName("openai/o4-mini"), "o4 Mini");
  assert.equal(compactModelDisplayName("openai/gpt-oss-120b"), "OSS 120b");
  assert.equal(compactModelDisplayName("GPT-5.3-Codex"), "5.3 Codex");
  assert.equal(compactModelDisplayName("chatgpt-4o-latest"), "4o Latest");
  assert.equal(compactModelDisplayName("gpt-4o"), "4o");
  assert.equal(
    compactModelDisplayName("anthropic/claude-opus-5-5"),
    "Opus 5.5",
  );
  assert.equal(
    compactModelDisplayName("claude-sonnet-4-6[1m]"),
    "Sonnet 4.6[1m]",
  );
  assert.equal(
    compactModelDisplayName("google/gemini-2.5-flash-lite"),
    "2.5 Flash Lite",
  );
  assert.equal(compactModelDisplayName("deepseek-flash"), "Flash");
  assert.equal(compactModelDisplayName("deepseek-v4-flash"), "V4 Flash");
  assert.equal(compactModelDisplayName("deepseek-r1"), "R1");
  assert.equal(compactModelDisplayName("deepseek/deepseek-v3.2"), "V3.2");
  assert.equal(compactModelDisplayName("moonshotai/kimi-k2"), "Kimi K2");
  assert.equal(compactModelDisplayName("x-ai/grok-4"), "Grok 4");
  assert.equal(
    compactModelDisplayName("qwen/qwen2.5-vl-72b"),
    "Qwen2.5 VL 72b",
  );
  assert.equal(compactModelDisplayName("claude-review"), "Review");
});

test("compactModelDisplayName preserves edge cases without over-stripping", () => {
  assert.equal(compactModelDisplayName(""), "");
  assert.equal(compactModelDisplayName("   "), "");
  assert.equal(compactModelDisplayName("  Gemini 4 Neon  "), "4 Neon");
  assert.equal(compactModelDisplayName("Plain"), "Plain");
  assert.equal(compactModelDisplayName("default"), "default");
  assert.equal(compactModelDisplayName("GPT"), "GPT");
  assert.equal(compactModelDisplayName("GPT-"), "GPT-");
  assert.equal(compactModelDisplayName("My-Custom-Model"), "My-Custom-Model");
  assert.equal(compactModelDisplayName("foo-2026-1-2"), "Foo 2026 1 2");
  assert.equal(
    compactModelDisplayName("openrouter/openai/gpt-5.4"),
    "openrouter/openai/gpt-5.4",
  );
  assert.equal(
    compactModelDisplayName('["deepseek-official","deepseek-flash"]'),
    '["deepseek-official","deepseek-flash"]',
  );
  assert.equal(compactModelDisplayName("默认模型"), "默认模型");
});

test("modelSearchAliases includes compact display name when distinct", () => {
  assert.deepEqual(
    modelSearchAliases({
      id: "gpt-6.2-sol",
      name: "gpt-6.2-sol",
      efforts: [],
      fast: false,
      default: false,
    }),
    ["gpt-6.2-sol", "6.2 Sol"],
  );
  assert.deepEqual(
    modelSearchAliases({
      id: "plain",
      name: "Plain",
      efforts: [],
      fast: false,
      default: false,
    }),
    ["plain"],
  );
  assert.deepEqual(
    modelSearchAliases({
      id: "default",
      name: "Default",
      resolvedModel: "claude-opus-5-5",
      efforts: [],
      fast: false,
      default: true,
    }),
    ["default", "claude-opus-5-5"],
  );
});
