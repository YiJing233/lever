import assert from "node:assert/strict";
import test from "node:test";
import type { Run } from "../src/api/types.gen.ts";
import { conversationRetentionKey } from "../src/components/workbench/useRecentConversations.ts";
import {
  estimateRunHeight,
  estimateTopicCardHeight,
} from "../src/features/chat/estimateRunHeight.ts";

test("conversationRetentionKey isolates same-agent hub chats and inline topics while preserving standalone ids", () => {
  assert.equal(
    conversationRetentionKey({
      id: "chats:a1",
      kind: "chats",
      title: "Chats",
      chatId: "c1",
    }),
    "chats:a1:c1",
  );
  assert.equal(
    conversationRetentionKey({
      id: "chats:a1",
      kind: "chats",
      title: "Chats",
      chatMode: "chat",
      chatId: "c1",
    }),
    "chats:a1:c1",
  );
  assert.equal(
    conversationRetentionKey({
      id: "chats:a1",
      kind: "chats",
      title: "Chats",
      chatMode: "chat",
      chatId: "c2",
    }),
    "chats:a1:c2",
  );
  assert.equal(
    conversationRetentionKey({
      id: "chats:a1",
      kind: "chats",
      title: "Chats",
      chatMode: "chat",
      chatId: "c1",
      expandedTopicId: "t1",
    }),
    "chats:a1:c1:topic:t1",
  );
  assert.equal(
    conversationRetentionKey({
      id: "chats:a1",
      kind: "chats",
      title: "Chats",
      chatMode: "all",
    }),
    "chats:a1:all",
  );
  assert.equal(
    conversationRetentionKey({
      id: "topic:t1",
      kind: "topic",
      title: "Topic 1",
    }),
    "topic:t1",
  );
});

test("estimateRunHeight scales with markdown prose, tables, and fenced code blocks", () => {
  const shortRun = {
    input: "hello",
    items: [{ kind: "text", text: "Hi there!" }],
  } as unknown as Run;
  const heavyRun = {
    input: "Please audit cold switch performance in detail.",
    items: [
      {
        kind: "text",
        text: [
          "## Summary",
          "Paragraph explaining virtualizer reflows and layout caching.",
          "",
          "| Col A | Col B |",
          "| --- | --- |",
          "| 1 | 2 |",
          "| 3 | 4 |",
          "",
          "```ts",
          "export const a = 1;",
          "export const b = 2;",
          "export const c = 3;",
          "export const d = 4;",
          "```",
        ].join("\n"),
      },
    ],
  } as unknown as Run;

  const shortHeight = estimateRunHeight(shortRun);
  const heavyHeight = estimateRunHeight(heavyRun);
  assert.ok(shortHeight >= 120 && shortHeight < 240, `shortHeight=${shortHeight}`);
  assert.ok(heavyHeight > shortHeight + 250, `heavyHeight=${heavyHeight}`);
  assert.ok(estimateTopicCardHeight(3) > estimateTopicCardHeight(0));
});
