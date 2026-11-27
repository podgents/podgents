import { useState, type ReactNode } from "react";
import { AlertTriangle, Boxes, HardDrive, Layers, Network, Pencil, Radar, RefreshCw, Rocket, Target } from "lucide-react";

import { AgentMark } from "@/components/agents/AgentMark";
import { installedTools } from "@/components/agents/runtime";
import { RuntimeLogo } from "@/components/brand/RuntimeLogo";
import { useConsoleData } from "@/components/console/ConsoleDataContext";
import { MachinePlate, ToolTiles } from "@/components/infra/MachineTools";
import { RuntimeDetailDialog } from "@/components/infra/RuntimeDetail";
import { clusterTone as rawClusterTone, daemonTone, environmentHealth, ReadinessRing } from "@/components/infra/shared";
import { ModuleCard } from "@/components/shell/ModulePage";
import { Button } from "@/components/ui/button";
import { Menu, MenuItem, MenuLabel } from "@/components/ui/menu";
import { StatusDot, Tag } from "@/components/ui/pill";
import { useToast } from "@/components/ui/toast";
import { Tooltip, TooltipContent, TooltipTrigger } from "@/components/ui/tooltip";
import { cn } from "@/lib/cn";
import { probeMachineTools, type Agent, type Machine, type MachineTool } from "@/lib/catalog";
import type { WidgetSize } from "@/lib/console";
import type { App } from "@/lib/delivery";
import { ApiFailure } from "@/lib/errors";
import { useI18n } from "@/lib/i18n";
import { nodeCountsCurrent, reconnectCluster, type Cluster, type ClusterNode, type Environment } from "@/lib/infra";
import { useSession } from "@/lib/session";
import { useFormat } from "@/lib/useFormat";

export type InfraTone = "ok" | "warn" | "err" | "run" | "off";

const TONE_BAR: Record<InfraTone, string> = {
  err: "bg-err",
  warn: "bg-warn",
  run: "bg-run",
  ok: "bg-ok",
  off: "bg-ink-4",
};

export function machineTone(machine: Machine): InfraTone {
  if (machine.daemon_state === "online") return "ok";
  if (machine.daemon_state === "offline") return "err";
  return "off";
}

export function clusterTone(cluster: Cluster): InfraTone {
  const ready = cluster.ready_node_count ?? 0;
  const total = cluster.node_count ?? 0;
  if (cluster.state === "failed" || cluster.state === "destroyed") return "err";
  if (cluster.state === "degraded" || cluster.state === "unreachable") return "warn";
  if (cluster.state === "installing" || cluster.state === "destroying" || cluster.state === "detaching") return "run";
  // A failed or expired observation cannot vouch for a healthy cluster, even while the recorded
  // state is still settling.
  if (cluster.state === "ready" && ["unreachable", "stale"].includes(cluster.connectivity?.state ?? "")) return "warn";
  if (cluster.state === "ready") return total > 0 && ready < total ? "warn" : "ok";
  return "off";
}

export function environmentTone(environment: Environment, clustersById: Map<string, Cluster>): InfraTone {
  const related = environment.cluster_ids
    .map((id) => clustersById.get(id))
    .filter((cluster): cluster is Cluster => Boolean(cluster));
  if (related.length === 0) return "off";
  if (related.length !== environment.cluster_ids.length) return "warn";
  if (related.some((cluster) => clusterTone(cluster) === "err")) return "err";
  if (related.some((cluster) => clusterTone(cluster) !== "ok")) return "warn";
  return "ok";
}

/**
 * Shared tactile tool-probe button for an online machine card, row or widget.
 */
