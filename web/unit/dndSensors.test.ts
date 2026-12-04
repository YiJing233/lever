import assert from "node:assert/strict";
import test from "node:test";
import type {
  SensorProps,
  PointerSensorOptions,
  MouseSensorOptions,
} from "@dnd-kit/core";
import { MouseSensor, PointerSensor } from "../src/lib/dndSensors.ts";

class FakeEventTarget {
  private readonly listeners = new Map<
    string,
    Set<{
      listener: (event: any) => void;
      capture: boolean;
    }>
  >();

  addEventListener(
    type: string,
    listener: (event: any) => void,
    options?: boolean | AddEventListenerOptions,
  ) {
    const capture =
      typeof options === "boolean" ? options : Boolean(options?.capture);
    const signal = typeof options === "object" ? options?.signal : undefined;
    if (signal?.aborted) return;
    let bucket = this.listeners.get(type);
    if (!bucket) {
      bucket = new Set();
      this.listeners.set(type, bucket);
    }
    const entry = { listener, capture };
    bucket.add(entry);
    signal?.addEventListener(
      "abort",
      () => {
        bucket?.delete(entry);
      },
      { once: true },
    );
  }

  removeEventListener(
    type: string,
    listener: (event: any) => void,
    options?: boolean | EventListenerOptions,
  ) {
    const capture =
      typeof options === "boolean" ? options : Boolean(options?.capture);
    const bucket = this.listeners.get(type);
    if (!bucket) return;
    for (const entry of bucket) {
      if (entry.listener === listener && entry.capture === capture) {
        bucket.delete(entry);
      }
    }
  }

  dispatch(type: string, event: any) {
    const bucket = this.listeners.get(type);
    if (!bucket) return;
    for (const entry of [...bucket]) {
      entry.listener(event);
    }
  }

  listenerCount(type?: string): number {
    if (type) return this.listeners.get(type)?.size ?? 0;
    let total = 0;
    for (const bucket of this.listeners.values()) {
      total += bucket.size;
    }
    return total;
  }
}

function createFakeEnv() {
  const win = new FakeEventTarget() as FakeEventTarget & {
    window: unknown;
  };
  win.window = win;
  const doc = new FakeEventTarget() as FakeEventTarget & {
    defaultView: unknown;
    visibilityState: DocumentVisibilityState;
    getSelection: () => { removeAllRanges: () => void };
  };
  doc.defaultView = win;
  doc.visibilityState = "visible";
  doc.getSelection = () => ({ removeAllRanges() {} });
  const target = { ownerDocument: doc } as unknown as EventTarget;

  const prevWindow = globalThis.window;
  const prevDocument = globalThis.document;
  (globalThis as any).window = win;
  (globalThis as any).document = doc;

  return {
    win,
    doc,
    target,
    restore() {
      (globalThis as any).window = prevWindow;
      (globalThis as any).document = prevDocument;
    },
  };
}

function makePointerEvent(
  type: string,
  target: EventTarget,
  overrides: Partial<{
    pointerId: number;
    pointerType: string;
    isPrimary: boolean;
    button: number;
    buttons: number;
    ctrlKey: boolean;
    clientX: number;
    clientY: number;
    timeStamp: number;
    cancelable: boolean;
  }> = {},
) {
  let prevented = false;
  let stopped = false;
  return {
    type,
    target,
    pointerId: 1,
    pointerType: "mouse",
    isPrimary: true,
    button: 0,
    buttons: type === "pointerup" ? 0 : 1,
    ctrlKey: false,
    clientX: 100,
    clientY: 100,
    timeStamp: 100,
    cancelable: true,
    get defaultPrevented() {
      return prevented;
    },
    get propagationStopped() {
      return stopped;
    },
    preventDefault() {
      prevented = true;
    },
    stopPropagation() {
      stopped = true;
    },
    ...overrides,
  };
}

function makeMouseEvent(
  type: string,
  target: EventTarget,
  overrides: Partial<{
    button: number;
    buttons: number;
    ctrlKey: boolean;
    clientX: number;
    clientY: number;
    timeStamp: number;
    cancelable: boolean;
  }> = {},
) {
  let prevented = false;
  let stopped = false;
  return {
    type,
    target,
    button: 0,
    buttons: type === "mouseup" ? 0 : 1,
    ctrlKey: false,
    clientX: 100,
    clientY: 100,
    timeStamp: 100,
    cancelable: true,
    get defaultPrevented() {
      return prevented;
    },
    get propagationStopped() {
      return stopped;
    },
    preventDefault() {
      prevented = true;
    },
    stopPropagation() {
      stopped = true;
    },
    ...overrides,
  };
}

