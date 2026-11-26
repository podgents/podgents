import { useEffect, useState } from "react";
import { ArrowLeft, ArrowRight, LogIn, UserPlus } from "lucide-react";

import { ErrorNotice } from "@/components/ErrorNotice";
import { Gent } from "@/components/gent/Gent";
import { MosaicSpinner } from "@/components/gent/MosaicSpinner";
import { MIN_ACTION_MS, useMinimumVisible } from "@/hooks/useMinimumVisible";
import { Button } from "@/components/ui/button";
import { InlineState } from "@/components/ui/state-panel";
import { acceptInvitation, listLoginProviders, previewInvitation } from "@/lib/api";
import { ApiFailure } from "@/lib/errors";
import { useI18n } from "@/lib/i18n";
import { navigate } from "@/lib/router";
import { clearPendingInvitation, rememberPendingInvitation } from "@/lib/pendingInvitation";
import { Centered } from "@/pages/RegisterPage";
import { useSession } from "@/lib/session";
import type { InvitationPreview } from "@/lib/identity";

/**
 * Landing page for an invitation link.
 *
 * The preview needs no account. Signed-out visitors can sign in or register first;
 * the token is remembered so they return here and explicitly choose whether to join.
 */
export function InvitationPage({ token }: { token: string | null }) {
  const { t } = useI18n();
  const session = useSession();
  const [preview, setPreview] = useState<InvitationPreview | null>(null);
  const [loading, setLoading] = useState(true);
  const [failure, setFailure] = useState<ApiFailure | null>(null);
  const [registration, setRegistration] = useState(false);
  const [submitting, setSubmitting] = useState(false);
  // Minimum visible time for the submit spinner.
  const submittingVisible = useMinimumVisible(submitting, MIN_ACTION_MS);
  const [acceptFailure, setAcceptFailure] = useState<ApiFailure | null>(null);
  const [accepted, setAccepted] = useState(false);
  const [attempt, setAttempt] = useState(0);
  const baseUrl = session.config.baseUrl;

  useEffect(() => {
    if (!token) {
      setLoading(false);
      return;
    }
    const controller = new AbortController();
    setLoading(true);
    setFailure(null);
    previewInvitation({ baseUrl }, token, controller.signal)
      .then((result) => {
        if (controller.signal.aborted) return;
        setPreview(result);
        setLoading(false);
      })
      .catch((error: unknown) => {
        if (controller.signal.aborted) return;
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
        setLoading(false);
      });
    listLoginProviders({ baseUrl }, controller.signal)
      .then((result) => {
        if (!controller.signal.aborted) setRegistration(Boolean(result.registration));
      })
      .catch(() => {
        /* The register action is optional; a failed capability probe just hides it. */
      });
    return () => controller.abort();
  }, [attempt, baseUrl, token]);

  if (!token) {
    return (
      <Centered>
        <Gent expression="surprised" className="mx-auto w-16" />
        <h1 className="m-0 mt-3 text-heading font-bold text-ink">{t("login.inviteTitle")}</h1>
        <div className="mt-4">
          <InlineState kind="notFound" title={t("login.inviteMissingToken")} />
        </div>
        <Button className="mt-4 w-full" onClick={() => navigate(session.status === "authenticated" ? "topics" : "login")}>
          <ArrowLeft className="ic" aria-hidden="true" />
          {t(session.status === "authenticated" ? "login.backToTopics" : "login.backToLogin")}
        </Button>
      </Centered>
    );
  }

  if (loading || session.status === "booting") {
    return (
      <Centered>
        <MosaicSpinner size={28} label={t("common.loading")} />
      </Centered>
    );
  }

  if (failure?.code === "invitation_invalid") {
    return (
      <Centered>
        <Gent expression="surprised" className="mx-auto w-16" />
        <h1 className="m-0 mt-3 text-heading font-bold text-ink">{t("login.inviteInvalid")}</h1>
        <Button className="mt-4 w-full" onClick={() => navigate(session.status === "authenticated" ? "topics" : "login")}>
          <ArrowLeft className="ic" aria-hidden="true" />
          {t(session.status === "authenticated" ? "login.backToTopics" : "login.backToLogin")}
        </Button>
      </Centered>
    );
  }

  if (failure || !preview) {
    return (
      <Centered>
        <Gent expression="surprised" className="mx-auto w-16" />
        <h1 className="m-0 mt-3 text-heading font-bold text-ink">{t("login.inviteTitle")}</h1>
        {failure ? (
          <div className="mt-4 w-full">
            <ErrorNotice failure={failure} onRetry={() => setAttempt((value) => value + 1)} />
          </div>
        ) : null}
        <Button className="mt-4 w-full" onClick={() => navigate(session.status === "authenticated" ? "topics" : "login")}>
          <ArrowLeft className="ic" aria-hidden="true" />
          {t(session.status === "authenticated" ? "login.backToTopics" : "login.backToLogin")}
        </Button>
      </Centered>
    );
  }

  const invitation = preview;
  const inviteToken = token;
  const alreadyMember = session.workspaces.some((workspace) => workspace.id === invitation.workspace_id);
  const role = invitation.role_name || t(`role.${invitation.role}`);

  async function accept() {
    if (submitting) return;
    setSubmitting(true);
    setAcceptFailure(null);
    try {
      await acceptInvitation(session.config, inviteToken);
      clearPendingInvitation();
      await session.refresh();
      session.selectWorkspace(invitation.workspace_id);
      setAccepted(true);
      window.setTimeout(() => navigate("topics"), 700);
    } catch (error) {
      setAcceptFailure(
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
    } finally {
      setSubmitting(false);
    }
  }

  function enterWorkspace() {
    clearPendingInvitation();
    session.selectWorkspace(invitation.workspace_id);
    navigate("topics");
  }

  function decline() {
    clearPendingInvitation();
    navigate(session.status === "authenticated" ? "topics" : "login");
  }

  function continueTo(route: "login" | "register") {
    rememberPendingInvitation(inviteToken);
    navigate(route);
  }

  return (
    <Centered>
      <Gent expression={accepted ? "happy" : "calm"} className="mx-auto w-16" />
      <h1 className="m-0 mt-3 text-heading font-bold text-ink">
        {t("login.inviteJoinTitle", { workspace: invitation.workspace_name })}
      </h1>
      <p className="m-0 mt-2 text-body leading-relaxed text-ink-3">
        {accepted
          ? t("login.inviteAccepted")
          : alreadyMember
            ? t("login.inviteAlreadyMember")
            : t("login.inviteRoleBody", { inviter: invitation.invited_by_name ?? "", role })}
      </p>
      {acceptFailure ? (
        <div className="mt-4 w-full">
          <ErrorNotice failure={acceptFailure} />
        </div>
      ) : null}

      {accepted ? null : alreadyMember && session.status === "authenticated" ? (
        <Button variant="primary" size="lg" className="mt-4 w-full" onClick={enterWorkspace}>
          <ArrowRight className="ic" aria-hidden="true" />
          {t("login.inviteEnter")}
        </Button>
      ) : session.status === "authenticated" ? (
        <Button variant="primary" size="lg" className="mt-4 w-full" disabled={submittingVisible} onClick={() => void accept()}>
          {submittingVisible ? <MosaicSpinner size={14} /> : <UserPlus className="ic" aria-hidden="true" />}
          {t("login.inviteJoin")}
        </Button>
      ) : (
        <>
          <Button variant="primary" size="lg" className="mt-4 w-full" onClick={() => continueTo("login")}>
            <LogIn className="ic" aria-hidden="true" />
            {t("login.inviteLoginAndJoin")}
          </Button>
          {registration ? (
            <Button size="lg" className="mt-2 w-full" onClick={() => continueTo("register")}>
              <UserPlus className="ic" aria-hidden="true" />
              {t("login.inviteRegisterAndJoin")}
            </Button>
          ) : null}
        </>
      )}

      {accepted || (alreadyMember && session.status === "authenticated") ? null : (
        <button type="button" onClick={decline} className="mt-3 text-small text-ink-3 hover:text-ink">
          {t("login.inviteDecline")}
        </button>
      )}
    </Centered>
  );
}
