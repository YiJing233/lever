import * as React from "react";
import {
  useVirtualizer,
  type VirtualItem,
  type Virtualizer,
} from "@tanstack/react-virtual";
import { ArrowDown } from "lucide-react";
import { useTranslation } from "react-i18next";
import { Button } from "@/components/ui/button";
import { cn } from "@/lib/utils";

export type MessagePositions = Map<
  string,
  { item: VirtualItem; offset: number; anchor?: string }
>;

export type ScrollAlign = "start" | "center";

type ScrollControls = {
  scrollToEnd: () => void;
  scrollToMessage: (id: string, align?: ScrollAlign) => boolean;
  getViewport: () => HTMLDivElement | null;
  scrollRangeIntoView: (range: Range, topInset?: number) => void;
};

const estimatedHeight = 260;
const rowGap = 24;
const paddingStart = 32;
const revealSettleMs = 450;
const scrollKeys = new Set([
  "ArrowUp",
  "ArrowDown",
  "PageUp",
  "PageDown",
  "Home",
  "End",
  " ",
]);

const observeVisibleElementRect = (
  instance: Virtualizer<HTMLDivElement, HTMLDivElement>,
  cb: (rect: { width: number; height: number }) => void,
) => {
  const element = instance.scrollElement;
  const targetWindow = instance.targetWindow;
  if (!element || !targetWindow) return;
  const notify = (width: number, height: number) => {
    if (width <= 0 || height <= 0) return;
    cb({ width: Math.round(width), height: Math.round(height) });
  };
  notify(element.clientWidth, element.clientHeight);
  if (!targetWindow.ResizeObserver) return;
  const observer = new targetWindow.ResizeObserver(([entry]) => {
    const width = entry?.contentRect.width ?? element.clientWidth;
    const height = entry?.contentRect.height ?? element.clientHeight;
    notify(width, height);
  });
  observer.observe(element, { box: "content-box" });
  return () => observer.unobserve(element);
};

// Defer initial row measurement to TanStack Virtual's batched ResizeObserver
// pass instead of forcing N unbatched offsetHeight reflows during React ref
// commits, and ignore 0-height reports from content-visibility: hidden panels.
const measureVisibleRowElement = (
  element: HTMLDivElement,
  entry: ResizeObserverEntry | undefined,
  instance: Virtualizer<HTMLDivElement, HTMLDivElement>,
) => {
  if (entry) {
    const blockSize = entry.borderBoxSize?.[0]?.blockSize;
    const size = Math.round(
      blockSize !== undefined ? blockSize : entry.contentRect.height,
    );
    if (size > 0) return size;
  }
  const index = instance.indexFromElement(element);
  const key = instance.options.getItemKey(index);
  const cached = instance.itemSizeCache.get(key);
  if (cached !== undefined) return cached;
  if (entry || instance.targetWindow?.ResizeObserver) {
    return instance.options.estimateSize(index);
  }
  return element.offsetHeight;
};

type History = {
  active?: boolean;
  historyId?: string;
  positions?: MessagePositions;
};
const HistoryContext = React.createContext<
  | (History & {
      controls: React.RefObject<ScrollControls | null>;
    })
  | null
>(null);

export function MessageScrollerProvider({
  active = true,
  historyId,
  positions,
  children,
}: React.PropsWithChildren<History>) {
  const controls = React.useRef<ScrollControls>(null);
  const value = React.useMemo(
    () => ({ active, historyId, positions, controls }),
    [active, historyId, positions],
  );
  return (
    <HistoryContext.Provider value={value}>{children}</HistoryContext.Provider>
  );
}

const emptyControls: React.RefObject<ScrollControls | null> = { current: null };

export function useMessageScroller() {
  return React.useContext(HistoryContext)?.controls ?? emptyControls;
}

const RowContext = React.createContext<{
  id: string;
  index: number;
  measure: (node: HTMLDivElement | null) => void;
} | null>(null);

function TimelineRow({
  id,
  index,
  measure,
  children,
}: {
  id: string;
  index: number;
  measure: (node: HTMLDivElement | null) => void;
  children: React.ReactNode;
}) {
  const value = React.useMemo(
    () => ({ id, index, measure }),
    [id, index, measure],
  );
  return <RowContext.Provider value={value}>{children}</RowContext.Provider>;
}

export function MessageScrollerItem({
  className,
  ...props
}: React.ComponentProps<"div">) {
  const { id, index, measure } = React.useContext(RowContext)!;
  return (
    <div
      {...props}
      ref={measure}
      data-index={index}
      data-message-id={id}
      className={cn("min-w-0", className)}
    />
  );
}