export function MachineProbeButton({
  machine,
  compact = false,
  onProbed,
}: {
  machine: Machine;
  compact?: boolean;
  onProbed?: () => void;
}) {
  const { t } = useI18n();
  const session = useSession();
  const { toast } = useToast();
  const [probing, setProbing] = useState(false);

  if (machine.daemon_state !== "online") return null;

  const probe = async () => {
    if (probing) return;
    setProbing(true);
    try {
      await probeMachineTools(session.config, session.config.workspaceId ?? "", machine.id);
      toast({ message: t("console.machine.probed", { name: machine.name }) });
      onProbed?.();
    } catch (error) {
      const failure = error instanceof ApiFailure ? error : null;
      toast({ message: failure ? t(failure.messageKey) || failure.code : t("console.machine.probeFailed"), tone: "error" });
    } finally {
      setProbing(false);
    }
  };

  return (
    <button
      type="button"
      className={cn(
        "console-action-pill pointer-events-auto relative z-20 inline-flex flex-none items-center justify-center gap-1 rounded-pill font-medium focus-visible:outline-none focus-visible:shadow-ring",
        compact ? "size-7" : "h-7 px-2.5 text-micro",
      )}
      aria-label={t("console.machine.probe", { name: machine.name })}
      title={t("console.machine.probe", { name: machine.name })}
      disabled={probing}
      onClick={(event) => {
        event.stopPropagation();
        void probe();
      }}
    >
      <Radar className={cn("h-3.5 w-3.5", probing && "animate-spin")} aria-hidden="true" />
      {compact ? null : <span>{t("console.action.probe")}</span>}
    </button>
  );
}

/**
 * Shared tactile reconnect button for a degraded or failed cluster card, row or widget.
 */
export function ClusterReconnectButton({
  cluster,
  compact = false,
  onReconnected,
}: {
  cluster: Cluster;
  compact?: boolean;
  onReconnected?: () => void;
}) {
  const { t } = useI18n();
  const session = useSession();
  const { toast } = useToast();
  const [reconnecting, setReconnecting] = useState(false);

  const tone = clusterTone(cluster);
  const canReconnect = session.can("infra.cluster.adopt") && (tone === "warn" || tone === "err");
  if (!canReconnect) return null;

  const reconnect = async () => {
    if (reconnecting) return;
    setReconnecting(true);
    try {
      await reconnectCluster(session.config, session.config.workspaceId ?? "", cluster.id);
      toast({ message: t("console.infra.reconnected", { name: cluster.name }) });
      onReconnected?.();
    } catch (error) {
      const failure = error instanceof ApiFailure ? error : null;
      toast({ message: failure ? t(failure.messageKey) || failure.code : t("console.infra.reconnectFailed"), tone: "error" });
    } finally {
      setReconnecting(false);
    }
  };

  return (
    <button
      type="button"
      className={cn(
        "console-action-pill pointer-events-auto relative z-20 inline-flex flex-none items-center justify-center gap-1 rounded-pill font-medium focus-visible:outline-none focus-visible:shadow-ring",
        compact ? "size-7" : "h-7 px-2.5 text-micro",
      )}
      aria-label={t("console.infra.reconnect", { name: cluster.name })}
      title={t("console.infra.reconnect", { name: cluster.name })}
      disabled={reconnecting}
      onClick={(event) => {
        event.stopPropagation();
        void reconnect();
      }}
    >
      <RefreshCw className={cn("h-3 w-3", reconnecting && "animate-spin")} aria-hidden="true" />
      {compact ? null : <span>{t("console.action.reconnect")}</span>}
    </button>
  );
}

/**
 * Visual segmented node matrix bar for cluster topology health at a glance.
 */
export function ClusterNodeMatrix({
  ready,
  total,
  tone,
}: {
  ready: number;
  total: number;
  tone: InfraTone;
}) {
  const cellCount = Math.min(Math.max(total, 1), 12);
  const readyCells = total > 0 ? Math.round((ready / total) * cellCount) : 0;
  return (
    <div className="flex items-center gap-1" aria-hidden="true">
      {Array.from({ length: cellCount }, (_, idx) => {
        const isReady = idx < readyCells;
        return (
          <span
            key={idx}
            className={cn(
              "h-2 flex-1 rounded-[4px] transition-all duration-300",
              isReady
                ? "bg-ok opacity-90"
                : tone === "err"
                  ? "bg-err opacity-80"
                  : tone === "warn"
                    ? "bg-warn opacity-85 animate-pulse-soft"
                    : "bg-surface-3",
            )}
          />
        );
      })}
    </div>
  );
}

