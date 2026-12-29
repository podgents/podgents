import { memo } from "react";
import { Clock } from "lucide-react";

import { AgentAvatar } from "@/components/gent/AgentPresence";
import { EntityLink } from "@/components/ui/entity-link";
import { Message, MessageAvatar, MessageContent, MessageHeader } from "@/components/ui/message";
import type { ClientConfig } from "@/lib/api";
import type { Run } from "@/lib/conversation";
import { useI18n } from "@/lib/i18n";
import type { PresenceState } from "@/lib/presence";
import { agentWho } from "@/lib/agentIdentity";
import type { Directory } from "./directory";
import { DirectModelAvatar } from "./DirectModelAvatar";
import type { PendingReply } from "./pendingReplies";
import { RunActivity } from "./RunActivity";

export interface PendingReplyItemProps {
  pending: PendingReply
  directory: Directory
  config?: ClientConfig
  onStopRun?: (run: Run) => void
  /** Earlier records in the process card: opens details for this run. */
  onOpenRun?: (runId: string) => void
}

/**
 * A replying Agent occupies a single row.
 *
 * Progress must not hang under the user's own message posing as "my status".
 * This Agent message carries it: the avatar shows presence and the line below
 * is the current status and elapsed time — no separate "thinking" line followed
 * by an "execution" line. The message disappears when the real reply arrives and
 * the reply takes its place; while waiting, the wait reason (machine offline,
 * tool not signed in…) goes on the same line.
 *
 * Runs that end without a reply (failed, aborted, or judged silent) stay on this
 * card: the run outcome belongs to the Agent, not to the user message that
 * triggered it or another Agent.
 */
export const PendingReplyItem = memo(function PendingReplyItem({
  pending,
  directory,
  config,
  onStopRun,
  onOpenRun,
}: PendingReplyItemProps) {
  const { t } = useI18n();
  const agent = directory.get("agent", pending.agentId);
  // Settled runs (failed, aborted, or judged silent) have no presence state; the run card states the outcome.
  const settled = pending.phase === "settled";
  const state: PresenceState = pending.phase === "working" ? "thinking" : settled ? "idle" : "waiting";
  const status = pending.phase === "working" ? t("agent.presence.thinking") : t(pending.reasonKey);

  return (
    <Message align="start" className="py-3 animate-rise" data-pending={pending.key} data-phase={pending.phase}>
      <MessageAvatar>
        {agent.isDirectModel ? (
          <DirectModelAvatar tool={agent.directModelTool} name={agent.name} size={26} />
        ) : (
          <EntityLink kind="agent" id={pending.agentId} name={agent.name} variant="avatar">
            <AgentAvatar who={agent.who ?? agentWho(pending.agentId)} avatar={agent.avatar} name={agent.name} size={26} state={state} />
          </EntityLink>
        )}
      </MessageAvatar>
      <MessageContent>
        <MessageHeader>
          {agent.isDirectModel ? (
            <b className="truncate text-body font-semibold text-ink">{agent.name}</b>
          ) : (
            <EntityLink kind="agent" id={pending.agentId} name={agent.name} className="truncate text-body font-semibold text-ink">
              <b className="truncate font-semibold">{agent.name}</b>
            </EntityLink>
          )}
        </MessageHeader>

        {/* Announce state changes to screen readers; the visible line stays out of the live region so elapsed time is not re-read every second. */}
        {settled ? null : (
          <span className="sr-only" role="status" aria-live="polite" data-slot="pending-status">
            {t(`agent.presence.${state}`)}
          </span>
        )}

        {pending.runs.length > 0 ? (
          pending.runs.map((run) => (
            <RunActivity
              key={run.id}
              run={run}
              directory={directory}
              config={config}
              liveStatus={pending.phase === "waiting" ? status : undefined}
              onStop={onStopRun ? () => onStopRun(run) : undefined}
              onOpenRun={onOpenRun ? () => onOpenRun(run.id) : undefined}
            />
          ))
        ) : (
          // Not yet this agent's turn: same card shell in waiting colors, with no expandable process.
          <div
            data-slot="pending-card"
            className="flex w-full max-w-[560px] items-center gap-2 rounded-lg border border-warn-line bg-warn-bg/60 px-2.5 py-1.5 text-tiny text-warn"
          >
            <Clock className="size-3 flex-none" aria-hidden="true" />
            <span className="min-w-0 truncate font-medium">{status}</span>
          </div>
        )}
      </MessageContent>
    </Message>
  );
});
