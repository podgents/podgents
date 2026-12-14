import {
  ArrowUpRight,
  ChevronRight,
  CornerUpLeft,
  Lock,
  Plus,
} from "lucide-react";

import { UserAvatar } from "@/components/avatars/UserAvatar";
import { AgentAvatar } from "@/components/gent/AgentPresence";
import type { TopicDecisionsState } from "@/hooks/useTopicDecisions";
import { agentWho } from "@/lib/agentIdentity";
import { cn } from "@/lib/cn";
import type { TopicDecision } from "@/lib/conversation";
import { useI18n } from "@/lib/i18n";
import { useFormat } from "@/lib/useFormat";
import type { Directory } from "./directory";
import { describeResourceLink } from "./resourceDisplay";
import { linkIcon } from "./TopicResources";

/** How many decisions the detail column previews before opening the full ledger dialog. */
export const DECISION_PREVIEW_LIMIT = 4;

/**
 * Decision ledger section in the topic detail column.
 *
 * Keeps recorded decisions scannable in one flat list: title, optional rationale,
 * decider + timestamp, provenance jump pill (`#seq`), and linked PR/resource pills.
 */
export function TopicDecisions({
  state,
  directory,
  onCreate,
  onEdit,
  onOpenAll,
  onJumpToSource,
}: {
  state?: TopicDecisionsState;
  directory: Directory;
  onCreate?: () => void;
  onEdit?: (decision: TopicDecision) => void;
  onOpenAll?: () => void;
  onJumpToSource?: (decision: TopicDecision) => void;
}) {
  const { t } = useI18n();
  if (!state) return null;

  const items = state.items;
  const visible = items.slice(0, DECISION_PREVIEW_LIMIT);
  const truncated = items.length > visible.length;

  return (
    <section
      className="detail-sec"
      data-slot="topic-decisions"
      aria-label={t("detail.decisions")}
      aria-busy={state.loading || undefined}
    >
      <h4>
        <span>
          {items.length > 0 ? `${t("detail.decisions")} · ${items.length}` : t("detail.decisions")}
        </span>
        <span className="right inline-flex items-center gap-1">
          {truncated && onOpenAll ? (
            <button type="button" className="detail-link" onClick={onOpenAll}>
              {t("detail.resources.viewAll")}
              <ChevronRight className="h-3 w-3" aria-hidden="true" />
            </button>
          ) : null}
          {onCreate ? (
            <button type="button" className="detail-link" onClick={onCreate}>
              <Plus className="h-3 w-3" aria-hidden="true" />
              {t("decision.add")}
            </button>
          ) : null}
        </span>
      </h4>

      {state.failed ? (
        <button type="button" className="w-fit text-left text-small text-err hover:underline" onClick={state.reload}>
          {t("decision.loadFailed")}
        </button>
      ) : state.loading && items.length === 0 ? (
        <div role="status" aria-label={t("common.loading")} data-slot="topic-decisions-loading">
          <div className="flex flex-col gap-2.5" aria-hidden="true">
            {[0, 1].map((index) => (
              <div key={index} className="flex flex-col gap-1.5">
                <span className="h-3 w-4/5 animate-pulse-soft rounded-xs bg-surface-3" />
                <span className="h-2.5 w-1/2 animate-pulse-soft rounded-xs bg-surface-3" />
              </div>
            ))}
          </div>
        </div>
      ) : items.length === 0 ? (
        <p className="m-0 text-small text-ink-3">{t("detail.decisionsEmpty")}</p>
      ) : (
        <div className="flex flex-col gap-1.5">
          {visible.map((decision) => (
            <DecisionRow
              key={decision.id}
              decision={decision}
              directory={directory}
              compact
              onEdit={onEdit}
              onJumpToSource={onJumpToSource}
            />
          ))}
        </div>
      )}
    </section>
  );
}

