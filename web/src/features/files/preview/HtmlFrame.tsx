import {
  useEffect,
  useRef,
  useState,
  type ComponentProps,
  type Ref,
} from "react";
import { useEventCallback } from "@/hooks/useEventCallback";
import {
  mapStaticPreviewNavigation,
  parseStaticPreviewURL,
  type HtmlPreviewNavigation,
  type StaticPreviewAnchor,
} from "./htmlPreviewNavigation";

function assignRef<T>(ref: Ref<T> | undefined, value: T | null) {
  if (typeof ref === "function") ref(value);
  else if (ref) ref.current = value;
}

export function HtmlFrame({
  ref,
  src,
  onNavigate,
  navigationBasePath: _navigationBasePath,
  ...props
}: Pick<
  ComponentProps<"iframe">,
  "ref" | "className" | "style" | "loading"
> & {
  src: string;
  title: string;
  navigationBasePath?: string;
  onNavigate?: (target: HtmlPreviewNavigation) => void;
}) {
  const frame = useRef<HTMLIFrameElement | null>(null);
  const [rendered, setRendered] = useState({ src, gen: 0 });
  const syncedSrcRef = useRef<string | null>(null);
  const lastPropSrcRef = useRef(src);
  const anchorRef = useRef<StaticPreviewAnchor | null>(null);
  const cleanupsRef = useRef<Array<() => void>>([]);

  // Sync the underlying iframe when the parent selects a different document
  // (e.g. prev/next preview or link click), while skipping redundant reloads when
  // the src change was reported from inside the iframe itself (e.g. location.href).
  useEffect(() => {
    if (src === lastPropSrcRef.current) return;
    lastPropSrcRef.current = src;
    if (syncedSrcRef.current === src) {
      syncedSrcRef.current = null;
      return;
    }
    syncedSrcRef.current = null;
    anchorRef.current = null;
    setRendered((prev) => ({
      src,
      gen: prev.src === src ? prev.gen + 1 : prev.gen,
    }));
  }, [src]);

  const cleanupDocListeners = useEventCallback(() => {
    for (const fn of cleanupsRef.current) {
      try {
        fn();
      } catch {
        // Ignore cross-origin or already-unloaded iframe errors.
      }
    }
    cleanupsRef.current = [];
  });

  useEffect(() => () => cleanupDocListeners(), [cleanupDocListeners]);

  const attachDocumentHandlers = useEventCallback(
    (doc: Document, isRootFrame: boolean, visited: WeakSet<Document>) => {
      if (visited.has(doc)) return;
      visited.add(doc);

      const onClick = (event: MouseEvent) => {
        if (
          event.defaultPrevented ||
          event.button !== 0 ||
          event.metaKey ||
          event.ctrlKey ||
          event.shiftKey ||
          event.altKey
        ) {
          return;
        }
        const targetEl = event.target as Element | null;
        const link = targetEl?.closest?.("a[href]") as HTMLAnchorElement | null;
        if (!link || link.hasAttribute("download")) return;

        const rawHref = link.getAttribute("href")?.trim() ?? "";
        if (!rawHref || rawHref.startsWith("#")) return;

        const anchor = anchorRef.current;
        if (!anchor) return;

        const targetAttr = (link.getAttribute("target") ?? "")
          .trim()
          .toLowerCase();

        // In nested child iframes, only intercept _blank, _top, and _parent (when
        // directly under the root preview frame) so normal child navigation runs
        // natively while never escaping to the Lever app shell.
        if (!isRootFrame) {
          const parentIsRoot =
            doc.defaultView?.parent === frame.current?.contentWindow;
          const wantsOuter =
            targetAttr === "_top" || (targetAttr === "_parent" && parentIsRoot);
          const wantsBlank = targetAttr === "_blank";
          if (!wantsOuter && !wantsBlank) return;

          const mapped = mapStaticPreviewNavigation(
            anchor,
            link.href,
            location.origin,
          );
          if (!mapped) {
            if (wantsOuter) {
              // Prevent a nested iframe's _top link from navigating the Lever shell.
              event.preventDefault();
              if (frame.current?.contentWindow) {
                frame.current.contentWindow.location.href = link.href;
              }
            }
            return;
          }
          event.preventDefault();
          if (onNavigate) {
            onNavigate(wantsBlank ? { ...mapped, newTab: true } : mapped);
          } else if (wantsOuter && frame.current?.contentWindow) {
            frame.current.contentWindow.location.href = link.href;
          }
          return;
        }

        // In the root preview frame:
        // - Named targets (e.g. target="previewFrame") navigate child iframes natively.
        if (
          targetAttr &&
          targetAttr !== "_self" &&
          targetAttr !== "_parent" &&
          targetAttr !== "_top" &&
          targetAttr !== "_blank"
        ) {
          return;
        }

        const mapped = mapStaticPreviewNavigation(
          anchor,
          link.href,
          location.origin,
        );
        if (!mapped) {
          // Keep _top / _parent links from replacing Lever's outer application frame.
          if (targetAttr === "_top" || targetAttr === "_parent") {
            event.preventDefault();
            if (frame.current?.contentWindow) {
              frame.current.contentWindow.location.href = link.href;
            }
          }
          return;
        }

        if (!onNavigate) {
          if (targetAttr === "_top" || targetAttr === "_parent") {
            event.preventDefault();
            if (frame.current?.contentWindow) {
              frame.current.contentWindow.location.href = link.href;
            }
          }
          return;
        }

        event.preventDefault();
        onNavigate(
          targetAttr === "_blank" ? { ...mapped, newTab: true } : mapped,
        );
      };

      doc.addEventListener("click", onClick);
      cleanupsRef.current.push(() => doc.removeEventListener("click", onClick));

      const attachChildFrame = (child: HTMLIFrameElement) => {
        const onChildLoad = () => {
          try {
            const childDoc = child.contentDocument;
            if (childDoc) {
              attachDocumentHandlers(childDoc, false, visited);
            }
          } catch {
            // Cross-origin child iframe — leave completely untouched.
          }
        };
        child.addEventListener("load", onChildLoad);
        cleanupsRef.current.push(() =>
          child.removeEventListener("load", onChildLoad),
        );
        try {
          if (child.contentDocument?.readyState === "complete") {
            attachDocumentHandlers(child.contentDocument, false, visited);
          }
        } catch {
          // Cross-origin child iframe.
        }
      };

      for (const child of Array.from(doc.getElementsByTagName("iframe"))) {
        attachChildFrame(child);
      }

      if (typeof MutationObserver === "function" && doc.documentElement) {
        const observer = new MutationObserver((mutations) => {
          for (const mut of mutations) {
            for (const node of Array.from(mut.addedNodes)) {
              if (node.nodeType !== 1) continue;
              const el = node as Element;
              if (el.tagName === "IFRAME") {
                attachChildFrame(el as HTMLIFrameElement);
              } else {
                for (const nested of Array.from(
                  el.getElementsByTagName("iframe"),
                )) {
                  attachChildFrame(nested);
                }
              }
            }
          }
        });
        observer.observe(doc.documentElement, {
          childList: true,
          subtree: true,
        });
        cleanupsRef.current.push(() => observer.disconnect());
      }
    },
  );

  const syncFrameLocation = useEventCallback(() => {
    const win = frame.current?.contentWindow;
    if (!win) return;
    let currentHref: string;
    try {
      currentHref = win.location.href;
    } catch {
      return;
    }
    const parsed = parseStaticPreviewURL(currentHref, location.origin);
    if (!parsed) return;

    if (
      !anchorRef.current ||
      anchorRef.current.staticPrefix !== parsed.prefix
    ) {
      anchorRef.current = {
        logicalSrc: src,
        staticPrefix: parsed.prefix,
        initialRel: parsed.relativePath,
      };
      return;
    }

    if (!onNavigate) return;
    const mapped = mapStaticPreviewNavigation(
      anchorRef.current,
      currentHref,
      location.origin,
    );
    if (!mapped || mapped.src === src) return;

    syncedSrcRef.current = mapped.src;
    onNavigate(mapped);
  });

  const handleLoad = useEventCallback(() => {
    cleanupDocListeners();
    syncFrameLocation();

    const win = frame.current?.contentWindow;
    const doc = frame.current?.contentDocument;
    if (win) {
      const onHashChange = () => syncFrameLocation();
      win.addEventListener("hashchange", onHashChange);
      cleanupsRef.current.push(() =>
        win.removeEventListener("hashchange", onHashChange),
      );
    }
    if (doc) {
      attachDocumentHandlers(doc, true, new WeakSet());
    }
  });

  return (
    <iframe
      {...props}
      key={rendered.gen}
      ref={(node) => {
        frame.current = node;
        assignRef(ref, node);
      }}
      src={rendered.src}
      onLoad={handleLoad}
      referrerPolicy="no-referrer"
    />
  );
}