/**
 * Shared quick deploy menu for an environment card, row or widget.
 */
export function EnvironmentDeployTrigger({
  environment,
  apps,
  canDeploy,
  compact = false,
  onDeploy,
}: {
  environment: Environment;
  apps: App[];
  canDeploy: boolean;
  compact?: boolean;
  onDeploy: (app: App) => void;
}) {
  const { t } = useI18n();
  if (!canDeploy || apps.length === 0) return null;
  return (
    <Menu
      align="end"
      trigger={() => (
        <button
          type="button"
          aria-label={t("console.apps.deploy", { name: environment.name })}
          title={t("console.apps.deploy", { name: environment.name })}
          className={cn(
            "console-action-pill pointer-events-auto relative z-20 inline-flex flex-none items-center justify-center gap-1 rounded-pill font-medium focus-visible:outline-none focus-visible:shadow-ring",
            compact ? "size-7" : "h-7 px-2.5 text-micro",
          )}
        >
          <Rocket className="h-3 w-3" aria-hidden="true" />
          {compact ? null : <span>{t("console.action.deploy")}</span>}
        </button>
      )}
    >
      {({ close }) => (
        <>
          <MenuLabel>{environment.name}</MenuLabel>
          {apps.map((app) => (
            <MenuItem
              key={app.id}
              onSelect={() => {
                close();
                onDeploy(app);
              }}
            >
              {app.name}
            </MenuItem>
          ))}
        </>
      )}
    </Menu>
  );
}

/**
 * Canonical unified Machine card shared between the Console desktop (2x2, 3x2, 4x2)
 * and the Infrastructure Machines list page (Card and List modes).
 */
export function MachineCard({
  machine,
  boundAgents = [],
  machineNodes = [],
  versionCell,
  extraFooterActions,
  embedded = false,
  onOpenTool,
  onProbed,
}: {
  machine: Machine;
  boundAgents?: Agent[];
  machineNodes?: ClusterNode[];
  versionCell?: ReactNode;
  extraFooterActions?: ReactNode;
  embedded?: boolean;
  onOpenTool: (tool: MachineTool) => void;
  onProbed?: () => void;
}) {
  const { t } = useI18n();
  const format = useFormat();
  const revoked = Boolean(machine.registrations?.some((registration) => registration.state === "revoked"));
  const tools = installedTools(machine);
  const tone = revoked ? "off" : daemonTone(machine.daemon_state);
  const subtitle =
    machine.hostname && machine.hostname !== machine.name ? machine.hostname : `${machine.os} · ${machine.arch}`;

  return (
    <ModuleCard
      href={`#/infra/machines/${machine.id}`}
      overlay
      embedded={embedded}
      label={t("infra.machine.detail.open", { name: machine.name })}
      media={<MachinePlate machine={machine} revoked={revoked} size={42} />}
      title={machine.name}
      badges={
        <>
          <StatusDot tone={tone === "ok" ? "ok" : tone === "warn" ? "warn" : tone === "err" ? "err" : "off"} />
          {machineNodes.length > 0 ? (
            <span className="inline-flex items-center gap-1 rounded-pill bg-surface-3 px-2 py-0.5 text-[10px] tabular-nums text-ink-3">
              <Boxes className="h-2.5 w-2.5" aria-hidden="true" />
              {t("infra.cluster.nodeCount", { count: machineNodes.length })}
            </span>
          ) : null}
        </>
      }
      subtitle={subtitle}
      footer={
        <>
          {boundAgents.length === 0 ? (
            <span className="truncate text-ink-4">{t("infra.machine.noAgents")}</span>
          ) : (
            <div className="flex min-w-0 items-center">
              {boundAgents.slice(0, 5).map((agent) => (
                <Tooltip key={agent.id}>
                  <TooltipTrigger asChild>
                    <a
                      href={`#/agents/${agent.id}`}
                      aria-label={t("infra.machine.agent.open", { name: agent.name })}
                      className="pointer-events-auto relative z-30 -ml-1.5 block rounded-[9px] transition-transform duration-150 first:ml-0 hover:z-40 hover:-translate-y-0.5 focus-visible:outline-none focus-visible:shadow-ring"
                    >
                      <AgentMark
                        agentId={agent.id}
                        name={agent.name}
                        size={24}
                        showTitle={false}
                        className="ring-2 ring-surface"
                      />
                    </a>
                  </TooltipTrigger>
                  <TooltipContent>{agent.name}</TooltipContent>
                </Tooltip>
              ))}
              {boundAgents.length > 5 ? (
                <span className="ml-1 font-mono text-micro text-ink-4">+{boundAgents.length - 5}</span>
              ) : null}
            </div>
          )}
          <span className="ml-auto flex flex-none items-center gap-2">
            {versionCell ?? (
              <span className="font-mono text-micro text-ink-4">
                {machine.daemon_version ? `v${machine.daemon_version}` : machine.last_seen_at ? format.relative(machine.last_seen_at) : "—"}
              </span>
            )}
          </span>
        </>
      }
      footerActions={
        <>
          {extraFooterActions}
          {!revoked ? <MachineProbeButton machine={machine} onProbed={onProbed} /> : null}
        </>
      }
    >
      <div className="pointer-events-auto relative z-30 flex min-h-[28px] items-center justify-between gap-2">
        <ToolTiles tools={tools} onOpen={onOpenTool} />
        {machine.last_seen_at ? (
          <span className="ml-auto flex-none font-mono text-micro text-ink-4">
            {format.relative(machine.last_seen_at)}
          </span>
        ) : null}
      </div>
    </ModuleCard>
  );
}

