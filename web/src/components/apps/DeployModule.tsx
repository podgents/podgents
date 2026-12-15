import { useEffect, useMemo, useRef, useState } from "react";
import {
  AlertTriangle,
  ChevronDown,
  Container,
  GitBranch,
  GitCommitHorizontal,
  GitMerge,
  MoreHorizontal,
  RefreshCw,
  Rocket,
  RotateCcw,
  SlidersHorizontal,
  Terminal,
  X,
} from "lucide-react";

import { ErrorNotice } from "@/components/ErrorNotice";
import { ReleaseHealthCard } from "@/components/apps/ReleaseHealthCard";
import { DeployDialog } from "@/components/apps/DeployDialog";
import { deployToneOf, imageTagOf, releaseToneOf, trunkBranchOf } from "@/components/apps/shared";
import { buildReleaseTimeline } from "@/components/apps/timeline";
import { MosaicSpinner } from "@/components/gent/MosaicSpinner";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card";
import { EntityLink } from "@/components/ui/entity-link";
import {
  Dialog,
  DialogContent,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuGroup,
  DropdownMenuItem,
  DropdownMenuTrigger,
} from "@/components/ui/dropdown-menu";
import { FormField } from "@/components/ui/form-field";
import { Input } from "@/components/ui/input";
import { Pill, StatusDot, Tag } from "@/components/ui/pill";
import { StatePanel } from "@/components/ui/state-panel";
import { useToast } from "@/components/ui/toast";
import {
  useAppBuild,
  useAppConfig,
  useAppDeploys,
  useAppInstances,
  useRelease,
} from "@/hooks/useDelivery";
import {
  cancelAppDeploy,
  createRelease,
  restartAppInstances,
  retryAppDeploy,
  retryFailedTargets,
  scaleAppReplicas,
  type App,
  type AppDeploy,
  type AppDeployMode,
  type ReleaseIntent,
  type ReleaseSummary,
  type ReleaseTarget,
} from "@/lib/delivery";
import { ApiFailure } from "@/lib/errors";
import { useI18n } from "@/lib/i18n";
import type { Environment } from "@/lib/infra";
import { useSession } from "@/lib/session";
import { useFormat } from "@/lib/useFormat";
import { cn } from "@/lib/cn";

