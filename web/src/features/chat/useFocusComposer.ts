import { useEffect, useRef, type RefObject } from "react";

export function useFocusComposer(
  panel: RefObject<HTMLElement | null>,
  focus: boolean | number,
  onFocused?: (key?: number) => void,
) {
  const handledKey = useRef<number>(0);

  useEffect(() => {
    if (!focus) return;
    const key = typeof focus === "number" ? focus : undefined;
    if (key !== undefined && handledKey.current === key) return;
    let timer = 0;
    // Focus after the first paint of the switched panel so focusing the
    // contenteditable ProseMirror editor never forces a synchronous WebKit
    // layout pass ahead of Frame 1 paint.
    const frame = requestAnimationFrame(() => {
      timer = window.setTimeout(() => {
        const active = document.activeElement;
        if (
          active instanceof HTMLElement &&
          active.closest('.conversation-find-bar, [role="dialog"]')
        ) {
          if (key !== undefined) handledKey.current = key;
          onFocused?.(key);
          return;
        }
        const composer =
          panel.current?.querySelector<HTMLElement>(".prompt-editor");
        if (composer) {
          if (key !== undefined) handledKey.current = key;
          if (document.activeElement !== composer) {
            composer.focus({ preventScroll: true });
          }
          onFocused?.(key);
        }
      }, 0);
    });
    return () => {
      cancelAnimationFrame(frame);
      clearTimeout(timer);
    };
  }, [panel, focus, onFocused]);
}