/**
 * Canonical unified Cluster card shared between the Console desktop (2x2, 3x2, 4x2)
 * and the Infrastructure Clusters list page (Card and List modes).
 */
export function ClusterCard({
  cluster,
  environmentNames,
  embedded = false,
  onChanged,
}: {
  cluster: Cluster;
  environmentNames: Map<string, string>;
  embedded?: boolean;
  onChanged?: () => void;
}) {
  const { t } = useI18n();
  const format = useFormat();
  const ready = cluster.ready_node_count ?? 0;
  const total = cluster.node_count ?? 0;
  const tone = clusterTone(cluster);
  // Counts stop describing the cluster as soon as it is unreachable or the observation expired.
  const nodesCurrent = nodeCountsCurrent(cluster);
  const ringTone =
    !nodesCurrent || total === 0
      ? "neutral"
      : cluster.state === "ready"
        ? ready >= total
          ? "ok"
          : "warn"
        : tone === "err"
          ? "err"
          : tone === "warn"
            ? "warn"
            : "neutral";
  const connectivity = cluster.connectivity;
  const category = connectivity?.category;
  // One line says why the cluster is not current: connection problem, expired observation or the
  // last failure. Otherwise the card dates the last real change.
  const note: { tone: "err" | "warn"; text: string; mono?: boolean } | null =
    connectivity?.state === "unreachable" && category
      ? { tone: "err", text: t(`infra.cluster.category.${category}`) }
      : connectivity?.state === "stale"
        ? { tone: "warn", text: t("infra.cluster.connectivity.stale") }
        : cluster.last_error?.code
          ? { tone: "err", text: cluster.last_error.code, mono: true }
          : category
            ? { tone: "warn", text: t(`infra.cluster.category.${category}`) }
            : null;
  const environments = cluster.environment_ids ?? [];

  return (
    <ModuleCard
      href={`#/infra/clusters/${cluster.id}`}
      overlay
      embedded={embedded}
      label={t("infra.cluster.open", { name: cluster.name })}
      media={
        <ReadinessRing
          ready={ready}
          total={total}
          label={t("infra.node.title")}
          tone={ringTone}
          size={44}
          compact
          known={nodesCurrent}
        />
      }
      title={cluster.name}
      badges={
        <>
          <StatusDot tone={tone} />
          {cluster.distribution ? (
            <Tag className="h-[18px] font-mono text-micro">{cluster.distribution}</Tag>
          ) : null}
        </>
      }
      subtitle={cluster.api_server || undefined}
      footer={
        <>
          {note ? (
            <span
              className={cn(
                "inline-flex min-w-0 flex-1 items-center gap-1",
                note.tone === "err" ? "text-err" : "text-warn",
              )}
            >
              <AlertTriangle className="h-3 w-3 flex-none" aria-hidden="true" />
              <span className={cn("truncate", note.mono && "font-mono text-micro")}>{note.text}</span>
            </span>
          ) : (
            <span className="truncate text-micro text-ink-4">
              {cluster.updated_at ? format.relative(cluster.updated_at) : "—"}
            </span>
          )}
          {cluster.ingress_class ? (
            <span className="ml-auto flex-none font-mono text-micro text-ink-3">{cluster.ingress_class}</span>
          ) : null}
        </>
      }
      footerActions={<ClusterReconnectButton cluster={cluster} onReconnected={onChanged} />}
    >
      <div className="flex flex-col gap-2">
        <ClusterNodeMatrix ready={nodesCurrent ? ready : 0} total={total} tone={nodesCurrent ? tone : "off"} />
        <div className="flex flex-wrap items-center gap-1">
          {environments.slice(0, 3).map((id) => (
            <a
              key={id}
              href={`#/infra/environments/${id}`}
              className="console-inset-tile-interactive inline-flex h-[20px] items-center gap-1 rounded-pill bg-surface/85 px-2 text-micro text-ink-2 hover:bg-surface hover:text-ink"
            >
              <Layers className="h-2.5 w-2.5" aria-hidden="true" />
              {environmentNames.get(id) ?? id.slice(0, 6)}
            </a>
          ))}
          {environments.length > 3 ? (
            <span className="text-micro text-ink-3">+{environments.length - 3}</span>
          ) : null}
          {cluster.kubernetes_version ? (
            <span className="ml-auto font-mono text-micro text-ink-3">{cluster.kubernetes_version}</span>
          ) : null}
        </div>
      </div>
    </ModuleCard>
  );
}

