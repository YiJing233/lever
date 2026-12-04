import { useEffect, useRef, type RefObject } from "react";
import type { UseInfiniteQueryResult } from "@tanstack/react-query";
import {
  type ScrollAlign,
  useMessageScroller,
} from "@/components/ui/message-scroller";

export function useRevealEntry(
  panel: RefObject<HTMLElement | null>,
  messageId: string | undefined,
  visible: boolean,
  view: UseInfiniteQueryResult,
  onRevealed?: (requestKey?: number) => void,
  focusEntry: boolean | "expand" = true,
  requestKey?: number,
  align: ScrollAlign = "center",
  history?: {
    anchor?: string;
    target?: string;
    setAnchor: (id: string) => void;
  },
) {
  const scroller = useMessageScroller();
  const handledKey = useRef<number | undefined>(undefined);
  const { data, isFetching, hasNextPage, hasPreviousPage } = view;
  const { anchor, target, setAnchor } = history ?? {};

  useEffect(() => {
    if (!visible || !data || !scroller.current) return;
    if (requestKey !== undefined && handledKey.current === requestKey) return;
    let frame = 0;
    let timer = 0;
    let observer: MutationObserver | undefined;
    const run = () => {
      const complete = () => {
        if (requestKey !== undefined) handledKey.current = requestKey;
        onRevealed?.(requestKey);
      };
      const element = panel.current;
      if (
        element &&
        messageId &&
        scroller.current?.scrollToMessage(messageId, align)
      ) {
        const selector = `[data-message-id="${CSS.escape(messageId)}"]`;
        const finish = () => {
          const entry = element.querySelector<HTMLElement>(selector);
          if (!entry) return false;
          if (focusEntry) {
            (
              entry.querySelector<HTMLElement>(
                focusEntry === "expand"
                  ? ".topic-expand"
                  : ".topic-open, .topic-reply-button",
              ) ?? entry
            ).focus({ preventScroll: true });
          }
          complete();
          return true;
        };
        if (finish()) return;
        observer = new MutationObserver(() => {
          if (finish()) observer?.disconnect();
        });
        observer.observe(element, { childList: true, subtree: true });
      } else if (!isFetching) {
        if (
          target &&
          setAnchor &&
          anchor !== target &&
          (hasNextPage || hasPreviousPage)
        )
          setAnchor(target);
        else complete();
      }
    };
    // Background companion reveals (focusEntry === false) defer past Frame 1
    // paint so scrolling the companion Chat never delays painting the Topic.
    if (focusEntry === false) {
      frame = requestAnimationFrame(() => {
        timer = window.setTimeout(run, 0);
      });
    } else {
      run();
    }
    return () => {
      cancelAnimationFrame(frame);
      clearTimeout(timer);
      observer?.disconnect();
    };
  }, [
    data,
    focusEntry,
    hasNextPage,
    hasPreviousPage,
    isFetching,
    onRevealed,
    panel,
    requestKey,
    align,
    scroller,
    messageId,
    anchor,
    target,
    setAnchor,
    visible,
  ]);
}
