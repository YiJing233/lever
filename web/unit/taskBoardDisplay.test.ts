import assert from "node:assert/strict";
import test from "node:test";
import {
  boardDisplayStorageKey,
  boardViewStorageKey,
  deleteBoardDisplayMode,
  getBoardDisplayMode,
  resetBoardDisplayCacheForTests,
  setBoardDisplayMode,
} from "../src/features/tasks/taskBoardDisplay.ts";

function installMockStorage() {
  const backing = new Map<string, string>();
  const storage = {
    get length() {
      return backing.size;
    },
    clear() {
      backing.clear();
    },
    getItem(key: string) {
      return backing.has(key) ? backing.get(key)! : null;
    },
    key(index: number) {
      return [...backing.keys()][index] ?? null;
    },
    removeItem(key: string) {
      backing.delete(key);
    },
    setItem(key: string, value: string) {
      backing.set(key, String(value));
    },
  };
  Object.defineProperty(globalThis, "localStorage", {
    value: storage,
    configurable: true,
    writable: true,
  });
  resetBoardDisplayCacheForTests();
  return backing;
}

test("boardViewStorageKey builds distinct keys for all, active preset, and saved views", () => {
  assert.equal(boardViewStorageKey({}), "all");
  assert.equal(boardViewStorageKey({ activePreset: true }), "active");
  assert.equal(
    boardViewStorageKey({ activePreset: true, viewId: "v1" }),
    "active",
  );
  assert.equal(boardViewStorageKey({ viewId: "v1" }), "view:v1");
});

test("board display mode persists independently per view and survives cache reload", () => {
  const backing = installMockStorage();

  assert.equal(getBoardDisplayMode("all"), "board");
  assert.equal(getBoardDisplayMode("view:meego"), "board");

  setBoardDisplayMode("all", "list");
  setBoardDisplayMode("view:meego", "board");
  setBoardDisplayMode("active", "list");

  assert.equal(getBoardDisplayMode("all"), "list");
  assert.equal(getBoardDisplayMode("view:meego"), "board");
  assert.equal(getBoardDisplayMode("active"), "list");

  // Simulate reload: clear in-memory cache and read back from localStorage.
  resetBoardDisplayCacheForTests();
  assert.equal(getBoardDisplayMode("all"), "list");
  assert.equal(getBoardDisplayMode("view:meego"), "board");
  assert.equal(getBoardDisplayMode("active"), "list");

  deleteBoardDisplayMode("view:meego");
  assert.equal(getBoardDisplayMode("view:meego"), "board");
  assert.equal(
    JSON.parse(backing.get(boardDisplayStorageKey)!).hasOwnProperty("view:meego"),
    false,
  );
});

test("board display mode ignores malformed storage payloads safely", () => {
  const backing = installMockStorage();
  backing.set(boardDisplayStorageKey, "{invalid json");
  resetBoardDisplayCacheForTests();
  assert.equal(getBoardDisplayMode("all"), "board");

  backing.set(
    boardDisplayStorageKey,
    JSON.stringify({ all: "list", bad: "grid", active: 123 }),
  );
  resetBoardDisplayCacheForTests();
  assert.equal(getBoardDisplayMode("all"), "list");
  assert.equal(getBoardDisplayMode("bad"), "board");
  assert.equal(getBoardDisplayMode("active"), "board");
});
