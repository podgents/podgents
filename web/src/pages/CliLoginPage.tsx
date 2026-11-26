import { useState, type ReactNode } from "react";
import { Check, ShieldCheck, Terminal } from "lucide-react";

import { ErrorNotice } from "@/components/ErrorNotice";
import { MosaicSpinner } from "@/components/gent/MosaicSpinner";
import { GentLoader } from "@/components/gent/GentLoader";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card";
import { StatePanel } from "@/components/ui/state-panel";
import type { Plane } from "@/hooks/useControlPlane";
import {
  createCLIPairingCode,
  isLoopbackRedirect,
  isPKCEChallenge,
  pairingCallbackUrl,
} from "@/lib/automation";
import { ApiFailure } from "@/lib/errors";
import { useI18n } from "@/lib/i18n";
import { MIN_ACTION_MS, useMinimumVisible } from "@/hooks/useMinimumVisible";
import type { Route } from "@/lib/router";
import { useSession } from "@/lib/session";
import { LoginPage } from "@/pages/LoginPage";

type CliLoginRoute = Extract<Route, { name: "cli-login" }>;

/**
 * CLI browser pairing (`#/cli-login`).
 *
 * Mirrors the CLI flow: the CLI creates a loopback callback, a PKCE challenge and state;
 * the page only requires an interactive sign-in, posts the challenge and redirect_uri to
 * `POST /auth/cli/sessions`, and returns the short-lived code and state to loopback.
 * The CLI exchanges the code with its verifier, so the token never touches the browser.
 *
 * Boundary: the callback must be `http://127.0.0.1:<port>/callback`; nothing is requested before the check,
 * foreign origins are rejected, and links without state or challenge are refused.
 */
export function CliLoginPage({ plane, route }: { plane: Plane; route: CliLoginRoute }) {
  const { t } = useI18n();
  const session = useSession();
  const [phase, setPhase] = useState<"idle" | "creating" | "done">("idle");
  const [failure, setFailure] = useState<ApiFailure | null>(null);
  // Minimum visible time for the code spinner.
  const creatingVisible = useMinimumVisible(phase === "creating", MIN_ACTION_MS);

  const redirect = route.redirectUri;
  const challenge = route.challenge;
  const state = route.state ?? "";
  const validRedirect = isLoopbackRedirect(redirect);
  const validChallenge = isPKCEChallenge(challenge);
  const valid = validRedirect && validChallenge && state !== "";

  const allow = async () => {
    if (!valid || !redirect || !challenge) return;
    setPhase("creating");
    setFailure(null);
    try {
      const issued = await createCLIPairingCode(session.config, { challenge, redirect_uri: redirect });
      setPhase("done");
      // Only the code and state go to loopback; the server re-checked the callback and challenge.
      window.location.assign(pairingCallbackUrl(redirect, state, issued.code));
    } catch (error) {
      setFailure(error instanceof ApiFailure ? error : null);
      setPhase("idle");
    }
  };

  if (!valid) {
    return (
      <PlainShell>
        <StatePanel
          kind="permission"
          title={t("cli.login.invalidTitle")}
          body={!validRedirect ? t("cli.login.invalidRedirect") : t("cli.login.invalidChallenge")}
          action={
            <p className="m-0 text-tiny text-ink-3">{t("cli.login.reverse")}</p>
          }
        />
      </PlainShell>
    );
  }

  if (session.status === "booting") {
    return (
      <PlainShell>
        <GentLoader size={72} label={t("session.booting")} />
      </PlainShell>
    );
  }

  if (session.status === "anonymous") {
    // Interactive sign-in: reuse the login page and stay on this route after success.
    // Password sign-in returns here; OAuth callbacks restore this route through OAuthCallbackPage.
    return (
      <LoginPage
        plane={plane}
        onAuthenticated={() => undefined}
        cliPairing={{ state, redirectUri: redirect as string, challenge: challenge as string }}
      />
    );
  }

  if (session.status === "error") {
    return (
      <PlainShell>
        <StatePanel
          kind="error"
          title={t("cli.login.failed")}
          action={
            <Button size="sm" onClick={() => void session.refresh()}>
              {t("error.retry")}
            </Button>
          }
        />
      </PlainShell>
    );
  }

  const target = new URL(redirect as string);

  return (
    <PlainShell>
      <Card className="w-full max-w-[440px] shadow-[0_18px_50px_-30px_rgba(19,32,28,0.45)]">
        <CardHeader>
          <span className="grid h-9 w-9 place-items-center rounded-[11px] bg-sage-100 text-brand-500">
            <Terminal className="ic" aria-hidden="true" />
          </span>
          <CardTitle>{t("cli.login.title")}</CardTitle>
        </CardHeader>
        <CardContent className="flex flex-col gap-4">
          <p className="m-0 text-small leading-[1.65] text-ink-3">{t("cli.login.body")}</p>

          <div className="flex flex-col gap-1.5 rounded-[10px] border border-line bg-surface-2 px-3 py-2.5">
            <span className="text-micro text-ink-4">{t("cli.login.target")}</span>
            <span className="truncate font-mono text-small text-ink">
              {target.host}
              {target.pathname}
            </span>
          </div>

          <div className="flex items-center gap-2 text-tiny text-ink-3">
            <ShieldCheck className="ic h-3.5 w-3.5 flex-none text-brand-500" aria-hidden="true" />
            <span className="min-w-0 truncate">{t("cli.login.signedInAs", { email: session.user?.email ?? "" })}</span>
            <button type="button" className="ml-auto whitespace-nowrap text-brand-500 hover:underline" onClick={() => void session.signOut()}>
              {t("cli.login.notYou")}
            </button>
          </div>

          {failure ? <ErrorNotice failure={failure} /> : null}

          <div className="flex items-center justify-between gap-2">
            <Button size="sm" variant="ghost" onClick={() => void session.signOut()}>
              {t("common.cancel")}
            </Button>
            <Button variant="primary" onClick={() => void allow()} disabled={phase !== "idle"}>
              {creatingVisible ? (
                <MosaicSpinner size={14} />
              ) : phase === "done" ? (
                <Check className="ic" aria-hidden="true" />
              ) : null}
              {creatingVisible ? t("cli.login.allowing") : t("cli.login.allow")}
            </Button>
          </div>
        </CardContent>
      </Card>
    </PlainShell>
  );
}

function PlainShell({ children }: { children: ReactNode }) {
  return (
    <div className="grid min-h-screen place-items-center bg-bg px-5 py-10">
      <div className="flex w-full max-w-[560px] flex-col items-center gap-4">{children}</div>
    </div>
  );
}
