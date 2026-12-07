import { useState } from "react";
import { History, RotateCcw } from "lucide-react";

import { ErrorNotice } from "@/components/ErrorNotice";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card";
import { Modal } from "@/components/ui/modal";
import { Pill, Tag } from "@/components/ui/pill";
import { Timeline, TimelineContent, TimelineIndicator, TimelineItem, TimelineSeparator } from "@/components/ui/timeline";
import { cn } from "@/lib/cn";
import { MosaicSpinner } from "@/components/gent/MosaicSpinner";
import { useToast } from "@/components/ui/toast";
import { StatePanel } from "@/components/ui/state-panel";
import { MIN_ACTION_MS, useMinimumVisible } from "@/hooks/useMinimumVisible";
import { restoreAgentVersion, type Agent, type AgentConfigChange, type AgentConfigVersion } from "@/lib/catalog";
import { ApiFailure } from "@/lib/errors";
import { useFormat } from "@/lib/useFormat";
import { useI18n } from "@/lib/i18n";
import { useSession } from "@/lib/session";
import type { ResourceState } from "@/hooks/useCatalog";

export interface VersionHistoryPaneProps {
  agent: Agent;
  versions: ResourceState<AgentConfigVersion[]>;
  /** Resolves creator names: records store user IDs, display needs names. */
  actorName: (userId: string) => string;
  canManage: boolean;
  /** Count of unsaved draft changes; restore discards them, so warn first. */
  dirtyChanges: number;
  onRestored: (agent: Agent, unrestoredSecrets: string[]) => void;
}

const VISIBLE_CHANGES = 4;

/**
 * Version history (the "Version history" tab of prototype `#/agent`).
 *
 * An entry records when, who, and what changed rather than a version number:
 * version numbers mean nothing to users; what matters is the content of the
 * change and whether they can return to that point.
 * Restore is append-only: history and in-flight runs are preserved, never
 * rewritten in place.
 */