function createSensorHarness<
  T extends PointerSensorOptions | MouseSensorOptions,
>(SensorClass: typeof PointerSensor | typeof MouseSensor, options: T) {
  const calls: string[] = [];
  const moves: Array<{ x: number; y: number }> = [];
  const activator = SensorClass.activators[0];
  let active = false;

  return {
    calls,
    moves,
    activate(nativeEvent: any): boolean {
      const ok = activator.handler({ nativeEvent } as any, options, {
        active: {} as any,
      });
      if (!ok) return false;
      active = true;
      new SensorClass({
        active: "item-1",
        activeNode: {
          id: "item-1",
          key: "k1",
          node: { current: null },
          activatorNode: { current: null },
          data: { current: undefined },
        },
        event: nativeEvent,
        context: { current: {} as any },
        options,
        onPending: () => calls.push("pending"),
        onAbort: () => calls.push("abort"),
        onStart: () => calls.push("start"),
        onMove: (coords) => {
          calls.push("move");
          moves.push(coords);
        },
        onEnd: () => {
          active = false;
          calls.push("end");
        },
        onCancel: () => {
          active = false;
          calls.push("cancel");
        },
      } as SensorProps<any>);
      return true;
    },
    isActive() {
      return active;
    },
  };
}

test("PointerSensor rejects out-of-order pointerup before pointerdown and never enters drag on hover move", () => {
  const env = createFakeEnv();
  const teardown = PointerSensor.setup();
  try {
    const harness = createSensorHarness(PointerSensor, {
      activationConstraint: { distance: 6 },
    });

    // macOS WKWebView delivers pointerup (t=105) before older pointerdown (t=100).
    const earlyUp = makePointerEvent("pointerup", env.target, {
      timeStamp: 105,
      buttons: 0,
    });
    env.win.dispatch("pointerup", earlyUp);

    const lateDown = makePointerEvent("pointerdown", env.target, {
      timeStamp: 100,
      buttons: 1,
    });
    env.win.dispatch("pointerdown", lateDown);
    assert.equal(harness.activate(lateDown), false);
    assert.deepEqual(harness.calls, []);

    // Moving the cursor with buttons=0 after the click must never start dragging.
    env.win.dispatch(
      "pointermove",
      makePointerEvent("pointermove", env.target, {
        clientX: 150,
        clientY: 100,
        buttons: 0,
        timeStamp: 120,
      }),
    );
    assert.deepEqual(harness.calls, []);

    // Subsequent real press-and-drag works normally.
    const nextDown = makePointerEvent("pointerdown", env.target, {
      timeStamp: 140,
      buttons: 1,
      clientX: 100,
      clientY: 100,
    });
    env.win.dispatch("pointerdown", nextDown);
    assert.equal(harness.activate(nextDown), true);
    env.win.dispatch(
      "pointermove",
      makePointerEvent("pointermove", env.target, {
        clientX: 120,
        clientY: 100,
        buttons: 1,
        timeStamp: 145,
      }),
    );
    assert.deepEqual(harness.calls, ["pending", "start"]);
    env.win.dispatch(
      "pointerup",
      makePointerEvent("pointerup", env.target, {
        clientX: 120,
        clientY: 100,
        buttons: 0,
        timeStamp: 150,
      }),
    );
    assert.deepEqual(harness.calls, ["pending", "start", "end"]);
  } finally {
    teardown?.();
    env.restore();
  }
});

test("MouseSensor rejects out-of-order mouseup before mousedown and allows consecutive same-ms clicks", () => {
  const env = createFakeEnv();
  const teardown = MouseSensor.setup();
  try {
    const harness = createSensorHarness(MouseSensor, {
      activationConstraint: { distance: { y: 10 } },
    });

    // Normal click 1 followed immediately by click 2 in the exact same millisecond.
    const down1 = makeMouseEvent("mousedown", env.target, { timeStamp: 200 });
    env.win.dispatch("mousedown", down1);
    assert.equal(harness.activate(down1), true);
    const up1 = makeMouseEvent("mouseup", env.target, { timeStamp: 200 });
    env.win.dispatch("mouseup", up1);
    assert.deepEqual(harness.calls, ["pending", "abort", "end"]);

    harness.calls.length = 0;
    const down2 = makeMouseEvent("mousedown", env.target, { timeStamp: 200 });
    env.win.dispatch("mousedown", down2);
    assert.equal(harness.activate(down2), true);
    const up2 = makeMouseEvent("mouseup", env.target, { timeStamp: 200 });
    env.win.dispatch("mouseup", up2);
    assert.deepEqual(harness.calls, ["pending", "abort", "end"]);

    // Out-of-order mouseup before mousedown is rejected.
    harness.calls.length = 0;
    const earlyUp = makeMouseEvent("mouseup", env.target, { timeStamp: 305 });
    env.win.dispatch("mouseup", earlyUp);
    const lateDown = makeMouseEvent("mousedown", env.target, {
      timeStamp: 300,
      buttons: 1,
    });
    env.win.dispatch("mousedown", lateDown);
    assert.equal(harness.activate(lateDown), false);
    assert.deepEqual(harness.calls, []);
  } finally {
    teardown?.();
    env.restore();
  }
});