export function useFloatingDockHeight<T extends HTMLElement = HTMLElement>() {
  const [node, setNode] = React.useState<T | null>(null);
  const [height, setHeight] = React.useState(0);
  React.useLayoutEffect(() => {
    if (!node) {
      setHeight(0);
      return;
    }
    const update = () => {
      const next = Math.ceil(node.getBoundingClientRect().height);
      setHeight((prev) => (prev === next ? prev : next));
    };
    update();
    if (typeof ResizeObserver === "undefined") return;
    const observer = new ResizeObserver(update);
    observer.observe(node);
    return () => observer.disconnect();
  }, [node]);
  return [setNode, height] as const;
}

export function MessageTimeline<Item>({
  items,
  itemKey,
  children,
  onLoadEarlier,
  historyAnchor,
  onLoadNewer,
  loadingNewer,
  onLatest,
  bottomInset = 0,
  empty,
  notice,
  overlay,
  busy,
  inert,
  className,
}: {
  items: readonly Item[];
  itemKey: (item: Item) => string;
  children: (item: Item, index: number) => React.ReactNode;
  onLoadEarlier?: () => void;
  historyAnchor?: string;
  onLoadNewer?: () => void;
  loadingNewer?: boolean;
  onLatest?: () => void;
  bottomInset?: number;
  empty?: React.ReactNode;
  notice?: React.ReactNode;
  overlay?: React.ReactNode;
  busy?: boolean;
  inert?: boolean;
  className?: string;
}) {
  const { t } = useTranslation();
  const { active, historyId, positions, controls } =
    React.useContext(HistoryContext)!;
  const viewport = React.useRef<HTMLDivElement>(null);
  const [initial] = React.useState(() =>
    historyId ? positions?.get(historyId) : undefined,
  );
  const [atEnd, setAtEnd] = React.useState(!initial);
  const atEndRef = React.useRef(!initial);
  const bottomInsetRef = React.useRef(bottomInset);
  bottomInsetRef.current = bottomInset;
  const prevBottomInsetRef = React.useRef(bottomInset);
  const requestedAtStart = React.useRef(false);
  const activeRef = React.useRef(active);
  activeRef.current = active;
  const itemsRef = React.useRef(items);
  itemsRef.current = items;
  const itemKeyRef = React.useRef(itemKey);
  itemKeyRef.current = itemKey;
  const windowRef = React.useRef({ anchor: historyAnchor, hasNewer: !!onLoadNewer });
  windowRef.current = { anchor: historyAnchor, hasNewer: !!onLoadNewer };
  const pendingReveal = React.useRef<{
    id: string;
    index: number;
    align: ScrollAlign;
    until: number;
  } | null>(null);
  const realignFrame = React.useRef<number | null>(null);
  const lastTotalSize = React.useRef(0);
  const lastWrittenScrollTop = React.useRef<number | null>(null);
  const retainedRows = React.useRef<VirtualItem[]>([]);
  const initializedRef = React.useRef(false);
  const lastHistoryIdRef = React.useRef<string | undefined>(historyId);
  const itemsSig =
    items.length === 0
      ? "0"
      : `${items.length}:${itemKey(items[0])}:${itemKey(items[items.length - 1])}`;
  const lastVisibleItemsSigRef = React.useRef(itemsSig);
  const staleWhileHiddenRef = React.useRef(false);
  if (active) {
    lastVisibleItemsSigRef.current = itemsSig;
  } else if (itemsSig !== lastVisibleItemsSigRef.current) {
    staleWhileHiddenRef.current = true;
  }
  const listRef = React.useRef<ReturnType<
    typeof useVirtualizer<HTMLDivElement, HTMLDivElement>
  > | null>(null);
  const itemIndex = React.useCallback(
    (id: string) =>
      itemsRef.current.findIndex((item) => itemKeyRef.current(item) === id),
    [],
  );
  const syncScrollPosition = React.useCallback(
    (element: HTMLDivElement | null) => {
      if (!activeRef.current || !element || !element.clientHeight) return;
      const instance = listRef.current;
      if (!instance) return;
      const top = element.scrollTop;
      const end = element.scrollHeight - element.clientHeight - top <= 2;
      atEndRef.current = end;
      setAtEnd(end);
      if (!historyId || !positions) return;
      const item = instance.getVirtualItemForOffset(top);
      if (end && !windowRef.current.hasNewer) positions.delete(historyId);
      else if (item)
        positions.set(historyId, { item, offset: top - item.start, anchor: windowRef.current.anchor });
    },
    [historyId, positions],
  );
  const scrollToTarget = React.useCallback(
    (index: number, align: ScrollAlign) => {
      const instance = listRef.current;
      if (!instance) return;
      if (align === "start" && index === 0) {
        instance.scrollToOffset(0, { behavior: "instant" });
      } else {
        instance.scrollToIndex(index, { align, behavior: "instant" });
      }
      lastWrittenScrollTop.current = viewport.current?.scrollTop ?? null;
      syncScrollPosition(viewport.current);
    },
    [syncScrollPosition],
  );
  const clearPendingReveal = React.useCallback(() => {
    pendingReveal.current = null;
    lastWrittenScrollTop.current = null;
    if (realignFrame.current !== null) {
      cancelAnimationFrame(realignFrame.current);
      realignFrame.current = null;
    }
  }, []);
  const scheduleRealign = React.useCallback(() => {
    if (realignFrame.current !== null) return;
    realignFrame.current = requestAnimationFrame(() => {
      realignFrame.current = null;
      const pending = pendingReveal.current;
      if (!activeRef.current || !pending) return;
      if (performance.now() > pending.until) {
        if (!requestedAtStart.current) pendingReveal.current = null;
        return;
      }
      const index = itemIndex(pending.id);
      if (index < 0) {
        pendingReveal.current = null;
        return;
      }
      pending.index = index;
      scrollToTarget(index, pending.align);
    });
  }, [itemIndex, scrollToTarget]);
  const getItemKey = React.useCallback(
    (index: number) => itemKey(items[index]),
    [items, itemKey],
  );
  const getScrollElement = React.useCallback(() => viewport.current, []);
  const paddingEnd = onLoadNewer ? 12 : (bottomInset > 0 ? 20 : 24) + bottomInset;
  const list = useVirtualizer<HTMLDivElement, HTMLDivElement>({
    count: items.length,
    getItemKey,
    getScrollElement,
    observeElementRect: observeVisibleElementRect,
    measureElement: measureVisibleRowElement,
    estimateSize: () => estimatedHeight,
    paddingStart,
    paddingEnd,
    scrollPaddingStart: rowGap,
    scrollPaddingEnd: rowGap + bottomInset,
    gap: rowGap,
    overscan: 2,
    anchorTo: "end",
    followOnAppend: true,
    scrollEndThreshold: 2,
    directDomUpdates: true,
    directDomUpdatesMode: "position",
    initialOffset: () =>
      initial
        ? Math.max(
            0,
            paddingStart +
              initial.item.index * (estimatedHeight + rowGap) +
              initial.offset,
          )
        : Math.max(
            0,
            paddingStart +
              items.length * (estimatedHeight + rowGap) +
              paddingEnd -
              (viewport.current?.clientHeight ?? 0),
          ),
    initialMeasurementsCache: initial && [initial.item],
    onChange: (instance) => {
      if (!active || !instance.scrollRect?.height) return;
      const end = instance.isAtEnd();
      if (bottomInsetRef.current === prevBottomInsetRef.current) {
        atEndRef.current = end;
      }
      setAtEnd(end);
      const size = instance.getTotalSize();
      if (size !== lastTotalSize.current) {
        lastTotalSize.current = size;
        if (pendingReveal.current) scheduleRealign();
      }
    },
  });
  listRef.current = list;
  React.useImperativeHandle(controls, () => ({
    scrollToEnd: () => {
      clearPendingReveal();
      if (historyId && !windowRef.current.hasNewer) positions?.delete(historyId);
      list.scrollToEnd();
    },
    scrollToMessage: (id, align = "center") => {
      const index = itemIndex(id);
      if (index < 0) return false;
      pendingReveal.current = {
        id,
        index,
        align,
        until: performance.now() + revealSettleMs,
      };
      lastTotalSize.current = list.getTotalSize();
      scrollToTarget(index, align);
      return true;
    },
    getViewport: () => viewport.current,
    scrollRangeIntoView: (range, topInset = 64) => {
      const node = viewport.current;
      if (!node) return;
      const rects = range.getClientRects();
      const rect = rects[0] ?? range.getBoundingClientRect();
      if (!rect || (!rect.width && !rect.height)) return;
      const box = node.getBoundingClientRect();
      const visibleBottomInset = 28 + bottomInsetRef.current;
      const visibleTop = box.top + topInset;
      const visibleBottom = box.bottom - visibleBottomInset;
      if (rect.top < visibleTop || rect.bottom > visibleBottom) {
        clearPendingReveal();
        const usableHeight = Math.max(40, visibleBottom - visibleTop);
        const targetTop = visibleTop + usableHeight * 0.4;
        const delta = rect.top + rect.height / 2 - targetTop;
        const nextTop = Math.max(
          0,
          Math.min(
            node.scrollHeight - node.clientHeight,
            node.scrollTop + delta,
          ),
        );
        node.scrollTop = nextTop;
        syncScrollPosition(node);
      }
      let container: Node | null = range.startContainer;
      if (container.nodeType === Node.TEXT_NODE)
        container = container.parentElement;
      while (container instanceof HTMLElement && container !== node) {
        if (container.scrollWidth > container.clientWidth + 1) {
          const style = getComputedStyle(container);
          if (style.overflowX === "auto" || style.overflowX === "scroll") {
            const cBox = container.getBoundingClientRect();
            if (rect.left < cBox.left + 16 || rect.right > cBox.right - 16) {
              const deltaX =
                rect.left + rect.width / 2 - (cBox.left + cBox.width / 2);
              container.scrollLeft = Math.max(
                0,
                Math.min(
                  container.scrollWidth - container.clientWidth,
                  container.scrollLeft + deltaX,
                ),
              );
            }
            break;
          }
        }
        container = container.parentElement;
      }
    },
  }));

  React.useLayoutEffect(() => {
    if (!active) {
      clearPendingReveal();
      return;
    }
    const pending = pendingReveal.current;
    if (pending && performance.now() <= pending.until) {
      const index = itemIndex(pending.id);
      if (index >= 0) {
        pending.index = index;
        initializedRef.current = true;
        lastHistoryIdRef.current = historyId;
        staleWhileHiddenRef.current = false;
        scrollToTarget(index, pending.align);
        return;
      }
    }
    clearPendingReveal();
    const needsRestore =
      !initializedRef.current ||
      lastHistoryIdRef.current !== historyId ||
      staleWhileHiddenRef.current;
    initializedRef.current = true;
    lastHistoryIdRef.current = historyId;
    staleWhileHiddenRef.current = false;
    if (!needsRestore) return;
    const saved = historyId ? positions?.get(historyId) : undefined;
    const anchor =
      saved &&
      list.measurementsCache.find((item) => item.key === saved.item.key);
    if (saved && anchor) list.scrollToOffset(anchor.start + saved.offset);
    else list.scrollToEnd();
  }, [
    active,
    historyId,
    positions,
    list,
    itemIndex,
    clearPendingReveal,
    scrollToTarget,
  ]);

  React.useLayoutEffect(() => {
    const pending = pendingReveal.current;
    if (!active || !pending) return;
    const index = itemIndex(pending.id);
    if (index < 0) {
      clearPendingReveal();
      return;
    }
    const now = performance.now();
    const shifted = index !== pending.index;
    if (shifted && (now <= pending.until || requestedAtStart.current)) {
      pending.index = index;
      pending.until = Math.max(pending.until, now + revealSettleMs);
      scrollToTarget(index, pending.align);
    } else if (now > pending.until && !requestedAtStart.current) {
      clearPendingReveal();
    }
  }, [active, items, list, itemIndex, clearPendingReveal, scrollToTarget]);

  React.useEffect(() => {
    const node = viewport.current;
    if (!active || !node) return;
    let lastWidth: number | undefined;
    let lastHeight: number | undefined;
    const observer = new ResizeObserver(([entry]) => {
      const width = entry?.contentRect.width ?? node.clientWidth;
      const height = entry?.contentRect.height ?? node.clientHeight;
      if (lastWidth === undefined) {
        lastWidth = width;
        lastHeight = height;
        return;
      }
      if (width === lastWidth && height === lastHeight) return;
      lastWidth = width;
      lastHeight = height;
      if (pendingReveal.current) scheduleRealign();
    });
    observer.observe(node);
    return () => observer.disconnect();
  }, [active, scheduleRealign]);

  React.useEffect(
    () => () => {
      if (realignFrame.current !== null) {
        cancelAnimationFrame(realignFrame.current);
        realignFrame.current = null;
      }
    },
    [],
  );

  const totalSize = list.getTotalSize();
  const liveRows = list.getVirtualItems();
  if (liveRows.length > 0) {
    retainedRows.current = liveRows;
  } else if (items.length === 0) {
    retainedRows.current = [];
  }
  // Keep the visible window mounted while a retained panel is hidden so
  // switching back does not unmount and rebuild Markdown or code blocks.
  const rows =
    liveRows.length > 0 || items.length === 0
      ? liveRows
      : retainedRows.current.filter(
          (row) =>
            row.index < items.length && getItemKey(row.index) === row.key,
        );
  // Overscan can include the first row while the reader is still at the end.
  const nearStart = list.range?.startIndex === 0;
  React.useEffect(() => {
    if (!active || inert || !items.length) return;
    if (!nearStart) {
      requestedAtStart.current = false;
      return;
    }
    if (!onLoadEarlier) return;
    const node = viewport.current;
    if (!node?.clientHeight) return;
    if (
      totalSize <= node.clientHeight ||
      (!atEnd &&
        node.scrollHeight - node.clientHeight - node.scrollTop > 2 &&
        !requestedAtStart.current)
    ) {
      requestedAtStart.current = true;
      onLoadEarlier();
    }
  }, [active, inert, nearStart, atEnd, totalSize, items.length, onLoadEarlier]);

  React.useLayoutEffect(() => {
    const prev = prevBottomInsetRef.current;
    if (bottomInset === prev) return;
    prevBottomInsetRef.current = bottomInset;
    if (!active || pendingReveal.current) return;
    const node = viewport.current;
    const delta = bottomInset - prev;
    const wasAtEnd =
      atEndRef.current &&
      (node === null ||
        node.clientHeight <= 0 ||
        node.scrollHeight -
          Math.max(0, delta) -
          node.clientHeight -
          node.scrollTop <=
          6);
    if (wasAtEnd) {
      list.scrollToEnd({ behavior: "instant" });
      atEndRef.current = true;
      setAtEnd(true);
    }
  }, [active, bottomInset, list]);

  return (
    <div
      className="relative flex min-h-0 min-w-0 flex-1 flex-col overflow-hidden"
      style={
        bottomInset > 0
          ? ({ "--timeline-bottom-inset": `${bottomInset}px` } as React.CSSProperties)
          : undefined
      }
    >
      <div
        ref={viewport}
        className="chat-scroll scrollbar-thin scrollbar-gutter-stable overscroll-contain"
        role="region"
        aria-label={t("chat.conversation")}
        tabIndex={0}
        inert={inert}
        onWheel={clearPendingReveal}
        onTouchStart={clearPendingReveal}
        onPointerDown={clearPendingReveal}
        onKeyDown={(event) => {
          if (scrollKeys.has(event.key)) clearPendingReveal();
        }}
        onScroll={({ currentTarget }) => {
          if (
            pendingReveal.current &&
            realignFrame.current === null &&
            lastWrittenScrollTop.current !== null &&
            list.getTotalSize() === lastTotalSize.current &&
            Math.abs(currentTarget.scrollTop - lastWrittenScrollTop.current) > 4
          ) {
            clearPendingReveal();
          }
          syncScrollPosition(currentTarget);
        }}
      >
        <div
          ref={list.containerRef}
          role="log"
          aria-relevant="additions text"
          aria-busy={busy}
          className={cn(
            "conversation relative flex min-h-full flex-col",
            !items.length && "px-[var(--conversation-gutter)] py-8",
            className,
          )}
          style={
            !items.length && bottomInset > 0
              ? { paddingBottom: bottomInset + 32 }
              : undefined
          }
        >
          {rows.map((row) => (
            <TimelineRow
              key={row.key}
              id={String(row.key)}
              index={row.index}
              measure={list.measureElement}
            >
              {children(items[row.index], row.index)}
            </TimelineRow>
          ))}
          {!items.length && empty}
        </div>
        {onLoadNewer && (
          <div
            className={cn("flex justify-center", bottomInset <= 0 && "pb-14")}
            style={bottomInset > 0 ? { paddingBottom: bottomInset + 28 } : undefined}
          >
            <Button
              variant="ghost"
              size="sm"
              disabled={loadingNewer}
              onClick={onLoadNewer}
            >
              {t("chat.loadNewer")}
            </Button>
          </div>
        )}
      </div>
      {notice && !inert && (
        <div className="absolute inset-x-0 top-0 z-10 mx-auto w-fit max-w-full bg-background">
          {notice}
        </div>
      )}
      {(!atEnd || onLoadNewer) && !inert && (
        <Button
          type="button"
          variant="outline"
          size="icon-sm"
          className="timeline-scroll-latest absolute left-1/2 -translate-x-1/2 rounded-full"
          style={{ bottom: bottomInset > 0 ? bottomInset + 6 : 16 }}
          aria-label={t("chat.latest")}
          title={t("chat.latest")}
          onClick={() => {
            clearPendingReveal();
            if (onLatest) {
              if (historyId) positions?.delete(historyId);
              onLatest();
              requestAnimationFrame(() => controls.current?.scrollToEnd());
            } else list.scrollToEnd({ behavior: "instant" });
          }}
        >
          <ArrowDown />
        </Button>
      )}
      {overlay}
    </div>
  );
}