export function VersionHistoryPane({
  agent,
  versions,
  actorName,
  canManage,
  dirtyChanges,
  onRestored,
}: VersionHistoryPaneProps) {
  const { t } = useI18n();
  const format = useFormat();
  const session = useSession();
  const { toast } = useToast();
  const [target, setTarget] = useState<AgentConfigVersion | null>(null);
  const [restoring, setRestoring] = useState(false);
  const [failure, setFailure] = useState<ApiFailure | null>(null);
  const restoringVisible = useMinimumVisible(restoring, MIN_ACTION_MS);

  const items = versions.data ?? [];

  const close = () => {
    if (restoringVisible) return;
    setTarget(null);
    setFailure(null);
  };

  const restore = async () => {
    if (!target) return;
    setRestoring(true);
    setFailure(null);
    try {
      const result = await restoreAgentVersion(
        session.config,
        session.config.workspaceId ?? "",
        agent.id,
        target.version,
        agent.config_version,
      );
      const { unrestored_secrets: unrestored, ...restored } = result;
      const keys = unrestored ?? [];
      setTarget(null);
      onRestored(restored as Agent, keys);
      toast({
        message: keys.length
          ? t("agent.versions.restoredSecrets", { keys: keys.join("、") })
          : t("agent.versions.restored"),
      });
    } catch (error) {
      setFailure(error instanceof ApiFailure ? error : null);
    } finally {
      setRestoring(false);
    }
  };

  return (
    <>
      <Card>
        <CardHeader>
          <CardTitle>{t("agent.versions.title")}</CardTitle>
          <span className="ml-auto font-mono text-mini text-ink-4">{items.length}</span>
        </CardHeader>
        <CardContent className="p-0">
          {versions.failure ? (
            <div className="p-4">
              <ErrorNotice failure={versions.failure} onRetry={versions.reload} />
            </div>
          ) : versions.loading && items.length === 0 ? (
            <StatePanel kind="loading" title={t("common.loading")} />
          ) : items.length === 0 ? (
            <div className="flex flex-col items-center gap-1 px-4 py-10 text-center">
              <History className="ic mb-1 h-6 w-6 text-ink-4" aria-hidden="true" />
              <b className="text-body font-semibold text-ink">{t("agent.versions.empty")}</b>
            </div>
          ) : (
            <Timeline defaultValue={0} className="px-4 py-1.5" data-testid="agent-version-list">
              {items.map((item, index) => (
                <TimelineItem
                  key={item.version}
                  step={index + 1}
                  className="border-b border-line-soft py-3 last:border-b-0 group-data-[orientation=vertical]/timeline:ms-7 group-data-[orientation=vertical]/timeline:pb-3 group-data-[orientation=vertical]/timeline:last:pb-3"
                >
                  <TimelineSeparator className="group-data-[orientation=vertical]/timeline:-left-5 group-data-[orientation=vertical]/timeline:top-[18px] group-data-[orientation=vertical]/timeline:h-[calc(100%-1.125rem)] group-data-[orientation=vertical]/timeline:translate-y-[13px]" />
                  <TimelineIndicator
                    className={cn(
                      "size-2 border-0 group-data-[orientation=vertical]/timeline:-left-5 group-data-[orientation=vertical]/timeline:top-[18px]",
                      item.current
                        ? "bg-brand-500 ring-[3px] ring-sage-100"
                        : item.restored_from
                          ? "bg-info ring-[3px] ring-info-bg"
                          : "bg-line-2",
                    )}
                  />
                  <TimelineContent className="flex items-start gap-3">
                    <div className="min-w-0 flex-1">
                      <div className="flex flex-wrap items-center gap-x-2 gap-y-1">
                        <span className="text-body font-semibold text-ink">{format.relative(item.created_at)}</span>
                        <span className="text-mini text-ink-3">{actorName(item.created_by)}</span>
                        {item.current ? <Pill tone="ok" size="sm">{t("agent.versions.currentBadge")}</Pill> : null}
                        {item.restored_from ? (
                          <Pill tone="info" size="sm">{t("agent.versions.restoredBadge")}</Pill>
                        ) : null}
                      </div>
                      <div className="mt-1.5 flex flex-wrap items-center gap-1.5">
                        {item.changes.length === 0 ? (
                          <Tag>{t("agent.versions.initial")}</Tag>
                        ) : (
                          <>
                            {item.changes.slice(0, VISIBLE_CHANGES).map((change) => (
                              <Tag key={change}>{changeLabel(t, change)}</Tag>
                            ))}
                            {item.changes.length > VISIBLE_CHANGES ? (
                              <Tag className="font-mono">+{item.changes.length - VISIBLE_CHANGES}</Tag>
                            ) : null}
                          </>
                        )}
                      </div>
                    </div>
                    <span className="hidden flex-none text-mini text-ink-4 tabular-nums desk:block">
                      {format.dateTime(item.created_at)}
                    </span>
                    {canManage && !item.current ? (
                      <Button size="sm" variant="ghost" onClick={() => setTarget(item)}>
                        <RotateCcw className="ic h-3.5 w-3.5" aria-hidden="true" />
                        {t("agent.versions.restore")}
                      </Button>
                    ) : null}
                  </TimelineContent>
                </TimelineItem>
              ))}
            </Timeline>
          )}
        </CardContent>
      </Card>

      <Modal
        open={target !== null}
        onClose={close}
        title={t("agent.versions.confirmTitle")}
        description={target ? t("agent.versions.savedAt", { time: format.dateTime(target.created_at) }) : undefined}
        footer={
          <>
            <Button onClick={close} disabled={restoringVisible}>
              {t("common.cancel")}
            </Button>
            <Button variant="primary" onClick={() => void restore()} disabled={restoringVisible}>
              {restoringVisible ? <MosaicSpinner size={14} /> : <RotateCcw className="ic" aria-hidden="true" />}
              {t("agent.versions.restore")}
            </Button>
          </>
        }
      >
        <div className="flex flex-col gap-3 text-body text-ink-2">
          {target ? (
            <div className="flex flex-wrap items-center gap-1.5">
              <span className="text-mini text-ink-3">{actorName(target.created_by)}</span>
              {target.changes.length === 0 ? (
                <Tag>{t("agent.versions.initial")}</Tag>
              ) : (
                target.changes.map((change) => <Tag key={change}>{changeLabel(t, change)}</Tag>)
              )}
            </div>
          ) : null}
          <p className="m-0 text-small leading-relaxed">{t("agent.versions.confirmBody")}</p>
          <p className="m-0 text-small leading-relaxed text-ink-3">{t("agent.versions.confirmEnabled")}</p>
          {dirtyChanges > 0 ? (
            <p className="m-0 rounded-[10px] border border-warn-line bg-warn-bg px-3 py-2 text-small text-ink-2">
              {t("agent.versions.confirmDirty", { count: dirtyChanges })}
            </p>
          ) : null}
          {failure ? <ErrorNotice failure={failure} /> : null}
        </div>
      </Modal>
    </>
  );
}

/** Label for a changed field: the server sends stable IDs, the UI translates by locale. */
function changeLabel(t: (key: string) => string, change: AgentConfigChange): string {
  return t(`agent.change.${change}`);
}
