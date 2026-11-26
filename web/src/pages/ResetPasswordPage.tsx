import { useState, type FormEvent } from "react";
import { ArrowLeft, KeyRound } from "lucide-react";

import { ErrorNotice } from "@/components/ErrorNotice";
import { Gent } from "@/components/gent/Gent";
import { MosaicSpinner } from "@/components/gent/MosaicSpinner";
import { MIN_ACTION_MS, useMinimumVisible } from "@/hooks/useMinimumVisible";
import { Button } from "@/components/ui/button";
import { FormField } from "@/components/ui/form-field";
import { Input } from "@/components/ui/input";
import { InlineState } from "@/components/ui/state-panel";
import { resetPassword } from "@/lib/api";
import { ApiFailure } from "@/lib/errors";
import { useI18n } from "@/lib/i18n";
import { navigate } from "@/lib/router";
import { useOptionalSession } from "@/lib/session";
import { Centered } from "@/pages/RegisterPage";

/**
 * Sets a new password with the one-time token from the email.
 * On success the server revokes every session of the account; this page does not sign in.
 */
export function ResetPasswordPage({ baseUrl, token }: { baseUrl: string; token: string | null }) {
  const { t } = useI18n();
  const session = useOptionalSession();
  const [password, setPassword] = useState("");
  const [confirm, setConfirm] = useState("");
  const [submitting, setSubmitting] = useState(false);
  // Minimum visible time for the submit spinner.
  const submittingVisible = useMinimumVisible(submitting, MIN_ACTION_MS);
  const [done, setDone] = useState(false);
  const [invalid, setInvalid] = useState<string | null>(null);
  const [failure, setFailure] = useState<ApiFailure | null>(null);

  async function submit(event: FormEvent) {
    event.preventDefault();
    if (submitting || !token) return;
    if (password.length < 8) {
      setInvalid(t("login.passwordTooShort"));
      return;
    }
    if (password !== confirm) {
      setInvalid(t("login.passwordMismatch"));
      return;
    }
    setInvalid(null);
    setFailure(null);
    setSubmitting(true);
    try {
      await resetPassword({ baseUrl }, token, password);
      // The server revoked all sessions; clear locally so this tab cannot return with an old token.
      await session?.signOut();
      setDone(true);
    } catch (error) {
      setFailure(
        error instanceof ApiFailure
          ? error
          : new ApiFailure({
              code: "internal_error",
              message_key: "error.internal_error",
              retryable: true,
              schema_version: "v1",
              details: {},
            }),
      );
    } finally {
      setSubmitting(false);
    }
  }

  return (
    <Centered>
      <Gent expression={done ? "happy" : "calm"} className="mx-auto w-16" />
      <h1 className="m-0 mt-3 text-heading font-bold text-ink">{t("login.resetTitle")}</h1>
      <p className="m-0 mt-2 text-body leading-relaxed text-ink-3">{t("login.resetBody")}</p>

      {!token ? (
        <div className="mt-4">
          <InlineState kind="notFound" title={t("login.resetMissingToken")} />
        </div>
      ) : done ? (
        <div className="mt-4 flex flex-col gap-3">
          <p className="m-0 rounded-lg bg-ok-bg px-3 py-2.5 text-body text-ok">{t("login.resetDone")}</p>
          <Button variant="primary" size="lg" className="w-full" onClick={() => navigate("login")}>
            {t("login.backToLogin")}
          </Button>
        </div>
      ) : (
        <form onSubmit={submit} className="mt-4 flex flex-col gap-3 text-left">
          <FormField label={t("login.newPassword")} htmlFor="reset-password">
            <Input
              id="reset-password"
              type="password"
              autoComplete="new-password"
              value={password}
              onChange={(event) => setPassword(event.target.value)}
              aria-invalid={Boolean(invalid)}
            />
          </FormField>
          <FormField label={t("login.confirmPassword")} htmlFor="reset-confirm">
            <Input
              id="reset-confirm"
              type="password"
              autoComplete="new-password"
              value={confirm}
              onChange={(event) => setConfirm(event.target.value)}
              aria-invalid={Boolean(invalid)}
            />
          </FormField>
          {invalid ? <p className="m-0 text-small text-err">{invalid}</p> : null}
          {failure ? <ErrorNotice failure={failure} /> : null}
          <Button type="submit" variant="primary" size="lg" className="w-full" disabled={submittingVisible}>
            {submittingVisible ? <MosaicSpinner size={14} /> : <KeyRound className="ic" aria-hidden="true" />}
            {t("login.resetSubmit")}
          </Button>
        </form>
      )}

      <button
        type="button"
        onClick={() => navigate("login")}
        className="mt-4 inline-flex items-center gap-1.5 text-small text-ink-3 hover:text-ink"
      >
        <ArrowLeft className="ic h-3.5 w-3.5" aria-hidden="true" />
        {t("login.backToLogin")}
      </button>
    </Centered>
  );
}
