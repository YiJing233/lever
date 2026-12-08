import { memo } from "react";
import { useTranslation } from "react-i18next";
import {
  formatCompactTime,
  formatMediumDateTime,
} from "@/features/chat/messageTime";

export const ActivityTime = memo(function ActivityTime({
  timestamp,
  compact = false,
}: {
  timestamp?: string;
  compact?: boolean;
}) {
  const { t, i18n } = useTranslation();
  if (!timestamp) return null;
  const locale = i18n.language;
  const full = formatMediumDateTime(timestamp, locale);
  if (!full) return null;
  const displayed = compact ? formatCompactTime(timestamp, locale) : full;
  const label = compact ? t("tasks.lastExecutionAt", { time: full }) : full;
  return (
    <time
      className="flex-none whitespace-nowrap text-[11px] font-[450] text-muted-foreground tabular-nums"
      dateTime={timestamp}
      title={label}
      aria-label={label}
    >
      {displayed}
    </time>
  );
});
