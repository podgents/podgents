import { useEffect, useState, type FormEvent } from "react";
import { ArrowLeft, UserPlus } from "lucide-react";

import { ErrorNotice } from "@/components/ErrorNotice";
import { AuthCardHeader, AuthSplitShell, PasswordInput, asAuthFailure } from "@/components/auth/AuthShell";
import { MosaicSpinner } from "@/components/gent/MosaicSpinner";
import { Button } from "@/components/ui/button";
import { FieldGroup } from "@/components/ui/field";
import { FormField } from "@/components/ui/form-field";
import { Input } from "@/components/ui/input";
import { Segmented } from "@/components/ui/segmented";
import { InlineState } from "@/components/ui/state-panel";
import type { Plane } from "@/hooks/useControlPlane";
import { MIN_ACTION_MS, useMinimumVisible } from "@/hooks/useMinimumVisible";
import { listLoginProviders, register, requestEmailCode } from "@/lib/api";
import { ApiFailure } from "@/lib/errors";
import { desktopBridge } from "@/lib/desktop";
import { useI18n } from "@/lib/i18n";
import type { LoginProviders } from "@/lib/identity";
import { readPendingInvitation } from "@/lib/pendingInvitation";
import { navigate } from "@/lib/router";
import { useSession } from "@/lib/session";
import { ServerContactPage } from "@/pages/ServerContactPage";
import { detectTimeZone } from "@/providers/preferences";

/**
 * Creates an account without creating a workspace.
 *
 * Email can be owned by a password or proven with a one-time code; both paths require
 * self sign-up to be open. With sign-up disabled the page asks for an invitation
 * instead of a doomed submit button.
 */
