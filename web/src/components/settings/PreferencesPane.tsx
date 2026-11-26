import { useMemo, useState } from "react";
import { Globe } from "lucide-react";

import { ErrorNotice } from "@/components/ErrorNotice";
import { AvatarPicker } from "@/components/avatars/AvatarPicker";
import { UserInitial } from "@/components/avatars/UserAvatar";
import { AgentAvatar } from "@/components/gent/AgentPresence";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card";
import { FormField } from "@/components/ui/form-field";
import { Input } from "@/components/ui/input";
import { Select, SelectContent, SelectGroup, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select";
import { Segmented } from "@/components/ui/segmented";
import { Switch } from "@/components/ui/switch";
import { useToast } from "@/components/ui/toast";
import { useFormat } from "@/lib/useFormat";
import { listTimeZones } from "@/lib/format";
import { useLocalePreference, useTimeZonePreference } from "@/hooks/useProfilePreference";
import { useI18n } from "@/lib/i18n";
import { LOCALE_LABEL } from "@/lib/messages";
import { ApiFailure } from "@/lib/errors";
import { useSession } from "@/lib/session";
import { usePreferences } from "@/providers/preferences";

/** Accounts pick from the global avatar pool (presets, icons, emoji); uploads belong to a workspace. */
const ACCOUNT_AVATAR_SOURCES = ["presets", "icons", "emoji"] as const;

/**
 * Personal preferences (first screen of the prototype settings page).
 *
 * Profile (avatar + display name), language and time zone are written back to the account
 * after login (`PATCH /me`), so they survive refresh and workspace switches; theme and
 * reduced motion are display preferences for this device and stay local.
 */
export function PreferencesPane() {
  const { t } = useI18n();
  const locale = useLocalePreference();
  const time = useTimeZonePreference();
  const { theme, setTheme, motion, reduceMotion, setReduceMotion } = usePreferences();
  const format = useFormat();
  const zones = useMemo(() => listTimeZones(time.timeZone), [time.timeZone]);
  const now = useMemo(() => new Date(), []);

  return (
    <>
      {locale.failure ? <ErrorNotice failure={locale.failure} /> : null}
      {time.failure ? <ErrorNotice failure={time.failure} /> : null}

      <DisplayNameCard />

      <Card>
        <CardHeader>
          <CardTitle>{t("settings.language.section")}</CardTitle>
        </CardHeader>
        <CardContent className="flex flex-col gap-4.5">
          <div className="flex flex-col gap-3 desk:flex-row desk:items-start desk:gap-4">
            <div className="min-w-0 flex-1">
              <b className="block text-body text-ink">{t("settings.language.title")}</b>
              <p className="m-0 mt-0.5 text-small text-ink-3">{t("settings.language.hint")}</p>
            </div>
            <div className="flex-none">
              <Segmented
                value={locale.locale}
                options={locale.available.map((value) => ({ value, label: LOCALE_LABEL[value] }))}
                onValueChange={(value) => void locale.setLocale(value)}
                label={t("settings.language.title")}
              />
            </div>
          </div>

          <div className="flex flex-col gap-3 desk:flex-row desk:items-start desk:gap-4">
            <div className="min-w-0 flex-1">
              <b className="block text-body text-ink">{t("settings.timezone.title")}</b>
              <p className="m-0 mt-0.5 text-small text-ink-3">{t("settings.timezone.hint")}</p>
            </div>
            <div className="w-full flex-none desk:w-[300px]">
              <FormField htmlFor="settings-timezone">
                <Select value={time.timeZone} onValueChange={(next) => void time.setTimeZone(next)}>
                  <SelectTrigger id="settings-timezone">
                    <SelectValue />
                  </SelectTrigger>
                  <SelectContent>
                    <SelectGroup>
                      {zones.map((zone) => (
                        <SelectItem key={zone} value={zone}>
                          {zone}
                        </SelectItem>
                      ))}
                    </SelectGroup>
                  </SelectContent>
                </Select>
              </FormField>
              <div className="mt-1.5 flex flex-wrap items-center gap-x-1.5 gap-y-0.5 text-tiny text-ink-3">
                <Globe className="ic h-3.5 w-3.5 flex-none" aria-hidden="true" />
                <span className="whitespace-nowrap font-mono">{format.zoneLabel}</span>
                <span>·</span>
                <span className="whitespace-nowrap font-mono">{format.dateTime(now)}</span>
              </div>
            </div>
          </div>
        </CardContent>
      </Card>

      <Card>
        <CardHeader>
          <CardTitle>{t("settings.appearance.title")}</CardTitle>
        </CardHeader>
        <CardContent className="flex flex-col gap-4.5">
          <div className="flex flex-col gap-3 desk:flex-row desk:items-start desk:gap-4">
            <div className="min-w-0 flex-1">
              <b className="block text-body text-ink">{t("settings.theme.title")}</b>
            </div>
            <div className="flex-none">
              <Segmented
                value={theme}
                options={[
                  { value: "light", label: t("settings.theme.light") },
                  { value: "dark", label: t("settings.theme.dark") },
                  { value: "system", label: t("settings.theme.system") },
                ]}
                onValueChange={(value) => setTheme(value)}
                label={t("settings.theme.title")}
              />
            </div>
          </div>

          <div className="flex flex-wrap items-center gap-4">
            <div className="min-w-0 flex-1">
              <b className="block text-body text-ink">{t("settings.motion.title")}</b>
            </div>
            <div className="mr-2 flex items-center gap-3.5">
              <AgentAvatar who="beacon" size={34} state="thinking" still={reduceMotion} />
              <AgentAvatar who="forge" size={34} state="working" still={reduceMotion} showRing={!reduceMotion} />
            </div>
            <Switch
              checked={reduceMotion}
              onCheckedChange={setReduceMotion}
              aria-label={t("settings.motion.title")}
              aria-describedby="motion-state"
            />
          </div>
          <p id="motion-state" className="m-0 text-tiny text-ink-4" aria-live="polite">
            {motion === "reduced" ? t("settings.motion.active") : ""}
          </p>
        </CardContent>
      </Card>
    </>
  );
}

/**
 * Display name: only the owner can change it, via `PATCH /me`; after saving,
 * the session and message author names refresh together. Empty or overlong
 * values are treated as server validation failures, keeping the input and
 * showing the reason inline.
 */
function DisplayNameCard() {
  const { t } = useI18n();
  const session = useSession();
  const { toast } = useToast();
  const current = session.user?.display_name ?? "";
  const savedAvatar = session.user?.avatar ?? "";
  const [value, setValue] = useState(current);
  const [avatar, setAvatar] = useState(savedAvatar);
  const [saving, setSaving] = useState(false);
  const [error, setError] = useState<string | null>(null);

  // Follow profile updates made elsewhere (e.g. session reload after switching workspace).
  const [syncedFrom, setSyncedFrom] = useState(current);
  if (current !== syncedFrom) {
    setSyncedFrom(current);
    setValue(current);
    setAvatar(savedAvatar);
  }

  const dirty = value.trim() !== current.trim() || avatar !== savedAvatar;
  const submit = async () => {
    const next = value.trim();
    if (next.length === 0) {
      setError(t("settings.name.empty"));
      return;
    }
    if (next.length > 80) {
      setError(t("settings.name.tooLong"));
      return;
    }
    setSaving(true);
    setError(null);
    try {
      await session.updateProfile({ display_name: next, avatar });
      toast({ message: t("settings.profile.saved") });
    } catch (failure) {
      if (failure instanceof ApiFailure && failure.code === "invalid_argument") {
        setError(t(failure.details?.field === "display_name" ? "settings.name.tooLong" : failure.messageKey));
      } else {
        setError(t(failure instanceof ApiFailure ? failure.messageKey : "error.unavailable"));
      }
    } finally {
      setSaving(false);
    }
  };

  return (
    <Card>
      <CardHeader>
        <CardTitle>{t("settings.profile.title")}</CardTitle>
      </CardHeader>
      <CardContent>
        <div className="flex flex-col gap-4 desk:flex-row desk:items-start">
          <AvatarPicker
            value={avatar}
            name={current}
            fallback={<UserInitial name={current} color={session.user?.avatar_color} size={44} />}
            onChange={setAvatar}
            size="lg"
            shape="circle"
            sources={ACCOUNT_AVATAR_SOURCES}
            disabled={saving}
          />
          <div className="min-w-0 flex-1">
            <b className="block text-body text-ink">{t("settings.name.title")}</b>
            <p className="m-0 mt-0.5 text-small text-ink-3">{t("settings.name.hint")}</p>
          </div>
          <div className="w-full flex-none desk:w-[300px]">
            <FormField htmlFor="settings-display-name">
              <Input
                id="settings-display-name"
                value={value}
                maxLength={120}
                onChange={(event) => {
                  setValue(event.target.value);
                  setError(null);
                }}
                aria-invalid={Boolean(error)}
                aria-describedby={error ? "settings-display-name-error" : undefined}
              />
            </FormField>
            {error ? (
              <p id="settings-display-name-error" className="m-0 mt-1 text-tiny text-err" role="alert">
                {error}
              </p>
            ) : null}
            <div className="mt-2 flex justify-end">
              <Button size="sm" variant="primary" onClick={() => void submit()} disabled={!dirty || saving}>
                {saving ? t("common.saving") : t("common.save")}
              </Button>
            </div>
          </div>
        </div>
      </CardContent>
    </Card>
  );
}

