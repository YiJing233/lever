import {
  useCallback,
  useEffect,
  useMemo,
  useRef,
  useState,
  type ComponentProps,
  type CSSProperties,
  type Ref,
} from "react";
import type { ExtraProps } from "streamdown";
import { useTranslation } from "react-i18next";
import { Maximize2 } from "lucide-react";
import { cn } from "cn";
import { Button } from "@/components/ui/button";
import {
  Dialog,
  DialogContent,
  DialogTitle,
  DialogTrigger,
} from "@/components/ui/dialog";
import { analyzeHastTable, type HastLikeNode } from "./table-layout";

// Keep Streamdown's cell rendering; use our dialog for focus trapping/restoration.
export function ResponseTable({
  children,
  className,
  node,
  style,
  ...props
}: ComponentProps<"table"> & ExtraProps) {
  const { t } = useTranslation();
  const scrollRef = useRef<HTMLDivElement>(null);
  const inlineTableRef = useRef<HTMLTableElement>(null);
  const [scrollEdges, setScrollEdges] = useState({ left: false, right: false });

  const layout = useMemo(
    () => analyzeHastTable(node as HastLikeNode | undefined),
    [node],
  );

  const syncScrollEdges = useCallback(() => {
    const scroller = scrollRef.current;
    if (!scroller) return;
    const left = scroller.scrollLeft > 1;
    const right =
      scroller.scrollLeft + scroller.clientWidth < scroller.scrollWidth - 1;
    setScrollEdges((current) =>
      current.left === left && current.right === right
        ? current
        : { left, right },
    );
  }, []);

  useEffect(() => {
    syncScrollEdges();
    const scroller = scrollRef.current;
    if (!scroller || typeof ResizeObserver === "undefined") return;
    const observer = new ResizeObserver(syncScrollEdges);
    observer.observe(scroller);
    if (inlineTableRef.current) observer.observe(inlineTableRef.current);
    return () => observer.disconnect();
  }, [syncScrollEdges, layout]);

  const blockStyle = useMemo<CSSProperties | undefined>(
    () =>
      layout
        ? ({
            "--table-min-width": `${layout.minWidthEm}em`,
            "--table-pref-width": `${layout.prefWidthEm}em`,
          } as CSSProperties)
        : undefined,
    [layout],
  );

  const tableStyle = useMemo<CSSProperties | undefined>(
    () =>
      layout
        ? ({
            ...style,
            "--table-min-width": `${layout.minWidthEm}em`,
          } as CSSProperties)
        : style,
    [layout, style],
  );

  const colgroup = layout ? (
    <colgroup>
      {layout.columns.map((column, index) => (
        <col key={index} style={{ width: `${column.weight}%` }} />
      ))}
    </colgroup>
  ) : null;

  const renderTable = (ref?: Ref<HTMLTableElement>) => (
    <table
      {...props}
      ref={ref}
      style={tableStyle}
      data-streamdown="table"
      data-sized={layout ? "" : undefined}
      className={cn("response-table", className)}
    >
      {colgroup}
      {children}
    </table>
  );

  return (
    <Dialog>
      <div
        className="response-table-block group/response-table relative flex min-w-0 flex-col"
        style={blockStyle}
      >
        <div className="response-table-actions">
          <DialogTrigger asChild>
            <Button
              variant="outline"
              size="icon-xs"
              aria-label={t("chat.expandTable")}
              title={t("chat.expandTable")}
              className="bg-background text-muted-foreground hover:text-foreground focus-visible:text-foreground"
            >
              <Maximize2 />
            </Button>
          </DialogTrigger>
        </div>
        <div
          className="response-table-frame relative min-w-0 overflow-hidden rounded-md border border-border"
          data-scroll-left={scrollEdges.left ? "" : undefined}
          data-scroll-right={scrollEdges.right ? "" : undefined}
        >
          <div
            ref={scrollRef}
            className="response-table-scroll overflow-x-auto outline-none"
            role="region"
            aria-label={t("chat.tableContent")}
            tabIndex={0}
            onScroll={syncScrollEdges}
          >
            {renderTable(inlineTableRef)}
          </div>
        </div>
      </div>
      <DialogContent
        className="flex h-[calc(100dvh-2rem)] flex-col pt-12 sm:max-w-[calc(100%-2rem)]"
        aria-describedby={undefined}
      >
        <DialogTitle className="sr-only">{t("chat.expandTable")}</DialogTitle>
        <div
          className="response-table-preview min-h-0 flex-1 overflow-auto rounded-md border border-border outline-none focus-visible:border-foreground/30"
          role="region"
          aria-label={t("chat.tableContent")}
          tabIndex={0}
        >
          {renderTable()}
        </div>
      </DialogContent>
    </Dialog>
  );
}
