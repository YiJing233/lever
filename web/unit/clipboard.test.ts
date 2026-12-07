import assert from "node:assert/strict";
import test from "node:test";
import { copyTextToClipboard } from "../src/lib/clipboard.ts";

type GlobalKey = "window" | "navigator" | "document" | "HTMLElement";

function withGlobals(
  overrides: Partial<Record<GlobalKey, unknown>>,
  run: () => Promise<void>,
): Promise<void> {
  const saved = new Map<GlobalKey, PropertyDescriptor | undefined>();
  for (const key of ["window", "navigator", "document", "HTMLElement"] as const) {
    saved.set(key, Object.getOwnPropertyDescriptor(globalThis, key));
    if (key in overrides) {
      Object.defineProperty(globalThis, key, {
        configurable: true,
        writable: true,
        value: overrides[key],
      });
    }
  }
  return run().finally(() => {
    for (const [key, desc] of saved) {
      if (desc) {
        Object.defineProperty(globalThis, key, desc);
      } else {
        delete (globalThis as Record<string, unknown>)[key];
      }
    }
  });
}

function createFakeDom(opts: { execResult: boolean; insideDialog?: boolean }) {
  class FakeHTMLElement {
    isConnected = true;
    focused = 0;
    focusOpts: unknown;
    children: FakeTextarea[] = [];
    parent: FakeHTMLElement | null = null;
    readonly dialog: FakeHTMLElement | null;
    constructor(dialog: FakeHTMLElement | null = null) {
      this.dialog = dialog;
    }
    appendChild(child: FakeTextarea) {
      this.children.push(child);
      child.parent = this;
      return child;
    }
    closest(selector: string) {
      return selector === '[role="dialog"]' ? this.dialog : null;
    }
    focus(options?: unknown) {
      this.focused += 1;
      this.focusOpts = options;
    }
  }

  class FakeTextarea {
    value = "";
    tabIndex = 0;
    style: Record<string, string> = {};
    attrs: Record<string, string> = {};
    parent: FakeHTMLElement | null = null;
    selected = false;
    selectionRange: [number, number] | null = null;
    focused = false;
    removed = false;
    setAttribute(name: string, value: string) {
      this.attrs[name] = value;
    }
    focus() {
      this.focused = true;
    }
    select() {
      this.selected = true;
    }
    setSelectionRange(start: number, end: number) {
      this.selectionRange = [start, end];
    }
    remove() {
      this.removed = true;
      if (this.parent) {
        this.parent.children = this.parent.children.filter((c) => c !== this);
        this.parent = null;
      }
    }
  }

  const body = new FakeHTMLElement();
  const dialog = opts.insideDialog ? new FakeHTMLElement() : null;
  const active = new FakeHTMLElement(dialog);
  let lastTextarea: FakeTextarea | null = null;
  let execCopiedValue: string | null = null;
  let mountedParent: FakeHTMLElement | null = null;

  const originalRange = {
    id: "r1",
    cloneRange() {
      return { id: "r1-clone" };
    },
  };
  let ranges: Array<{ id: string }> = [originalRange];
  const selection = {
    get rangeCount() {
      return ranges.length;
    },
    getRangeAt(index: number) {
      return ranges[index];
    },
    removeAllRanges() {
      ranges = [];
    },
    addRange(range: { id: string }) {
      ranges.push(range);
    },
  };

  const document = {
    body,
    activeElement: active,
    getSelection: () => selection,
    createElement(tag: string) {
      assert.equal(tag, "textarea");
      lastTextarea = new FakeTextarea();
      return lastTextarea;
    },
    execCommand(command: string) {
      assert.equal(command, "copy");
      assert.ok(lastTextarea?.focused, "textarea must be focused before copy");
      assert.ok(lastTextarea?.selected, "textarea must be selected before copy");
      mountedParent = lastTextarea?.parent ?? null;
      execCopiedValue = lastTextarea?.value ?? null;
      return opts.execResult;
    },
  };

  return {
    HTMLElement: FakeHTMLElement,
    document,
    body,
    dialog,
    active,
    getLastTextarea: () => lastTextarea,
    getExecCopiedValue: () => execCopiedValue,
    getMountedParent: () => mountedParent,
    getRanges: () => ranges,
  };
}

test("prefers Dialogs.WriteClipboard when desktop bridge is present", async () => {
  const ipcCalls: Array<{ method: string; args: unknown[] }> = [];
  let webCalled = false;

  await withGlobals(
    {
      window: {
        __leverDesktop: {
          platform: "darwin",
          locale: "zh-CN",
          version: "0.3.0",
          isPackaged: true,
          async invoke(method: string, ...args: unknown[]) {
            ipcCalls.push({ method, args });
          },
          on: () => () => {},
        },
      },
      navigator: {
        clipboard: {
          async writeText() {
            webCalled = true;
          },
        },
      },
      document: undefined,
    },
    async () => {
      await copyTextToClipboard("hello desktop");
    },
  );

  assert.deepEqual(ipcCalls, [
    { method: "Dialogs.WriteClipboard", args: ["hello desktop", ""] },
  ]);
  assert.equal(webCalled, false);
});

