import { useLayoutEffect, useRef, type ReactNode } from "react";
import { flushSync } from "react-dom";
import { useTranslation } from "react-i18next";
import { ChevronRight } from "lucide-react";
import { Button } from "@/components/ui/button";
import {
  Collapsible,
  CollapsibleContent,
  CollapsibleTrigger,
} from "@/components/ui/collapsible";

export function CreateAgentOptions({
  open,
  onOpenChange,
  label,
  summary,
  children,
}: {
  open?: boolean;
  onOpenChange: (open: boolean) => void;
  label?: string;
  summary?: string;
  children: ReactNode;
}) {
  const { t } = useTranslation();
  const section = useRef<HTMLDivElement>(null);
  useLayoutEffect(() => {
    if (open) section.current?.scrollIntoView({ block: "nearest" });
  }, [open]);

  return (
    <Collapsible
      ref={section}
      open={!!open}
      onOpenChange={onOpenChange}
      className="agent-create-options"
    >
      <div className="flex items-center justify-between gap-2">
        <CollapsibleTrigger asChild>
          <Button
            type="button"
            variant="ghost"
            size="sm"
            className="agent-more-options group"
          >
            <ChevronRight className="group-data-[state=open]:rotate-90" />
            {label ?? t("profile.moreOptions")}
          </Button>
        </CollapsibleTrigger>
        {summary && !open && (
          <span className="text-xs text-muted-foreground">{summary}</span>
        )}
      </div>
      {open !== undefined && (
        <CollapsibleContent
          forceMount
          hidden={!open}
          className="agent-create-options-content"
          onInvalidCapture={() => {
            // Reveal the invalid field before the browser attempts to focus it.
            if (!open) flushSync(() => onOpenChange(true));
          }}
        >
          {children}
        </CollapsibleContent>
      )}
    </Collapsible>
  );
}
