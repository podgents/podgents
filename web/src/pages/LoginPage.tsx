import { useEffect, useMemo, useState, type FormEvent } from "react";
import { ArrowRight, CircleCheck, MessagesSquare, Plug, Rocket } from "lucide-react";

import { ErrorNotice } from "@/components/ErrorNotice";
import { InlineState } from "@/components/ui/state-panel";
import { LogoMark } from "@/components/brand/Logo";
import { AgentAvatar } from "@/components/gent/AgentPresence";
import { Gent } from "@/components/gent/Gent";
import { GentFigure } from "@/components/gent/GentFigure";
import { MosaicSpinner } from "@/components/gent/MosaicSpinner";
import { MIN_ACTION_MS, useMinimumVisible } from "@/hooks/useMinimumVisible";
import { Button } from "@/components/ui/button";
import { FormField } from "@/components/ui/form-field";
import { Input } from "@/components/ui/input";
import { Segmented } from "@/components/ui/segmented";
import { ForgotPasswordDialog } from "@/components/settings/ForgotPasswordDialog";
import type { Plane } from "@/hooks/useControlPlane";
import { listLoginProviders, randomState, requestEmailCode } from "@/lib/api";
import { saveCliPairingIntent, type CliPairingIntent } from "@/lib/cliPairing";
import { desktopBridge } from "@/lib/desktop";
import { ApiFailure } from "@/lib/errors";
import { useLocalePreference } from "@/hooks/useProfilePreference";
import { detectTimeZone } from "@/providers/preferences";
import { LOCALE_LABEL } from "@/lib/messages";
import { navigate } from "@/lib/router";
import { readPendingInvitation } from "@/lib/pendingInvitation";
import { useI18n } from "@/lib/i18n";
import { useSession } from "@/lib/session";
import { cn } from "@/lib/cn";
import type { LoginProvider, LoginProviders, OAuthProviderInfo } from "@/lib/identity";

const OAUTH_STATE_KEY = "podgents.oauthState";

/**
 * Sign-in page.
 *
 * - Methods come from `GET /auth/login/providers`: password, OAuth, password reset and self sign-up
 *   appear only when the instance supports them.
 * - OAuth jumps to the provider and returns to `#/login/oauth/{provider}` with a code;
 *   a method announced without an authorization entry point reports a config gap instead of a dead button.
 * - Failures keep the input and show the stable error code in place.
 */
