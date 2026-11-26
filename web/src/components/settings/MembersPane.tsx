import { useState } from "react";
import { Link2, LogOut, MoreHorizontal, Plus, ShieldCheck, UserMinus, X } from "lucide-react";

import { ErrorNotice } from "@/components/ErrorNotice";
import { InviteMemberDialog } from "@/components/settings/InviteMemberDialog";
import { ConfirmDialog, MemberCell, memberName } from "@/components/settings/shared";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card";
import { Menu, MenuItem, MenuLabel, MenuSeparator } from "@/components/ui/menu";
import { Pill } from "@/components/ui/pill";
import { Select, SelectContent, SelectGroup, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select";
import { StatePanel } from "@/components/ui/state-panel";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { useToast } from "@/components/ui/toast";
import { useFormat } from "@/lib/useFormat";
import { useInvitations } from "@/hooks/useInvitations";
import { useMembers } from "@/hooks/useMembers";
import { useRoles } from "@/hooks/useRoles";
import { removeMember, revokeInvitation, transferSuperAdmin, updateMemberRole } from "@/lib/api";
import { ApiFailure } from "@/lib/errors";
import { useI18n } from "@/lib/i18n";
import { LOCALE_LABEL } from "@/lib/messages";
import { presetPermissionPoints } from "@/lib/permissions";
import { navigate } from "@/lib/router";
import { useSession } from "@/lib/session";
import type { Member, UserRole } from "@/lib/identity";

/**
 * Members and roles.
 *
 * - Member details come from display_name / email / locale / version in `GET /members`;
 * - Only a superadmin can change roles, and nobody can be made superadmin here (use transfer instead);
 * - Removing a member takes effect immediately; removing yourself leaves the workspace;
 * - Invitations go through `/invitations`; pending invitations can be revoked.
 */
export function MembersPane() {
  const { t } = useI18n();
  const session = useSession();
  const format = useFormat();
  const { toast } = useToast();
  const { members, loading, failure, reload } = useMembers(session.config);
  const { roles } = useRoles(
    session.config,
    session.can("workspace.member.role") || session.can("workspace.member.invite"),
  );
  const [inviteOpen, setInviteOpen] = useState(false);
  const [savingId, setSavingId] = useState<string | null>(null);
  const [actionFailure, setActionFailure] = useState<ApiFailure | null>(null);
  const [removeTarget, setRemoveTarget] = useState<Member | null>(null);
  const [transferTarget, setTransferTarget] = useState<Member | null>(null);
  const [busy, setBusy] = useState(false);

  const canInvite = session.can("workspace.member.invite");
  const canRemove = session.can("workspace.member.remove");
  const canAssignRole = session.can("workspace.member.role");
  const canManageRoles = session.can("workspace.role.manage");
  const canTransfer = session.can("workspace.role.transfer");
  const canAssignMemberPreset = presetPermissionPoints("member").every((point) => session.can(point));
  const invitations = useInvitations(session.config, canInvite);
  const self = session.user?.id;
  const customRoles = roles.filter(
    (role) => !role.builtin && role.permission_points.every((point) => session.can(point)),
  );

  async function changeRole(member: Member, value: string) {
    if (savingId) return;
    const nextRole: UserRole = value === "admin" ? "admin" : "member";
    const nextRoleID = value === "member" || value === "admin" ? null : value;
    if (nextRole === member.role && (nextRoleID ?? null) === (member.role_id ?? null)) return;
    setSavingId(member.user_id);
    setActionFailure(null);
    try {
      await updateMemberRole(session.config, session.workspace?.id ?? "", member.user_id, nextRole, nextRoleID, member.version);
      toast({ message: t("settings.members.roleUpdated", { name: memberName(member) }) });
      reload();
    } catch (error) {
      setActionFailure(error instanceof ApiFailure ? error : null);
    } finally {
      setSavingId(null);
    }
  }

  async function confirmRemove() {
    if (!removeTarget) return;
    setBusy(true);
    setActionFailure(null);
    try {
      await removeMember(session.config, session.workspace?.id ?? "", removeTarget.user_id);
      if (removeTarget.user_id === self) {
        await session.signOut();
        navigate("login");
        return;
      }
      toast({ message: t("settings.members.removed", { name: memberName(removeTarget) }) });
      setRemoveTarget(null);
      reload();
    } catch (error) {
      setActionFailure(error instanceof ApiFailure ? error : null);
    } finally {
      setBusy(false);
    }
  }

  async function confirmTransfer() {
    if (!transferTarget) return;
    setBusy(true);
    setActionFailure(null);
    try {
      await transferSuperAdmin(session.config, session.workspace?.id ?? "", transferTarget.user_id);
      toast({ message: t("settings.members.transferred", { name: memberName(transferTarget) }) });
      setTransferTarget(null);
      await session.refresh();
      reload();
      invitations.reload();
    } catch (error) {
      setActionFailure(error instanceof ApiFailure ? error : null);
    } finally {
      setBusy(false);
    }
  }

  return (
    <>
      <Card className="overflow-hidden">
        <CardHeader>
          <CardTitle>{t("settings.members.title")}</CardTitle>
          <span className="min-w-0 truncate text-mini text-ink-3">
            {session.workspace?.name} · {t("settings.members.count", { count: members.length })}
          </span>
          <div className="ml-auto flex flex-none items-center gap-2">
            {canManageRoles ? (
              <Button size="sm" onClick={() => navigate("settings/roles")}>
                {t("settings.roles.manage")}
              </Button>
            ) : null}
            {canInvite ? (
              <Button size="sm" variant="primary" onClick={() => setInviteOpen(true)}>
                <Plus className="ic" aria-hidden="true" />
                {t("settings.members.invite")}
              </Button>
            ) : null}
          </div>
        </CardHeader>

        {actionFailure ? (
          <div className="px-4 pt-3">
            <ErrorNotice failure={actionFailure} onRetry={reload} />
          </div>
        ) : null}

        {failure ? (
          <div className="p-4">
            <ErrorNotice failure={failure} onRetry={reload} />
            <StatePanel kind="unavailable" title={t("state.error.title")} size="sm" className="py-6" />
          </div>
        ) : loading ? (
          <StatePanel kind="loading" title={t("common.loading")} />
        ) : members.length === 0 ? (
          <StatePanel
            kind="empty"
            title={t("settings.members.empty")}
            prop="bubble"
            action={
              canInvite ? (
                <Button size="sm" variant="primary" onClick={() => setInviteOpen(true)}>
                  <Plus className="ic" aria-hidden="true" />
                  {t("settings.members.invite")}
                </Button>
              ) : undefined
            }
          />
        ) : (
          <Table>
            <TableHeader>
              <TableRow>
                <TableHead>{t("settings.members.col.member")}</TableHead>
                <TableHead>{t("settings.members.col.role")}</TableHead>
                <TableHead>{t("settings.members.col.grants")}</TableHead>
                <TableHead>{t("settings.members.col.language")}</TableHead>
                <TableHead className="w-12 text-right">
                  <span className="sr-only">{t("settings.members.actions")}</span>
                </TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {members.map((member) => {
                const isSelf = member.user_id === self;
                const currentRoleAssignable =
                  member.role === "admin"
                    ? canTransfer
                    : member.role_id
                      ? customRoles.some((role) => role.id === member.role_id)
                      : canAssignMemberPreset;
                const editable =
                  canAssignRole && !isSelf && member.role !== "superadmin" && currentRoleAssignable && !savingId;
                const adminChangeAllowed = canTransfer;
                const removable = isSelf || canRemove;
                return (
                  <TableRow key={member.user_id}>
                    <TableCell>
                      <MemberCell
                        member={member}
                        self={isSelf}
                        joined={member.joined_at ? t("settings.members.joined", { date: format.date(member.joined_at) }) : undefined}
                      />
                    </TableCell>
                    <TableCell>
                      {editable ? (
                        <Select
                          value={member.role_id || member.role}
                          disabled={savingId === member.user_id}
                          onValueChange={(next) => void changeRole(member, next)}
                        >
                          <SelectTrigger
                            aria-label={`${t("common.role")} · ${memberName(member)}`}
                            className="h-8 w-[148px] text-mini"
                          >
                            <SelectValue />
                          </SelectTrigger>
                          <SelectContent>
                            <SelectGroup>
                              {canAssignMemberPreset ? <SelectItem value="member">{t("role.member")}</SelectItem> : null}
                              {adminChangeAllowed ? (
                                <SelectItem value="admin">{t("role.admin")}</SelectItem>
                              ) : null}
                              {customRoles.map((role) => (
                                <SelectItem key={role.id} value={role.id}>
                                  {role.name}
                                </SelectItem>
                              ))}
                            </SelectGroup>
                          </SelectContent>
                        </Select>
                      ) : (
                        <div className="flex items-center gap-1.5" title={isSelf ? t("settings.members.roleSelf") : t("settings.members.roleHint")}>
                          <RolePill role={member.role} name={member.role_name} />
                        </div>
                      )}
                    </TableCell>
                    <TableCell className="text-small text-ink-2">
                      {member.role === "superadmin" || member.role === "admin" ? (
                        t("settings.members.grants.all")
                      ) : member.app_ids.length === 0 ? (
                        <span className="text-ink-4">{t("settings.members.grants.none")}</span>
                      ) : (
                        <span title={member.app_ids.join(", ")}>
                          {t("settings.members.grants.count", { count: member.app_ids.length })}
                        </span>
                      )}
                    </TableCell>
                    <TableCell className="text-small text-ink-3">
                      {member.locale ? LOCALE_LABEL[member.locale] ?? member.locale : "—"}
                    </TableCell>
                    <TableCell className="text-right">
                      {removable ? (
                        <Menu
                          align="end"
                          className="inline-block"
                          panelClassName="w-[196px]"
                          trigger={({ open }) => (
                            <Button
                              size="icon"
                              variant="ghost"
                              aria-label={t("settings.members.actions")}
                              aria-haspopup="menu"
                              aria-expanded={open}
                            >
                              <MoreHorizontal className="ic" aria-hidden="true" />
                            </Button>
                          )}
                        >
                          {({ close }) => (
                            <>
                              <MenuLabel>{memberName(member)}</MenuLabel>
                              {canTransfer && !isSelf && member.role !== "superadmin" ? (
                                <MenuItem
                                  icon={<ShieldCheck className="ic" aria-hidden="true" />}
                                  onSelect={() => {
                                    close();
                                    setTransferTarget(member);
                                  }}
                                >
                                  {t("settings.members.transfer")}
                                </MenuItem>
                              ) : null}
                              <MenuSeparator />
                              <MenuItem
                                icon={isSelf ? <LogOut className="ic" aria-hidden="true" /> : <UserMinus className="ic" aria-hidden="true" />}
                                onSelect={() => {
                                  close();
                                  setRemoveTarget(member);
                                }}
                              >
                                {isSelf ? t("settings.members.leave") : t("settings.members.remove")}
                              </MenuItem>
                            </>
                          )}
                        </Menu>
                      ) : null}
                    </TableCell>
                  </TableRow>
                );
              })}
            </TableBody>
          </Table>
        )}
      </Card>

      {canInvite ? (
        <Card className="overflow-hidden">
          <CardHeader>
            <CardTitle>{t("settings.invitations.title")}</CardTitle>
            <span className="ml-auto text-mini text-ink-3">
              {t("settings.invitations.pending", { count: invitations.invitations.length })}
            </span>
          </CardHeader>
          {invitations.failure ? (
            <div className="p-4">
              <ErrorNotice failure={invitations.failure} onRetry={invitations.reload} />
            </div>
          ) : invitations.loading ? (
            <StatePanel kind="loading" title={t("common.loading")} />
          ) : invitations.invitations.length === 0 ? (
            <CardContent>
              <p className="m-0 text-body text-ink-3">{t("settings.invitations.empty")}</p>
            </CardContent>
          ) : (
            <Table>
              <TableHeader>
                <TableRow>
                  <TableHead>{t("settings.invitations.col.target")}</TableHead>
                  <TableHead>{t("settings.members.col.role")}</TableHead>
                  <TableHead>{t("settings.invitations.col.expiry")}</TableHead>
                  <TableHead className="text-right">
                    <span className="sr-only">{t("settings.invitations.revoke")}</span>
                  </TableHead>
                </TableRow>
              </TableHeader>
              <TableBody>
                {invitations.invitations.map((invitation) => (
                  <TableRow key={invitation.id}>
                    <TableCell className="text-body text-ink">
                      {invitation.email || (
                        <span className="inline-flex items-center gap-1.5 text-ink-2">
                          <Link2 className="ic h-3.5 w-3.5" aria-hidden="true" />
                          {t("settings.invitations.link")}
                        </span>
                      )}
                    </TableCell>
                    <TableCell>
                      <RolePill role={invitation.role} name={invitation.role_name} />
                    </TableCell>
                    <TableCell className="text-small text-ink-3">
                      {invitation.expires_at ? t("settings.invitations.expires", { date: format.dateTime(invitation.expires_at) }) : "—"}
                    </TableCell>
                    <TableCell className="text-right">
                      <Button
                        size="sm"
                        variant="ghost"
                        onClick={async () => {
                          try {
                            await revokeInvitation(session.config, session.workspace?.id ?? "", invitation.id);
                            toast({
                              message: invitation.email
                                ? t("settings.invitations.revoked", { email: invitation.email })
                                : t("settings.invitations.revokedLink"),
                            });
                            invitations.reload();
                          } catch (error) {
                            setActionFailure(error instanceof ApiFailure ? error : null);
                          }
                        }}
                      >
                        <X className="ic" aria-hidden="true" />
                        {t("settings.invitations.revoke")}
                      </Button>
                    </TableCell>
                  </TableRow>
                ))}
              </TableBody>
            </Table>
          )}
        </Card>
      ) : null}

      <InviteMemberDialog
        open={inviteOpen}
        onClose={() => setInviteOpen(false)}
        onInvited={() => {
          invitations.reload();
          reload();
        }}
      />

      <ConfirmDialog
        open={Boolean(removeTarget)}
        onClose={() => setRemoveTarget(null)}
        title={t("settings.members.removeTitle", { name: removeTarget ? memberName(removeTarget) : "" })}
        body={removeTarget?.user_id === self ? t("settings.members.removeSelfBody") : t("settings.members.removeBody")}
        confirmLabel={removeTarget?.user_id === self ? t("settings.members.leave") : t("settings.members.removeConfirm")}
        danger
        busy={busy}
        failure={actionFailure}
        onConfirm={() => void confirmRemove()}
      />

      <ConfirmDialog
        open={Boolean(transferTarget)}
        onClose={() => setTransferTarget(null)}
        title={t("settings.members.transferTitle")}
        body={t("settings.members.transferBody", { name: transferTarget ? memberName(transferTarget) : "" })}
        confirmLabel={t("settings.members.transferSubmit")}
        busy={busy}
        failure={actionFailure}
        onConfirm={() => void confirmTransfer()}
      />
    </>
  );
}

export function RolePill({ role, name }: { role: UserRole; name?: string }) {
  const { t } = useI18n();
  const tone = name ? "brand" : role === "superadmin" ? "run" : role === "admin" ? "brand" : "neutral";
  return <Pill tone={tone}>{name || t(`role.${role}`)}</Pill>;
}
