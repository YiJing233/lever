import assert from "node:assert/strict";
import { describe, it } from "node:test";
import { mergeNoteJSON, type NoteJSONNode } from "../src/features/tasks/noteMerge.ts";
import {
  classifySaveAck,
  mergeMobileNoteProject,
  mergeMobileNoteTitle,
  normalizeMobileNoteTitle,
} from "../src/mobile-note/syncState.ts";

const doc = (...texts: string[]): NoteJSONNode => ({
  type: "doc",
  content: texts.map((text) => ({
    type: "paragraph",
    content: [{ type: "text", text }],
  })),
});

describe("mobile-note sync state (anti self-conflict)", () => {
  it("treats unmerged save ACK while user keeps typing as advance-only (never self-conflict)", () => {
    const action = classifySaveAck({
      seq: 2,
      lastAckSeq: 1,
      merged: false,
      dirtyContent: true,
      dirtyMeta: false,
      ackClientEditGen: 1,
      ackSessionId: "sess-a",
      currentEditGen: 2,
      currentSessionId: "sess-a",
      docMatchesSent: false,
      metaMatchesSent: true,
    });
    assert.equal(action, "advance-only");
  });

  it("ignores stale/out-of-order save ACK sequences", () => {
    const action = classifySaveAck({
      seq: 3,
      lastAckSeq: 4,
      merged: true,
      dirtyContent: false,
      dirtyMeta: false,
      ackClientEditGen: 1,
      ackSessionId: "sess-a",
      currentEditGen: 1,
      currentSessionId: "sess-a",
      docMatchesSent: true,
      metaMatchesSent: true,
    });
    assert.equal(action, "ignore");
  });

  it("applies server-merged ACK directly when no newer local edits happened during RTT", () => {
    const action = classifySaveAck({
      seq: 5,
      lastAckSeq: 4,
      merged: true,
      dirtyContent: false,
      dirtyMeta: false,
      ackClientEditGen: 3,
      ackSessionId: "sess-a",
      currentEditGen: 3,
      currentSessionId: "sess-a",
      docMatchesSent: true,
      metaMatchesSent: true,
    });
    assert.equal(action, "apply-merged-clean");
  });

  it("rebases server-merged ACK when user typed during RTT even across remounted editor sessions", () => {
    const action = classifySaveAck({
      seq: 6,
      lastAckSeq: 5,
      merged: true,
      dirtyContent: false,
      dirtyMeta: false,
      ackClientEditGen: 50, // larger number from a different session must NOT mask doc divergence
      ackSessionId: "sess-old",
      currentEditGen: 2,
      currentSessionId: "sess-new",
      docMatchesSent: false,
      metaMatchesSent: true,
    });
    assert.equal(action, "rebase-merged");

    // Rebase using `sent` (S1) as base instead of `oldBase` (B0) cleanly combines
    // continued typing in para 1 with concurrent desktop edit in para 2.
    const sentS1 = doc("Hello world", "para two");
    const localDuringRTT = doc("Hello world!", "para two");
    const serverMerged = doc("Hello world", "para two (desktop)");
    assert.deepEqual(
      mergeNoteJSON(sentS1, localDuringRTT, serverMerged),
      doc("Hello world!", "para two (desktop)"),
    );
  });

  it("avoids false title/project conflicts for trailing whitespace and blank-note placeholder", () => {
    assert.equal(normalizeMobileNoteTitle("   "), "未命名笔记");
    // Blank note edited on phone vs server returning normalized "未命名笔记"
    assert.equal(mergeMobileNoteTitle("", "", "未命名笔记"), "");
    // User typing with trailing space vs server returning trimmed title
    assert.equal(mergeMobileNoteTitle("Old", "Plan ", "Plan"), "Plan ");
    // Project trailing space vs server trimmed project
    assert.equal(mergeMobileNoteProject("", "lever ", "lever"), "lever ");
    // Remote rename while local untouched takes remote
    assert.equal(mergeMobileNoteTitle("Old", "Old", "New"), "New");
    // True divergent renames still surface conflict
    assert.equal(mergeMobileNoteTitle("Old", "Phone", "Desktop"), null);
    assert.equal(mergeMobileNoteProject("a", "b", "c"), null);
  });
});
