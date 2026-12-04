import {
  useLayoutEffect,
  useRef,
  useState,
  type PointerEvent as ReactPointerEvent,
  type ReactNode,
} from "react";

function conversationButton(target: EventTarget | null) {
  return target instanceof Element
    ? target.closest<HTMLButtonElement>(
        "button[data-session-id], button[data-draft-key]",
      )
    : null;
}

export function PressStableList({ children }: { children: ReactNode }) {
  const list = useRef<HTMLDivElement>(null);
  const lastMouseRelease = useRef<{
    pointerId: number;
    timeStamp: number;
    button: HTMLButtonElement | null;
  }>(undefined);
  const press = useRef<{ rows: ReactNode; pointerId: number } | undefined>(
    undefined,
  );
  const deferred = useRef(false);
  const latestRows = useRef<ReactNode>(children);
  const [, setReleaseTick] = useState(0);

  let rows: ReactNode;
  if (press.current) {
    deferred.current = true;
    rows = press.current.rows;
  } else {
    latestRows.current = children;
    rows = children;
  }

  useLayoutEffect(() => {
    const controller = new AbortController();
    const options = { capture: true, signal: controller.signal };
    let frame = 0;
    const clearPress = () => {
      if (!press.current) return;
      press.current = undefined;
      if (deferred.current) {
        deferred.current = false;
        setReleaseTick((tick) => tick + 1);
      }
    };
    const afterPointer = (event: PointerEvent) => {
      if (event.isPrimary && event.pointerType === "mouse") {
        const button = conversationButton(event.target);
        lastMouseRelease.current = {
          pointerId: event.pointerId,
          timeStamp: event.timeStamp,
          button:
            event.type === "pointerup" &&
            event.button === 0 &&
            !event.ctrlKey &&
            list.current?.contains(button)
              ? button
              : null,
        };
      }
      if (event.pointerId === press.current?.pointerId) {
        cancelAnimationFrame(frame);
        frame = requestAnimationFrame(clearPress);
      }
    };
    window.addEventListener("pointerup", afterPointer, options);
    window.addEventListener("pointercancel", afterPointer, options);
    window.addEventListener(
      "blur",
      () => {
        lastMouseRelease.current = undefined;
        clearPress();
      },
      { signal: controller.signal },
    );
    return () => {
      controller.abort();
      cancelAnimationFrame(frame);
    };
  }, []);

  function onPointerDownCapture(event: ReactPointerEvent<HTMLElement>) {
    if (event.button !== 0 || event.ctrlKey || !event.isPrimary) return;
    const button = conversationButton(event.target);
    if (!button) return;
    if (event.pointerType === "mouse") {
      const up = lastMouseRelease.current;
      lastMouseRelease.current = undefined;
      // macOS WebKit can dispatch mouseup before the older mousedown, without
      // a click. Native timestamps still pair the two ends of that gesture.
      if (
        up?.pointerId === event.pointerId &&
        event.timeStamp <= up.timeStamp
      ) {
        if (up.button === button) button.click();
        return;
      }
    }
    deferred.current = false;
    press.current = { rows: latestRows.current, pointerId: event.pointerId };
  }

  return (
    <div
      ref={list}
      onPointerDownCapture={onPointerDownCapture}
      onClickCapture={(event) => {
        // WebKit may already have delivered the click with the early release.
        const up = lastMouseRelease.current;
        if (up && up.button === conversationButton(event.target))
          up.button = null;
        if (press.current) {
          press.current = undefined;
          if (deferred.current) {
            deferred.current = false;
            setReleaseTick((tick) => tick + 1);
          }
        }
      }}
    >
      {rows}
    </div>
  );
}
