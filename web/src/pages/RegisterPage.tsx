import { useEffect, useState, type FormEvent, type ReactNode } from "react";
import { ArrowLeft, UserPlus } from "lucide-react";

import { ErrorNotice } from "@/components/ErrorNotice";
import { LogoMark } from "@/components/brand/Logo";
import { Gent } from "@/components/gent/Gent";
import { MosaicSpinner } from "@/components/gent/MosaicSpinner";
import { MIN_ACTION_MS, useMinimumVisible } from "@/hooks/useMinimumVisible";
import { Button } from "@/components/ui/button";
import { Card } from "@/components/ui/card";
import { FormField } from "@/components/ui/form-field";
import { Input } from "@/components/ui/input";
import { Segmented } from "@/components/ui/segmented";
import { InlineState } from "@/components/ui/state-panel";
import type { Plane } from "@/hooks/useControlPlane";
import { listLoginProviders, register, requestEmailCode } from "@/lib/api";
import { ApiFailure } from "@/lib/errors";
import type { LoginProviders } from "@/lib/identity";
import { useI18n } from "@/lib/i18n";
import { navigate } from "@/lib/router";
import { readPendingInvitation } from "@/lib/pendingInvitation";
import { useSession } from "@/lib/session";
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

  function finish() {
    const pending = readPendingInvitation();
    navigate(pending ? `invite?token=${encodeURIComponent(pending)}` : "topics");
  }

  function asFailure(error: unknown): ApiFailure {
    return error instanceof ApiFailure
      ? error
      : new ApiFailure({
          code: "internal_error",
          message_key: "error.internal_error",
          retryable: true,
          schema_version: "v1",
          details: {},
        });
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
      setFailure(asFailure(error));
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
      setFailure(asFailure(error));
    } finally {
      setSubmitting(false);
    }
  }

  return (
    <Centered>
      <div className="mb-3 flex items-center justify-center gap-2">
        <LogoMark className="h-6 w-6" />
        <span className="text-body font-semibold text-ink">{t("app.name")}</span>
      </div>
      <Gent expression="happy" className="mx-auto w-16" />
      <h1 className="m-0 mt-3 text-heading font-bold text-ink">{t("login.registerTitle")}</h1>
      <p className="m-0 mt-2 text-body leading-relaxed text-ink-3">{t("login.registerBody")}</p>

      {allowed === false ? (
        <div className="mt-4">
          <InlineState kind="permission" title={t("login.registrationClosed")} />
        </div>
      ) : (
        <form onSubmit={submit} className="mt-4 flex flex-col gap-3 text-left">
          {passwordEnabled && emailEnabled ? (
            <Segmented
              size="sm"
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
          <FormField label={t("login.displayName")} htmlFor="register-name">
            <Input
              id="register-name"
              autoComplete="name"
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
                  className="text-small font-normal text-brand-500 hover:underline disabled:text-ink-4 disabled:no-underline"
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
                className="h-[42px] tracking-[0.3em]"
                placeholder={t("login.codePlaceholder")}
                value={code}
                onChange={(event) => setCode(event.target.value.replace(/\D/g, ""))}
                aria-invalid={Boolean(invalid)}
              />
            </FormField>
          ) : (
            <FormField label={t("login.password")} htmlFor="register-password" hint={t("login.passwordTooShort")}>
              <Input
                id="register-password"
                type="password"
                autoComplete="new-password"
                value={password}
                onChange={(event) => setPassword(event.target.value)}
                aria-invalid={Boolean(invalid)}
              />
            </FormField>
          )}
          {codeSent && method === "code" ? (
            <p className="m-0 text-small text-ink-3">{t("login.codeSent", { minutes: 10 })}</p>
          ) : null}
          {invalid ? <p className="m-0 text-small text-err">{invalid}</p> : null}
          {failure ? <ErrorNotice failure={failure} /> : null}
          <Button type="submit" variant="primary" size="lg" className="w-full" disabled={submittingVisible || allowed === null}>
            {submittingVisible ? <MosaicSpinner size={14} /> : <UserPlus className="ic" aria-hidden="true" />}
            {t("login.registerSubmit")}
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

export function Centered({ children }: { children: ReactNode }) {
  return (
    <div className="grid min-h-screen place-items-center bg-bg px-5 py-10">
      <Card className="w-full max-w-[420px] animate-pop px-7 py-8 text-center">{children}</Card>
    </div>
  );
}