/** Unified deploy module: current running state + one-step deploy + conflict entry + timeline. */
export function DeployModule({
  app,
  environment,
  releases,
  releasesLoading,
  actorNames,
  clusterNames,
  onReloadReleases,
  onOpenConflict,
}: {
  app: App;
  environment: Environment | null;
  releases: ReleaseSummary[];
  releasesLoading: boolean;
  actorNames: Map<string, string>;
  clusterNames: Map<string, string>;
  onReloadReleases: () => void;
  onOpenConflict: (deployId: string) => void;
}) {
  const { t } = useI18n();
  const format = useFormat();
  const session = useSession();
  const { toast } = useToast();
  const environmentId = environment?.id ?? null;

  const deploysState = useAppDeploys(session.config, app.id, environmentId);
  const instancesState = useAppInstances(session.config, app.id, environmentId, {});
  const configState = useAppConfig(session.config, app.id, environmentId);

  const [deployOpen, setDeployOpen] = useState(false);
  const [scaleOpen, setScaleOpen] = useState(false);
  const [scaleReplicas, setScaleReplicas] = useState("1");
  const [scaleFailure, setScaleFailure] = useState<ApiFailure | null>(null);
  const [expandedId, setExpandedId] = useState<string | null>(null);
  const [busyAction, setBusyAction] = useState<string | null>(null);
  const [actionFailure, setActionFailure] = useState<ApiFailure | null>(null);

  const deploys = deploysState.data ?? [];
  const prevDeployStatusRef = useRef<Map<string, { state: string; releaseId?: string }>>(new Map());
  const onReloadReleasesRef = useRef(onReloadReleases);
  onReloadReleasesRef.current = onReloadReleases;
  const reloadInstancesRef = useRef(instancesState.reload);
  reloadInstancesRef.current = instancesState.reload;

  // Refresh releases and instances whenever a polled deploy links a release or finishes.
  useEffect(() => {
    const prev = prevDeployStatusRef.current;
    let shouldReload = false;
    if (prev.size > 0) {
      for (const deploy of deploys) {
        const prior = prev.get(deploy.id);
        if (!prior) continue;
        const wasActive = prior.state === "building" || prior.state === "deploying";
        const isActive = deploy.state === "building" || deploy.state === "deploying";
        if ((wasActive && !isActive) || (!prior.releaseId && Boolean(deploy.release_id))) {
          shouldReload = true;
          break;
        }
      }
    }
    const next = new Map<string, { state: string; releaseId?: string }>();
    for (const deploy of deploys) {
      next.set(deploy.id, { state: deploy.state, releaseId: deploy.release_id });
    }
    prevDeployStatusRef.current = next;
    if (shouldReload) {
      onReloadReleasesRef.current();
      reloadInstancesRef.current();
    }
  }, [deploys]);

  useEffect(() => {
    prevDeployStatusRef.current = new Map();
  }, [app.id, environmentId]);
  const envReleases = useMemo(
    () => releases.filter((r) => r.environment_id === environmentId),
    [releases, environmentId],
  );
  const releaseById = useMemo(
    () => new Map(envReleases.map((release) => [release.id, release])),
    [envReleases],
  );
  const timeline = useMemo(() => buildReleaseTimeline(deploys, envReleases), [deploys, envReleases]);
  // A deploy left in deploying after its release ended has nothing running behind it, so closing the
  // record is the only way out; the deploy row only lists states, the release carries the outcome.
  const settledReleaseIds = useMemo(
    () =>
      new Set(
        envReleases
          .filter(
            (release) =>
              release.state === "succeeded" || release.state === "partial" || release.state === "failed",
          )
          .map((release) => release.id),
      ),
    [envReleases],
  );

  const activeConflict = deploys.find((d) => d.state === "conflict") ?? null;
  const latestSucceededDeploy = deploys.find((d) => d.state === "succeeded") ?? null;
  const latestEffectiveRelease =
    envReleases.find((release) => release.state === "succeeded" || release.state === "partial") ?? null;
  const runningDeploy = latestEffectiveRelease
    ? deploys.find((deploy) => deploy.release_id === latestEffectiveRelease.id) ?? null
    : latestSucceededDeploy;

  // Ready pod counts across all clusters in this environment.
  const podStats = useMemo(() => {
    const clusters = instancesState.data?.clusters ?? [];
    let total = 0;
    let ready = 0;
    for (const c of clusters) {
      for (const pod of c.pods) {
        total += 1;
        if (pod.ready) ready += 1;
      }
    }
    return { total, ready };
  }, [instancesState.data]);

  const canDeploy = session.can("app.release.deploy");
  const canRollback = session.can("app.release.rollback");
  const canRetryFailed = session.can("app.release.retry_failed");
  const canRestart = session.can("app.instance.restart");
  const canScale = session.can("app.instance.scale");

  const baselineReplicas =
    typeof configState.data?.replicas === "number"
      ? configState.data.replicas
      : Math.max(1, instancesState.data?.clusters?.[0]?.pods.length ?? 1);

  const handleRestart = async () => {
    if (!environmentId || busyAction) return;
    setBusyAction("restart");
    setActionFailure(null);
    try {
      await restartAppInstances(session.config, session.config.workspaceId ?? "", app.id, environmentId, {});
      toast({ message: t("apps.ops.restartDone") });
      instancesState.reload();
    } catch (error) {
      setActionFailure(error instanceof ApiFailure ? error : null);
    } finally {
      setBusyAction(null);
    }
  };

  const handleScale = async () => {
    if (!environmentId || busyAction) return;
    setBusyAction("scale");
    setScaleFailure(null);
    try {
      await scaleAppReplicas(session.config, session.config.workspaceId ?? "", app.id, environmentId, {
        replicas: Math.max(0, Number(scaleReplicas) || 0),
      });
      toast({ message: t("apps.ops.scaleDone") });
      setScaleOpen(false);
      instancesState.reload();
      configState.reload();
    } catch (error) {
      setScaleFailure(error instanceof ApiFailure ? error : null);
    } finally {
      setBusyAction(null);
    }
  };

  const handleRetryFailedTargets = async (releaseId: string) => {
    if (busyAction) return;
    setBusyAction(`retry-failed:${releaseId}`);
    setActionFailure(null);
    try {
      const retried = await retryFailedTargets(session.config, session.config.workspaceId ?? "", app.id, releaseId);
      toast({ message: t("apps.release.retryStarted", { id: retried.id.slice(0, 8) }) });
      onReloadReleases();
      deploysState.reload();
      instancesState.reload();
    } catch (error) {
      setActionFailure(error instanceof ApiFailure ? error : null);
    } finally {
      setBusyAction(null);
    }
  };

  const handleRetry = async (deployId: string) => {
    if (busyAction) return;
    setBusyAction(`retry:${deployId}`);
    setActionFailure(null);
    try {
      await retryAppDeploy(session.config, session.config.workspaceId ?? "", app.id, deployId);
      toast({ message: t("apps.deploy.started") });
      deploysState.reload();
    } catch (error) {
      setActionFailure(error instanceof ApiFailure ? error : null);
    } finally {
      setBusyAction(null);
    }
  };

  const handleCancel = async (deployId: string) => {
    if (busyAction) return;
    setBusyAction(`cancel:${deployId}`);
    setActionFailure(null);
    try {
      await cancelAppDeploy(session.config, session.config.workspaceId ?? "", app.id, deployId);
      deploysState.reload();
    } catch (error) {
      setActionFailure(error instanceof ApiFailure ? error : null);
    } finally {
      setBusyAction(null);
    }
  };

  const handleRollback = async (releaseId: string) => {
    if (!environmentId || busyAction) return;
    setBusyAction(`rollback:${releaseId}`);
    setActionFailure(null);
    try {
      await createRelease(session.config, session.config.workspaceId ?? "", app.id, {
        environment_id: environmentId,
        intent: "rollback",
        rollback_of_release_id: releaseId,
      });
      toast({ message: t("apps.deploy.started") });
      onReloadReleases();
      deploysState.reload();
    } catch (error) {
      setActionFailure(error instanceof ApiFailure ? error : null);
    } finally {
      setBusyAction(null);
    }
  };

  if (!environment) {
    return (
      <Card>
        <StatePanel kind="empty" prop="wrench" size="sm" title={t("apps.env.empty.title")} />
      </Card>
    );
  }

  const runningTone = latestEffectiveRelease
    ? releaseToneOf(latestEffectiveRelease.state)
    : runningDeploy
      ? deployToneOf(runningDeploy.state)
      : "off";

  const runningHeadline = latestEffectiveRelease
    ? releaseHeadline(latestEffectiveRelease, t("apps.release.record", { id: latestEffectiveRelease.id.slice(0, 8) }))
    : runningDeploy
      ? deployHeadline(runningDeploy, app)
      : t("apps.deploy.notDeployed");

  const runningAuthor = latestEffectiveRelease?.commit_author ||
    (latestEffectiveRelease?.actor.id ? actorNames.get(latestEffectiveRelease.actor.id) : undefined) ||
    runningDeploy?.commit_author ||
    (runningDeploy?.actor_id ? actorNames.get(runningDeploy.actor_id) : undefined);
  const runningAt = latestEffectiveRelease?.finished_at ?? latestEffectiveRelease?.created_at ??
    runningDeploy?.finished_at ?? runningDeploy?.created_at;
  const runningMode = latestEffectiveRelease ? releaseMode(latestEffectiveRelease, app) : runningDeploy?.mode;
  const runningModeDetail = latestEffectiveRelease
    ? releaseModeDetail(latestEffectiveRelease, app)
    : deployModeDetail(runningDeploy);

  return (
    <div className="flex flex-col gap-4 animate-rise">
      {activeConflict && activeConflict.conflict ? (
        <div className="flex flex-wrap items-center justify-between gap-3 rounded-xl border border-warn-line bg-warn-bg/60 px-4 py-3 animate-rise">
          <div className="flex items-center gap-2.5">
            <AlertTriangle className="h-4 w-4 flex-none text-warn" aria-hidden="true" />
            <span className="text-body font-medium text-ink">
              {t("apps.deploy.conflictBanner", {
                branch: activeConflict.conflict.branch,
                count: activeConflict.conflict.files.length,
              })}
            </span>
          </div>
          <Button size="sm" variant="primary" onClick={() => onOpenConflict(activeConflict.id)}>
            <GitMerge className="ic h-3.5 w-3.5" aria-hidden="true" />
            {t("apps.deploy.resolveConflict")}
          </Button>
        </div>
      ) : null}

      <Card>
        <CardContent className="flex flex-wrap items-center justify-between gap-4 py-4">
          <div className="flex min-w-0 flex-1 items-start gap-3">
            <span className="mt-1.5 flex-none">
              <StatusDot tone={runningTone === "off" ? "off" : runningTone} />
            </span>
            <div className="min-w-0 flex-1">
              <div className="flex flex-wrap items-center gap-2">
                <span className="truncate text-body-lg font-semibold text-ink">{runningHeadline}</span>
                {runningMode ? <ModeTag mode={runningMode} detail={runningModeDetail} /> : null}
                {podStats.total > 0 ? (
                  <Pill tone={podStats.ready === podStats.total ? "ok" : "warn"} size="sm">
                    {podStats.ready}/{podStats.total}
                  </Pill>
                ) : null}
              </div>
              {runningAuthor || runningAt ? (
                <div className="mt-1 flex flex-wrap items-center gap-1.5 text-micro text-ink-3">
                  {runningAuthor ? <span>{runningAuthor}</span> : null}
                  {runningAuthor && runningAt ? <span>·</span> : null}
                  {runningAt ? <span>{format.relative(runningAt)}</span> : null}
                </div>
              ) : null}
            </div>
          </div>

          <div className="flex flex-none items-center gap-2">
            {(canRestart || canScale) && (latestEffectiveRelease || runningDeploy) ? (
              <DropdownMenu>
                <DropdownMenuTrigger asChild>
                  <Button size="icon-sm" variant="outline" aria-label={t("common.more")}>
                    <MoreHorizontal className="h-4 w-4" aria-hidden="true" />
                  </Button>
                </DropdownMenuTrigger>
                <DropdownMenuContent align="end">
                  <DropdownMenuGroup>
                    {canRestart ? (
                      <DropdownMenuItem disabled={busyAction !== null} onSelect={() => void handleRestart()}>
                        <RefreshCw className="mr-2 h-3.5 w-3.5" aria-hidden="true" />
                        {t("apps.ops.restart")}
                      </DropdownMenuItem>
                    ) : null}
                    {canScale ? (
                      <DropdownMenuItem
                        disabled={busyAction !== null}
                        onSelect={() => {
                          setScaleReplicas(String(baselineReplicas));
                          setScaleFailure(null);
                          setScaleOpen(true);
                        }}
                      >
                        <SlidersHorizontal className="mr-2 h-3.5 w-3.5" aria-hidden="true" />
                        {t("apps.ops.scale")}
                      </DropdownMenuItem>
                    ) : null}
                  </DropdownMenuGroup>
                </DropdownMenuContent>
              </DropdownMenu>
            ) : null}

            {canDeploy ? (
              <Button size="sm" variant="primary" onClick={() => setDeployOpen(true)}>
                <Rocket className="ic h-3.5 w-3.5" aria-hidden="true" />
                {t("apps.deploy.action")}
              </Button>
            ) : null}
          </div>
        </CardContent>
      </Card>

      {actionFailure ? <ErrorNotice failure={actionFailure} /> : null}

      <Card>
        <CardHeader className="flex-row items-center justify-between gap-2">
          <CardTitle>{t("apps.deploy.timeline")}</CardTitle>
        </CardHeader>
        <CardContent className="p-0">
          {(deploysState.loading || releasesLoading) && timeline.length === 0 ? (
            <div className="p-6">
              <StatePanel kind="loading" title={t("common.loading")} />
            </div>
          ) : timeline.length === 0 ? (
            <div className="flex flex-col items-center justify-center gap-3 py-12 text-center">
              <span className="text-small text-ink-3">{t("apps.deploy.notDeployed")}</span>
              {canDeploy ? (
                <Button size="sm" variant="primary" onClick={() => setDeployOpen(true)}>
                  <Rocket className="ic h-3.5 w-3.5" aria-hidden="true" />
                  {t("apps.deploy.action")}
                </Button>
              ) : null}
            </div>
          ) : (
            <div className="divide-y divide-line-soft">
              {timeline.map((entry) => {
                const deploy = entry.kind === "deploy" ? entry.deploy : null;
                const release = entry.kind === "release" ? entry.release : null;
                const linkedRelease = deploy?.release_id ? releaseById.get(deploy.release_id) ?? null : null;
                const retryableRelease =
                  release && (release.state === "partial" || release.state === "failed") && release.targets_failed > 0
                    ? release
                    : linkedRelease &&
                        (linkedRelease.state === "partial" || linkedRelease.state === "failed") &&
                        linkedRelease.targets_failed > 0
                      ? linkedRelease
                      : null;
                const expanded = expandedId === entry.key;
                const toggle = () => setExpandedId(expanded ? null : entry.key);
                const tone = deploy ? deployToneOf(deploy.state) : releaseToneOf(release?.state);
                const headline = deploy
                  ? deployHeadline(deploy, app)
                  : release
                    ? releaseHeadline(release, t("apps.release.record", { id: release.id.slice(0, 8) }))
                    : "";
                const who = deploy
                  ? deploy.commit_author || actorNames.get(deploy.actor_id) || "—"
                  : release?.commit_author || (release ? actorNames.get(release.actor.id) : "") || "—";
                const happenedAt = deploy ? deploy.created_at : release?.created_at || entry.at;
                const stateLabel = deploy
                  ? t(`apps.deploy.state.${deploy.state}`)
                  : t(`apps.release.state.${release?.state ?? "created"}`);
                const isLatestSucceeded = deploy ? latestSucceededDeploy?.id === deploy.id : false;
                const closable = Boolean(
                  deploy?.state === "deploying" && deploy.release_id && settledReleaseIds.has(deploy.release_id),
                );
                const mode = deploy ? deploy.mode : release ? releaseMode(release, app) : null;
                const modeDetail = deploy
                  ? deployModeDetail(deploy)
                  : release
                    ? releaseModeDetail(release, app)
                    : undefined;
                const mergeBranches = deploy?.merge_branches ?? release?.merge_branches ?? [];
                const commitSHA = deploy?.commit_sha || release?.commit_sha;
                return (
                  <div key={entry.key} className="transition-colors">
                    <div
                      role="button"
                      tabIndex={0}
                      onClick={toggle}
                      onKeyDown={(e) => {
                        if (e.key === "Enter" || e.key === " ") {
                          e.preventDefault();
                          toggle();
                        }
                      }}
                      className="flex cursor-pointer flex-wrap items-center gap-3 px-[18px] py-3.5 hover:bg-surface-2/40"
                    >
                      <StatusDot tone={tone === "off" ? "off" : tone} />
                      <div className="min-w-0 flex-1">
                        <div className="flex flex-wrap items-center gap-2">
                          <span className="truncate text-body font-medium text-ink">{headline}</span>
                          {release ? <ReleaseIntentTag intent={release.intent} /> : null}
                          {mode ? <ModeTag mode={mode} detail={modeDetail} /> : null}
                          <CommitTag sha={commitSHA} />
                        </div>
                        <div className="mt-0.5 flex flex-wrap items-center gap-1.5 text-micro text-ink-3">
                          <span>{who}</span>
                          <span>·</span>
                          <span>{format.relative(happenedAt)}</span>
                          {mergeBranches.length > 0 ? (
                            <>
                              <span>·</span>
                              <span className="font-mono text-ink-4">{mergeBranches.join(" + ")}</span>
                            </>
                          ) : null}
                        </div>
                      </div>

                      <div className="flex flex-none items-center gap-2" onClick={(e) => e.stopPropagation()}>
                        <Pill
                          size="sm"
                          tone={
                            tone === "ok"
                              ? "ok"
                              : tone === "run"
                                ? "run"
                                : tone === "warn"
                                  ? "warn"
                                  : tone === "err"
                                    ? "err"
                                    : "neutral"
                          }
                        >
                          {stateLabel}
                        </Pill>

                        {deploy?.state === "conflict" ? (
                          <Button size="sm" variant="primary" className="h-7 px-2.5 text-micro" onClick={() => onOpenConflict(deploy.id)}>
                            {t("apps.deploy.resolveConflict")}
                          </Button>
                        ) : null}

                        {retryableRelease && canRetryFailed ? (
                          <Button
                            size="sm"
                            variant="outline"
                            className="h-7 px-2.5 text-micro"
                            disabled={busyAction !== null}
                            onClick={() => void handleRetryFailedTargets(retryableRelease.id)}
                          >
                            <RefreshCw className="mr-1 h-3 w-3" aria-hidden="true" />
                            {t("apps.release.retryFailed", { count: retryableRelease.targets_failed })}
                          </Button>
                        ) : null}

                        {deploy && (deploy.state === "failed" || deploy.state === "cancelled" || deploy.state === "partial") && canDeploy ? (
                          <Button
                            size="sm"
                            variant="outline"
                            className="h-7 px-2.5 text-micro"
                            disabled={busyAction !== null}
                            onClick={() => void handleRetry(deploy.id)}
                          >
                            <RotateCcw className="mr-1 h-3 w-3" aria-hidden="true" />
                            {t("apps.deploy.retry")}
                          </Button>
                        ) : null}

                        {deploy && (deploy.state === "building" || closable) && canDeploy ? (
                          <Button
                            size="sm"
                            variant="ghost"
                            className="h-7 px-2 text-micro text-ink-3"
                            disabled={busyAction !== null}
                            onClick={() => void handleCancel(deploy.id)}
                          >
                            <X className="h-3.5 w-3.5" aria-hidden="true" />
                          </Button>
                        ) : null}

                        {deploy?.state === "succeeded" && deploy.release_id && !isLatestSucceeded && canRollback ? (
                          <Button
                            size="sm"
                            variant="ghost"
                            className="h-7 px-2.5 text-micro"
                            disabled={busyAction !== null}
                            onClick={() => void handleRollback(deploy.release_id!)}
                          >
                            <RotateCcw className="mr-1 h-3 w-3" aria-hidden="true" />
                            {t("apps.deploy.rollbackTo")}
                          </Button>
                        ) : null}

                        {release &&
                        (release.state === "succeeded" || release.state === "partial") &&
                        release.id !== latestEffectiveRelease?.id &&
                        canRollback ? (
                          <Button
                            size="sm"
                            variant="ghost"
                            className="h-7 px-2.5 text-micro"
                            disabled={busyAction !== null}
                            onClick={() => void handleRollback(release.id)}
                          >
                            <RotateCcw className="mr-1 h-3 w-3" aria-hidden="true" />
                            {t("apps.deploy.rollbackTo")}
                          </Button>
                        ) : null}

                        <ChevronDown
                          className={cn(
                            "h-4 w-4 text-ink-4 transition-transform duration-200",
                            expanded && "rotate-180",
                          )}
                          aria-hidden="true"
                        />
                      </div>
                    </div>

                    {expanded ? (
                      deploy ? (
                        <DeployExpandedDetail
                          appId={app.id}
                          deploy={deploy}
                          onRollback={onReloadReleases}
                          clusterNames={clusterNames}
                          canRetryFailed={canRetryFailed && !retryableRelease}
                          busy={busyAction !== null}
                          onRetryFailed={handleRetryFailedTargets}
                        />
                      ) : release ? (
                        <ReleaseExpandedDetail
                          appId={app.id}
                          release={release}
                          onRollback={onReloadReleases}
                          clusterNames={clusterNames}
                        />
                      ) : null
                    ) : null}
                  </div>
                );
              })}
            </div>
          )}
        </CardContent>
      </Card>

      <DeployDialog
        open={deployOpen}
        app={app}
        environment={environment}
        clusterNames={clusterNames}
        onClose={() => setDeployOpen(false)}
        onCreated={() => {
          deploysState.reload();
          onReloadReleases();
        }}
      />

      <Dialog
        open={scaleOpen}
        onOpenChange={(next) => {
          setScaleOpen(next);
          if (!next) setScaleFailure(null);
        }}
      >
        <DialogContent className="max-w-[360px]">
          <DialogHeader>
            <DialogTitle>{t("apps.ops.scale")}</DialogTitle>
          </DialogHeader>
          <div className="flex flex-col gap-3 py-2">
            <FormField label={t("apps.config.replicas")} htmlFor="quick-scale-replicas">
              <Input
                id="quick-scale-replicas"
                type="number"
                min={0}
                max={10000}
                value={scaleReplicas}
                onChange={(e) => setScaleReplicas(e.target.value)}
              />
            </FormField>
            {scaleFailure ? <ErrorNotice failure={scaleFailure} /> : null}
          </div>
          <DialogFooter>
            <Button variant="ghost" onClick={() => setScaleOpen(false)}>
              {t("common.cancel")}
            </Button>
            <Button variant="primary" disabled={busyAction !== null} onClick={() => void handleScale()}>
              {busyAction === "scale" ? <MosaicSpinner size={14} /> : null}
              {t("common.confirm")}
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>
    </div>
  );
}

