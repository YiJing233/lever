import * as React from "react";
import { Collapsible as CollapsiblePrimitive } from "radix-ui";

type CollapsibleMountContextValue = {
  mounted: boolean;
  prepare: () => void;
};

const CollapsibleMountContext =
  React.createContext<CollapsibleMountContextValue | null>(null);

function Collapsible({
  open,
  defaultOpen,
  onOpenChange,
  ...props
}: React.ComponentProps<typeof CollapsiblePrimitive.Root>) {
  const [prepared, setPrepared] = React.useState(() =>
    Boolean(open ?? defaultOpen),
  );
  if (open && !prepared) {
    setPrepared(true);
  }
  const prepare = React.useCallback(() => setPrepared(true), []);
  const handleOpenChange = React.useCallback(
    (next: boolean) => {
      if (next) setPrepared(true);
      onOpenChange?.(next);
    },
    [onOpenChange],
  );
  const value = React.useMemo(
    () => ({ mounted: prepared || Boolean(open), prepare }),
    [prepared, open, prepare],
  );
  return (
    <CollapsibleMountContext.Provider value={value}>
      <CollapsiblePrimitive.Root
        data-slot="collapsible"
        open={open}
        defaultOpen={defaultOpen}
        onOpenChange={handleOpenChange}
        {...props}
      />
    </CollapsibleMountContext.Provider>
  );
}

function CollapsibleTrigger({
  onPointerEnter,
  onFocus,
  ...props
}: React.ComponentProps<typeof CollapsiblePrimitive.CollapsibleTrigger>) {
  const ctx = React.useContext(CollapsibleMountContext);
  return (
    <CollapsiblePrimitive.CollapsibleTrigger
      data-slot="collapsible-trigger"
      onPointerEnter={(event) => {
        ctx?.prepare();
        onPointerEnter?.(event);
      }}
      onFocus={(event) => {
        ctx?.prepare();
        onFocus?.(event);
      }}
      {...props}
    />
  );
}

function CollapsibleContent({
  forceMount,
  ...props
}: React.ComponentProps<typeof CollapsiblePrimitive.CollapsibleContent>) {
  const ctx = React.useContext(CollapsibleMountContext);
  if (ctx && !ctx.mounted && !forceMount) return null;
  return (
    <CollapsiblePrimitive.CollapsibleContent
      data-slot="collapsible-content"
      forceMount={forceMount}
      {...props}
    />
  );
}

export { Collapsible, CollapsibleTrigger, CollapsibleContent };
