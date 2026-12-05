import { useEffect, useRef, type RefObject } from "react";
import type { UseInfiniteQueryResult } from "@tanstack/react-query";
import { toast } from "sonner";
import {
  type ScrollAlign,
  useMessageScroller,
} from "@/components/ui/message-scroller";
import {
  flashClipHighlight,
  type ClipHighlight,
} from "./conversationFindDom";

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
  clipReveal?: {
    highlight?: ClipHighlight;
    missingMessage?: string;
  },
) {
  const scroller = useMessageScroller();
  const handledKey = useRef<number | undefined>(undefined);
  const { data, isFetching, hasNextPage, hasPreviousPage } = view;
  const { anchor, target, setAnchor } = history ?? {};
  const highlight = clipReveal?.highlight;
  const missingMessage = clipReveal?.missingMessage;

  useEffect(() => {
    if (!visible || !data || !scroller.current) return;
    if (requestKey !== undefined && handledKey.current === requestKey) return;
    let frame = 0;
    let highlightFrame = 0;
    let timer = 0;
    let observer: MutationObserver | undefined;
    const run = () => {
      const complete = () => {
        if (requestKey !== undefined) handledKey.current = requestKey;
        onRevealed?.(requestKey);
      };
      const applyHighlight = (entry: HTMLElement) => {
        if (!highlight) return;
        cancelAnimationFrame(highlightFrame);
        highlightFrame = requestAnimationFrame(() => {
          if (entry.isConnected) flashClipHighlight(entry, highlight);
        });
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
          applyHighlight(entry);
          complete();
          return true;
        };
        if (finish()) return;
        observer = new MutationObserver(() => {
          if (finish()) observer?.disconnect();
        });
        observer.observe(element, { childList: true, subtree: true });
      } else if (
        element &&
        messageId &&
        highlight
      ) {
        const nested = element.querySelector<HTMLElement>(
          `[data-clip-run="${CSS.escape(messageId)}"]`,
        );
        if (nested) {
          nested.scrollIntoView({ block: "center", behavior: "auto" });
          applyHighlight(nested);
          complete();
          return;
        }
        if (!isFetching) {
          if (
            target &&
            setAnchor &&
            anchor !== target &&
            (hasNextPage || hasPreviousPage)
          ) {
            setAnchor(target);
          } else {
            if (missingMessage) toast.info(missingMessage);
            complete();
          }
        }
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
      cancelAnimationFrame(highlightFrame);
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
    highlight,
    missingMessage,
  ]);
}