export function RegisterPage({ plane }: { plane: Plane }) {
  const { t, locale } = useI18n();
  const session = useSession();
  const [allowed, setAllowed] = useState<boolean | null>(null);
  const [providers, setProviders] = useState<LoginProviders | null>(null);
  const [method, setMethod] = useState<"password" | "code">("password");
  const [displayName, setDisplayName] = useState("");
  const [email, setEmail] = useState("");
  const [password, setPassword] = useState("");
  const [code, setCode] = useState("");
  const [codeSent, setCodeSent] = useState(false);
  const [sendingCode, setSendingCode] = useState(false);
  const [resendLeft, setResendLeft] = useState(0);
  const sendingVisible = useMinimumVisible(sendingCode, MIN_ACTION_MS);
  const [submitting, setSubmitting] = useState(false);
  // Minimum visible time for the submit spinner.
  const submittingVisible = useMinimumVisible(submitting, MIN_ACTION_MS);
  const [failure, setFailure] = useState<ApiFailure | null>(null);
  const [invalid, setInvalid] = useState<string | null>(null);

  useEffect(() => {
    const controller = new AbortController();
    listLoginProviders({ baseUrl: plane.baseUrl }, controller.signal)
      .then((result) => {
        setProviders(result);
        setAllowed(Boolean(result.registration));
        if (!result.providers.includes("password") && result.providers.includes("email")) {
          setMethod("code");
        }
      })
      .catch(() => {
        const features = plane.meta.meta?.features ?? {};
        const passwordEnabled = Boolean(features.password_login);
        const emailEnabled = Boolean(features.email_login);
        setProviders({
          providers: [...(passwordEnabled ? (["password"] as const) : []), ...(emailEnabled ? (["email"] as const) : [])],
        });
        setAllowed(passwordEnabled || emailEnabled);
        if (!passwordEnabled && emailEnabled) setMethod("code");
      });
    return () => controller.abort();
  }, [plane.baseUrl, plane.meta.meta]);

  useEffect(() => {
    if (resendLeft <= 0) return;
    const timer = window.setTimeout(() => setResendLeft((seconds) => Math.max(0, seconds - 1)), 1000);
    return () => window.clearTimeout(timer);
  }, [resendLeft]);

  const passwordEnabled = providers ? providers.providers.includes("password") : true;
  const emailEnabled = Boolean(providers?.providers.includes("email"));
  const desktop = desktopBridge();

  if (!desktop && plane.meta.meta === null && plane.meta.failure !== null && !plane.meta.loading) {
    return <ServerContactPage meta={plane.meta.meta} onRetry={() => plane.meta.reload()} retrying={plane.meta.loading} />;
  }

  function finish() {
    const pending = readPendingInvitation();
    navigate(pending ? `invite?token=${encodeURIComponent(pending)}` : "topics");
  }

  async function sendCode() {
    if (sendingCode || resendLeft > 0) return;
    if (!email.trim()) {
      setInvalid(t("login.emailRequired"));
      return;
    }
    setInvalid(null);
    setFailure(null);
    setSendingCode(true);
    try {
      const result = await requestEmailCode({ baseUrl: plane.baseUrl }, email.trim());
      setCodeSent(true);
      setResendLeft(result.resend_after_seconds ?? 60);
    } catch (error) {
      setFailure(asAuthFailure(error));
    } finally {
      setSendingCode(false);
    }
  }

  async function submit(event: FormEvent) {
    event.preventDefault();
    if (submitting) return;
    if (!displayName.trim() || !email.trim()) {
      setInvalid(t("newWorkspace.nameRequired"));
      return;
    }
    if (method === "password" && password.length < 8) {
      setInvalid(t("login.passwordTooShort"));
      return;
    }
    if (method === "code" && code.trim().length !== 6) {
      setInvalid(t("login.codeRequired"));
      return;
    }
    setInvalid(null);
    setFailure(null);
    setSubmitting(true);
    try {
      if (method === "code") {
        await session.login("email", {
          email: email.trim(),
          code: code.trim(),
          display_name: displayName.trim(),
          locale,
          timezone: detectTimeZone(),
        });
      } else {
        const result = await register(
          { baseUrl: plane.baseUrl },
          {
            email: email.trim(),
            password,
            display_name: displayName.trim(),
            locale,
            timezone: detectTimeZone(),
          },
        );
        await session.adoptSession(result.token);
      }
      finish();
    } catch (error) {
      setFailure(asAuthFailure(error));
    } finally {
      setSubmitting(false);
    }
  }

  return (
    <AuthSplitShell mode="register">
      <div className="flex flex-col gap-5">
        <AuthCardHeader
          title={t("login.registerTitle")}
          expression={submittingVisible ? "thinking" : failure || invalid || allowed === false ? "worried" : "happy"}
        />

        {allowed === false ? (
          <InlineState kind="permission" title={t("login.registrationClosed")} />
        ) : (
          <form onSubmit={submit} className="flex flex-col gap-4" noValidate>
            {passwordEnabled && emailEnabled ? (
              <Segmented
                size="sm"
                className="grid w-full grid-cols-2"
                value={method}
                options={[
                  { value: "password", label: t("login.method.password") },
                  { value: "code", label: t("login.method.code") },
                ]}
                onValueChange={(value) => {
                  setMethod(value);
                  setInvalid(null);
                  setFailure(null);
                }}
                label={t("login.registerMethod")}
              />
            ) : null}

            <FieldGroup className="gap-3.5">
              <FormField label={t("login.displayName")} htmlFor="register-name">
                <Input
                  id="register-name"
                  autoComplete="name"
                  className="h-11"
                  value={displayName}
                  maxLength={80}
                  onChange={(event) => setDisplayName(event.target.value)}
                />
              </FormField>

              <FormField label={t("login.email")} htmlFor="register-email">
                <Input
                  id="register-email"
                  type="email"
                  inputMode="email"
                  autoComplete="email"
                  className="h-11"
                  placeholder={t("login.emailPlaceholder")}
                  value={email}
                  onChange={(event) => {
                    setEmail(event.target.value);
                    if (codeSent) {
                      setCodeSent(false);
                      setCode("");
                    }
                  }}
                  aria-invalid={Boolean(failure || invalid)}
                />
              </FormField>

              {method === "code" ? (
                <FormField
                  label={t("login.code")}
                  htmlFor="register-code"
                  aside={
                    <button
                      type="button"
                      onClick={() => void sendCode()}
                      disabled={sendingCode || resendLeft > 0}
                      className="text-small font-medium text-brand-500 hover:underline disabled:text-ink-4 disabled:no-underline"
                    >
                      {sendingVisible
                        ? t("login.sendingCode")
                        : resendLeft > 0
                          ? t("login.resendIn", { seconds: resendLeft })
                          : codeSent
                            ? t("login.resendCode")
                            : t("login.sendCode")}
                    </button>
                  }
                >
                  <Input
                    id="register-code"
                    inputMode="numeric"
                    autoComplete="one-time-code"
                    maxLength={6}
                    className="h-11 font-mono tracking-[0.3em]"
                    placeholder={t("login.codePlaceholder")}
                    value={code}
                    onChange={(event) => setCode(event.target.value.replace(/\D/g, ""))}
                    aria-invalid={Boolean(invalid)}
                  />
                </FormField>
              ) : (
                <FormField label={t("login.password")} htmlFor="register-password">
                  <PasswordInput
                    id="register-password"
                    autoComplete="new-password"
                    placeholder={t("login.passwordTooShort")}
                    value={password}
                    onChange={setPassword}
                    invalid={Boolean(invalid)}
                  />
                </FormField>
              )}
            </FieldGroup>

            {codeSent && method === "code" ? (
              <p className="m-0 rounded-lg bg-ok-bg px-3 py-2 text-small text-ok">{t("login.codeSent", { minutes: 10 })}</p>
            ) : null}
            {invalid ? <p className="m-0 text-small text-err">{invalid}</p> : null}
            {failure ? <ErrorNotice failure={failure} /> : null}

            <Button
              type="submit"
              variant="primary"
              size="lg"
              className="h-11 w-full rounded-[10px] transition-transform duration-150 active:scale-[0.99]"
              disabled={submittingVisible || allowed === null}
            >
              {submittingVisible ? <MosaicSpinner size={14} /> : <UserPlus className="ic" aria-hidden="true" />}
              {t("login.registerSubmit")}
            </Button>
          </form>
        )}

        <div className="flex flex-wrap items-center justify-center gap-1.5 border-t border-line-soft pt-4 text-small text-ink-3">
          <span>{t("login.haveAccount")}</span>
          <button
            type="button"
            onClick={() => navigate("login")}
            className="inline-flex items-center gap-1 font-semibold text-brand-500 transition-colors hover:text-brand-600 hover:underline"
          >
            <ArrowLeft className="ic h-3.5 w-3.5" aria-hidden="true" />
            {t("login.backToLogin")}
          </button>
        </div>
      </div>
    </AuthSplitShell>
  );
}
