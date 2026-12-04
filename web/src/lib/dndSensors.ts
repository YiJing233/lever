import type {
  Activators,
  DistanceMeasurement,
  MouseSensorOptions,
  PointerActivationConstraint,
  PointerSensorOptions,
  SensorInstance,
  SensorProps,
} from "@dnd-kit/core";
import type {
  MouseEvent as ReactMouseEvent,
  PointerEvent as ReactPointerEvent,
} from "react";

type Coordinates = { x: number; y: number };

const PRIMARY_BUTTON_MASK = 1;
const CLICK_SUPPRESSION_MS = 50;

type StreamKind = "pointer" | "mouse";
type GuardedSensorOptions = PointerSensorOptions | MouseSensorOptions;

type DistanceConstraint = {
  distance: DistanceMeasurement;
  tolerance?: DistanceMeasurement;
};

type DelayConstraint = {
  delay: number;
  tolerance: DistanceMeasurement;
};

type TrackerState = {
  refCount: number;
  controller: AbortController;
  pressedPointers: Set<number>;
  orphanPointerReleases: Map<number, number>;
  mousePressed: boolean;
  orphanMouseRelease: number | undefined;
};

const trackers = new WeakMap<
  Window,
  Record<StreamKind, TrackerState | undefined>
>();
const staleDownEvents = new WeakSet<Event>();

function hasPrimaryButton(event: MouseEvent): boolean {
  return (event.buttons & PRIMARY_BUTTON_MASK) === PRIMARY_BUTTON_MASK;
}

function requiresHeldButton(event: MouseEvent | PointerEvent): boolean {
  return !("pointerType" in event) || event.pointerType !== "touch";
}

function getOwnerDocument(target: EventTarget | null): Document | null {
  if (!target) return typeof document !== "undefined" ? document : null;
  if ("ownerDocument" in target && target.ownerDocument) {
    return target.ownerDocument as Document;
  }
  if ("defaultView" in target) {
    return target as Document;
  }
  return typeof document !== "undefined" ? document : null;
}

function getOwnerWindow(target: EventTarget | null): Window | null {
  const doc = getOwnerDocument(target);
  if (doc?.defaultView) return doc.defaultView;
  if (target && "window" in target && (target as Window).window === target) {
    return target as Window;
  }
  return typeof window !== "undefined" ? window : null;
}

function getCoordinates(event: MouseEvent): Coordinates {
  return { x: event.clientX, y: event.clientY };
}

function isDistanceConstraint(
  constraint: PointerActivationConstraint,
): constraint is DistanceConstraint {
  return "distance" in constraint;
}

function isDelayConstraint(
  constraint: PointerActivationConstraint,
): constraint is DelayConstraint {
  return "delay" in constraint;
}

function hasExceededDistance(
  delta: Coordinates,
  measurement: DistanceMeasurement,
): boolean {
  const dx = Math.abs(delta.x);
  const dy = Math.abs(delta.y);
  if (typeof measurement === "number") {
    return Math.hypot(dx, dy) > measurement;
  }
  if ("x" in measurement && "y" in measurement) {
    return dx > measurement.x && dy > measurement.y;
  }
  if ("x" in measurement) {
    return dx > measurement.x;
  }
  if ("y" in measurement) {
    return dy > measurement.y;
  }
  return false;
}

