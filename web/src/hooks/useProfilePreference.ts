import { useCallback, useState } from "react";

import { ApiFailure } from "@/lib/errors";
import { useI18n } from "@/lib/i18n";
import type { Locale } from "@/lib/messages";
import { useOptionalSession } from "@/lib/session";
import { usePreferences } from "@/providers/preferences";

function toFailure(error: unknown): ApiFailure {
  if (error instanceof ApiFailure) return error;
  return new ApiFailure({
    code: "unavailable",
    message_key: "error.unavailable",
    retryable: true,
    schema_version: "v1",
    details: {},
  });
}

/**
 * Language preference: persisted per user by the server via `PATCH /me` after login;
 * reverts to the previous value on failure so the UI never diverges from the saved account state.
 */
export function useLocalePreference() {
  const { locale, available, setLocale } = useI18n();
  const session = useOptionalSession();
  const [saving, setSaving] = useState(false);
  const [failure, setFailure] = useState<ApiFailure | null>(null);

  const change = useCallback(
    async (next: Locale) => {
      if (next === locale || saving) return;
      const previous = locale;
      setFailure(null);
      setLocale(next);
      if (session?.status !== "authenticated" || !session.token) return;
      setSaving(true);
      try {
        await session.updateProfile({ locale: next });
      } catch (error) {
        setLocale(previous);
        setFailure(toFailure(error));
      } finally {
        setSaving(false);
      }
    },
    [locale, saving, session, setLocale],
  );

  return { locale, available, setLocale: change, saving, failure, clearFailure: () => setFailure(null) };
}

/** Time zone preference: saved per user like the locale; display uses local state while storage and requests stay UTC. */
export function useTimeZonePreference() {
  const { timeZone, setTimeZone } = usePreferences();
  const session = useOptionalSession();
  const [saving, setSaving] = useState(false);
  const [failure, setFailure] = useState<ApiFailure | null>(null);

  const change = useCallback(
    async (next: string) => {
      if (next === timeZone || saving) return;
      const previous = timeZone;
      setFailure(null);
      setTimeZone(next);
      if (session?.status !== "authenticated" || !session.token) return;
      setSaving(true);
      try {
        await session.updateProfile({ timezone: next });
      } catch (error) {
        setTimeZone(previous);
        setFailure(toFailure(error));
      } finally {
        setSaving(false);
      }
    },
    [timeZone, saving, session, setTimeZone],
  );

  return { timeZone, setTimeZone: change, saving, failure, clearFailure: () => setFailure(null) };
}
