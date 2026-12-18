import { useMemo } from "react";
import { useI18n } from "@/lib/i18n";
import { formatDate, formatDateTime, formatNumber, formatPercent, formatRelative, formatTime, timeZoneLabel } from "@/lib/format";
import { usePreferences } from "@/providers/preferences";

export function useFormat() {
  const { locale } = useI18n(), { timeZone } = usePreferences();
  return useMemo(() => {
    const ctx = { locale, timeZone };
    return {
      locale, timeZone, zoneLabel: timeZoneLabel(timeZone, locale),
      dateTime: (v: string | number | Date) => formatDateTime(v, ctx), date: (v: string | number | Date) => formatDate(v, ctx),
      time: (v: string | number | Date, seconds = false) => formatTime(v, ctx, seconds),
      number: (v: number, options?: Intl.NumberFormatOptions) => formatNumber(v, ctx, options),
      percent: (ratio: number | null, fractionDigits?: number) => formatPercent(ratio, ctx, fractionDigits),
      relative: (v: string | number | Date) => formatRelative(v, ctx),
    };
  }, [locale, timeZone]);
}