function acquireTracker(win: Window, kind: StreamKind): () => void {
  let byKind = trackers.get(win);
  if (!byKind) {
    byKind = { pointer: undefined, mouse: undefined };
    trackers.set(win, byKind);
  }
  const existing = byKind[kind];
  if (existing) {
    existing.refCount += 1;
    return () => releaseTracker(win, kind);
  }

  const controller = new AbortController();
  const state: TrackerState = {
    refCount: 1,
    controller,
    pressedPointers: new Set(),
    orphanPointerReleases: new Map(),
    mousePressed: false,
    orphanMouseRelease: undefined,
  };
  byKind[kind] = state;

  const captureOptions = {
    capture: true,
    passive: true,
    signal: controller.signal,
  } as const;

  if (kind === "pointer") {
    win.addEventListener(
      "pointerdown",
      (event: PointerEvent) => {
        if (!event.isPrimary || event.button !== 0 || event.ctrlKey) return;
        const needsHeld = requiresHeldButton(event);
        if (needsHeld) {
          const orphan = state.orphanPointerReleases.get(event.pointerId);
          if (orphan !== undefined) {
            state.orphanPointerReleases.delete(event.pointerId);
            if (event.timeStamp <= orphan) {
              // macOS WKWebView can deliver pointerup before the older
              // pointerdown for a finished click; reject the stale press.
              staleDownEvents.add(event);
              return;
            }
          }
          if (!hasPrimaryButton(event)) {
            staleDownEvents.add(event);
            return;
          }
        }
        state.pressedPointers.add(event.pointerId);
      },
      captureOptions,
    );
    win.addEventListener(
      "pointerup",
      (event: PointerEvent) => {
        if (!event.isPrimary) return;
        if (state.pressedPointers.delete(event.pointerId)) return;
        if (requiresHeldButton(event) && event.button === 0 && !event.ctrlKey) {
          const prev = state.orphanPointerReleases.get(event.pointerId);
          state.orphanPointerReleases.set(
            event.pointerId,
            prev === undefined
              ? event.timeStamp
              : Math.max(prev, event.timeStamp),
          );
        }
      },
      captureOptions,
    );
    win.addEventListener(
      "pointercancel",
      (event: PointerEvent) => {
        if (!event.isPrimary) return;
        state.pressedPointers.delete(event.pointerId);
      },
      captureOptions,
    );
    win.addEventListener(
      "pointermove",
      (event: PointerEvent) => {
        if (
          event.isPrimary &&
          requiresHeldButton(event) &&
          !hasPrimaryButton(event)
        ) {
          state.pressedPointers.delete(event.pointerId);
        }
      },
      captureOptions,
    );
    win.addEventListener(
      "blur",
      () => {
        state.pressedPointers.clear();
      },
      { signal: controller.signal },
    );
  } else {
    win.addEventListener(
      "mousedown",
      (event: MouseEvent) => {
        if (event.button !== 0 || event.ctrlKey) return;
        const orphan = state.orphanMouseRelease;
        if (orphan !== undefined) {
          state.orphanMouseRelease = undefined;
          if (event.timeStamp <= orphan) {
            staleDownEvents.add(event);
            return;
          }
        }
        if (!hasPrimaryButton(event)) {
          staleDownEvents.add(event);
          return;
        }
        state.mousePressed = true;
      },
      captureOptions,
    );
    win.addEventListener(
      "mouseup",
      (event: MouseEvent) => {
        if (event.button !== 0) return;
        if (state.mousePressed) {
          state.mousePressed = false;
          return;
        }
        if (!event.ctrlKey) {
          state.orphanMouseRelease =
            state.orphanMouseRelease === undefined
              ? event.timeStamp
              : Math.max(state.orphanMouseRelease, event.timeStamp);
        }
      },
      captureOptions,
    );
    win.addEventListener(
      "mousemove",
      (event: MouseEvent) => {
        if (!hasPrimaryButton(event)) {
          state.mousePressed = false;
        }
      },
      captureOptions,
    );
    win.addEventListener(
      "blur",
      () => {
        state.mousePressed = false;
      },
      { signal: controller.signal },
    );
  }

  return () => releaseTracker(win, kind);
}

function releaseTracker(win: Window, kind: StreamKind) {
  const byKind = trackers.get(win);
  const state = byKind?.[kind];
  if (!state) return;
  state.refCount -= 1;
  if (state.refCount > 0) return;
  state.controller.abort();
  byKind[kind] = undefined;
}

function isTrackerStillPressed(
  win: Window | null,
  kind: StreamKind,
  pointerId: number | null,
): boolean {
  if (!win) return true;
  const state = trackers.get(win)?.[kind];
  if (!state) return true;
  if (kind === "pointer") {
    return pointerId !== null ? state.pressedPointers.has(pointerId) : true;
  }
  return state.mousePressed;
}

export function canActivatePrimaryPress(
  event: MouseEvent | PointerEvent,
): boolean {
  if (staleDownEvents.has(event)) return false;
  if ("isPrimary" in event && !event.isPrimary) return false;
  if (event.button !== 0 || event.ctrlKey) return false;
  if (requiresHeldButton(event) && !hasPrimaryButton(event)) return false;
  return true;
}

function preventDefault(event: Event) {
  event.preventDefault();
}

function stopPropagation(event: Event) {
  event.stopPropagation();
}

class GuardedAbstractPointerSensor implements SensorInstance {
  autoScrollEnabled = true;

