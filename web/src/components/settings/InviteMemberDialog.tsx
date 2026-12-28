import { useEffect, useState, type FormEvent } from "react";
import { Check, Copy, Link2 } from "lucide-react";

import { ErrorNotice } from "@/components/ErrorNotice";
import { useOptionalToast } from "@/components/ui/toast";
import { copyTextToClipboard } from "@/lib/clipboard";
import { Modal } from "@/components/ui/modal";
import { Button } from "@/components/ui/button";
import { FormField } from "@/components/ui/form-field";
import { Input } from "@/components/ui/input";
import { Select, SelectContent, SelectGroup, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select";
import { MosaicSpinner } from "@/components/gent/MosaicSpinner";
import { MIN_ACTION_MS, useMinimumVisible } from "@/hooks/useMinimumVisible";
import { useRoles } from "@/hooks/useRoles";
import { createInvitation } from "@/lib/api";
import { ApiFailure } from "@/lib/errors";
import { useFormat } from "@/lib/useFormat";
import { useI18n } from "@/lib/i18n";
import { presetPermissionPoints } from "@/lib/permissions";
import { useSession } from "@/lib/session";
import type { InvitationCreated, UserRole } from "@/lib/identity";

export interface InviteMemberDialogProps {
  open: boolean;
  onClose: () => void;
  onInvited?: () => void;
}

/**
 * Creates a share-link invitation (`POST /workspaces/{id}/invitations` without an email).
 *
 * The invitation grants no access by itself: everyone opens the link, signs in or
 * registers, and chooses whether to join. The token appears only in this response.
 */
export function InviteMemberDialog({ open, onClose, onInvited }: InviteMemberDialogProps) {
  const { t } = useI18n();
  const toastCtx = useOptionalToast();
  const session = useSession();
  const format = useFormat();
  const { roles } = useRoles(session.config, open);
  // Built-in role key or a custom role id; the server maps it back to role + role_id.
  const [roleChoice, setRoleChoice] = useState("member");
  const [submitting, setSubmitting] = useState(false);
  const [failure, setFailure] = useState<ApiFailure | null>(null);
  const [created, setCreated] = useState<InvitationCreated | null>(null);
  // Minimum visible duration for the submit spinner.
  const submittingVisible = useMinimumVisible(submitting, MIN_ACTION_MS);
  const [copied, setCopied] = useState(false);

  useEffect(() => {
    if (!open) {
      setRoleChoice("member");
      setFailure(null);
      setCreated(null);
      setCopied(false);
    }
  }, [open]);

  const acceptLink = created
    ? `${window.location.origin}${created.accept_path ?? "/invitations/accept"}?token=${encodeURIComponent(created.token)}`
    : "";
  const canInviteAdmin = session.can("workspace.role.transfer");
  const canInviteMemberPreset = presetPermissionPoints("member").every((point) => session.can(point));
  const customRoles = roles.filter(
    (item) => !item.builtin && item.permission_points.every((point) => session.can(point)),
  );
  const hasInviteChoice = canInviteMemberPreset || canInviteAdmin || customRoles.length > 0;

  useEffect(() => {
    if (!open) return;
    const choices = [
      ...(canInviteMemberPreset ? ["member"] : []),
      ...(canInviteAdmin ? ["admin"] : []),
      ...customRoles.map((item) => item.id),
    ];
    setRoleChoice((current) => (choices.includes(current) ? current : (choices[0] ?? "")));
  }, [open, roles, canInviteMemberPreset, canInviteAdmin]);

  async function submit(event: FormEvent) {
    event.preventDefault();
    if (submitting || !roleChoice) return;
    setSubmitting(true);
    setFailure(null);
    try {
      const builtin = roleChoice === "member" || roleChoice === "admin";
      const invitation = await createInvitation(
        session.config,
        session.workspace?.id ?? "",
        builtin ? (roleChoice as UserRole) : "member",
        builtin ? null : roleChoice,
      );
      setCreated(invitation);
      setCopied(false);
      onInvited?.();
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

  async function copy() {
    const ok = await copyTextToClipboard(acceptLink);
    setCopied(ok);
    if (!ok) toastCtx?.toast({ message: t("common.copyFailed"), tone: "error" });
  }

  return (
    <Modal
      open={open}
      onClose={onClose}
      parent={t("nav.settings")}
      title={created ? t("settings.invitations.linkTitle") : t("settings.members.inviteTitle")}
      footer={
        created ? (
          <Button variant="primary" onClick={onClose}>
            {t("common.done")}
          </Button>
        ) : (
          <>
            <Button onClick={onClose}>{t("common.cancel")}</Button>
            <Button
              variant="primary"
              type="submit"
              form="invite-member-form"
              disabled={submittingVisible || !roleChoice}
            >
              {submittingVisible ? <MosaicSpinner size={14} /> : <Link2 className="ic" aria-hidden="true" />}
              {t("settings.members.inviteSubmit")}
            </Button>
          </>
        )
      }
    >
      {created ? (
        <div className="flex flex-col gap-3">
          <p className="m-0 text-small text-ink-3">{t("settings.invitations.linkBody")}</p>
          <FormField
            label={t("settings.invitations.linkTitle")}
            htmlFor="invite-created-link"
            hint={t("settings.invitations.expires", { date: format.dateTime(created.expires_at) })}
          >
            <div className="flex gap-2">
              <Input id="invite-created-link" value={acceptLink} readOnly onFocus={(event) => event.currentTarget.select()} />
              <Button onClick={() => void copy()} className="flex-none">
                {copied ? <Check className="ic" aria-hidden="true" /> : <Copy className="ic" aria-hidden="true" />}
                {copied ? t("common.copied") : t("common.copy")}
              </Button>
            </div>
          </FormField>
        </div>
      ) : (
        <form id="invite-member-form" onSubmit={submit} className="flex flex-col gap-3.5">
          <p className="m-0 text-small text-ink-3">{t("settings.members.inviteBody")}</p>
          <FormField label={t("settings.members.inviteRole")} htmlFor="invite-role" hint={t("settings.members.inviteNoSuperadmin")}>
            <Select value={roleChoice} onValueChange={setRoleChoice}>
              <SelectTrigger id="invite-role">
                <SelectValue />
              </SelectTrigger>
              <SelectContent>
                <SelectGroup>
                  {canInviteMemberPreset ? <SelectItem value="member">{t("role.member")}</SelectItem> : null}
                  {canInviteAdmin ? <SelectItem value="admin">{t("role.admin")}</SelectItem> : null}
                  {customRoles.map((item) => (
                    <SelectItem key={item.id} value={item.id}>
                      {item.name}
                    </SelectItem>
                  ))}
                </SelectGroup>
              </SelectContent>
            </Select>
            {hasInviteChoice ? null : (
              <span className="text-mini text-ink-3">{t("settings.members.noInviteRole")}</span>
            )}
          </FormField>
          {failure ? <ErrorNotice failure={failure} /> : null}
        </form>
      )}
    </Modal>
  );
}
