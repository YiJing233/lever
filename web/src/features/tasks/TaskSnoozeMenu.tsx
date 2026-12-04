import { useMemo, useState, type ReactNode } from "react";
import { AlarmClock, AlarmClockOff, CalendarClock } from "lucide-react";
import { useTranslation } from "react-i18next";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import {
  Popover,
  PopoverContent,
  PopoverTrigger,
} from "@/components/ui/popover";
import {
  computeSnoozePresetUntil,
  formatSnoozeUntilLabel,
  snoozePresetOrder,
  type SnoozePresetId,
} from "./taskTriageLogic";

function formatLocalDateTimeInput(ms: number) {
  const d = new Date(ms);
  const pad = (n: number) => String(n).padStart(2, "0");
  return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())}T${pad(d.getHours())}:${pad(d.getMinutes())}`;
}

export function TaskSnoozeMenu({
  open,
  onOpenChange,
  nowMs = Date.now(),
  snoozedUntil,
  disabled,
  align = "end",
  side = "top",
  onSnooze,
  onUnsnooze,
  children,
}: {
  open?: boolean;
  onOpenChange?: (open: boolean) => void;
  nowMs?: number;
  snoozedUntil?: number;
  disabled?: boolean;
  align?: "start" | "center" | "end";
  side?: "top" | "bottom" | "left" | "right";
  onSnooze: (untilMs: number) => void;
  onUnsnooze?: () => void;
  children: ReactNode;
}) {
  const { t, i18n } = useTranslation();
  const [internalOpen, setInternalOpen] = useState(false);
  const isOpen = open ?? internalOpen;
  const setOpen = (next: boolean) => {
    if (onOpenChange) onOpenChange(next);
    else setInternalOpen(next);
  };
  const [customOpen, setCustomOpen] = useState(false);
  const [customValue, setCustomValue] = useState("");

  const labels = useMemo(
    () => ({
      today: t("tasks.deadline.today"),
      tomorrow: t("tasks.deadline.tomorrow"),
    }),
    [t],
  );

  const presets = useMemo(
    () =>
      snoozePresetOrder.map((id: SnoozePresetId) => {
        const until = computeSnoozePresetUntil(id, nowMs);
        return {
          id,
          until,
          label: t("tasks.snooze.preset." + id),
          hint: formatSnoozeUntilLabel(until, nowMs, labels, i18n.language),
        };
      }),
    [nowMs, labels, i18n.language, t],
  );

  const activeSnooze = !!snoozedUntil && snoozedUntil > nowMs;

  function applyCustom() {
    const parsed = Date.parse(customValue);
    if (!Number.isFinite(parsed) || parsed <= Date.now()) return;
    setOpen(false);
    setCustomOpen(false);
    onSnooze(parsed);
  }

  return (
    <Popover
      open={isOpen}
      onOpenChange={(next) => {
        setOpen(next);
        if (!next) setCustomOpen(false);
      }}
    >
      <PopoverTrigger asChild>{children}</PopoverTrigger>
      <PopoverContent
        align={align}
        side={side}
        sideOffset={6}
        aria-label={t("tasks.snooze.title")}
        className="task-snooze-popover w-60 p-1.5"
      >
        <div className="px-2 py-1 text-xs font-medium text-muted-foreground">
          {t("tasks.snooze.title")}
        </div>
        <div className="flex flex-col gap-0.5">
          {presets.map((preset) => (
            <button
              key={preset.id}
              type="button"
              disabled={disabled}
              className="task-quick-option justify-between"
              onClick={() => {
                setOpen(false);
                onSnooze(preset.until);
              }}
            >
              <span className="inline-flex min-w-0 items-center gap-2">
                <AlarmClock
                  className="size-3.5 shrink-0 text-muted-foreground"
                  aria-hidden="true"
                />
                <span className="truncate">{preset.label}</span>
              </span>
              <span className="shrink-0 text-[11px] text-muted-foreground tabular-nums">
                {preset.hint}
              </span>
            </button>
          ))}
        </div>
        <div className="my-1 border-t border-border/60" />
        {customOpen ? (
          <form
            className="flex flex-col gap-2 px-1.5 py-1"
            onSubmit={(event) => {
              event.preventDefault();
              applyCustom();
            }}
          >
            <Input
              type="datetime-local"
              aria-label={t("tasks.snooze.custom")}
              min={formatLocalDateTimeInput(Date.now() + 60_000)}
              value={customValue}
              onChange={(event) => setCustomValue(event.target.value)}
              className="h-8 text-xs tabular-nums"
              autoFocus
            />
            <div className="flex justify-end gap-1.5">
              <Button
                type="button"
                size="xs"
                variant="ghost"
                onClick={() => setCustomOpen(false)}
              >
                {t("common.cancel")}
              </Button>
              <Button
                type="submit"
                size="xs"
                disabled={
                  disabled ||
                  !customValue ||
                  !(Date.parse(customValue) > Date.now())
                }
              >
                {t("tasks.snooze.apply")}
              </Button>
            </div>
          </form>
        ) : (
          <button
            type="button"
            disabled={disabled}
            className="task-quick-option"
            onClick={() => {
              setCustomValue(
                formatLocalDateTimeInput(
                  computeSnoozePresetUntil("tomorrow", nowMs),
                ),
              );
              setCustomOpen(true);
            }}
          >
            <CalendarClock
              className="size-3.5 shrink-0 text-muted-foreground"
              aria-hidden="true"
            />
            <span className="truncate">{t("tasks.snooze.custom")}</span>
          </button>
        )}
        {activeSnooze && onUnsnooze && (
          <>
            <div className="my-1 border-t border-border/60" />
            <button
              type="button"
              disabled={disabled}
              className="task-quick-option"
              onClick={() => {
                setOpen(false);
                onUnsnooze();
              }}
            >
              <AlarmClockOff
                className="size-3.5 shrink-0 text-muted-foreground"
                aria-hidden="true"
              />
              <span className="truncate">{t("tasks.snooze.wakeNow")}</span>
            </button>
          </>
        )}
      </PopoverContent>
    </Popover>
  );
}