/**
 * Canonical unified Environment card shared between the Console desktop (2x2, 3x2, 4x2)
 * and the Infrastructure Environments list page (Card and List modes).
 */
export function EnvironmentCard({
  environment,
  clusters,
  apps = [],
  canManageEnv = false,
  canDeploy = false,
  embedded = false,
  onEdit,
  onDeploy,
}: {
  environment: Environment;
  clusters: Cluster[];
  apps?: App[];
  canManageEnv?: boolean;
  canDeploy?: boolean;
  embedded?: boolean;
  onEdit?: () => void;
  onDeploy: (app: App) => void;
}) {
  const { t } = useI18n();
  const format = useFormat();
  const status = environmentHealth(environment, clusters);
  const scopeCount = environment.app_scope_count ?? 0;

  return (
    <ModuleCard
      href={`#/infra/environments/${environment.id}`}
      overlay
      embedded={embedded}
      label={t("infra.env.open", { name: environment.name })}
      actions={
        canManageEnv && onEdit ? (
          <Button
            size="icon-xs"
            variant="ghost"
            className="console-icon-pill size-7 rounded-full"
            aria-label={t("common.edit")}
            title={t("common.edit")}
            onClick={onEdit}
          >
            <Pencil className="h-3.5 w-3.5" aria-hidden="true" />
          </Button>
        ) : undefined
      }
      media={
        <span className="console-inset-tile grid size-[42px] flex-none place-items-center rounded-xl text-ink-2">
          <Target className="h-4 w-4" aria-hidden="true" />
        </span>
      }
      title={environment.name}
      badges={<StatusDot tone={status.tone} />}
      subtitle={environment.description || environment.namespace || undefined}
      footer={
        <>
          {environment.namespace ? (
            <span className="min-w-0 truncate font-mono text-micro text-ink-3">{environment.namespace}</span>
          ) : null}
          {environment.namespace && environment.updated_at ? <span className="text-ink-4">·</span> : null}
          {environment.updated_at ? (
            <span className="flex-none text-micro text-ink-4">{format.relative(environment.updated_at)}</span>
          ) : null}
        </>
      }
      footerActions={
        <EnvironmentDeployTrigger
          environment={environment}
          apps={apps}
          canDeploy={canDeploy}
          onDeploy={onDeploy}
        />
      }
    >
      <div className="flex flex-wrap items-center gap-1.5">
        {environment.cluster_ids.slice(0, 3).map((id) => {
          const cluster = clusters.find((item) => item.id === id);
          const cTone = cluster ? rawClusterTone(cluster.state) : "neutral";
          const dot = cTone === "ok" ? "ok" : cTone === "err" ? "err" : cTone === "warn" ? "warn" : "off";
          return (
            <a
              key={id}
              href={`#/infra/clusters/${id}`}
              className="console-inset-tile-interactive inline-flex h-[22px] items-center gap-1.5 rounded-pill bg-surface/85 px-2.5 text-micro text-ink-2 hover:bg-surface hover:text-ink"
            >
              <StatusDot tone={dot} />
              {cluster?.name ?? id.slice(0, 6)}
            </a>
          );
        })}
        {environment.cluster_ids.length > 3 ? (
          <span className="text-micro text-ink-4">+{environment.cluster_ids.length - 3}</span>
        ) : null}
        {scopeCount > 0 ? (
          <span className="ml-auto inline-flex items-center gap-1 text-micro tabular-nums text-ink-3">
            <Boxes className="h-3 w-3 text-ink-4" aria-hidden="true" />
            {t("console.infra.appCount", { count: scopeCount })}
          </span>
        ) : null}
      </div>
    </ModuleCard>
  );
}

