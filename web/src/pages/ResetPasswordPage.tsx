import { useState, type FormEvent } from "react";
import { ArrowLeft, KeyRound } from "lucide-react";

import { ErrorNotice } from "@/components/ErrorNotice";
import { AuthCardHeader, AuthCenteredShell, PasswordInput, asAuthFailure } from "@/components/auth/AuthShell";
import { MosaicSpinner } from "@/components/gent/MosaicSpinner";
import { Button } from "@/components/ui/button";
import { FieldGroup } from "@/components/ui/field";
import { FormField } from "@/components/ui/form-field";
import { InlineState } from "@/components/ui/state-panel";
import { MIN_ACTION_MS, useMinimumVisible } from "@/hooks/useMinimumVisible";
import { resetPassword } from "@/lib/api";
import { ApiFailure } from "@/lib/errors";
import { useI18n } from "@/lib/i18n";
import { navigate } from "@/lib/router";
import { useOptionalSession } from "@/lib/session";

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
      setFailure(asAuthFailure(error));
    } finally {
      setSubmitting(false);
    }
  }

  return (
    <AuthCenteredShell
      footer={
        <button
          type="button"
          onClick={() => navigate("login")}
          className="inline-flex items-center gap-1.5 rounded-pill px-3 py-1 text-small text-ink-3 transition-colors hover:bg-surface-2 hover:text-ink"
        >
          <ArrowLeft className="ic h-3.5 w-3.5" aria-hidden="true" />
          {t("login.backToLogin")}
        </button>
      }
    >
      <div className="flex flex-col gap-5">
        <AuthCardHeader
          title={t("login.resetTitle")}
          expression={done ? "happy" : failure || invalid || !token ? "worried" : "calm"}
        />

        {!token ? (
          <InlineState kind="notFound" title={t("login.resetMissingToken")} />
        ) : done ? (
          <div className="flex flex-col gap-3.5">
            <p className="m-0 rounded-xl bg-ok-bg px-3.5 py-2.5 text-body text-ok">{t("login.resetDone")}</p>
            <Button variant="primary" size="lg" className="h-11 w-full rounded-[10px]" onClick={() => navigate("login")}>
              {t("login.backToLogin")}
            </Button>
          </div>
        ) : (
          <form onSubmit={submit} className="flex flex-col gap-4" noValidate>
            <FieldGroup className="gap-3.5">
              <FormField label={t("login.newPassword")} htmlFor="reset-password">
                <PasswordInput
                  id="reset-password"
                  autoComplete="new-password"
                  placeholder={t("login.passwordTooShort")}
                  value={password}
                  onChange={setPassword}
                  invalid={Boolean(invalid)}
                />
              </FormField>
              <FormField label={t("login.confirmPassword")} htmlFor="reset-confirm">
                <PasswordInput
                  id="reset-confirm"
                  autoComplete="new-password"
                  value={confirm}
                  onChange={setConfirm}
                  invalid={Boolean(invalid)}
                />
              </FormField>
            </FieldGroup>

            {invalid ? <p className="m-0 text-small text-err">{invalid}</p> : null}
            {failure ? <ErrorNotice failure={failure} /> : null}

            <Button
              type="submit"
              variant="primary"
              size="lg"
              className="h-11 w-full rounded-[10px]"
              disabled={submittingVisible}
            >
              {submittingVisible ? <MosaicSpinner size={14} /> : <KeyRound className="ic" aria-hidden="true" />}
              {t("login.resetSubmit")}
            </Button>
          </form>
        )}
      </div>
    </AuthCenteredShell>
  );
}