test("pending and active drags cancel immediately when pointermove/mousemove reports buttons === 0", () => {
  const env = createFakeEnv();
  const teardownPointer = PointerSensor.setup();
  const teardownMouse = MouseSensor.setup();
  try {
    // 1. Pending PointerSensor cancels instead of starting when release was missed.
    const pendingHarness = createSensorHarness(PointerSensor, {
      activationConstraint: { distance: 6 },
    });
    const down = makePointerEvent("pointerdown", env.target, {
      clientX: 100,
      clientY: 100,
      buttons: 1,
      timeStamp: 10,
    });
    env.win.dispatch("pointerdown", down);
    assert.equal(pendingHarness.activate(down), true);
    env.win.dispatch(
      "pointermove",
      makePointerEvent("pointermove", env.target, {
        clientX: 160,
        clientY: 100,
        buttons: 0,
        timeStamp: 20,
      }),
    );
    assert.deepEqual(pendingHarness.calls, ["pending", "abort", "cancel"]);
    assert.equal(pendingHarness.isActive(), false);

    // 2. Active MouseSensor cancels immediately when button is no longer held.
    const activeHarness = createSensorHarness(MouseSensor, {
      activationConstraint: { distance: { y: 10 } },
    });
    const mDown = makeMouseEvent("mousedown", env.target, {
      clientX: 100,
      clientY: 100,
      buttons: 1,
      timeStamp: 30,
    });
    env.win.dispatch("mousedown", mDown);
    assert.equal(activeHarness.activate(mDown), true);
    env.win.dispatch(
      "mousemove",
      makeMouseEvent("mousemove", env.target, {
        clientX: 100,
        clientY: 120,
        buttons: 1,
        timeStamp: 35,
      }),
    );
    env.win.dispatch(
      "mousemove",
      makeMouseEvent("mousemove", env.target, {
        clientX: 100,
        clientY: 140,
        buttons: 1,
        timeStamp: 40,
      }),
    );
    assert.deepEqual(activeHarness.calls, ["pending", "start", "move"]);
    // Release happened outside window (no mouseup), then mouse re-enters with buttons=0.
    env.win.dispatch(
      "mousemove",
      makeMouseEvent("mousemove", env.target, {
        clientX: 100,
        clientY: 180,
        buttons: 0,
        timeStamp: 50,
      }),
    );
    assert.deepEqual(activeHarness.calls, [
      "pending",
      "start",
      "move",
      "cancel",
    ]);
    assert.equal(activeHarness.isActive(), false);
  } finally {
    teardownPointer?.();
    teardownMouse?.();
    env.restore();
  }
});