/** Single-machine desktop widget with installed runtime dock and tactile tool probe action. */
export function MachineWidget({ machine, size }: { machine: Machine; size: WidgetSize }) {
  const { t } = useI18n();
  const { machinesState, agents } = useConsoleData();
  const [toolDetail, setToolDetail] = useState<MachineTool | null>(null);

  const tone = machineTone(machine);
  const installed = (machine.tools ?? []).filter((tool) => tool.installed);
  const meta = [
    machine.os && machine.arch ? `${machine.os}/${machine.arch}` : "",
    machine.daemon_version ? `v${machine.daemon_version}` : "",
  ]
    .filter(Boolean)
    .join(" · ");

  if (size === "1x1") {
    return (
      <div className="relative flex h-full flex-col justify-between p-3">
        <a
          href={`#/infra/machines/${machine.id}`}
          aria-label={t("console.infra.open", { kind: t("console.infra.machine"), name: machine.name })}
          className="absolute inset-0 z-0 rounded-[20px] focus-visible:outline-none focus-visible:shadow-ring"
        />
        <div className="pointer-events-none relative z-10 flex items-center justify-between">
          <span className="console-inset-tile grid size-9 place-items-center rounded-xl text-ink-2">
            <HardDrive className="h-4 w-4" aria-hidden="true" />
          </span>
          <StatusDot tone={tone} />
        </div>
        <div className="pointer-events-none relative z-10 min-w-0">
          <b className="block truncate text-tiny font-semibold text-ink">{machine.name}</b>
          <span className="block truncate font-mono text-[10px] text-ink-4">
            {machine.os}/{machine.arch}
          </span>
        </div>
      </div>
    );
  }

  if (size === "2x1") {
    return (
      <div className="relative flex h-full items-center gap-3 px-3.5 py-2.5">
        <a
          href={`#/infra/machines/${machine.id}`}
          aria-label={t("console.infra.open", { kind: t("console.infra.machine"), name: machine.name })}
          className="absolute inset-0 z-0 rounded-[20px] focus-visible:outline-none focus-visible:shadow-ring"
        />
        <span className="console-inset-tile pointer-events-none relative z-10 grid size-9 flex-none place-items-center rounded-xl text-ink-2">
          <HardDrive className="h-4 w-4" aria-hidden="true" />
        </span>
        <div className="pointer-events-none relative z-10 min-w-0 flex-1">
          <div className="flex min-w-0 items-center gap-1.5">
            <b className="min-w-0 truncate text-body font-semibold text-ink">{machine.name}</b>
            <StatusDot tone={tone} />
          </div>
          <div className="mt-0.5 flex items-center gap-1.5">
            <span className="truncate font-mono text-micro text-ink-4">{meta || "—"}</span>
            {installed.length > 0 ? (
              <span className="flex flex-none items-center gap-0.5">
                {installed.slice(0, 3).map((tool) => (
                  <RuntimeLogo key={tool.tool} tool={tool.tool} className="h-3 w-3" />
                ))}
              </span>
            ) : null}
          </div>
        </div>
        <MachineProbeButton machine={machine} compact onProbed={machinesState.reload} />
      </div>
    );
  }

  const boundAgents = agents.filter((agent) => agent.machine_id === machine.id);

  return (
    <>
      <MachineCard
        machine={machine}
        boundAgents={boundAgents}
        embedded
        onOpenTool={setToolDetail}
        onProbed={machinesState.reload}
      />
      {toolDetail ? (
        <RuntimeDetailDialog machine={machine} tool={toolDetail} onClose={() => setToolDetail(null)} />
      ) : null}
    </>
  );
}

