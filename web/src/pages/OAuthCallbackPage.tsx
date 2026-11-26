import { useEffect, useRef, useState } from "react";
import { ArrowLeft } from "lucide-react";

import { ErrorNotice } from "@/components/ErrorNotice";
import { GentLoader } from "@/components/gent/GentLoader";
import { Button } from "@/components/ui/button";
import { InlineState } from "@/components/ui/state-panel";
import { login } from "@/lib/api";
import { ApiFailure } from "@/lib/errors";
import { useI18n } from "@/lib/i18n";
import { navigate, replaceRoute } from "@/lib/router";
import { readPendingInvitation } from "@/lib/pendingInvitation";
import { useSession } from "@/lib/session";
import { cliLoginRoute, takeCliPairingIntent } from "@/lib/cliPairing";
import { Centered } from "@/pages/RegisterPage";

const OAUTH_STATE_KEY = "podgents.oauthState";

/**
 * OAuth return (`#/login/oauth/{provider}?code=…&state=…`).
 *
 * Exchanges the code once, since re-rendering must not replay a one-time code.
 * `state` is compared with the stored value so a foreign code cannot enter this session.
 */
export function OAuthCallbackPage({
  baseUrl,
  provider,
  code,
  state,
}: {
  baseUrl: string;
  provider: string;
  code: string | null;
  state: string | null;
}) {
  const { t } = useI18n();
  const session = useSession();
  const started = useRef(false);
  const [failure, setFailure] = useState<ApiFailure | null>(null);
  const [stateInvalid, setStateInvalid] = useState(false);

  useEffect(() => {
    if (started.current) return;
    started.current = true;

    let expected: string | null = null;
    let expectedProvider: string | null = null;
    try {
      const raw = window.sessionStorage.getItem(OAUTH_STATE_KEY);
      if (raw) {
        const saved = JSON.parse(raw) as { provider?: string; state?: string };
        expected = saved.state ?? null;
        expectedProvider = saved.provider ?? null;
      }
      window.sessionStorage.removeItem(OAUTH_STATE_KEY);
    } catch {
      expected = null;
    }

    if (provider !== "github" && provider !== "gitlab" && provider !== "google") {
      setFailure(new ApiFailure({
        code: "invalid_argument",
        message_key: "error.invalid_argument",
        retryable: false,
        schema_version: "v1",
        details: { field: "provider" },
      }));
      return;
    }
    if (!code || !expected || expected !== state || expectedProvider !== provider) {
      setStateInvalid(true);
      return;
    }

    login({ baseUrl }, { provider, code })
      .then(async (result) => {
        await session.adoptSession(result.token);
        // Launched from #/cli-login: return to the pairing page to confirm, without passing the code back.
        const pairing = takeCliPairingIntent();
        if (pairing) {
          replaceRoute(cliLoginRoute(pairing));
          return;
        }
        const pending = readPendingInvitation();
        replaceRoute(pending ? `invite?token=${encodeURIComponent(pending)}` : "topics");
      })
      .catch((error: unknown) => {
        setFailure(
          error instanceof ApiFailure
            ? error
            : new ApiFailure({
                code: "unavailable",
                message_key: "error.unavailable",
                retryable: true,
                schema_version: "v1",
                details: {},
              }),
        );
      });
  }, [baseUrl, code, provider, session, state]);

  if (failure || stateInvalid) {
    return (
      <Centered>
        <h1 className="m-0 text-heading font-bold text-ink">{t("login.oauthFailed")}</h1>
        <div className="mt-4">
          {stateInvalid ? (
            <InlineState kind="permission" title={t("login.oauthStateMismatch")} />
          ) : failure ? (
            <ErrorNotice failure={failure} />
          ) : null}
        </div>
        <Button className="mt-4 w-full" onClick={() => navigate("login")}>
          <ArrowLeft className="ic" aria-hidden="true" />
          {t("login.backToLogin")}
        </Button>
      </Centered>
    );
  }

  return (
    <Centered>
      <GentLoader size={84} label={t("login.oauthRedirect", { provider: t(`login.provider.${provider}`) })} />
    </Centered>
  );
}