export function LoginPage({
  plane,
  onAuthenticated,
  cliPairing,
}: {
  plane: Plane;
  onAuthenticated?: () => void;
  /** Carried in from `#/cli-login` so an OAuth return lands back on the pairing page. */
  cliPairing?: CliPairingIntent;
}) {
  const { t } = useI18n();
  const { locale, available, setLocale } = useLocalePreference();
  const session = useSession();
  const [email, setEmail] = useState("");
  const [password, setPassword] = useState("");
  // Email can be proven either by password or by a one-time code.
  const [method, setMethod] = useState<"password" | "code">("password");
  const [code, setCode] = useState("");
  const [codeSent, setCodeSent] = useState(false);
  const [sendingCode, setSendingCode] = useState(false);
  const [resendLeft, setResendLeft] = useState(0);
  const sendingVisible = useMinimumVisible(sendingCode, MIN_ACTION_MS);
  const [submitting, setSubmitting] = useState(false);
  // Minimum visible time for the submit spinner.
  const submittingVisible = useMinimumVisible(submitting, MIN_ACTION_MS);
  const [failure, setFailure] = useState<ApiFailure | null>(null);
  const [notice, setNotice] = useState<string | null>(null);
  const [providers, setProviders] = useState<LoginProviders | null>(null);
  const [forgotOpen, setForgotOpen] = useState(false);

  const meta = plane.meta.meta;
  const baseUrl = plane.baseUrl;
  const desktop = desktopBridge();
  const downloadUrl = meta?.desktop_download_url;

  useEffect(() => {
    const controller = new AbortController();
    setProviders(null);
    listLoginProviders({ baseUrl }, controller.signal)
      .then((result) => setProviders(result))
      .catch(() => {
        // With the endpoint unavailable, render from meta capabilities without blocking password sign-in.
        const features = meta?.features ?? {};
        const list: LoginProvider[] = [];
        if (features.password_login !== false) list.push("password");
        if (features.email_login) list.push("email");
        if (features.github_login) list.push("github");
        if (features.gitlab_login) list.push("gitlab");
        if (features.google_login) list.push("google");
        setProviders({ providers: list, forgot_password: Boolean(meta?.features.forgot_password) });
      });
    return () => controller.abort();
  }, [baseUrl, meta]);

  const oauth = useMemo(() => providers?.oauth ?? [], [providers?.oauth]);
  const oauthEnabled = (provider: string) => Boolean(providers?.providers.includes(provider as LoginProvider));
  const passwordEnabled = Boolean(providers?.providers.includes("password"));
  const emailCodeEnabled = Boolean(providers?.providers.includes("email"));
  const oauthProviders = (["github", "gitlab", "google"] as const).filter((provider) => oauthEnabled(provider));

  // An instance may enable email codes only; start on the method that exists.
  useEffect(() => {
    if (providers && !providers.providers.includes("password") && providers.providers.includes("email")) {
      setMethod("code");
    }
  }, [providers]);

  useEffect(() => {
    if (resendLeft <= 0) return;
    const timer = window.setTimeout(() => setResendLeft((seconds) => Math.max(0, seconds - 1)), 1000);
    return () => window.clearTimeout(timer);
  }, [resendLeft]);
  const family = ["atlas", "pixel", "forge", "beacon", "quill"] as const;

  function finish() {
    const pending = readPendingInvitation();
    if (onAuthenticated) onAuthenticated();
    else navigate(pending ? `invite?token=${encodeURIComponent(pending)}` : "topics");
  }

  async function submit() {
    if (submitting) return;
    if (method === "code") {
      if (!email.trim() || code.trim().length !== 6) {
        setFailure(null);
        setNotice(t("login.codeRequired"));
        return;
      }
      setNotice(null);
      setFailure(null);
      setSubmitting(true);
      try {
        await session.login("email", {
          email: email.trim(),
          code: code.trim(),
          locale,
          timezone: detectTimeZone(),
        });
        finish();
      } catch (error) {
        setFailure(asFailure(error));
      } finally {
        setSubmitting(false);
      }
      return;
    }
    if (!email.trim() || !password) {
      setFailure(null);
      setNotice(t("login.passwordRequired"));
      return;
    }
    setNotice(null);
    setFailure(null);
    setSubmitting(true);
    try {
      await session.login("password", { email: email.trim(), password });
      finish();
    } catch (error) {
      setFailure(asFailure(error));
    } finally {
      setSubmitting(false);
    }
  }

  async function sendCode() {
    if (sendingCode || resendLeft > 0) return;
    if (!email.trim()) {
      setFailure(null);
      setNotice(t("login.emailRequired"));
      return;
    }
    setNotice(null);
    setFailure(null);
    setSendingCode(true);
    try {
      const result = await requestEmailCode({ baseUrl }, email.trim());
      setCodeSent(true);
      setResendLeft(result.resend_after_seconds ?? 60);
    } catch (error) {
      setFailure(asFailure(error));
    } finally {
      setSendingCode(false);
    }
  }

  function onPasswordSubmit(event: FormEvent) {
    event.preventDefault();
    void submit();
  }

  function startOAuth(info: OAuthProviderInfo) {
    const state = randomState();
    // The pairing intent must persist before leaving, because OAuth returns to /login/oauth/<provider>.
    if (cliPairing) saveCliPairingIntent(cliPairing);
    try {
      window.sessionStorage.setItem(OAUTH_STATE_KEY, JSON.stringify({ provider: info.provider, state }));
    } catch {
      setFailure(new ApiFailure({
        code: "unsupported",
        message_key: "error.unsupported",
        retryable: false,
        schema_version: "v1",
        details: { operation_id: "browser_oauth_state", reason: "storage_unavailable" },
      }));
      return;
    }
    const redirectUri = `${window.location.origin}${info.redirect_path}`;
    const target = new URL(info.authorize_url);
    target.searchParams.set("client_id", info.client_id);
    target.searchParams.set("redirect_uri", redirectUri);
    target.searchParams.set("scope", info.scopes.join(" "));
    target.searchParams.set("response_type", "code");
    target.searchParams.set("state", state);
    window.location.assign(target.toString());
  }

  const passwordEnabledOrUnknown = providers === null ? true : passwordEnabled;

  return (
    <div className="grid min-h-screen bg-surface desk:h-screen desk:grid-cols-[1.1fr_1fr] desk:overflow-hidden">
      <section className="relative hidden flex-col overflow-hidden border-r border-line bg-surface-2 px-[52px] pb-10 pt-10 desk:flex">
        {desktop ? (
          <div className="flex items-center gap-2.5 text-[17px] font-bold text-ink">
            <LogoMark className="h-7 w-7" />
            <span>{t("app.name")}</span>
          </div>
        ) : (
          <div className="flex items-center justify-between gap-4">
            <button
              type="button"
              onClick={() => navigate("")}
              className="flex items-center gap-2.5 text-[17px] font-bold text-ink transition-opacity hover:opacity-80"
            >
              <LogoMark className="h-7 w-7" />
              <span>{t("app.name")}</span>
            </button>
            <button
              type="button"
              onClick={() => navigate("docs")}
              className="text-small font-medium text-ink-3 transition-colors hover:text-ink"
            >
              {locale === "zh-CN" ? "产品文档" : "Docs"}
            </button>
          </div>
        )}

        <div className="flex flex-1 flex-col items-center justify-center gap-5.5">
          <GentFigure expression="happy" pose="wave" width={230} />
          <div className="flex gap-2.5">
            {family.map((who) => (
              <AgentAvatar key={who} who={who} size={38} still />
            ))}
          </div>
        </div>

        <div>
          <h1 className="mb-2.5 text-[32px] leading-[1.3] tracking-[-0.01em] text-ink">
            {t("login.headlineLead")}
            <em className="not-italic text-terra">{t("login.headlineAccent")}</em>
          </h1>
          <p className="m-0 max-w-[460px] text-base-lg leading-[1.75] text-ink-3">{t("login.heroBody")}</p>
          <div className="mt-5.5 flex gap-5.5 text-body text-ink-2">
            <span className="flex items-center gap-2">
              <MessagesSquare className="ic text-terra" aria-hidden="true" />
              {t("login.featureTopics")}
            </span>
            <span className="flex items-center gap-2">
              <Rocket className="ic text-terra" aria-hidden="true" />
              {t("login.featureDelivery")}
            </span>
            <span className="flex items-center gap-2">
              <CircleCheck className="ic text-terra" aria-hidden="true" />
              {t("login.featureTrace")}
            </span>
          </div>
        </div>
      </section>

      <section className="relative flex flex-col justify-center gap-4 px-6 py-10 desk:px-[max(60px,calc((100%-400px)/2))] desk:py-0">
        <div className="absolute right-6 top-6 flex items-center gap-2">
          <Segmented
            size="sm"
            value={locale}
            options={available.map((value) => ({ value, label: LOCALE_LABEL[value] }))}
            onValueChange={(value) => void setLocale(value)}
            label={t("settings.language.title")}
          />
        </div>

        <div className="flex items-center justify-between gap-2.5 desk:hidden">
          {desktop ? (
            <div className="flex items-center gap-2.5">
              <LogoMark className="h-7 w-7" />
              <span className="text-title-lg font-bold text-ink">{t("app.name")}</span>
            </div>
          ) : (
            <button
              type="button"
              onClick={() => navigate("")}
              className="flex items-center gap-2.5 text-title-lg font-bold text-ink"
            >
              <LogoMark className="h-7 w-7" />
              <span>{t("app.name")}</span>
            </button>
          )}
        </div>

        <div className="w-14">
          <Gent expression="wink" />
        </div>
        <div>
          <h2 className="m-0 text-display font-bold text-ink">{t("login.title")}</h2>
          <p className="m-0 mt-1.5 text-mini text-ink-3">{t("login.subtitle")}</p>
        </div>

        {meta === null ? (
          <InlineState kind="offline" title={t("login.instanceUnavailable")} body={t("error.unavailable")} />
        ) : null}

        {oauthProviders.length > 0 ? (
          <div className={cn("grid gap-2.5", oauthProviders.length >= 3 ? "grid-cols-3" : oauthProviders.length === 2 ? "grid-cols-2" : "grid-cols-1")}>
            {oauthProviders.map((provider) => (
              <OAuthButton
                key={provider}
                provider={provider}
                info={oauth.find((item) => item.provider === provider)}
                onStart={startOAuth}
                onMissing={() => setNotice(t("login.oauthUnavailable", { provider: t(`login.provider.${provider}`) }))}
              />
            ))}
          </div>
        ) : null}

        {oauthProviders.length > 0 && (passwordEnabledOrUnknown || emailCodeEnabled) ? (
          <div className="flex items-center gap-3 text-small text-ink-4">
            <span className="h-px flex-1 bg-line" />
            {t("login.or")}
            <span className="h-px flex-1 bg-line" />
          </div>
        ) : null}

        <form className="flex flex-col gap-4" onSubmit={onPasswordSubmit} noValidate>
          {emailCodeEnabled && passwordEnabledOrUnknown ? (
            <Segmented
              size="sm"
              value={method}
              options={[
                { value: "password", label: t("login.method.password") },
                { value: "code", label: t("login.method.code") },
              ]}
              onValueChange={(value) => {
                setMethod(value);
                setNotice(null);
                setFailure(null);
              }}
              label={t("login.method")}
            />
          ) : null}

          {passwordEnabledOrUnknown || emailCodeEnabled ? (
            <>
              <FormField label={t("login.email")} htmlFor="login-email">
                <Input
                  id="login-email"
                  type="email"
                  autoComplete="username"
                  inputMode="email"
                  className="h-[42px]"
                  placeholder={t("login.emailPlaceholder")}
                  value={email}
                  onChange={(event) => {
                    setEmail(event.target.value);
                    if (codeSent) {
                      setCodeSent(false);
                      setCode("");
                    }
                  }}
                  aria-invalid={Boolean(failure)}
                />
              </FormField>
              {method === "code" ? (
                <FormField
                  label={t("login.code")}
                  htmlFor="login-code"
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
                    id="login-code"
                    inputMode="numeric"
                    autoComplete="one-time-code"
                    maxLength={6}
                    className="h-[42px] tracking-[0.3em]"
                    placeholder={t("login.codePlaceholder")}
                    value={code}
                    onChange={(event) => setCode(event.target.value.replace(/\D/g, ""))}
                    aria-invalid={Boolean(failure)}
                  />
                </FormField>
              ) : (
                <FormField
                  label={t("login.password")}
                  htmlFor="login-password"
                  aside={
                    providers?.forgot_password ? (
                      <button
                        type="button"
                        onClick={() => setForgotOpen(true)}
                        className="text-small font-normal text-brand-500 hover:underline"
                      >
                        {t("login.forgot")}
                      </button>
                    ) : null
                  }
                >
                  <Input
                    id="login-password"
                    type="password"
                    autoComplete="current-password"
                    className="h-[42px]"
                    value={password}
                    onChange={(event) => setPassword(event.target.value)}
                    aria-invalid={Boolean(failure)}
                  />
                </FormField>
              )}
            </>
          ) : oauthProviders.length > 0 ? null : (
            <p className="m-0 text-body text-ink-3">{t("login.noProviders")}</p>
          )}

          {codeSent && method === "code" ? (
            <p className="m-0 text-small text-ink-3">{t("login.codeSent", { minutes: 10 })}</p>
          ) : null}
          {notice ? <InlineState kind="offline" title={notice} /> : null}
          {failure ? <ErrorNotice failure={failure} onRetry={() => void submit()} /> : null}

          {(method === "code" ? emailCodeEnabled : passwordEnabledOrUnknown) ? (
            <Button
              type="submit"
              variant="primary"
              size="lg"
              className="w-full"
              disabled={submittingVisible || (method === "code" && code.trim().length !== 6)}
            >
              {submittingVisible ? <MosaicSpinner size={14} label={t("login.submitting")} /> : null}
              {submittingVisible
                ? t("login.submitting")
                : method === "code" && providers?.registration
                  ? t("login.codeSubmit")
                  : t("login.submit")}
            </Button>
          ) : null}
        </form>

        <div className="flex flex-wrap items-center justify-center gap-1.5 text-small text-ink-3">
          <span>{t("login.noAccount")}</span>
          {providers?.registration ? (
            <button
              type="button"
              onClick={() => navigate("register")}
              className="inline-flex items-center gap-1 font-semibold text-terra-600 hover:underline"
            >
              {t("login.registerSubmit")}
              <ArrowRight className="ic h-3.5 w-3.5" aria-hidden="true" />
            </button>
          ) : (
            <span className="text-ink-4">{t("login.registrationClosed")}</span>
          )}
        </div>

        <div className="flex items-center justify-center gap-1.5 text-tiny text-ink-4">
          <Plug className="ic h-3.5 w-3.5" aria-hidden="true" />
          <span className="truncate" title={baseUrl || t("login.connectedTo", { host: window.location.host })}>
            {baseUrl ? t("login.connectedTo", { host: new URL(baseUrl, window.location.origin).host }) : window.location.host}
          </span>
          {desktop ? (
            <>
              <span aria-hidden="true">·</span>
              <span className="whitespace-nowrap">{t("desktop.version", { version: desktop.version })}</span>
            </>
          ) : downloadUrl ? (
            <>
              <span aria-hidden="true">·</span>
              <a href={downloadUrl} target="_blank" rel="noreferrer" className="whitespace-nowrap font-medium text-brand-500 hover:underline">
                {t("desktop.download")}
              </a>
            </>
          ) : null}
        </div>
      </section>

      <ForgotPasswordDialog open={forgotOpen} onClose={() => setForgotOpen(false)} baseUrl={baseUrl} />
    </div>
  );
}

