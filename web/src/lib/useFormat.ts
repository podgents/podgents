import { useMemo } from "react";

import { useI18n } from "@/lib/i18n";
import { formatDate, formatDateTime, formatNumber, formatPercent, formatRelative, formatTime, timeZoneLabel } from "@/lib/format";
import { usePreferences } from "@/providers/preferences";

/** Formatter combining the viewer's language and time zone, so components read one context instead of two. */
export function useFormat() {
  const { locale } = useI18n();
  const { timeZone } = usePreferences();

  return useMemo(() => {
    const context = { locale, timeZone };
    return {
      locale,
      timeZone,
      zoneLabel: timeZoneLabel(timeZone, locale),
      dateTime: (value: string | number | Date) => formatDateTime(value, context),
      date: (value: string | number | Date) => formatDate(value, context),
      time: (value: string | number | Date, seconds = false) => formatTime(value, context, seconds),
      number: (value: number, options?: Intl.NumberFormatOptions) => formatNumber(value, context, options),
      percent: (ratio: number | null, fractionDigits?: number) => formatPercent(ratio, context, fractionDigits),
      relative: (value: string | number | Date) => formatRelative(value, context),
    };
  }, [locale, timeZone]);
}