function DeployExpandedDetail({
  onRollback,
  appId,
  deploy,
  clusterNames,
  canRetryFailed,
  busy,
  onRetryFailed,
}: {
  appId: string;
  deploy: AppDeploy;
  onRollback: () => void;
  clusterNames: Map<string, string>;
  canRetryFailed: boolean;
  busy: boolean;
  onRetryFailed: (releaseId: string) => Promise<void>;
}) {
  const { t } = useI18n();
  const session = useSession();
  const buildState = useAppBuild(session.config, appId, deploy.build_id ?? null, 120);
  const releaseState = useRelease(session.config, appId, deploy.release_id ?? null);
  const logs = buildState.data?.logs ?? [];
  const targets = releaseState.data?.targets ?? [];
  const failedCount = targets.filter((target) => target.state === "failed").length;
  const showRetryFailed =
    canRetryFailed &&
    Boolean(deploy.release_id) &&
    failedCount > 0 &&
    (releaseState.data?.state === "partial" || releaseState.data?.state === "failed");

  return (
    <div className="flex flex-col gap-3 border-t border-line-soft bg-surface-2/30 px-[18px] py-3.5 animate-rise">
      {deploy.error?.message ? (
        <div className="rounded-lg border border-err-line bg-err-bg px-3 py-2 text-mini text-err">
          {deploy.error.message}
        </div>
      ) : null}

      <div className="flex flex-wrap items-center justify-between gap-2">
        <TargetPills targets={targets} clusterNames={clusterNames} />
        {showRetryFailed && deploy.release_id ? (
          <Button
            size="sm"
            variant="outline"
            className="h-7 px-2.5 text-micro"
            disabled={busy}
            onClick={() => void onRetryFailed(deploy.release_id!)}
          >
            <RefreshCw className="mr-1 h-3 w-3" aria-hidden="true" />
            {t("apps.release.retryFailed", { count: failedCount })}
          </Button>
        ) : null}
      </div>

      {releaseState.data?.health_receipt ? (
        <ReleaseHealthCard release={releaseState.data} onRollback={() => { releaseState.reload(); onRollback(); }} />
      ) : null}

      {deploy.build_id ? (
        <div className="flex flex-col gap-1.5">
          <div className="flex items-center gap-1.5 text-micro font-medium text-ink-3">
            <Terminal className="h-3.5 w-3.5" aria-hidden="true" />
            <span>{t("apps.deploy.buildLogs")}</span>
          </div>
          <div className="max-h-[220px] overflow-auto rounded-lg border border-line bg-surface p-3 font-mono text-micro leading-relaxed text-ink-2">
            {buildState.loading && logs.length === 0 ? (
              <span className="text-ink-4">{t("common.loading")}</span>
            ) : logs.length === 0 ? (
              <span className="text-ink-4">—</span>
            ) : (
              logs.map((line) => (
                <div
                  key={line.seq}
                  className={cn(
                    "whitespace-pre-wrap break-all",
                    line.level === "error" && "text-err",
                    line.level === "warn" && "text-warn",
                  )}
                >
                  {line.message}
                </div>
              ))
            )}
          </div>
        </div>
      ) : null}
    </div>
  );
}

