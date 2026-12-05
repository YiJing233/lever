import { useEffect, useRef, type ComponentProps, type Ref } from "react";
import { useEventCallback } from "@/hooks/useEventCallback";
import {
  resolveHtmlPreviewNavigation,
  type HtmlPreviewNavigation,
} from "./htmlPreviewNavigation";

function assignRef<T>(ref: Ref<T> | undefined, value: T | null) {
  if (typeof ref === "function") ref(value);
  else if (ref) ref.current = value;
}

export function HtmlFrame({
  ref,
  onNavigate,
  navigationBasePath,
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
  const enabled = Boolean(onNavigate);
  const handleNavigate = useEventCallback((href: string) => {
    if (!onNavigate) return;
    const target = resolveHtmlPreviewNavigation(
      props.src,
      href,
      location.origin,
      navigationBasePath,
    );
    if (target) onNavigate(target);
  });

  useEffect(() => {
    if (!enabled) return;
    const onMessage = (event: MessageEvent) => {
      if (
        event.origin !== "null" ||
        event.source !== frame.current?.contentWindow
      ) {
        return;
      }
      const data = event.data as { type?: unknown; href?: unknown } | null;
      if (
        data?.type === "lever:html-preview-navigate" &&
        typeof data.href === "string"
      ) {
        handleNavigate(data.href);
      }
    };
    window.addEventListener("message", onMessage);
    return () => window.removeEventListener("message", onMessage);
  }, [enabled, handleNavigate]);

  return (
    <iframe
      {...props}
      ref={(node) => {
        frame.current = node;
        assignRef(ref, node);
      }}
      sandbox="allow-scripts"
      referrerPolicy="no-referrer"
    />
  );
}
