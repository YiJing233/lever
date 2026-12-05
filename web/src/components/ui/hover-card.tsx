import type { ComponentProps } from "react";
import { HoverCard as Primitive } from "radix-ui";
import { cn } from "@/lib/utils";

export function HoverCard({
  openDelay = 350,
  closeDelay = 140,
  ...props
}: ComponentProps<typeof Primitive.Root>) {
  return (
    <Primitive.Root
      data-slot="hover-card"
      openDelay={openDelay}
      closeDelay={closeDelay}
      {...props}
    />
  );
}

export const HoverCardTrigger = Primitive.Trigger;

export function HoverCardContent({
  className,
  align = "start",
  sideOffset = 8,
  portalContainer,
  ...props
}: ComponentProps<typeof Primitive.Content> & {
  portalContainer?: HTMLElement;
}) {
  return (
    <Primitive.Portal container={portalContainer}>
      <Primitive.Content
        data-slot="hover-card-content"
        align={align}
        sideOffset={sideOffset}
        collisionPadding={12}
        className={cn(
          "floating-surface z-50 origin-(--radix-hover-card-content-transform-origin) text-popover-foreground outline-none data-[state=open]:animate-in data-[state=open]:fade-in-0 data-[state=open]:zoom-in-95 data-[state=closed]:animate-out data-[state=closed]:fade-out-0 data-[state=closed]:zoom-out-95 data-[side=bottom]:slide-in-from-top-1 data-[side=top]:slide-in-from-bottom-1 motion-reduce:animate-none",
          className,
        )}
        {...props}
      />
    </Primitive.Portal>
  );
}