/** Single-cluster desktop widget with segmented node matrix and tactile reconnect pill. */
export function ClusterWidget({ cluster, size }: { cluster: Cluster; size: WidgetSize }) {
  const { t } = useI18n();
  const { clustersState, environmentsState, environments } = useConsoleData();

  const tone = clusterTone(cluster);
  const ready = cluster.ready_node_count ?? 0;
  const total = cluster.node_count ?? 0;
  const nodesCurrent = nodeCountsCurrent(cluster);
  const percent = nodesCurrent && total > 0 ? Math.round((ready / total) * 100) : 0;

  const onReconnected = () => {
    clustersState.reload();
    environmentsState.reload();
  };

  if (size === "1x1") {
    return (
      <div className="relative flex h-full flex-col justify-between p-3">
        <a
          href={`#/infra/clusters/${cluster.id}`}
          aria-label={t("console.infra.open", { kind: t("console.infra.cluster"), name: cluster.name })}
          className="absolute inset-0 z-0 rounded-[20px] focus-visible:outline-none focus-visible:shadow-ring"
        />
        <div className="pointer-events-none relative z-10 flex items-center justify-between">
          <span className="console-inset-tile grid size-9 place-items-center rounded-xl text-ink-2">
            <Network className="h-4 w-4" aria-hidden="true" />
          </span>
          <span className="font-mono text-small font-semibold tabular-nums text-ink">
            {nodesCurrent ? `${ready}/${total}` : "—"}
          </span>
        </div>
        <div className="pointer-events-none relative z-10 flex items-center gap-1.5 min-w-0">
          <StatusDot tone={tone} />
          <b className="min-w-0 truncate text-tiny font-semibold text-ink">{cluster.name}</b>
        </div>
      </div>
    );
  }

  if (size === "2x1") {
    return (
      <div className="relative flex h-full items-center gap-3 px-3.5 py-2.5">
        <a
          href={`#/infra/clusters/${cluster.id}`}
          aria-label={t("console.infra.open", { kind: t("console.infra.cluster"), name: cluster.name })}
          className="absolute inset-0 z-0 rounded-[20px] focus-visible:outline-none focus-visible:shadow-ring"
        />
        <span className="console-inset-tile pointer-events-none relative z-10 grid size-9 flex-none place-items-center rounded-xl text-ink-2">
          <Network className="h-4 w-4" aria-hidden="true" />
        </span>
        <div className="pointer-events-none relative z-10 min-w-0 flex-1">
          <div className="flex min-w-0 items-center gap-1.5">
            <b className="min-w-0 truncate text-body font-semibold text-ink">{cluster.name}</b>
            <StatusDot tone={tone} />
          </div>
          <div className="mt-1.5 flex items-center gap-2">
            <span className="h-1.5 flex-1 overflow-hidden rounded-pill bg-surface-3">
              <span className={cn("block h-full rounded-pill", TONE_BAR[tone])} style={{ width: `${percent}%` }} />
            </span>
            <span className="font-mono text-micro tabular-nums text-ink-3">
              {nodesCurrent ? `${ready}/${total}` : "—"}
            </span>
          </div>
        </div>
        <ClusterReconnectButton cluster={cluster} compact onReconnected={onReconnected} />
      </div>
    );
  }

  const environmentNames = new Map(environments.map((env) => [env.id, env.name]));

  return (
    <ClusterCard
      cluster={cluster}
      environmentNames={environmentNames}
      embedded
      onChanged={onReconnected}
    />
  );
}