/** One decision row, shared by the sidebar preview and the full ledger dialog. */
export function DecisionRow({
  decision,
  directory,
  compact = false,
  onEdit,
  onJumpToSource,
}: {
  decision: TopicDecision;
  directory: Directory;
  compact?: boolean;
  onEdit?: (decision: TopicDecision) => void;
  onJumpToSource?: (decision: TopicDecision) => void;
}) {
  const { t } = useI18n();
  const format = useFormat();
  const entry = directory.get(decision.decided_by.kind, decision.decided_by.id);
  const deciderName = decision.decided_by.name || entry.name;
  const deciderAvatar = decision.decided_by.avatar || entry.avatar;
  const inactive = decision.status !== "active";
  const canJump = Boolean(
    !decision.source_restricted &&
      (decision.source_message_id || decision.source_sequence) &&
      onJumpToSource,
  );
  const sourceLabel = decision.source_sequence
    ? decision.source_topic_title
      ? `${decision.source_topic_title} #${decision.source_sequence}`
      : `#${decision.source_sequence}`
    : "";

  return (
    <article
      data-slot="decision-row"
      data-decision-id={decision.id}
      data-status={decision.status}
      className={cn(
        "group/decision flex flex-col gap-1.5 rounded-lg transition-colors",
        compact
          ? "-mx-1.5 px-2 py-1.5 hover:bg-surface-2"
          : "border border-line-soft bg-surface px-3.5 py-3 hover:border-line",
      )}
    >
      <div className="flex items-start gap-2">
        <button
          type="button"
          onClick={() => onEdit?.(decision)}
          className={cn(
            "min-w-0 flex-1 cursor-pointer text-left text-small font-medium leading-snug text-ink outline-none",
            "focus-visible:underline",
            compact ? "line-clamp-2" : "break-words",
            inactive && "text-ink-3 line-through",
          )}
        >
          {decision.title}
        </button>
        {inactive ? (
          <span className="mt-0.5 flex-none rounded-pill bg-surface-3 px-1.5 py-0.5 text-[10px] font-medium leading-none text-ink-3">
            {t(`decision.status.${decision.status}`)}
          </span>
        ) : null}
      </div>

      {decision.rationale ? (
        <p
          className={cn(
            "m-0 text-tiny leading-relaxed text-ink-3",
            compact ? "line-clamp-2" : "whitespace-pre-wrap break-words",
          )}
        >
          {decision.rationale}
        </p>
      ) : null}

      {!compact && !decision.source_restricted && decision.source_excerpt ? (
        <blockquote className="m-0 line-clamp-2 border-s-2 border-line-2 ps-2.5 text-tiny italic text-ink-3">
          {decision.source_excerpt}
        </blockquote>
      ) : null}

      <div className="flex flex-wrap items-center gap-x-2 gap-y-1 text-micro text-ink-4">
        <span className="inline-flex min-w-0 max-w-full items-center gap-1 text-ink-3">
          {decision.decided_by.kind === "agent" ? (
            <AgentAvatar
              who={agentWho(decision.decided_by.id)}
              avatar={deciderAvatar}
              size={16}
              name={deciderName}
            />
          ) : (
            <UserAvatar name={deciderName} avatar={deciderAvatar} size={16} />
          )}
          <span className="truncate">{deciderName}</span>
        </span>
        <time className="flex-none tabular-nums" dateTime={decision.decided_at}>
          {format.date(decision.decided_at)}
        </time>

        {canJump && sourceLabel ? (
          <button
            type="button"
            data-slot="decision-provenance-jump"
            onClick={() => onJumpToSource?.(decision)}
            title={decision.source_excerpt || t("decision.jumpToSource")}
            aria-label={t("decision.jumpToSourceLabel", { ref: sourceLabel })}
            className="inline-flex max-w-full items-center gap-1 rounded-pill bg-sage-100/80 px-1.5 py-0.5 font-mono text-[11px] font-medium text-brand-600 transition-colors hover:bg-sage-100 hover:text-brand-700"
          >
            <CornerUpLeft className="size-2.5 flex-none" aria-hidden="true" />
            <span className="truncate">{sourceLabel}</span>
          </button>
        ) : decision.source_restricted ? (
          <span
            data-slot="decision-provenance-restricted"
            title={t("decision.sourceRestricted")}
            aria-label={t("decision.sourceRestricted")}
            className="inline-flex items-center gap-1 rounded-pill bg-surface-3 px-1.5 py-0.5 text-[11px] text-ink-4"
          >
            <Lock className="size-2.5" aria-hidden="true" />
          </span>
        ) : null}

        {decision.references.map((ref) => {
          const view = describeResourceLink({ url: ref.url, title: ref.title });
          const Icon = linkIcon(ref.kind ?? view.kind);
          return (
            <a
              key={ref.url}
              href={view.href}
              target="_blank"
              rel="noreferrer noopener"
              title={view.href}
              className="inline-flex max-w-[180px] items-center gap-1 rounded-pill border border-line-soft bg-surface px-1.5 py-0.5 text-[11px] text-ink-3 transition-colors hover:border-line-2 hover:text-ink"
            >
              <Icon className="size-2.5 flex-none" aria-hidden="true" />
              <span className="truncate">{view.title}</span>
              <ArrowUpRight className="size-2.5 flex-none text-ink-4" aria-hidden="true" />
            </a>
          );
        })}
      </div>
    </article>
  );
}
