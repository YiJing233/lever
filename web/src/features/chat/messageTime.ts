export type FormattedMessageTime = {
  displayed: string;
  full: string;
};

type FormatMessageTimeOptions = {
  now?: Date;
  formatYesterday?: (time: string) => string;
};

function isSameCalendarDay(a: Date, b: Date) {
  return (
    a.getFullYear() === b.getFullYear() &&
    a.getMonth() === b.getMonth() &&
    a.getDate() === b.getDate()
  );
}

const formatterCache = new Map<string, Intl.DateTimeFormat>();

function cachedFormatter(
  locale: string,
  key: string,
  options: Intl.DateTimeFormatOptions,
) {
  const cacheKey = `${locale}\0${key}`;
  let formatter = formatterCache.get(cacheKey);
  if (!formatter) {
    formatter = new Intl.DateTimeFormat(locale, options);
    formatterCache.set(cacheKey, formatter);
  }
  return formatter;
}

export function formatMessageTime(
  timestamp: string | undefined,
  locale: string,
  options?: FormatMessageTimeOptions,
): FormattedMessageTime | null {
  if (!timestamp) return null;
  const date = new Date(timestamp);
  if (!Number.isFinite(date.getTime())) return null;

  const now = options?.now ?? new Date();
  const time = cachedFormatter(locale, "time", {
    hour: "2-digit",
    minute: "2-digit",
    hourCycle: "h23",
  }).format(date);
  const full = cachedFormatter(locale, "full", {
    dateStyle: "medium",
    timeStyle: "medium",
    hourCycle: "h23",
  }).format(date);

  if (isSameCalendarDay(date, now)) {
    return { displayed: time, full };
  }

  const yesterday = new Date(
    now.getFullYear(),
    now.getMonth(),
    now.getDate() - 1,
  );
  if (options?.formatYesterday && isSameCalendarDay(date, yesterday)) {
    return { displayed: options.formatYesterday(time), full };
  }

  const sameYear = date.getFullYear() === now.getFullYear();
  const displayed = cachedFormatter(
    locale,
    sameYear ? "sameYear" : "otherYear",
    {
      ...(sameYear ? {} : { year: "numeric" }),
      month: "short",
      day: "numeric",
      hour: "2-digit",
      minute: "2-digit",
      hourCycle: "h23",
    },
  ).format(date);

  return { displayed, full };
}

export function formatCompactTime(
  timestamp: string | number | undefined,
  locale: string,
): string {
  if (!timestamp) return "";
  const date = new Date(timestamp);
  if (!Number.isFinite(date.getTime())) return "";
  const now = new Date();
  if (isSameCalendarDay(date, now)) {
    return cachedFormatter(locale, "compactTime", {
      hour: "numeric",
      minute: "2-digit",
    }).format(date);
  }
  const sameYear = date.getFullYear() === now.getFullYear();
  return cachedFormatter(
    locale,
    sameYear ? "compactDateSameYear" : "compactDateOtherYear",
    {
      month: "short",
      day: "numeric",
      ...(sameYear ? {} : { year: "numeric" }),
    },
  ).format(date);
}

export function formatMediumDateTime(
  timestamp: string | number | undefined,
  locale: string,
): string {
  if (!timestamp) return "";
  const date = new Date(timestamp);
  if (!Number.isFinite(date.getTime())) return "";
  return cachedFormatter(locale, "mediumDateTime", {
    dateStyle: "medium",
    timeStyle: "short",
  }).format(date);
}