/** Single-environment desktop widget with deployed apps pills and quick deploy menu. */
export function EnvironmentWidget({ environment, size }: { environment: Environment; size: WidgetSize }) {
  const { t } = useI18n();
  const session = useSession();
  const { clustersById, clusters, apps, openDeploy } = useConsoleData();
  const tone = environmentTone(environment, clustersById);
  const canDeploy = session.can("app.release.deploy") || session.can("app.config.save");

  const deployMenu = (
    <EnvironmentDeployTrigger
      environment={environment}
      apps={apps}
      canDeploy={canDeploy}
      compact={size === "2x1"}
      onDeploy={(app) => openDeploy(app, environment)}
    />
  );

  if (size === "1x1") {
    return (
      <div className="relative flex h-full flex-col justify-between p-3">
        <a
          href={`#/infra/environments/${environment.id}`}
          aria-label={t("console.infra.open", { kind: t("console.infra.environment"), name: environment.name })}
          className="absolute inset-0 z-0 rounded-[20px] focus-visible:outline-none focus-visible:shadow-ring"
        />
        <div className="pointer-events-none relative z-10 flex items-center justify-between">
          <span className="console-inset-tile grid size-9 place-items-center rounded-xl text-ink-2">
            <Layers className="h-4 w-4" aria-hidden="true" />
          </span>
          <StatusDot tone={tone} />
        </div>
        <b className="pointer-events-none relative z-10 truncate text-tiny font-semibold text-ink">{environment.name}</b>
      </div>
    );
  }

  if (size === "2x1") {
    return (
      <div className="relative flex h-full items-center gap-3 px-3.5 py-2.5">
        <a
          href={`#/infra/environments/${environment.id}`}
          aria-label={t("console.infra.open", { kind: t("console.infra.environment"), name: environment.name })}
          className="absolute inset-0 z-0 rounded-[20px] focus-visible:outline-none focus-visible:shadow-ring"
        />
        <span className="console-inset-tile pointer-events-none relative z-10 grid size-9 flex-none place-items-center rounded-xl text-ink-2">
          <Layers className="h-4 w-4" aria-hidden="true" />
        </span>
        <div className="pointer-events-none relative z-10 min-w-0 flex-1">
          <div className="flex min-w-0 items-center gap-1.5">
            <b className="min-w-0 truncate text-body font-semibold text-ink">{environment.name}</b>
            <StatusDot tone={tone} />
          </div>
          <span className="mt-0.5 block truncate text-micro text-ink-4">
            {t("console.infra.clusterCount", { count: environment.cluster_ids.length })}
            {typeof environment.app_scope_count === "number"
              ? ` · ${t("console.infra.appCount", { count: environment.app_scope_count })}`
              : ""}
          </span>
        </div>
        {deployMenu ? <div className="pointer-events-auto relative z-20 flex-none">{deployMenu}</div> : null}
      </div>
    );
  }

  return (
    <EnvironmentCard
      environment={environment}
      clusters={clusters}
      apps={apps}
      canDeploy={canDeploy}
      embedded
      onDeploy={(app) => openDeploy(app, environment)}
    />
  );
}
