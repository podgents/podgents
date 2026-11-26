import {type ReactNode } from "react";

import { ErrorNotice } from "@/components/ErrorNotice";
import { UserAvatar } from "@/components/avatars/UserAvatar";
import { Button } from "@/components/ui/button";
import { Modal } from "@/components/ui/modal";
import { MosaicSpinner } from "@/components/gent/MosaicSpinner";
import { MIN_ACTION_MS, useMinimumVisible } from "@/hooks/useMinimumVisible";
import type { ApiFailure } from "@/lib/errors";
import { useI18n } from "@/lib/i18n";
import type { Member } from "@/lib/identity";

/** Generic confirmation dialog: destructive actions show their impact before confirming. */
export function ConfirmDialog({
  open,
  onClose,
  title,
  /** Breadcrumb parent of the title row; supplied by the caller per module. */
  parent,
  body,
  confirmLabel,
  danger,
  busy,
  failure,
  onConfirm,
  children,
}: {
  open: boolean;
  onClose: () => void;
  title: string;
  parent?: string;
  body?: ReactNode;
  confirmLabel: string;
  danger?: boolean;
  busy?: boolean;
  failure?: ApiFailure | null;
  onConfirm: () => void;
  children?: ReactNode;
}) {
  const { t } = useI18n();
  // Minimum display time for the confirm dialog spinner.
  const busyVisible = useMinimumVisible(Boolean(busy), MIN_ACTION_MS);
  return (
    <Modal
      open={open}
      onClose={onClose}
      title={title}
      parent={parent}
      footer={
        <>
          <Button onClick={onClose}>{t("common.cancel")}</Button>
          <Button
            type="button"
            variant={danger ? "accent" : "primary"}
            disabled={busyVisible}
            onClick={onConfirm}
          >
            {busyVisible ? <MosaicSpinner size={14} /> : null}
            {confirmLabel}
          </Button>
        </>
      }
    >
      <div className="flex flex-col gap-3">
        {body ? <div className="text-body leading-relaxed text-ink-2">{body}</div> : null}
        {children}
        {failure ? <ErrorNotice failure={failure} /> : null}
      </div>
    </Modal>
  );
}

/** Member display name: the server provides `display_name`; fall back to a short identifier when missing, never guess. */
export function memberName(member: Member): string {
  if (member.display_name) return member.display_name;
  if (member.email) return member.email.split("@")[0] ?? member.email;
  return member.user_id;
}

export function MemberCell({ member, self, joined }: { member: Member; self: boolean; joined?: string }) {
  const { t } = useI18n();
  return (
    <div className="flex items-center gap-2.5">
      <UserAvatarCell member={member} />
      <div className="min-w-0">
        <div className="flex items-center gap-1.5">
          <b className="truncate text-body font-semibold text-ink">{memberName(member)}</b>
          {self ? <span className="rounded-xs bg-surface-3 px-1.5 text-micro text-ink-3">{t("common.you")}</span> : null}
        </div>
        <div className="flex min-w-0 items-center gap-2 text-micro text-ink-4">
          {member.email ? <span className="truncate">{member.email}</span> : null}
          {joined ? <span className="whitespace-nowrap">{joined}</span> : null}
        </div>
      </div>
    </div>
  );
}

function UserAvatarCell({ member }: { member: Member }) {
  return <UserAvatar name={memberName(member)} avatar={member.avatar} color={member.avatar_color} size={28} />;
}