test("window blur, visibility hidden, ctrl+click, middle-click, and buttons=0 down cannot leave drag stuck", () => {
  const env = createFakeEnv();
  const teardownPointer = PointerSensor.setup();
  const teardownMouse = MouseSensor.setup();
  try {
    const pointerHarness = createSensorHarness(PointerSensor, {
      activationConstraint: { distance: 6 },
    });
    const mouseHarness = createSensorHarness(MouseSensor, {
      activationConstraint: { distance: 8 },
    });

    // Reject Ctrl+Click, middle-click, right-click, and buttons=0 presses.
    assert.equal(
      pointerHarness.activate(
        makePointerEvent("pointerdown", env.target, { ctrlKey: true }),
      ),
      false,
    );
    assert.equal(
      pointerHarness.activate(
        makePointerEvent("pointerdown", env.target, { buttons: 0 }),
      ),
      false,
    );
    assert.equal(
      mouseHarness.activate(
        makeMouseEvent("mousedown", env.target, { ctrlKey: true }),
      ),
      false,
    );
    assert.equal(
      mouseHarness.activate(
        makeMouseEvent("mousedown", env.target, { button: 1 }),
      ),
      false,
    );
    assert.equal(
      mouseHarness.activate(
        makeMouseEvent("mousedown", env.target, { button: 2 }),
      ),
      false,
    );
    assert.equal(
      mouseHarness.activate(
        makeMouseEvent("mousedown", env.target, { buttons: 0 }),
      ),
      false,
    );

    // Window blur cancels an active drag immediately.
    const down = makePointerEvent("pointerdown", env.target, {
      clientX: 10,
      clientY: 10,
      buttons: 1,
      timeStamp: 100,
    });
    env.win.dispatch("pointerdown", down);
    assert.equal(pointerHarness.activate(down), true);
    env.win.dispatch(
      "pointermove",
      makePointerEvent("pointermove", env.target, {
        clientX: 30,
        clientY: 10,
        buttons: 1,
        timeStamp: 110,
      }),
    );
    assert.deepEqual(pointerHarness.calls, ["pending", "start"]);
    env.win.dispatch("blur", { type: "blur" });
    assert.deepEqual(pointerHarness.calls, ["pending", "start", "cancel"]);

    // Document visibilitychange to hidden cancels an active drag.
    const mDown = makeMouseEvent("mousedown", env.target, {
      clientX: 10,
      clientY: 10,
      buttons: 1,
      timeStamp: 200,
    });
    env.win.dispatch("mousedown", mDown);
    assert.equal(mouseHarness.activate(mDown), true);
    env.win.dispatch(
      "mousemove",
      makeMouseEvent("mousemove", env.target, {
        clientX: 30,
        clientY: 10,
        buttons: 1,
        timeStamp: 210,
      }),
    );
    env.doc.visibilityState = "hidden";
    env.doc.dispatch("visibilitychange", { type: "visibilitychange" });
    assert.deepEqual(mouseHarness.calls, ["pending", "start", "cancel"]);
  } finally {
    teardownPointer?.();
    teardownMouse?.();
    env.restore();
  }
});

test("touch PointerSensor ignores non-matching pointerId and still drags normally", () => {
  const env = createFakeEnv();
  const teardown = PointerSensor.setup();
  try {
    const harness = createSensorHarness(PointerSensor, {
      activationConstraint: { distance: 6 },
    });
    const down = makePointerEvent("pointerdown", env.target, {
      pointerId: 7,
      pointerType: "touch",
      buttons: 0,
      clientX: 100,
      clientY: 100,
      timeStamp: 10,
    });
    env.win.dispatch("pointerdown", down);
    assert.equal(harness.activate(down), true);

    // Movement from a second finger (different pointerId) is ignored.
    env.win.dispatch(
      "pointermove",
      makePointerEvent("pointermove", env.target, {
        pointerId: 8,
        pointerType: "touch",
        isPrimary: false,
        buttons: 0,
        clientX: 200,
        clientY: 100,
        timeStamp: 15,
      }),
    );
    assert.deepEqual(harness.calls, ["pending"]);

    // Movement from the active touch pointer activates and moves.
    env.win.dispatch(
      "pointermove",
      makePointerEvent("pointermove", env.target, {
        pointerId: 7,
        pointerType: "touch",
        buttons: 0,
        clientX: 120,
        clientY: 100,
        timeStamp: 20,
      }),
    );
    env.win.dispatch(
      "pointermove",
      makePointerEvent("pointermove", env.target, {
        pointerId: 7,
        pointerType: "touch",
        buttons: 0,
        clientX: 140,
        clientY: 100,
        timeStamp: 25,
      }),
    );
    env.win.dispatch(
      "pointerup",
      makePointerEvent("pointerup", env.target, {
        pointerId: 7,
        pointerType: "touch",
        buttons: 0,
        clientX: 140,
        clientY: 100,
        timeStamp: 30,
      }),
    );
    assert.deepEqual(harness.calls, ["pending", "start", "move", "end"]);
    assert.deepEqual(harness.moves, [{ x: 140, y: 100 }]);
  } finally {
    teardown?.();
    env.restore();
  }
});

test("delay constraint cancels instead of starting when button was released via blur", async () => {
  const env = createFakeEnv();
  const teardown = PointerSensor.setup();
  try {
    const harness = createSensorHarness(PointerSensor, {
      activationConstraint: { delay: 15, tolerance: 5 },
    });
    const down = makePointerEvent("pointerdown", env.target, {
      buttons: 1,
      timeStamp: 10,
    });
    env.win.dispatch("pointerdown", down);
    assert.equal(harness.activate(down), true);
    env.win.dispatch("blur", { type: "blur" });
    await new Promise((resolve) => setTimeout(resolve, 30));
    assert.deepEqual(harness.calls, ["pending", "abort", "cancel"]);
  } finally {
    teardown?.();
    env.restore();
  }
});
