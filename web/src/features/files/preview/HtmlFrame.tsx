import { useEffect, useRef, type ComponentProps, type Ref } from "react";
import { useTranslation } from "react-i18next";
import { useEventCallback } from "@/hooks/useEventCallback";
import {
  resolveHtmlPreviewFrameTarget,
  resolveHtmlPreviewNavigation,
  type HtmlPreviewNavigation,
} from "./htmlPreviewNavigation";

const MAX_FRAME_DEPTH = 4;
const MAX_INFLIGHT_FRAMES = 16;
const MAX_FRAME_CACHE_ENTRIES = 16;
const MAX_FRAME_CACHE_BYTES = 8 * 1024 * 1024;
const MAX_FRAME_RESPONSE_BYTES = 20 * 1024 * 1024;

const HASH_SCROLL_SCRIPT =
  '<script>(function(){window.addEventListener("message",function(e){if(e.source!==window.parent||!e.data||e.data.type!=="lever:html-preview-hash"||typeof e.data.hash!=="string")return;var r=e.data.hash.slice(1),id=r;try{id=decodeURIComponent(r);}catch(_){}var el=document.getElementById(id)||document.getElementsByName(id)[0];if(el&&el.scrollIntoView)el.scrollIntoView();});})();</script>';

function assignRef<T>(ref: Ref<T> | undefined, value: T | null) {
  if (typeof ref === "function") ref(value);
  else if (ref) ref.current = value;
}

function escapeHtml(value: string): string {
  return value
    .replaceAll("&", "&amp;")
    .replaceAll("<", "&lt;")
    .replaceAll(">", "&gt;")
    .replaceAll('"', "&quot;")
    .replaceAll("'", "&#39;");
}

function unavailableFrameHtml(message: string): string {
  return `<!doctype html><meta charset="utf-8"><style>:root{color-scheme:light dark}body{margin:0;padding:24px;font:13px/1.5 -apple-system,BlinkMacSystemFont,sans-serif;color:#737373;background:transparent}@media(prefers-color-scheme:dark){body{color:#909096}}</style><p role="alert">${escapeHtml(message)}</p>`;
}

function lastTagIndex(html: string, pattern: RegExp): number {
  let index = -1;
  for (const match of html.matchAll(pattern)) {
    index = match.index;
  }
  return index;
}

