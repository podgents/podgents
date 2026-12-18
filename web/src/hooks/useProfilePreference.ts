import { useCallback, useState } from "react";
import type { ApiFailure } from "@/lib/errors";
import { useI18n } from "@/lib/i18n";
import type { Locale } from "@/lib/messages";
import { useOptionalSession } from "@/lib/session";
import { usePreferences } from "@/providers/preferences";
import { toApiFailure } from "./useAsyncResource";

function useProfileField<T>(cur: T, apply: (next: T) => void, field: "locale" | "timezone") {
  const session = useOptionalSession(), [saving, setSaving] = useState(false), [failure, setFailure] = useState<ApiFailure | null>(null);
  const set = useCallback(async (next: T) => {
    if (next === cur || saving) return;
    setFailure(null); apply(next);
    if (session?.status !== "authenticated" || !session.token) return;
    setSaving(true);
    try { await session.updateProfile({ [field]: next }); } catch (err) { apply(cur); setFailure(toApiFailure(err)); } finally { setSaving(false); }
  }, [cur, saving, session, apply, field]);
  return { set, saving, failure, clearFailure: () => setFailure(null) };
}
export function useLocalePreference() { const { locale, available, setLocale } = useI18n(), f = useProfileField<Locale>(locale, setLocale, "locale"); return { locale, available, setLocale: f.set, saving: f.saving, failure: f.failure, clearFailure: f.clearFailure }; }
export function useTimeZonePreference() { const { timeZone, setTimeZone } = usePreferences(), f = useProfileField<string>(timeZone, setTimeZone, "timezone"); return { timeZone, setTimeZone: f.set, saving: f.saving, failure: f.failure, clearFailure: f.clearFailure }; }