function TargetPills({
  targets,
  clusterNames,
}: {
  targets: ReleaseTarget[];
  clusterNames: Map<string, string>;
}) {
  if (targets.length === 0) return null;
  return (
    <div className="flex flex-wrap items-center gap-2">
      {targets.map((target) => {
        const ok = target.state === "succeeded";
        const err = target.state === "failed";
        const label = target.cluster_name || clusterNames.get(target.cluster_id) || target.namespace;
        return (
          <EntityLink
            key={target.target_id}
            kind="cluster"
            id={target.cluster_id}
            name={label}
            variant="plain"
            className="inline-flex items-center gap-1.5 rounded-pill border border-line bg-surface px-2.5 py-1 text-micro hover:border-brand-400/50 hover:bg-surface-2"
          >
            <StatusDot tone={ok ? "ok" : err ? "err" : "run"} />
            <span className="font-medium text-ink">{label}</span>
            {target.detail ? <span className="text-ink-3">· {target.detail}</span> : null}
          </EntityLink>
        );
      })}
    </div>
  );
}

function ReleaseExpandedDetail({
  onRollback,
  appId,
  release,
  clusterNames,
}: {
  appId: string;
  release: ReleaseSummary;
  onRollback: () => void;
  clusterNames: Map<string, string>;
}) {
  const session = useSession();
  const releaseState = useRelease(session.config, appId, release.id);
  const targets = releaseState.data?.targets ?? [];
  const reasonLines = (releaseState.data?.reasons ?? [])
    .map((reason) => (typeof reason === "string" ? reason : reason.detail || reason.code))
    .filter((line): line is string => Boolean(line && line.trim()));

  return (
    <div className="flex flex-col gap-3 border-t border-line-soft bg-surface-2/30 px-[18px] py-3.5 animate-rise">
      {reasonLines.length > 0 ? (
        <div className="rounded-lg border border-err-line bg-err-bg px-3 py-2 text-mini text-err">
          {reasonLines.map((line, index) => (
            <div key={`${index}:${line}`}>{line}</div>
          ))}
        </div>
      ) : null}
      <TargetPills targets={targets} clusterNames={clusterNames} />
      {releaseState.data?.health_receipt ? (
        <ReleaseHealthCard release={releaseState.data} onRollback={() => { releaseState.reload(); onRollback(); }} />
      ) : null}
    </div>
  );
}