function withHashListener(html: string, hash: string): string {
  if (hash.length <= 1) return html;
  const closeBody = lastTagIndex(html, /<\/body\s*>/gi);
  if (closeBody >= 0) {
    return (
      html.slice(0, closeBody) + HASH_SCROLL_SCRIPT + html.slice(closeBody)
    );
  }
  const closeHtml = lastTagIndex(html, /<\/html\s*>/gi);
  if (closeHtml >= 0) {
    return (
      html.slice(0, closeHtml) + HASH_SCROLL_SCRIPT + html.slice(closeHtml)
    );
  }
  return html + HASH_SCROLL_SCRIPT;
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
  const { t } = useTranslation();
  const frame = useRef<HTMLIFrameElement | null>(null);
  const srcWithoutHash = props.src.split("#", 1)[0];
  const unavailableHtml = unavailableFrameHtml(t("chat.htmlPreviewUnavailable"));

  const handleNavigate = useEventCallback(
    (href: string, target?: string, base?: string) => {
      if (!onNavigate) return;
      const normalized = (target ?? "").toLowerCase();
      if (
        normalized &&
        normalized !== "_self" &&
        normalized !== "_parent" &&
        normalized !== "_top" &&
        normalized !== "_blank"
      ) {
        return;
      }
      const resolved = resolveHtmlPreviewNavigation(
        props.src,
        href,
        location.origin,
        navigationBasePath,
        base,
      );
      if (!resolved) return;
      onNavigate(
        normalized === "_blank" ? { ...resolved, newTab: true } : resolved,
      );
    },
  );

  useEffect(() => {
    const controller = new AbortController();
    const cache = new Map<string, { html: string; bytes: number }>();
    let cacheBytes = 0;
    let inflight = 0;

    const reply = (
      source: Window,
      payload: {
        id: string;
        ok: boolean;
        html: string;
        base?: string;
        hash?: string;
      },
    ) => {
      if (controller.signal.aborted || frame.current?.contentWindow !== source) {
        return;
      }
      source.postMessage(
        { type: "lever:html-preview-frame-result", ...payload },
        "*",
      );
    };

    const setCached = (key: string, html: string, bytes: number) => {
      if (bytes > MAX_FRAME_CACHE_BYTES) return;
      const prev = cache.get(key);
      if (prev) {
        cacheBytes -= prev.bytes;
        cache.delete(key);
      }
      cache.set(key, { html, bytes });
      cacheBytes += bytes;
      while (
        cache.size > MAX_FRAME_CACHE_ENTRIES ||
        (cacheBytes > MAX_FRAME_CACHE_BYTES && cache.size > 1)
      ) {
        const oldestKey = cache.keys().next().value;
        if (oldestKey === undefined) break;
        const oldest = cache.get(oldestKey);
        cache.delete(oldestKey);
        if (oldest) cacheBytes -= oldest.bytes;
      }
    };

    const loadChildFrame = async (
      source: Window,
      id: string,
      href: string,
      depth: unknown,
      base?: string,
    ) => {
      if (
        typeof depth !== "number" ||
        !Number.isInteger(depth) ||
        depth < 1 ||
        depth > MAX_FRAME_DEPTH
      ) {
        reply(source, { id, ok: false, html: unavailableHtml });
        return;
      }
      const target = resolveHtmlPreviewFrameTarget(
        srcWithoutHash,
        href,
        location.origin,
        navigationBasePath,
        base,
      );
      if (!target) {
        reply(source, { id, ok: false, html: unavailableHtml });
        return;
      }
      const cached = cache.get(target.fetchSrc);
      if (cached) {
        cache.delete(target.fetchSrc);
        cache.set(target.fetchSrc, cached);
        reply(source, {
          id,
          ok: true,
          html: withHashListener(cached.html, target.hash),
          base: target.base,
          hash: target.hash,
        });
        return;
      }
      if (inflight >= MAX_INFLIGHT_FRAMES) {
        reply(source, { id, ok: false, html: unavailableHtml });
        return;
      }
      inflight += 1;
      try {
        const response = await fetch(target.fetchSrc, {
          credentials: "same-origin",
          headers: { "X-Lever-Preview-Embed": "1" },
          signal: controller.signal,
        });
        if (!response.ok) {
          reply(source, { id, ok: false, html: unavailableHtml });
          return;
        }
        const contentType = response.headers.get("content-type") ?? "";
        if (!/^text\/html(?:;|$)/i.test(contentType.trim())) {
          reply(source, { id, ok: false, html: unavailableHtml });
          return;
        }
        const lengthHeader = response.headers.get("content-length");
        if (lengthHeader !== null) {
          const expected = Number(lengthHeader);
          if (Number.isFinite(expected) && expected > MAX_FRAME_RESPONSE_BYTES) {
            reply(source, { id, ok: false, html: unavailableHtml });
            return;
          }
        }
        const buffer = await response.arrayBuffer();
        if (buffer.byteLength > MAX_FRAME_RESPONSE_BYTES) {
          reply(source, { id, ok: false, html: unavailableHtml });
          return;
        }
        const html = new TextDecoder().decode(buffer);
        setCached(target.fetchSrc, html, buffer.byteLength);
        reply(source, {
          id,
          ok: true,
          html: withHashListener(html, target.hash),
          base: target.base,
          hash: target.hash,
        });
      } catch {
        reply(source, { id, ok: false, html: unavailableHtml });
      } finally {
        inflight -= 1;
      }
    };

    const onMessage = (event: MessageEvent) => {
      const contentWindow = frame.current?.contentWindow;
      if (
        event.origin !== "null" ||
        !contentWindow ||
        event.source !== contentWindow
      ) {
        return;
      }
      const data = event.data as {
        type?: unknown;
        id?: unknown;
        href?: unknown;
        target?: unknown;
        base?: unknown;
        depth?: unknown;
      } | null;
      if (!data || typeof data !== "object") return;
      const base =
        typeof data.base === "string" && data.base ? data.base : undefined;
      if (
        data.type === "lever:html-preview-navigate" &&
        typeof data.href === "string"
      ) {
        handleNavigate(
          data.href,
          typeof data.target === "string" ? data.target : undefined,
          base,
        );
        return;
      }
      if (
        data.type === "lever:html-preview-frame" &&
        typeof data.id === "string" &&
        data.id.length > 0 &&
        data.id.length <= 64 &&
        typeof data.href === "string"
      ) {
        void loadChildFrame(
          contentWindow,
          data.id,
          data.href,
          data.depth,
          base,
        );
      }
    };
    window.addEventListener("message", onMessage);
    return () => {
      controller.abort();
      window.removeEventListener("message", onMessage);
    };
  }, [srcWithoutHash, navigationBasePath, unavailableHtml, handleNavigate]);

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
