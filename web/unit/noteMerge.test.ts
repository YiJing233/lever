import assert from "node:assert/strict";
import { describe, it } from "node:test";
import {
  mergeNoteJSON,
  mergeNoteText,
  type NoteJSONNode,
} from "../src/features/tasks/noteMerge.ts";

const t1 = "11111111-1111-4111-8111-111111111111";
const t2 = "22222222-2222-4222-8222-222222222222";

const doc = (...content: NoteJSONNode[]): NoteJSONNode => ({
  type: "doc",
  content,
});

const para = (text: string): NoteJSONNode => ({
  type: "paragraph",
  content: [{ type: "text", text }],
});

const task = (
  id: string,
  text: string,
  done = false,
  extra: Record<string, unknown> = {},
): NoteJSONNode => ({
  type: "paragraph",
  attrs: { taskId: id, done, ...extra },
  content: [{ type: "text", text }],
});

const bulletList = (...items: NoteJSONNode[][]): NoteJSONNode => ({
  type: "bulletList",
  content: items.map((content) => ({ type: "listItem", content })),
});

describe("3-way block merge (noteMerge)", () => {
  it("merges disjoint paragraphs and appended blocks", () => {
    const base = doc(para("a"), para("b"), para("c"));
    const local = doc(para("A"), para("b"), para("c"), para("d"));
    const remote = doc(para("a"), para("b"), para("C"));
    assert.deepEqual(
      mergeNoteJSON(base, local, remote),
      doc(para("A"), para("b"), para("C"), para("d")),
    );
  });

  it("merges adjacent edited paragraphs plus append without false conflict", () => {
    const base = doc(para("a"), para("b"));
    const local = doc(para("A"), para("b"), para("c"));
    const remote = doc(para("a"), para("B"));
    assert.deepEqual(
      mergeNoteJSON(base, local, remote),
      doc(para("A"), para("B"), para("c")),
    );
  });

  it("anchors task paragraphs across concurrent edits and sibling inserts", () => {
    const base = doc(task(t1, "one", false));
    const local = doc(task(t1, "one", true), para("extra"));
    const remote = doc(task(t1, "first", false));
    assert.deepEqual(
      mergeNoteJSON(base, local, remote),
      doc(task(t1, "first", true), para("extra")),
    );
  });

  it("anchors task list items across concurrent wording, done toggle, and sibling inserts", () => {
    const base = doc(bulletList([task(t1, "one", false)]));
    const local = doc(bulletList([task(t1, "one", true)], [para("added")]));
    const remote = doc(bulletList([task(t1, "renamed", false)]));
    assert.deepEqual(
      mergeNoteJSON(base, local, remote),
      doc(bulletList([task(t1, "renamed", true)], [para("added")])),
    );
  });

  it("merges disjoint node attributes on the same paragraph", () => {
    const base = doc(task(t1, "work", false));
    const local = doc(task(t1, "work", true));
    const remote = doc(task(t1, "work", false, { textAlign: "center" }));
    assert.deepEqual(
      mergeNoteJSON(base, local, remote),
      doc(task(t1, "work", true, { textAlign: "center" })),
    );
  });

  it("merges nested list item checkbox toggle with child list edit", () => {
    const base = doc(
      bulletList([task(t1, "parent", false), bulletList([para("sub")])]),
    );
    const local = doc(
      bulletList([task(t1, "parent", true), bulletList([para("sub")])]),
    );
    const remote = doc(
      bulletList([task(t1, "parent", false), bulletList([para("sub edited")])]),
    );
    assert.deepEqual(
      mergeNoteJSON(base, local, remote),
      doc(
        bulletList([task(t1, "parent", true), bulletList([para("sub edited")])]),
      ),
    );
  });

  it("merges two different items in one list", () => {
    const base = doc(bulletList([task(t1, "one", false)], [task(t2, "two", false)]));
    const local = doc(bulletList([task(t1, "one", true)], [task(t2, "two", false)]));
    const remote = doc(bulletList([task(t1, "one", false)], [task(t2, "two!", false)]));
    assert.deepEqual(
      mergeNoteJSON(base, local, remote),
      doc(bulletList([task(t1, "one", true)], [task(t2, "two!", false)])),
    );
  });

  it("merges disjoint table cells", () => {
    const table = (c1: string, c2: string): NoteJSONNode => ({
      type: "table",
      content: [
        {
          type: "tableRow",
          content: [
            { type: "tableCell", content: [para(c1)] },
            { type: "tableCell", content: [para(c2)] },
          ],
        },
      ],
    });
    assert.deepEqual(
      mergeNoteJSON(doc(table("a", "b")), doc(table("A", "b")), doc(table("a", "B"))),
      doc(table("A", "B")),
    );
  });

  it("deduplicates identical concurrent insertions", () => {
    const base = doc(para("a"));
    const local = doc(para("a"), para("same"));
    const remote = doc(para("a"), para("same"));
    assert.deepEqual(mergeNoteJSON(base, local, remote), doc(para("a"), para("same")));
  });

  it("conflicts when same paragraph text is edited differently", () => {
    assert.equal(
      mergeNoteJSON(doc(para("a")), doc(para("x")), doc(para("y"))),
      null,
    );
  });

  it("conflicts on delete vs edit", () => {
    assert.equal(
      mergeNoteJSON(
        doc(para("a"), para("b")),
        doc(para("b")),
        doc(para("A"), para("b")),
      ),
      null,
    );
  });

  it("conflicts when the same taskId is introduced on both sides", () => {
    assert.equal(
      mergeNoteJSON(
        doc(para("a")),
        doc(para("a"), task(t1, "x", false)),
        doc(task(t1, "y", false), para("a")),
      ),
      null,
    );
  });

  it("merges text fields cleanly", () => {
    assert.equal(mergeNoteText("base", "local", "base"), "local");
    assert.equal(mergeNoteText("base", "base", "remote"), "remote");
    assert.equal(mergeNoteText("base", "same", "same"), "same");
    assert.equal(mergeNoteText("base", "local", "remote"), null);
  });
});