function ReleaseIntentTag({ intent }: { intent: ReleaseIntent }) {
  const { t } = useI18n();
  if (intent === "deploy") return null;
  const label =
    intent === "rollback" ? t("apps.release.intent.rollback") : t("apps.release.intent.retryFailed");
  return (
    <Tag className="inline-flex items-center gap-1">
      <RotateCcw className="h-3 w-3" aria-hidden="true" />
      {label}
    </Tag>
  );
}

function ModeTag({ mode, detail }: { mode: AppDeployMode; detail?: string }) {
  const { t } = useI18n();
  const icon =
    mode === "integration" ? (
      <GitMerge className="h-3 w-3" aria-hidden="true" />
    ) : mode === "image" ? (
      <Container className="h-3 w-3" aria-hidden="true" />
    ) : (
      <GitBranch className="h-3 w-3" aria-hidden="true" />
    );
  return (
    <Tag className="inline-flex items-center gap-1">
      {icon}
      <span>{t(`apps.deploy.mode.${mode}`)}</span>
      {detail ? <span className="font-mono text-ink-3">· {detail}</span> : null}
    </Tag>
  );
}

function CommitTag({ sha }: { sha?: string }) {
  if (!sha) return null;
  return (
    <Tag className="inline-flex items-center gap-1 font-mono" title={sha}>
      <GitCommitHorizontal className="h-3 w-3" aria-hidden="true" />
      {sha.slice(0, 7)}
    </Tag>
  );
}

