"use client";

import * as React from "react";
import { type VariantProps } from "class-variance-authority";
import { cn } from "cn";
import { ToggleGroup as ToggleGroupPrimitive } from "radix-ui";

import { toggleVariants } from "@/components/ui/toggle";

type ToggleGroupVariant =
  | VariantProps<typeof toggleVariants>["variant"]
  | "segmented";

const ToggleGroupContext = React.createContext<{
  size?: VariantProps<typeof toggleVariants>["size"];
  variant?: ToggleGroupVariant;
  spacing?: number;
  orientation?: "horizontal" | "vertical";
}>({
  size: "default",
  variant: "default",
  spacing: 2,
  orientation: "horizontal",
});

function ToggleGroup({
  className,
  variant,
  size,
  spacing,
  orientation,
  required = false,
  style,
  ref,
  children,
  ...props
}: React.ComponentProps<typeof ToggleGroupPrimitive.Root> & {
  variant?: ToggleGroupVariant;
  size?: VariantProps<typeof toggleVariants>["size"];
  spacing?: number;
  orientation?: "horizontal" | "vertical";
  /** For type="single", ignore empty deselect clicks so one option stays active. */
  required?: boolean;
}) {
  const effectiveSpacing = spacing ?? (variant === "segmented" ? 0 : 2);
  const isSegmentedSingle = variant === "segmented" && props.type === "single";
  const controlledValue = props.type === "single" ? props.value : undefined;
  const rootRef = React.useRef<HTMLDivElement | null>(null);
  const [indicator, setIndicator] = React.useState({
    x: 0,
    width: 0,
    visible: false,
    ready: false,
    animate: false,
  });

  const setMergedRef = React.useCallback(
    (node: HTMLDivElement | null) => {
      rootRef.current = node;
      if (typeof ref === "function") {
        ref(node);
      } else if (ref && "current" in ref) {
        (ref as React.MutableRefObject<HTMLDivElement | null>).current = node;
      }
    },
    [ref],
  );

  const measure = React.useCallback((animate: boolean) => {
    const root = rootRef.current;
    if (!root) return;
    const active = root.querySelector<HTMLElement>(
      '[data-slot="toggle-group-item"][data-state="on"]',
    );
    if (!active) {
      setIndicator((prev) =>
        prev.visible ? { ...prev, visible: false } : prev,
      );
      return;
    }
    const rootRect = root.getBoundingClientRect();
    const activeRect = active.getBoundingClientRect();
    if (activeRect.width <= 0 || rootRect.width <= 0) return;
    const x =
      Math.round(
        (activeRect.left - rootRect.left + root.scrollLeft - root.clientLeft) *
          100,
      ) / 100;
    const width = Math.round(activeRect.width * 100) / 100;
    setIndicator((prev) => {
      if (prev.ready && prev.visible && prev.x === x && prev.width === width) {
        return prev;
      }
      return {
        x,
        width,
        visible: true,
        ready: true,
        animate: prev.ready && prev.visible && animate,
      };
    });
  }, []);

  React.useLayoutEffect(() => {
    if (!isSegmentedSingle) return;
    measure(true);
  }, [isSegmentedSingle, controlledValue, measure]);

  React.useEffect(() => {
    if (!isSegmentedSingle) return;
    const root = rootRef.current;
    if (!root) return;

    const mutationObserver = new MutationObserver(() => {
      measure(true);
    });
    mutationObserver.observe(root, {
      attributes: true,
      subtree: true,
      attributeFilter: ["data-state"],
    });

    const resizeObserver =
      typeof ResizeObserver !== "undefined"
        ? new ResizeObserver(() => measure(false))
        : null;
    if (resizeObserver) {
      resizeObserver.observe(root);
      for (const item of root.querySelectorAll<HTMLElement>(
        '[data-slot="toggle-group-item"]',
      )) {
        resizeObserver.observe(item);
      }
    }

    let cancelled = false;
    if (typeof document !== "undefined" && document.fonts?.ready) {
      void document.fonts.ready.then(() => {
        if (!cancelled) measure(false);
      });
    }

    return () => {
      cancelled = true;
      mutationObserver.disconnect();
      resizeObserver?.disconnect();
    };
  }, [isSegmentedSingle, measure, children]);

  const rootProps: React.ComponentProps<typeof ToggleGroupPrimitive.Root> =
    props.type === "single" && required && props.onValueChange
      ? {
          ...props,
          onValueChange: (value: string) => {
            if (value) props.onValueChange?.(value);
          },
        }
      : props;

  return (
    <ToggleGroupPrimitive.Root
      ref={setMergedRef}
      data-slot="toggle-group"
      data-variant={variant}
      data-size={size}
      data-spacing={effectiveSpacing}
      data-indicator-ready={
        isSegmentedSingle ? String(indicator.ready) : undefined
      }
      orientation={orientation}
      data-orientation={orientation ?? "horizontal"}
      style={{ ...style, "--gap": effectiveSpacing } as React.CSSProperties}
      className={cn(
        "group/toggle-group flex w-fit flex-row items-center gap-[--spacing(var(--gap))] rounded-lg data-[size=sm]:rounded-[min(var(--radius-md),10px)] data-vertical:flex-col data-vertical:items-stretch",
        className,
      )}
      {...rootProps}
    >
      {isSegmentedSingle && indicator.ready && (
        <span
          aria-hidden="true"
          data-slot="toggle-group-indicator"
          data-animate={indicator.animate ? "true" : "false"}
          data-visible={indicator.visible ? "true" : "false"}
          style={{
            width: `${indicator.width}px`,
            transform: `translate3d(${indicator.x}px, 0, 0)`,
          }}
        />
      )}
      <ToggleGroupContext.Provider
        value={{
          variant,
          size,
          spacing: effectiveSpacing,
          orientation: orientation ?? "horizontal",
        }}
      >
        {children}
      </ToggleGroupContext.Provider>
    </ToggleGroupPrimitive.Root>
  );
}