function OAuthButton({
  provider,
  info,
  onStart,
  onMissing,
}: {
  provider: "github" | "gitlab" | "google";
  info?: OAuthProviderInfo;
  onStart: (info: OAuthProviderInfo) => void;
  onMissing: () => void;
}) {
  const { t } = useI18n();
  return (
    <Button
      size="lg"
      onClick={() => (info ? onStart(info) : onMissing())}
      aria-disabled={!info}
      title={info ? undefined : t("login.oauthUnavailable", { provider: t(`login.provider.${provider}`) })}
    >
      {provider === "github" ? <GitHubMark /> : provider === "gitlab" ? <GitLabMark /> : <GoogleMark />}
      {t(`login.provider.${provider}`)}
    </Button>
  );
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

function GoogleMark() {
  return (
    <svg className="ic" viewBox="0 0 48 48" aria-hidden="true">
      <path fill="#EA4335" d="M24 9.5c3.54 0 6.71 1.22 9.21 3.6l6.85-6.85C35.9 2.38 30.47 0 24 0 14.62 0 6.51 5.38 2.56 13.22l7.98 6.19C12.43 13.72 17.74 9.5 24 9.5z" />
      <path fill="#4285F4" d="M46.98 24.55c0-1.57-.15-3.09-.38-4.55H24v9.02h12.94c-.58 2.96-2.26 5.48-4.78 7.18l7.73 6c4.51-4.18 7.09-10.36 7.09-17.65z" />
      <path fill="#FBBC05" d="M10.53 28.59c-.48-1.45-.76-2.99-.76-4.59s.27-3.14.76-4.59l-7.98-6.19C.92 16.46 0 20.12 0 24s.92 7.54 2.56 10.78l7.97-6.19z" />
      <path fill="#34A853" d="M24 48c6.48 0 11.93-2.13 15.89-5.81l-7.73-6c-2.15 1.45-4.92 2.3-8.16 2.3-6.26 0-11.57-4.22-13.47-9.91l-7.98 6.19C6.51 42.62 14.62 48 24 48z" />
    </svg>
  );
}

function GitHubMark() {
  return (
    <svg className="ic" viewBox="0 0 24 24" style={{ fill: "currentColor", stroke: "none" }} aria-hidden="true">
      <path d="M12 2a10 10 0 0 0-3.2 19.5c.5.1.7-.2.7-.5v-1.7c-2.8.6-3.4-1.3-3.4-1.3-.4-1.2-1.1-1.5-1.1-1.5-.9-.6.1-.6.1-.6 1 .1 1.5 1 1.5 1 .9 1.6 2.4 1.1 3 .9.1-.7.4-1.1.6-1.4-2.2-.3-4.6-1.1-4.6-5a3.9 3.9 0 0 1 1-2.7 3.6 3.6 0 0 1 .1-2.7s.8-.3 2.8 1a9.6 9.6 0 0 1 5 0c1.9-1.3 2.8-1 2.8-1 .5 1.4.2 2.4.1 2.7a3.9 3.9 0 0 1 1 2.7c0 3.9-2.3 4.7-4.6 5 .4.3.7.9.7 1.9V21c0 .3.2.6.7.5A10 10 0 0 0 12 2z" />
    </svg>
  );
}

function GitLabMark() {
  return (
    <svg className="ic" viewBox="0 0 24 24" style={{ fill: "#E24329", stroke: "none" }} aria-hidden="true">
      <path d="m12 21.4 3.7-11.3H8.3zM12 21.4 8.3 10.1H3.1zM3.1 10.1l-1.1 3.4a.8.8 0 0 0 .3.9L12 21.4zM3.1 10.1h5.2L6 3.1a.4.4 0 0 0-.8 0zM12 21.4l3.7-11.3h5.2zM20.9 10.1l1.1 3.4a.8.8 0 0 1-.3.9L12 21.4zM20.9 10.1h-5.2L18 3.1a.4.4 0 0 1 .8 0z" />
    </svg>
  );
}