test("falls back to browser clipboard when desktop IPC fails, or rethrows desktop error", async () => {
  let browserText = "";
  await withGlobals(
    {
      window: {
        __leverDesktop: {
          platform: "darwin",
          locale: "en-US",
          version: "0.3.0",
          isPackaged: false,
          invoke: async () => {
            throw new Error("ipc rejected");
          },
          on: () => () => {},
        },
      },
      navigator: {
        clipboard: {
          async writeText(text: string) {
            browserText = text;
          },
        },
      },
      document: undefined,
    },
    async () => {
      await copyTextToClipboard("fallback text");
    },
  );
  assert.equal(browserText, "fallback text");

  await withGlobals(
    {
      window: {
        __leverDesktop: {
          platform: "darwin",
          locale: "en-US",
          version: "0.3.0",
          isPackaged: false,
          invoke: async () => {
            throw new Error("desktop failed");
          },
          on: () => () => {},
        },
      },
      navigator: {},
      document: undefined,
    },
    async () => {
      await assert.rejects(() => copyTextToClipboard("nope"), /desktop failed/);
    },
  );
});

test("invokes navigator.clipboard.writeText synchronously with clipboard receiver", async () => {
  let calledSynchronously = false;
  let capturedReceiver: unknown = null;
  let capturedText = "";
  const clipboard = {
    writeText(this: unknown, text: string) {
      calledSynchronously = true;
      capturedReceiver = this;
      capturedText = text;
      return Promise.resolve();
    },
  };

  await withGlobals(
    { window: {}, navigator: { clipboard }, document: undefined },
    async () => {
      const promise = copyTextToClipboard("sync-gesture");
      assert.equal(
        calledSynchronously,
        true,
        "writeText must run synchronously inside the click stack",
      );
      await promise;
    },
  );

  assert.equal(capturedReceiver, clipboard);
  assert.equal(capturedText, "sync-gesture");
});

test("falls back to execCommand copy in non-secure contexts and preserves dialog focus/selection", async () => {
  const dom = createFakeDom({ execResult: true, insideDialog: true });

  await withGlobals(
    {
      window: {},
      navigator: {},
      document: dom.document,
      HTMLElement: dom.HTMLElement,
    },
    async () => {
      await copyTextToClipboard("http-fallback");
    },
  );

  assert.equal(dom.getExecCopiedValue(), "http-fallback");
  assert.equal(dom.getMountedParent(), dom.dialog);
  assert.equal(dom.getLastTextarea()?.removed, true);
  assert.equal(dom.getLastTextarea()?.attrs.readonly, "");
  assert.deepEqual(dom.getLastTextarea()?.selectionRange, [0, 13]);
  assert.deepEqual(dom.getRanges(), [{ id: "r1-clone" }]);
  assert.equal(dom.active.focused, 1);
});

test("falls back to execCommand copy when navigator.clipboard.writeText rejects or throws", async () => {
  const asyncDom = createFakeDom({ execResult: true });
  await withGlobals(
    {
      window: {},
      navigator: {
        clipboard: {
          writeText: () => Promise.reject(new Error("NotAllowedError")),
        },
      },
      document: asyncDom.document,
      HTMLElement: asyncDom.HTMLElement,
    },
    async () => {
      await copyTextToClipboard("after-reject");
    },
  );
  assert.equal(asyncDom.getExecCopiedValue(), "after-reject");
  assert.equal(asyncDom.getMountedParent(), asyncDom.body);

  const syncDom = createFakeDom({ execResult: true });
  await withGlobals(
    {
      window: {},
      navigator: {
        clipboard: {
          writeText: () => {
            throw new Error("sync throw");
          },
        },
      },
      document: syncDom.document,
      HTMLElement: syncDom.HTMLElement,
    },
    async () => {
      await copyTextToClipboard("after-throw");
    },
  );
  assert.equal(syncDom.getExecCopiedValue(), "after-throw");
});

test("rejects with original error or unavailable error when fallback also fails", async () => {
  const dom = createFakeDom({ execResult: false });

  await withGlobals(
    {
      window: {},
      navigator: {
        clipboard: {
          writeText: () => Promise.reject(new Error("Write permission denied")),
        },
      },
      document: dom.document,
      HTMLElement: dom.HTMLElement,
    },
    async () => {
      await assert.rejects(
        () => copyTextToClipboard("fail"),
        /Write permission denied/,
      );
    },
  );

  await withGlobals(
    {
      window: {},
      navigator: {},
      document: dom.document,
      HTMLElement: dom.HTMLElement,
    },
    async () => {
      await assert.rejects(
        () => copyTextToClipboard("fail"),
        /Clipboard API unavailable/,
      );
    },
  );
});