function ToggleGroupItem({
  className,
  children,
  variant = "default",
  size = "default",
  ...props
}: React.ComponentProps<typeof ToggleGroupPrimitive.Item> &
  VariantProps<typeof toggleVariants>) {
  const context = React.useContext(ToggleGroupContext);
  const resolvedVariant = context.variant || variant;
  const cvaVariant =
    resolvedVariant === "segmented" ? "default" : resolvedVariant;

  return (
    <ToggleGroupPrimitive.Item
      data-slot="toggle-group-item"
      data-variant={resolvedVariant}
      data-size={context.size || size}
      data-spacing={context.spacing}
      className={cn(
        "shrink-0 group-data-[spacing=0]/toggle-group:rounded-none group-data-[spacing=0]/toggle-group:px-2 focus:z-10 focus-visible:z-10 group-data-[spacing=0]/toggle-group:has-data-[icon=inline-end]:pr-1.5 group-data-[spacing=0]/toggle-group:has-data-[icon=inline-start]:pl-1.5 group-data-horizontal/toggle-group:data-[spacing=0]:first:rounded-l-lg group-data-vertical/toggle-group:data-[spacing=0]:first:rounded-t-lg group-data-horizontal/toggle-group:data-[spacing=0]:last:rounded-r-lg group-data-vertical/toggle-group:data-[spacing=0]:last:rounded-b-lg group-data-horizontal/toggle-group:data-[spacing=0]:data-[variant=outline]:border-l-0 group-data-vertical/toggle-group:data-[spacing=0]:data-[variant=outline]:border-t-0 group-data-horizontal/toggle-group:data-[spacing=0]:data-[variant=outline]:first:border-l group-data-vertical/toggle-group:data-[spacing=0]:data-[variant=outline]:first:border-t",
        toggleVariants({
          variant: cvaVariant,
          size: context.size || size,
        }),
        className,
      )}
      {...props}
    >
      {children}
    </ToggleGroupPrimitive.Item>
  );
}

export { ToggleGroup, ToggleGroupItem };
