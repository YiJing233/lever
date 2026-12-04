import assert from "node:assert/strict";
import test from "node:test";
import {
  companionPane,
  defaultOpenPane,
  locateChatPane,
  moveWorkspaceTab,
  primaryTabPane,
  resolveTopicPanes,
  type PaneTab,
} from "../src/components/workbench/workspacePanes.ts";

test("defaultOpenPane fills an empty main pane even when activePane is side", () => {
  const onlySide: PaneTab[] = [{ id: "topic:t1", pane: "side" }];
  assert.equal(defaultOpenPane(onlySide, "side", "chat-1"), "main");
  assert.equal(defaultOpenPane(onlySide, "side", "files"), "main");
  // Existing side tab stays in side; explicit side requests stay in side.
  assert.equal(defaultOpenPane(onlySide, "side", "topic:t1"), "side");
  assert.equal(defaultOpenPane(onlySide, "side", "draft", "side"), "side");

  // Once main has tabs, unspecified opens still follow activePane.
  const split: PaneTab[] = [
    { id: "chat-1", pane: "main" },
    { id: "files", pane: "side" },
  ];
  assert.equal(defaultOpenPane(split, "side", "files:a"), "side");
  assert.equal(defaultOpenPane(split, "main", "files:a"), "main");
  assert.equal(defaultOpenPane(split, "side", "chat-1"), "main");
});

test("primaryTabPane keeps open Chats in place and opens new Chats in main", () => {
  const split: PaneTab[] = [
    { id: "chat-1", pane: "main" },
    { id: "topic:t1", pane: "side" },
  ];
  assert.equal(primaryTabPane(split, "chat-2"), "main");
  assert.equal(primaryTabPane(split, "chat-2", "side"), "side");

  const movedChat: PaneTab[] = [{ id: "chat-1", pane: "side" }];
  assert.equal(primaryTabPane(movedChat, "chat-1"), "side");
  assert.equal(primaryTabPane(movedChat, "chat-2"), "main");
});

test("companionPane opens opposite the originating pane or fills an empty main pane", () => {
  const split: PaneTab[] = [
    { id: "chat-1", pane: "main" },
    { id: "topic:t1", pane: "side" },
  ];
  assert.equal(companionPane(split, "main"), "side");
  assert.equal(companionPane(split, "side"), "main");
  assert.equal(companionPane(split), "side");
  assert.equal(companionPane([{ id: "topic:t1", pane: "side" }]), "main");
  assert.equal(companionPane([]), "main");
});

test("resolveTopicPanes separates colliding Chat and Topic tabs when revealing in Chat", () => {
  // Canonical closed or normal split cases.
  assert.deepEqual(
    resolveTopicPanes({
      tabs: [],
      chatId: "chat-1",
      topicTabId: "topic:t1",
      revealInChat: true,
    }),
    { chatPane: "main", topicPane: "side" },
  );
  assert.deepEqual(
    resolveTopicPanes({
      tabs: [{ id: "chat-1", pane: "main" }],
      chatId: "chat-1",
      topicTabId: "topic:t1",
      revealInChat: true,
    }),
    { chatPane: "main", topicPane: "side" },
  );

  // Colliding in side or main separates them into main (Chat) + side (Topic).
  assert.deepEqual(
    resolveTopicPanes({
      tabs: [
        { id: "chat-1", pane: "side" },
        { id: "topic:t1", pane: "side" },
      ],
      chatId: "chat-1",
      topicTabId: "topic:t1",
      revealInChat: true,
    }),
    { chatPane: "main", topicPane: "side" },
  );
  assert.deepEqual(
    resolveTopicPanes({
      tabs: [
        { id: "chat-1", pane: "main" },
        { id: "topic:t1", pane: "main" },
      ],
      chatId: "chat-1",
      topicTabId: "topic:t1",
      revealInChat: true,
    }),
    { chatPane: "main", topicPane: "side" },
  );

  // Already in opposite panes preserves their homes.
  assert.deepEqual(
    resolveTopicPanes({
      tabs: [
        { id: "chat-1", pane: "side" },
        { id: "topic:t1", pane: "main" },
      ],
      chatId: "chat-1",
      topicTabId: "topic:t1",
      revealInChat: true,
    }),
    { chatPane: "side", topicPane: "main" },
  );

  // Without revealInChat, clicking an already-moved Topic keeps its pane.
  assert.deepEqual(
    resolveTopicPanes({
      tabs: [
        { id: "chat-1", pane: "main" },
        { id: "topic:t1", pane: "main" },
      ],
      chatId: "chat-1",
      topicTabId: "topic:t1",
      revealInChat: false,
    }),
    { chatPane: undefined, topicPane: "main" },
  );
});