function deployModeDetail(deploy?: AppDeploy | null): string | undefined {
  if (!deploy) return undefined;
  if (deploy.mode === "ref") return deploy.ref;
  if (deploy.mode === "trunk") return deploy.trunk_branch || undefined;
  return undefined;
}

function releaseMode(release: ReleaseSummary, app: App): AppDeployMode {
  if (release.merge_branches && release.merge_branches.length > 0) return "integration";
  if ((release.source || app.source) === "image") return "image";
  // Older versions may not record a branch; present them as trunk deploys of the app's trunk.
  const trunk = trunkBranchOf(app);
  return release.branch && release.branch !== trunk ? "ref" : "trunk";
}

function releaseModeDetail(release: ReleaseSummary, app: App): string | undefined {
  const mode = releaseMode(release, app);
  if (mode === "ref" || mode === "trunk") return release.branch || trunkBranchOf(app) || undefined;
  return undefined;
}

function deployHeadline(deploy: AppDeploy, app: App): string {
  if (deploy.commit_message) return deploy.commit_message;
  if (deploy.mode === "image") return imageTagOf(deploy.image_ref || app.image?.reference);
  if (deploy.mode === "integration" && deploy.merge_branches?.length) {
    return `${deploy.trunk_branch || trunkBranchOf(app)} ← ${deploy.merge_branches.join(", ")}`;
  }
  return deploy.ref || deploy.trunk_branch || trunkBranchOf(app) || app.name;
}

function releaseHeadline(release: ReleaseSummary, fallback: string): string {
  if (release.commit_message) return release.commit_message;
  if (release.image_ref) {
    const tag = imageTagOf(release.image_ref.split("@")[0]);
    if (tag && tag !== "latest") return tag;
  }
  return fallback;
}
