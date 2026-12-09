import assert from "node:assert/strict";
import test from "node:test";
import type { Chat, MessageQuote } from "../src/api/types.gen.ts";
import {
  buildForwardSendInput,
  eligibleForwardChats,
  resolveForwardChatId,
} from "../src/features/chat/forwardModel.ts";

function makeChat(overrides: Partial<Chat> & { id: string }): Chat {
  return {
    agentId: "agent-1",
    title: overrides.id,
    source: "user",
    createdAt: "2026-12-01T08:00:00Z",
    updatedAt: "2026-12-01T08:00:00Z",
    ...overrides,
  };
}

const sampleQuote: MessageQuote = {
  runId: "run-1",
  role: "assistant",
  author: "Alpha",
  text: "Deployment verified.",
};

test("eligibleForwardChats keeps only non-channel chats for the selected agent", () => {
  const chats = [
    makeChat({ id: "c-user", agentId: "agent-1", source: "user" }),
    makeChat({
      id: "c-feishu",
      agentId: "agent-1",
      source: "channel",
      channel: "feishu",
    }),
    makeChat({
      id: "c-other",
      agentId: "agent-2",
      source: "user",
    }),
    makeChat({
      id: "c-auto",
      agentId: "agent-1",
      source: "automation",
    }),
  ];

  assert.deepEqual(
    eligibleForwardChats(chats, "agent-1").map((chat) => chat.id),
    ["c-user", "c-auto"],
  );
  assert.deepEqual(eligibleForwardChats(chats, ""), []);
});

test("resolveForwardChatId prioritizes explicit selection, then current chat, then preferred user chat", () => {
  const chats = [
    makeChat({ id: "c-auto", agentId: "agent-1", source: "automation" }),
    makeChat({ id: "c-main", agentId: "agent-1", source: "user" }),
    makeChat({ id: "c-current", agentId: "agent-1", source: "user" }),
    makeChat({
      id: "c-channel",
      agentId: "agent-1",
      source: "channel",
      channel: "feishu",
    }),
    makeChat({ id: "c-agent2", agentId: "agent-2", source: "user" }),
  ];

  // Explicit selection wins if valid for agent.
  assert.equal(
    resolveForwardChatId(chats, "agent-1", "c-auto", "c-current"),
    "c-auto",
  );
  // Stale selection from another agent falls back to source chat when same agent.
  assert.equal(
    resolveForwardChatId(chats, "agent-1", "c-agent2", "c-current"),
    "c-current",
  );
  // Source chat from a channel cannot be selected; falls back to preferred user chat.
  assert.equal(
    resolveForwardChatId(chats, "agent-1", "", "c-channel"),
    "c-main",
  );
  // Forwarding across agents ignores source chat and picks target's preferred user chat.
  assert.equal(
    resolveForwardChatId(chats, "agent-2", "", "c-current"),
    "c-agent2",
  );
  // Agent with no eligible chats returns empty string.
  assert.equal(resolveForwardChatId(chats, "agent-empty", "", "c-current"), "");
});

test("buildForwardSendInput builds atomic payloads for existing-chat topic, auto-created topic, and new chat", () => {
  assert.deepEqual(
    buildForwardSendInput({
      commandId: "cmd-1",
      agentId: "agent-2",
      mode: "topic",
      chatId: "chat-2",
      text: "  Please review  ",
      quote: sampleQuote,
    }),
    {
      commandId: "cmd-1",
      chatId: "chat-2",
      operation: "topic",
      text: "Please review",
      quote: sampleQuote,
    },
  );

  // Agent without existing chats creates chat + topic atomically via agentId.
  assert.deepEqual(
    buildForwardSendInput({
      commandId: "cmd-2",
      agentId: "agent-new",
      mode: "topic",
      chatId: "",
      text: "   ",
      quote: sampleQuote,
    }),
    {
      commandId: "cmd-2",
      chatId: "",
      agentId: "agent-new",
      operation: "topic",
      text: "",
      quote: sampleQuote,
    },
  );

  // Explicit newChat mode creates a new main chat and ignores any chatId.
  assert.deepEqual(
    buildForwardSendInput({
      commandId: "cmd-3",
      agentId: "agent-2",
      mode: "newChat",
      chatId: "chat-2",
      text: "Fresh thread",
      quote: sampleQuote,
    }),
    {
      commandId: "cmd-3",
      chatId: "",
      agentId: "agent-2",
      operation: "main",
      text: "Fresh thread",
      quote: sampleQuote,
    },
  );
});