test("locateChatPane opens parent Chat opposite an open source Topic or in main", () => {
  assert.equal(
    locateChatPane({
      tabs: [{ id: "topic:t1", pane: "side" }],
      chatId: "chat-1",
      sourceTopicTabId: "topic:t1",
    }),
    "main",
  );
  assert.equal(
    locateChatPane({
      tabs: [{ id: "topic:t1", pane: "main" }],
      chatId: "chat-1",
      sourceTopicTabId: "topic:t1",
    }),
    "side",
  );
  // Colliding parent Chat in the same pane moves to the opposite pane.
  assert.equal(
    locateChatPane({
      tabs: [
        { id: "topic:t1", pane: "side" },
        { id: "chat-1", pane: "side" },
      ],
      chatId: "chat-1",
      sourceTopicTabId: "topic:t1",
    }),
    "main",
  );
  // Without an open source Topic, default to main even if another side tab exists.
  assert.equal(
    locateChatPane({
      tabs: [{ id: "topic:other", pane: "side" }],
      chatId: "chat-1",
      sourceTopicTabId: "topic:t1",
    }),
    "main",
  );
});

test("moveWorkspaceTab reorders within a pane and inserts before targetId across panes", () => {
  const paneIds = (tabs: readonly PaneTab[] | undefined, pane: "main" | "side") =>
    tabs?.filter((tab) => (tab.pane ?? "main") === pane).map((tab) => tab.id);

  const split: PaneTab[] = [
    { id: "m1", pane: "main" },
    { id: "m2", pane: "main" },
    { id: "s1", pane: "side" },
    { id: "s2", pane: "side" },
  ];

  // Cross-pane from earlier array index (main -> side) inserts BEFORE the target tab.
  const toSideFirst = moveWorkspaceTab(split, "m1", "side", "s1");
  assert.deepEqual(paneIds(toSideFirst, "main"), ["m2"]);
  assert.deepEqual(paneIds(toSideFirst, "side"), ["m1", "s1", "s2"]);

  const toSideMiddle = moveWorkspaceTab(split, "m1", "side", "s2");
  assert.deepEqual(paneIds(toSideMiddle, "main"), ["m2"]);
  assert.deepEqual(paneIds(toSideMiddle, "side"), ["s1", "m1", "s2"]);

  const toSideEnd = moveWorkspaceTab(split, "m1", "side");
  assert.deepEqual(paneIds(toSideEnd, "main"), ["m2"]);
  assert.deepEqual(paneIds(toSideEnd, "side"), ["s1", "s2", "m1"]);

  // Interleaved array order does not affect cross-pane insertion before targetId.
  const interleaved: PaneTab[] = [
    { id: "m1", pane: "main" },
    { id: "s1", pane: "side" },
    { id: "m2", pane: "main" },
    { id: "m3", pane: "main" },
  ];
  assert.deepEqual(
    paneIds(moveWorkspaceTab(interleaved, "s1", "main", "m1"), "main"),
    ["s1", "m1", "m2", "m3"],
  );
  assert.deepEqual(
    paneIds(moveWorkspaceTab(interleaved, "s1", "main", "m3"), "main"),
    ["m1", "m2", "s1", "m3"],
  );
  assert.deepEqual(
    paneIds(moveWorkspaceTab(interleaved, "s1", "main"), "main"),
    ["m1", "m2", "m3", "s1"],
  );

  // Same-pane reordering preserves sortable swap semantics in both directions.
  const threeMain: PaneTab[] = [
    { id: "a", pane: "main" },
    { id: "b", pane: "main" },
    { id: "c", pane: "main" },
  ];
  assert.deepEqual(
    paneIds(moveWorkspaceTab(threeMain, "a", "main", "b"), "main"),
    ["b", "a", "c"],
  );
  assert.deepEqual(
    paneIds(moveWorkspaceTab(threeMain, "c", "main", "a"), "main"),
    ["c", "a", "b"],
  );

  // No-op and invalid target guards return undefined.
  assert.equal(moveWorkspaceTab(threeMain, "a", "main", "a"), undefined);
  assert.equal(moveWorkspaceTab(split, "m1", "side", "m2"), undefined);
  assert.equal(moveWorkspaceTab(split, "missing", "side"), undefined);
});
