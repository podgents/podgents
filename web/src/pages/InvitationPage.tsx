import { useEffect, useState } from "react";
import { ArrowLeft, ArrowRight, LogIn, UserPlus } from "lucide-react";

import { ErrorNotice } from "@/components/ErrorNotice";
import { AuthCardHeader, AuthCenteredShell, asAuthFailure } from "@/components/auth/AuthShell";
import { MosaicSpinner } from "@/components/gent/MosaicSpinner";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { InlineState } from "@/components/ui/state-panel";
import { MIN_ACTION_MS, useMinimumVisible } from "@/hooks/useMinimumVisible";
import { acceptInvitation, listLoginProviders, previewInvitation } from "@/lib/api";
import { ApiFailure } from "@/lib/errors";
import { useI18n } from "@/lib/i18n";
import type { InvitationPreview } from "@/lib/identity";
import { clearPendingInvitation, rememberPendingInvitation } from "@/lib/pendingInvitation";
import { navigate } from "@/lib/router";
import { useSession } from "@/lib/session";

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
        setFailure(asAuthFailure(error, "unavailable"));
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
      <AuthCenteredShell>
        <div className="flex flex-col gap-4">
          <AuthCardHeader title={t("login.inviteTitle")} expression="surprised" />
          <InlineState kind="notFound" title={t("login.inviteMissingToken")} />
          <Button className="h-11 w-full rounded-[10px]" onClick={() => navigate(session.status === "authenticated" ? "topics" : "login")}>
            <ArrowLeft className="ic" aria-hidden="true" />
            {t(session.status === "authenticated" ? "login.backToTopics" : "login.backToLogin")}
          </Button>
        </div>
      </AuthCenteredShell>
    );
  }

  if (loading || session.status === "booting") {
    return (
      <AuthCenteredShell>
        <div className="flex items-center justify-center py-8">
          <MosaicSpinner size={28} label={t("common.loading")} />
        </div>
      </AuthCenteredShell>
    );
  }

  if (failure?.code === "invitation_invalid") {
    return (
      <AuthCenteredShell>
        <div className="flex flex-col gap-4">
          <AuthCardHeader title={t("login.inviteInvalid")} expression="surprised" />
          <Button className="h-11 w-full rounded-[10px]" onClick={() => navigate(session.status === "authenticated" ? "topics" : "login")}>
            <ArrowLeft className="ic" aria-hidden="true" />
            {t(session.status === "authenticated" ? "login.backToTopics" : "login.backToLogin")}
          </Button>
        </div>
      </AuthCenteredShell>
    );
  }

  if (failure || !preview) {
    return (
      <AuthCenteredShell>
        <div className="flex flex-col gap-4">
          <AuthCardHeader title={t("login.inviteTitle")} expression="surprised" />
          {failure ? <ErrorNotice failure={failure} onRetry={() => setAttempt((value) => value + 1)} /> : null}
          <Button className="h-11 w-full rounded-[10px]" onClick={() => navigate(session.status === "authenticated" ? "topics" : "login")}>
            <ArrowLeft className="ic" aria-hidden="true" />
            {t(session.status === "authenticated" ? "login.backToTopics" : "login.backToLogin")}
          </Button>
        </div>
      </AuthCenteredShell>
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
      window.setTimeout(() => navigate("welcome"), 700);
    } catch (error) {
      setAcceptFailure(asAuthFailure(error, "unavailable"));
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
    <AuthCenteredShell
      footer={
        accepted || (alreadyMember && session.status === "authenticated") ? null : (
          <button
            type="button"
            onClick={decline}
            className="rounded-pill px-3 py-1 text-small text-ink-3 transition-colors hover:bg-surface-2 hover:text-ink"
          >
            {t("login.inviteDecline")}
          </button>
        )
      }
    >
      <div className="flex flex-col gap-5">
        <AuthCardHeader
          title={t("login.inviteJoinTitle", { workspace: invitation.workspace_name })}
          expression={accepted ? "happy" : "calm"}
          badge={<Badge variant="neutral">{role}</Badge>}
        />

        {accepted ? (
          <p className="m-0 rounded-xl bg-ok-bg px-3.5 py-2.5 text-body text-ok">{t("login.inviteAccepted")}</p>
        ) : alreadyMember ? (
          <p className="m-0 rounded-xl bg-surface-2 px-3.5 py-2.5 text-body text-ink-2">{t("login.inviteAlreadyMember")}</p>
        ) : invitation.invited_by_name ? (
          <p className="m-0 text-body text-ink-3">{t("login.inviteRoleBody", { inviter: invitation.invited_by_name, role })}</p>
        ) : null}

        {acceptFailure ? <ErrorNotice failure={acceptFailure} /> : null}

        {accepted ? null : alreadyMember && session.status === "authenticated" ? (
          <Button variant="primary" size="lg" className="h-11 w-full rounded-[10px]" onClick={enterWorkspace}>
            <ArrowRight className="ic" aria-hidden="true" />
            {t("login.inviteEnter")}
          </Button>
        ) : session.status === "authenticated" ? (
          <Button
            variant="primary"
            size="lg"
            className="h-11 w-full rounded-[10px]"
            disabled={submittingVisible}
            onClick={() => void accept()}
          >
            {submittingVisible ? <MosaicSpinner size={14} /> : <UserPlus className="ic" aria-hidden="true" />}
            {t("login.inviteJoin")}
          </Button>
        ) : (
          <div className="flex flex-col gap-2.5">
            <Button variant="primary" size="lg" className="h-11 w-full rounded-[10px]" onClick={() => continueTo("login")}>
              <LogIn className="ic" aria-hidden="true" />
              {t("login.inviteLoginAndJoin")}
            </Button>
            {registration ? (
              <Button size="lg" className="h-11 w-full rounded-[10px]" onClick={() => continueTo("register")}>
                <UserPlus className="ic" aria-hidden="true" />
                {t("login.inviteRegisterAndJoin")}
              </Button>
            ) : null}
          </div>
        )}
      </div>
    </AuthCenteredShell>
  );
}
