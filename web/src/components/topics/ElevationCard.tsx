import { Check, KeyRound, Shield, X } from "lucide-react";

import { MosaicSpinner } from "@/components/gent/MosaicSpinner";
import { Button } from "@/components/ui/button";
import { EntityLink } from "@/components/ui/entity-link";
import { Pill } from "@/components/ui/pill";
import { useI18n } from "@/lib/i18n";
import { useFormat } from "@/lib/useFormat";
import { MIN_ACTION_MS, useMinimumVisible } from "@/hooks/useMinimumVisible";
import { PERMISSION_ITEMS } from "@/lib/permissions";
import { shortDigest } from "@/lib/conversationFormat";
import { cn } from "@/lib/cn";
import type { Operation, OperationState } from "@/lib/conversation";
import type { MessageKey } from "@/lib/messages";

const BLOCKED_REASON_KEYS: Record<string, MessageKey> = {
  expired: "elev.blocked.expired",
  already_decided: "elev.blocked.already_decided",
  already_applied: "elev.blocked.already_applied",
  voided: "elev.blocked.voided",
  not_decidable: "elev.blocked.not_decidable",
  role_insufficient: "elev.blocked.role_insufficient",
  app_not_authorized: "elev.blocked.app_not_authorized",
};

/** Unknown reasons fall back to a generic message, never blank space or the raw key. */
function blockedReasonKey(reason: string): MessageKey {
  return BLOCKED_REASON_KEYS[reason] ?? "elev.blocked.not_decidable";
}

const STATE_TONE: Record<OperationState, "warn" | "ok" | "neutral" | "err" | "info"> = {
  requested: "warn",
  approved: "ok",
  rejected: "neutral",
  expired: "neutral",
  voided: "neutral",
  applied: "info",
  failed: "err",
  unknown: "warn",
};

export interface ElevationCardProps {
  operation: Operation;
  agentName: string;
  /** Name of the current decider (from the member/agent roster). */
  decidedByName?: string;
  onDecide: (decision: "approved" | "rejected") => void;
  busy?: boolean;
  failure?: string | null;
  className?: string;
}

/**
 * Single elevation card (prototype `.elev`).
 *
 * An approval is valid only for the target and params digest bound to `operation_id`:
 * the card submits params_digest, and the server makes the final call based on current
 * visibility, role, and app authorization. State comes from server responses or events
 * and is never faked as "approved" by a click.
 */
export function ElevationCard({ operation, agentName, decidedByName, onDecide, busy, failure, className }: ElevationCardProps) {
  const { t } = useI18n();
  // Minimum display time for the approval spinner.
  const busyVisible = useMinimumVisible(Boolean(busy), MIN_ACTION_MS);
  const format = useFormat();
  const permission = PERMISSION_ITEMS.find((item) => item.point === operation.permission_point);
  const permissionLabel = permission ? t(permission.labelKey) : operation.permission_point;
  // summary_key is a localization key from the control plane; unregistered keys are not shown raw.
  const summary = operation.summary_key ? t(operation.summary_key) : "";
  const pending = operation.state === "requested";
  const approved = operation.state === "approved" || operation.state === "applied";
  const denied = operation.state === "rejected";
  // Decidability comes from the server (`can_decide`); when an older server omits it, keep the existing interactive behavior.
  const blockedReason = operation.can_decide === false ? operation.decision_blocked_reason ?? "not_decidable" : null;
  const decidable = blockedReason === null;

  return (
    <div
      className={cn("elev", approved && "approved", denied && "denied", className)}
      data-operation={operation.id}
      data-state={operation.state}
    >
      <div className="elev-h">
        <span className="ic-wrap" aria-hidden="true">
          {approved ? <Check className="ic" /> : denied ? <X className="ic" /> : <KeyRound className="ic" />}
        </span>
        <div className="min-w-0">
          <b>{t("elev.title", { agent: agentName })}</b>
          <div className="small muted">{t("elev.missing", { permission: permissionLabel })}</div>
        </div>
        <Pill tone={STATE_TONE[operation.state]} className="right">
          {pending ? <i className="d" aria-hidden="true" /> : null}
          {approved ? <Check className="ic" aria-hidden="true" /> : null}
          {t(`elev.state.${operation.state}`)}
        </Pill>
      </div>

      <div className="elev-b">
        <dl className="elev-grid">
          <dt>{t("elev.operation")}</dt>
          <dd>
            <b>{permissionLabel}</b>
            {summary ? <span className="muted">{summary}</span> : null}
          </dd>
          {operation.target_resource ? (
            <>
              <dt>{t("elev.target")}</dt>
              <dd>
                <span className="tag mono">{operation.target_resource}</span>
                {operation.app_id ? (
                  <EntityLink kind="app" id={operation.app_id} name={operation.app_id} className="muted small" />
                ) : null}
              </dd>
            </>
          ) : null}
          <dt>{t("elev.digest")}</dt>
          <dd>
            <span className="mono small" title={operation.params_digest}>
              {shortDigest(operation.params_digest)}
            </span>
            <span className="muted small">
              · {t("elev.expires")} {format.dateTime(operation.expires_at)}
            </span>
          </dd>
        </dl>
      </div>

      <div className="elev-f">
        <Shield className="ic flex-none" aria-hidden="true" />
        <span className="min-w-0">
          {approved && operation.decided_at
            ? t("elev.approvedBy", {
                name: decidedByName ?? operation.decided_by?.slice(0, 8) ?? "",
                time: format.time(operation.decided_at),
              })
            : denied
              ? t("elev.rejectedBy", { name: decidedByName ?? operation.decided_by?.slice(0, 8) ?? "" })
              : operation.state === "expired"
                ? t("elev.expiredNote")
                : operation.state === "voided"
                  ? t("elev.voidedNote")
                  : t("elev.scope", { agent: agentName })}
        </span>
        {pending && decidable ? (
          <div className="right">
            <Button size="sm" onClick={() => onDecide("rejected")} disabled={busyVisible}>
              {t("elev.deny")}
            </Button>
            <Button size="sm" variant="primary" onClick={() => onDecide("approved")} disabled={busyVisible}>
              {busyVisible ? <MosaicSpinner size={14} /> : <Check className="ic" aria-hidden="true" />}
              {t("elev.approve")}
            </Button>
          </div>
        ) : null}
      </div>

      {pending && blockedReason ? (
        <p className="m-0 border-t border-line-soft px-4 py-2 text-tiny text-warn" role="status">
          {t(blockedReasonKey(blockedReason))}
        </p>
      ) : null}

      {failure ? <p className="m-0 border-t border-line-soft px-4 py-2 text-tiny text-err">{failure}</p> : null}
      {operation.state === "failed" ? (
        <p className="m-0 border-t border-line-soft px-4 py-2 text-tiny text-err">
          {t("elev.failedNote", { code: String(operation.result?.["code"] ?? operation.state) })}
        </p>
      ) : null}
      {operation.state === "unknown" ? (
        <p className="m-0 border-t border-line-soft px-4 py-2 text-tiny text-warn">{t("elev.unknownNote")}</p>
      ) : null}
    </div>
  );
}
