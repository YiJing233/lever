import {
  createContext,
  useCallback,
  useContext,
  useId,
  useLayoutEffect,
  useMemo,
  useRef,
  useState,
  type ReactNode,
} from "react";
import type { HtmlPreview } from "./chatFileLinks";
import { HtmlPreviewPanel } from "./HtmlPreview";

const InlinePreviewContext = createContext<{
  id: string;
  src?: string;
  toggle: (preview: HtmlPreview, trigger: HTMLElement) => void;
} | null>(null);

export function useInlineHtmlPreview() {
  return useContext(InlinePreviewContext);
}

export function InlineHtmlPreview({
  children,
  after,
  defaultPreview,
  replaceChildren = false,
}: {
  children: ReactNode;
  after?: ReactNode;
  defaultPreview?: HtmlPreview;
  replaceChildren?: boolean;
}) {
  const id = useId();
  const [selection, setSelection] = useState<HtmlPreview | null>();
  const active = selection === undefined ? defaultPreview : selection;
  const src = active?.src;
  const lastTrigger = useRef<HTMLElement | null>(null);
  const panel = useRef<HTMLDivElement>(null);
  const shouldReveal = useRef(false);
  const shouldFocusPanel = useRef(false);
  const shouldFocusTrigger = useRef(false);
  const toggle = useCallback(
    (preview: HtmlPreview, trigger: HTMLElement) => {
      lastTrigger.current = trigger;
      const opening = preview.src !== src;
      shouldReveal.current = opening;
      shouldFocusPanel.current = opening && replaceChildren;
      shouldFocusTrigger.current = false;
      setSelection(opening ? preview : null);
    },
    [replaceChildren, src],
  );
  useLayoutEffect(() => {
    if (src) {
      if (shouldReveal.current) {
        shouldReveal.current = false;
        panel.current?.scrollIntoView({ block: "nearest" });
      }
      if (shouldFocusPanel.current) {
        shouldFocusPanel.current = false;
        panel.current?.focus({ preventScroll: true });
      }
      return;
    }
    if (!shouldFocusTrigger.current) return;
    shouldFocusTrigger.current = false;
    const escapedId = id.replace(/["\\]/g, "\\$&");
    const trigger = lastTrigger.current?.isConnected
      ? lastTrigger.current
      : document.querySelector<HTMLElement>(
          `[data-html-preview-trigger="${escapedId}"], [aria-controls="${escapedId}"]`,
        );
    trigger?.focus({ preventScroll: true });
  }, [id, src]);
  const value = useMemo(() => ({ id, src, toggle }), [id, src, toggle]);
  const hideChildren = replaceChildren && Boolean(active);
  return (
    <>
      <InlinePreviewContext.Provider value={value}>
        {!hideChildren && children}
        {active && (
          <div
            ref={panel}
            id={id}
            tabIndex={replaceChildren ? -1 : undefined}
            className="chat-inline-html-preview my-2 h-[min(26rem,55dvh)] w-full min-w-0 overflow-hidden rounded-md border bg-background font-normal not-italic text-foreground outline-none"
          >
            <HtmlPreviewPanel
              preview={active}
              onCollapse={() => {
                shouldFocusTrigger.current = true;
                setSelection(null);
              }}
            />
          </div>
        )}
      </InlinePreviewContext.Provider>
      {after}
    </>
  );
}