  private readonly props: SensorProps<GuardedSensorOptions>;
  private readonly kind: StreamKind;
  private readonly pointerId: number | null;
  private readonly enforceHeldButton: boolean;
  private readonly doc: Document | null;
  private readonly win: Window | null;
  private readonly initialCoordinates: Coordinates;
  private readonly sensorAbort = new AbortController();
  private clickAbort: AbortController | null = null;
  private timeoutId: ReturnType<typeof setTimeout> | null = null;
  private activated = false;
  private finished = false;

  constructor(props: SensorProps<GuardedSensorOptions>, kind: StreamKind) {
    this.props = props;
    this.kind = kind;
    const activatorEvent = props.event as MouseEvent | PointerEvent;
    this.pointerId =
      kind === "pointer" && "pointerId" in activatorEvent
        ? activatorEvent.pointerId
        : null;
    this.enforceHeldButton = requiresHeldButton(activatorEvent);
    this.doc = getOwnerDocument(activatorEvent.target);
    this.win = getOwnerWindow(activatorEvent.target);
    this.initialCoordinates = getCoordinates(activatorEvent);
    this.attach();
  }

  private attach() {
    const { signal } = this.sensorAbort;
    const { win, doc } = this;
    const moveEvent = this.kind === "pointer" ? "pointermove" : "mousemove";
    const endEvent = this.kind === "pointer" ? "pointerup" : "mouseup";

    if (win) {
      win.addEventListener(moveEvent, this.handleMove as EventListener, {
        capture: true,
        passive: false,
        signal,
      });
      win.addEventListener(endEvent, this.handleEnd as EventListener, {
        capture: true,
        signal,
      });
      if (this.kind === "pointer") {
        win.addEventListener(
          "pointercancel",
          this.handlePointerCancel as EventListener,
          { capture: true, signal },
        );
      }
      win.addEventListener("blur", this.handleWindowAbort, { signal });
      win.addEventListener("resize", this.handleWindowAbort, { signal });
      win.addEventListener("dragstart", preventDefault, { signal });
      win.addEventListener("contextmenu", this.handleContextMenu, {
        capture: true,
        signal,
      });
    }

    if (doc) {
      doc.addEventListener("visibilitychange", this.handleVisibilityChange, {
        signal,
      });
      doc.addEventListener("keydown", this.handleKeydown, { signal });
    }

    const { activationConstraint, bypassActivationConstraint } =
      this.props.options;
    if (activationConstraint) {
      if (
        bypassActivationConstraint?.({
          event: this.props.event,
          activeNode: this.props.activeNode,
          options: this.props.options,
        })
      ) {
        this.handleStart();
        return;
      }

      if (isDelayConstraint(activationConstraint)) {
        this.timeoutId = setTimeout(
          this.handleDelayElapsed,
          activationConstraint.delay,
        );
        this.handlePending(activationConstraint);
        return;
      }

      if (isDistanceConstraint(activationConstraint)) {
        this.handlePending(activationConstraint);
        return;
      }
    }

    this.handleStart();
  }

  private detach(suppressFollowingClick: boolean) {
    this.sensorAbort.abort();
    if (this.timeoutId !== null) {
      clearTimeout(this.timeoutId);
      this.timeoutId = null;
    }
    const clickAbort = this.clickAbort;
    this.clickAbort = null;
    if (clickAbort) {
      if (suppressFollowingClick) {
        setTimeout(() => clickAbort.abort(), CLICK_SUPPRESSION_MS);
      } else {
        clickAbort.abort();
      }
    }
  }

  private handlePending(
    constraint: PointerActivationConstraint,
    offset?: Coordinates,
  ) {
    this.props.onPending(
      this.props.active,
      constraint,
      this.initialCoordinates,
      offset,
    );
  }

  private handleDelayElapsed = () => {
    this.timeoutId = null;
    if (this.finished) return;
    if (
      this.enforceHeldButton &&
      !isTrackerStillPressed(this.win, this.kind, this.pointerId)
    ) {
      this.handleCancel(false);
      return;
    }
    this.handleStart();
  };

  private handleStart() {
    if (this.finished || this.activated) return;
    this.activated = true;
    if (this.doc) {
      const clickAbort = new AbortController();
      this.clickAbort = clickAbort;
      this.doc.addEventListener("click", stopPropagation, {
        capture: true,
        signal: clickAbort.signal,
      });
      this.removeTextSelection();
      this.doc.addEventListener("selectionchange", this.removeTextSelection, {
        signal: this.sensorAbort.signal,
      });
    }
    this.props.onStart(this.initialCoordinates);
  }

  private matchesEvent(event: MouseEvent | PointerEvent): boolean {
    if (this.kind === "pointer" && "pointerId" in event) {
      return event.pointerId === this.pointerId;
    }
    return true;
  }

  private handleMove = (event: MouseEvent | PointerEvent) => {
    if (this.finished || !this.matchesEvent(event)) return;

    // Never enter or remain in drag state once the primary button is released.
    if (this.enforceHeldButton && !hasPrimaryButton(event)) {
      this.handleCancel(false);
      return;
    }

    const coordinates = getCoordinates(event);
    const delta: Coordinates = {
      x: this.initialCoordinates.x - coordinates.x,
      y: this.initialCoordinates.y - coordinates.y,
    };
    const { activationConstraint } = this.props.options;

    if (!this.activated && activationConstraint) {
      if (isDistanceConstraint(activationConstraint)) {
        if (
          activationConstraint.tolerance != null &&
          hasExceededDistance(delta, activationConstraint.tolerance)
        ) {
          this.handleCancel(false);
          return;
        }
        if (hasExceededDistance(delta, activationConstraint.distance)) {
          this.handleStart();
          return;
        }
      }

      if (isDelayConstraint(activationConstraint)) {
        if (hasExceededDistance(delta, activationConstraint.tolerance)) {
          this.handleCancel(false);
          return;
        }
      }

      this.handlePending(activationConstraint, delta);
      return;
    }

    if (event.cancelable) {
      event.preventDefault();
    }
    this.props.onMove(coordinates);
  };

  private handleEnd = (event: MouseEvent | PointerEvent) => {
    if (this.finished || !this.matchesEvent(event)) return;
    if (
      this.kind === "mouse" &&
      event.button !== 0 &&
      hasPrimaryButton(event)
    ) {
      return;
    }
    this.finished = true;
    this.detach(this.activated);
    if (!this.activated) {
      this.props.onAbort(this.props.active);
    }
    this.props.onEnd();
  };

  private handlePointerCancel = (event: PointerEvent) => {
    if (!this.matchesEvent(event)) return;
    this.handleCancel(false);
  };

  private handleWindowAbort = () => {
    this.handleCancel(false);
  };

  private handleVisibilityChange = () => {
    if (this.doc?.visibilityState === "hidden") {
      this.handleCancel(false);
    }
  };

  private handleContextMenu = (event: Event) => {
    if (this.activated) {
      event.preventDefault();
    }
    this.handleCancel(false);
  };

  private handleKeydown = (event: KeyboardEvent) => {
    if (event.code === "Escape") {
      this.handleCancel(this.activated);
    }
  };

  private handleCancel(suppressFollowingClick: boolean) {
    if (this.finished) return;
    this.finished = true;
    this.detach(suppressFollowingClick);
    if (!this.activated) {
      this.props.onAbort(this.props.active);
    }
    this.props.onCancel();
  }

  private removeTextSelection = () => {
    this.doc?.getSelection()?.removeAllRanges();
  };
}

export class PointerSensor extends GuardedAbstractPointerSensor {
  static activators: Activators<PointerSensorOptions> = [
    {
      eventName: "onPointerDown",
      handler: (
        { nativeEvent: event }: ReactPointerEvent,
        { onActivation }: PointerSensorOptions,
      ) => {
        if (!canActivatePrimaryPress(event)) {
          return false;
        }
        onActivation?.({ event });
        return true;
      },
    },
  ];

  static setup(): (() => void) | undefined {
    if (typeof window === "undefined") return undefined;
    return acquireTracker(window, "pointer");
  }

  constructor(props: SensorProps<PointerSensorOptions>) {
    super(props, "pointer");
  }
}

export class MouseSensor extends GuardedAbstractPointerSensor {
  static activators: Activators<MouseSensorOptions> = [
    {
      eventName: "onMouseDown",
      handler: (
        { nativeEvent: event }: ReactMouseEvent,
        { onActivation }: MouseSensorOptions,
      ) => {
        if (!canActivatePrimaryPress(event)) {
          return false;
        }
        onActivation?.({ event });
        return true;
      },
    },
  ];

  static setup(): (() => void) | undefined {
    if (typeof window === "undefined") return undefined;
    return acquireTracker(window, "mouse");
  }

  constructor(props: SensorProps<MouseSensorOptions>) {
    super(props, "mouse");
  }
}
