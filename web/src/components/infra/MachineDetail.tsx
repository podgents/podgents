import { useState } from "react";
import { Download, MoreHorizontal, Pencil, RotateCcw, ShieldOff, TerminalSquare } from "lucide-react";

import { AgentMark } from "@/components/agents/AgentMark";
import { EmbeddedAlertingSection } from "@/components/alerting/EmbeddedAlertingSection";
import { ObjectAlertControls } from "@/components/alerting/ObjectAlertControls";
import { ResponsibleAgentControl } from "@/components/ops/ResponsibleAgentControl";
import { BackLink, DetailHeader, SectionCard } from "@/components/shell/ModulePage";
import { PageScaffold } from "@/components/shell/AppShell";
import { Button } from "@/components/ui/button";
import { FormField } from "@/components/ui/form-field";
import { Input } from "@/components/ui/input";
import { Menu, MenuItem } from "@/components/ui/menu";
import { Modal } from "@/components/ui/modal";
import { Pill, StatusDot, Tag } from "@/components/ui/pill";
import { useToast } from "@/components/ui/toast";
import { useMeta } from "@/hooks/useControlPlane";
import { ApiFailure } from "@/lib/errors";
import { useI18n } from "@/lib/i18n";
import { renameMachine, restoreMachine, revokeMachine, type Cluster, type ClusterNode } from "@/lib/infra";
import { TOOL_META, type Agent, type Machine, type MachineTool } from "@/lib/catalog";
import { useFormat } from "@/lib/useFormat";
import { useSession } from "@/lib/session";
import { inspectVDesktopImage, resolveVDesktopCatalog } from "@/lib/vdesktopImage";
import { installedTools } from "@/components/agents/runtime";
import { cn } from "@/lib/cn";
import { TerminalSheet } from "@/components/terminal/TerminalSheet";
import { DaemonUpdateDialog, isBelow, managesOwnDaemon } from "./DaemonUpdate";
import { MachinePlate } from "./MachineTools";
import { RuntimeLogo } from "@/components/brand/RuntimeLogo";
import { RuntimeDetailDialog, runtimeStatusKey, runtimeTone } from "./RuntimeDetail";
import { daemonTone, InfraError } from "./shared";
import { QuotaCompactStrip } from "@/components/quota/QuotaSummary";
import { VirtualDesktopPoolCard } from "./VirtualDesktopPoolCard";

/**
 * Machine detail: what this machine is, which tools it exposes, and the cluster nodes and
 * Agents it carries. Actions stay on the entity header; the sections are read-only snapshots.
 */
export function MachineDetailPage({
  machine,
  agents,
  nodes,
  clusters,
  updateTarget,
  onBack,
  onChanged,
}: {
  machine: Machine;
  agents: Agent[];
  nodes: ClusterNode[];
  clusters: Cluster[];
  updateTarget?: { target_version: string; min_daemon_version?: string; artifact_available: boolean } | null;
  onBack: () => void;
  onChanged: () => void;
}) {
  const { t } = useI18n();
  const format = useFormat();
  const session = useSession();
  const metaState = useMeta(session.config);
  const vdesktopCatalog = resolveVDesktopCatalog(metaState.meta?.virtual_desktop);
  const localVDesktopImageInfo =
    machine.virtual_desktop?.enabled && machine.virtual_desktop.backend !== "xvfb"
      ? inspectVDesktopImage(
          machine.virtual_desktop.running_image || machine.virtual_desktop.image,
          vdesktopCatalog,
        )
      : null;
  const poolVDesktopImageInfo = machine.virtual_desktop_pool?.enabled
    ? inspectVDesktopImage(machine.virtual_desktop_pool.image, vdesktopCatalog)
    : null;
  const { toast } = useToast();
  const [renaming, setRenaming] = useState(false);
  const [terminalOpen, setTerminalOpen] = useState(false);
  const [revoking, setRevoking] = useState(false);
  const [updating, setUpdating] = useState(false);
  const [detailTool, setDetailTool] = useState<MachineTool | null>(null);
  const [busy, setBusy] = useState(false);
  const [failure, setFailure] = useState<ApiFailure | null>(null);

  const canRename = session.can("infra.machine.rename");
  const canShell = session.can("infra.machine.shell");
  const canUpdateMachine = session.can("infra.machine.update");
  const canRevoke = session.can("infra.machine.revoke");
  const canManage = canRename || canUpdateMachine || canRevoke;
  const canReadAlerts = session.can("infra.read");
  const revoked = machine.registrations?.some((registration) => registration.state === "revoked") ?? false;
  const isDesktop = machine.kind === "desktop";
  const canRestoreDesktop =
    canRevoke && revoked && isDesktop && machine.revocation_reason === "admin_revoked";
  const tools = installedTools(machine);
  const targetVersion = updateTarget?.target_version;
  const canUpdate =
    canUpdateMachine &&
    !revoked &&
    Boolean(targetVersion) &&
    updateTarget?.artifact_available !== false &&
    managesOwnDaemon(machine) &&
    isBelow(machine.daemon_version, targetVersion);
  // A machine detail carries only what this machine runs: the incoming lists hold every record of
  // the workspace, and an Agent or node belongs here only when it names this machine.
  const machineAgents = agents.filter((agent) => agent.machine_id === machine.id);
  const machineNodes = nodes.filter((node) => node.machine_id === machine.id);
  const otherRegistrations = Math.max(0, (machine.registrations?.length ?? 1) - 1);
  const stateLabel = revoked ? t("machine.state.revoked") : t(`machine.state.${machine.daemon_state}`);
  const clusterName = (id: string) => clusters.find((cluster) => cluster.id === id)?.name ?? id.slice(0, 8);

  const revoke = async () => {
    if (busy) return;
    setBusy(true);
    setFailure(null);
    try {
      await revokeMachine(session.config, session.config.workspaceId ?? "", machine.id);
      toast({ message: t("infra.machine.revoked") });
      setRevoking(false);
      onChanged();
    } catch (error) {
      setFailure(error instanceof ApiFailure ? error : null);
    } finally {
      setBusy(false);
    }
  };

  const restore = async () => {
    if (busy) return;
    setBusy(true);
    setFailure(null);
    try {
      await restoreMachine(session.config, session.config.workspaceId ?? "", machine.id);
      toast({ message: t("infra.machine.restored") });
      onChanged();
    } catch (error) {
      setFailure(error instanceof ApiFailure ? error : null);
      toast({ message: t("infra.machine.restoreFailed"), tone: "error" });
    } finally {
      setBusy(false);
    }
  };

  const scrollToAlerts = () => {
    document.getElementById("object-alerting-section")?.scrollIntoView({ behavior: "smooth", block: "start" });
  };

  return (
    <PageScaffold
      wide
      header={
        <>
          <div className="mb-3">
            <BackLink label={t("infra.machine.back")} onClick={onBack} />
          </div>
          <DetailHeader
            wash={!revoked}
            media={<MachinePlate machine={machine} revoked={revoked} size={52} />}
            title={machine.name}
            badges={
              <>
                <Pill tone={revoked ? "neutral" : daemonTone(machine.daemon_state) === "ok" ? "ok" : "warn"} size="sm">
                  {stateLabel}
                </Pill>
                {machine.kind === "desktop" ? (
                  <Tag className="h-[18px] text-micro">{t("infra.machine.desktopDevice")}</Tag>
                ) : null}
              </>
            }
            subtitle={machine.hostname && machine.hostname !== machine.name ? machine.hostname : `${machine.os} · ${machine.arch}`}
            meta={
              <>
                <span className="font-mono text-tiny text-ink-3">{machine.os} · {machine.arch}</span>
                <span>
                  {machine.last_seen_at
                    ? t("infra.machine.lastSeen", { time: format.relative(machine.last_seen_at) })
                    : t("infra.machine.neverSeen")}
                </span>
                {machine.daemon_version ? (
                  <span className="font-mono text-tiny text-ink-3">Daemon {machine.daemon_version}</span>
                ) : null}
                {machine.virtual_desktop?.enabled ? (
                  <span className="inline-flex items-center gap-1 rounded-pill bg-surface-2 px-2 py-0.5 text-tiny text-ink-2">
                    <span
                      className={cn(
                        "h-1.5 w-1.5 rounded-full",
                        machine.virtual_desktop.state === "running"
                          ? "bg-ok"
                          : machine.virtual_desktop.state === "error"
                            ? "bg-err"
                            : "bg-[#8b7cf6]",
                      )}
                      aria-hidden="true"
                    />
                    {t("settings.vdesktop.title")} · {t(`settings.vdesktop.state.${machine.virtual_desktop.state === "preparing" ? "starting" : machine.virtual_desktop.state}`)}
                    {localVDesktopImageInfo?.updateAvailable ? (
                      <span className="font-mono text-info">
                        · {t("settings.vdesktop.updateAvailable", { version: vdesktopCatalog.recommendedTag })}
                      </span>
                    ) : null}
                  </span>
                ) : null}
                {machine.virtual_desktop_pool?.enabled ? (
                  <span className="inline-flex items-center gap-1 rounded-pill bg-surface-2 px-2 py-0.5 text-tiny text-ink-2 tabular-nums">
                    <span
                      className={cn(
                        "h-1.5 w-1.5 rounded-full",
                        !machine.virtual_desktop_pool.docker_available
                          ? "bg-warn"
                          : machine.virtual_desktop_pool.running_instances > 0
                            ? "bg-ok"
                            : "bg-[#8b7cf6]",
                      )}
                      aria-hidden="true"
                    />
                    {t("infra.vdesktopPool.title")} · {machine.virtual_desktop_pool.active_instances}/{machine.virtual_desktop_pool.max_instances}
                    {poolVDesktopImageInfo?.updateAvailable ? (
                      <span className="font-mono text-info">
                        · {t("settings.vdesktop.updateAvailable", { version: vdesktopCatalog.recommendedTag })}
                      </span>
                    ) : null}
                  </span>
                ) : null}
              </>
            }
            actions={
              canRestoreDesktop ? (
                <Button size="sm" variant="primary" onClick={() => void restore()} disabled={busy}>
                  <RotateCcw className="ic" aria-hidden="true" />
                  {t("infra.machine.restore")}
                </Button>
              ) : (canManage || canShell || canReadAlerts) && !revoked ? (
                <>
                  {canShell ? (
                    <Button size="sm" onClick={() => setTerminalOpen(true)}>
                      <TerminalSquare className="ic" aria-hidden="true" />
                      {t("terminal.open")}
                    </Button>
                  ) : null}
                  {canReadAlerts ? (
                    <>
                      <ResponsibleAgentControl
                        objectKind="machine"
                        objectId={machine.id}
                        objectName={machine.name}
                        canManage={session.can("infra.machine.collector.configure")}
                      />
                      <ObjectAlertControls scopeKind="machine" scopeId={machine.id} onOpenAlerts={scrollToAlerts} />
                    </>
                  ) : null}
                  {canRename ? (
                    <Button size="sm" onClick={() => setRenaming(true)}>
                      <Pencil className="ic" aria-hidden="true" />
                      {t("infra.machine.rename")}
                    </Button>
                  ) : null}
                  {canUpdate ? (
                    <Button size="sm" variant="primary" onClick={() => setUpdating(true)}>
                      <Download className="ic" aria-hidden="true" />
                      {t("infra.machine.update.action")}
                    </Button>
                  ) : null}
                  {canRevoke ? (
                    <Menu
                      align="end"
                      trigger={() => (
                        <Button size="icon" variant="ghost" aria-label={t("common.more")}>
                          <MoreHorizontal className="ic" aria-hidden="true" />
                        </Button>
                      )}
                    >
                      {({ close }) => (
                        <MenuItem
                          icon={<ShieldOff className="ic h-4 w-4" aria-hidden="true" />}
                          onSelect={() => {
                            close();
                            setRevoking(true);
                            setFailure(null);
                          }}
                        >
                          {t("infra.machine.revoke")}
                        </MenuItem>
                      )}
                    </Menu>
                  ) : null}
                </>
              ) : null
            }
            footer={
              <>
                <span className="text-micro text-ink-3">
                  {t("infra.machine.detail.tools")} · {tools.length}
                </span>
                <span className="text-micro text-ink-3">
                  {t("infra.machine.detail.nodes")} · {machineNodes.length}
                </span>
                <span className="text-micro text-ink-3">
                  {t("infra.machine.agents")} · {machineAgents.length}
                </span>
              </>
            }
          />
        </>
      }
    >
      {revoked ? (
        <div className="mt-4 rounded-xl border border-line bg-surface-2 px-3.5 py-2.5 text-mini text-ink-3">
          {isDesktop && machine.revocation_reason === "admin_revoked"
            ? t("infra.machine.revokedDesktopHint")
            : isDesktop && machine.revocation_reason === "restored"
              ? t("infra.machine.restoredDesktopHint")
              : isDesktop && machine.revocation_reason === "user_disconnected"
                ? t("infra.machine.disconnectedDesktopHint")
                : t("infra.machine.revokedHint")}
        </div>
      ) : null}

      <div data-section-grid="" className="mt-4 grid gap-4 desk:auto-rows-[360px] desk:grid-cols-2">
        <SectionCard
          scroll
          title={t("infra.machine.overview")}
          bodyClassName="grid grid-cols-2 content-start gap-x-4 gap-y-3 p-[18px]"
        >
          <DetailField label={t("infra.machine.detail.hostname")} value={machine.hostname || "—"} mono />
          <DetailField label={t("infra.machine.detail.registeredAt")} value={format.dateTime(machine.created_at)} />
          <DetailField label={t("infra.machine.os")} value={`${machine.os} · ${machine.arch}`} />
          <DetailField label={t("infra.machine.daemon")} value={machine.daemon_version || "—"} mono />
          {isDesktop && machine.owner_name ? (
            <DetailField label={t("infra.machine.detail.owner")} value={machine.owner_name} />
          ) : null}
          <DetailField
            label={t("infra.machine.detail.workspaces")}
            value={
              otherRegistrations > 0
                ? `${t("infra.machine.thisWorkspace")} · ${t("infra.machine.otherWorkspaces", { count: otherRegistrations })}`
                : t("infra.machine.thisWorkspace")
            }
          />
          <DetailField
            label={t("infra.machine.lastSeenLabel")}
            value={machine.last_seen_at ? format.relative(machine.last_seen_at) : t("infra.machine.neverSeen")}
          />
        </SectionCard>

        <SectionCard
          scroll
          title={t("infra.machine.detail.tools")}
          count={tools.length}
          bodyClassName="p-0"
          className="overflow-hidden"
        >
          {tools.length === 0 ? (
            <p className="m-0 px-[18px] py-6 text-small text-ink-4">{t("infra.machine.noTools")}</p>
          ) : (
            <div className="flex flex-col">
              {tools.map((tool) => {
                const tone = runtimeTone(tool);
                const status = t(runtimeStatusKey(tool));
                return (
                  <button
                    key={tool.tool}
                    type="button"
                    onClick={() => setDetailTool(tool)}
                    className="group flex w-full items-center gap-3 border-b border-line-soft px-[18px] py-3 text-left transition-colors duration-150 last:border-b-0 hover:bg-surface-2 focus-visible:outline-none focus-visible:shadow-ring-inset"
                  >
                    <span className={cn("runtime-tile", tone !== "ok" && tone)}>
                      <RuntimeLogo tool={tool.tool} />
                    </span>
                    <span className="min-w-0 flex-1">
                      <span className="block truncate text-body font-medium text-ink">{TOOL_META[tool.tool].name}</span>
                      <span className="block truncate text-micro text-ink-3">
                        {tool.version ? tool.version : t("infra.machine.tool.versionUnknown")}
                      </span>
                    </span>
                    {tool.quota ? <QuotaCompactStrip quota={tool.quota} className="hidden sm:inline-flex" /> : null}
                    <StatusDot tone={tone === "ok" ? "ok" : tone === "warn" ? "warn" : "err"} />
                    <span className="text-tiny text-ink-3">{status}</span>
                  </button>
                );
              })}
            </div>
          )}
        </SectionCard>

        <SectionCard
          scroll
          title={t("infra.machine.detail.nodes")}
          count={machineNodes.length}
          bodyClassName="p-0"
          className="overflow-hidden"
        >
          {machineNodes.length === 0 ? (
            <p className="m-0 px-[18px] py-6 text-small text-ink-4">{t("infra.machine.detail.noNodes")}</p>
          ) : (
            <div className="flex flex-col">
              {machineNodes.map((node) => (
                <a
                  key={node.id}
                  href={`#/infra/clusters/${node.cluster_id}`}
                  className="group flex items-center gap-3 border-b border-line-soft px-[18px] py-3 transition-colors duration-150 last:border-b-0 hover:bg-surface-2 focus-visible:outline-none focus-visible:shadow-ring-inset"
                >
                  <StatusDot tone={node.ready ? "ok" : "warn"} />
                  <span className="min-w-0 flex-1">
                    <span className="block truncate text-body font-medium text-ink">{node.name}</span>
                    <span className="block truncate text-micro text-ink-3">{clusterName(node.cluster_id)}</span>
                  </span>
                  <Tag className="h-[18px] text-micro">
                    {node.role === "control_plane" ? t("infra.node.roleShort.controlPlane") : t("infra.node.roleShort.worker")}
                  </Tag>
                  <span className="text-tiny text-ink-3">{t(`infra.node.state.${node.state}`)}</span>
                </a>
              ))}
            </div>
          )}
        </SectionCard>

        <SectionCard
          scroll
          title={t("infra.machine.agents")}
          count={machineAgents.length}
          bodyClassName="p-0"
          className="overflow-hidden"
        >
          {machineAgents.length === 0 ? (
            <p className="m-0 px-[18px] py-6 text-small text-ink-4">{t("infra.machine.noAgents")}</p>
          ) : (
            <div className="flex flex-col">
              {machineAgents.map((agent) => (
                <a
                  key={agent.id}
                  href={`#/agents/${agent.id}`}
                  className="group flex items-center gap-3 border-b border-line-soft px-[18px] py-3 transition-colors duration-150 last:border-b-0 hover:bg-surface-2 focus-visible:outline-none focus-visible:shadow-ring-inset"
                >
                  <AgentMark agentId={agent.id} name={agent.name} size={28} showTitle={false} />
                  <span className="min-w-0 flex-1">
                    <span className="block truncate text-body font-medium text-ink">{agent.name}</span>
                    <span className="block truncate text-micro text-ink-3">
                      {agent.tool ? TOOL_META[agent.tool]?.name : ""}
                      {agent.model ? ` · ${agent.model}` : ""}
                    </span>
                  </span>
                  <StatusDot tone={agent.enabled ? "ok" : "off"} />
                  <span className="text-tiny text-ink-3">
                    {t(agent.enabled ? "agent.status.enabled" : "agent.status.disabled")}
                  </span>
                </a>
              ))}
            </div>
          )}
        </SectionCard>
      </div>

      {!revoked ? (
        <VirtualDesktopPoolCard
          config={session.config}
          machine={machine}
          canEdit={session.can("infra.machine.vdesktop.configure")}
          vdesktopMeta={metaState.meta?.virtual_desktop}
          onChanged={onChanged}
          className="mt-4"
        />
      ) : null}

      {canReadAlerts && !revoked ? (
        <EmbeddedAlertingSection
          scopeKind="machine"
          scopeId={machine.id}
          scopeName={machine.name}
          className="mt-4"
        />
      ) : null}

      <TerminalSheet
        open={terminalOpen}
        onOpenChange={setTerminalOpen}
        target={`machine/${machine.id}`}
        label={machine.name}
      />

      {renaming ? (
        <MachineRenameDialog machine={machine} onClose={() => setRenaming(false)} onRenamed={onChanged} />
      ) : null}

      {updating && targetVersion ? (
        <DaemonUpdateDialog
          machines={[machine]}
          targetVersion={targetVersion}
          canForce={canUpdateMachine}
          onClose={() => setUpdating(false)}
          onDone={onChanged}
        />
      ) : null}

      {detailTool ? (
        <RuntimeDetailDialog machine={machine} tool={detailTool} onClose={() => setDetailTool(null)} />
      ) : null}

      <Modal
        open={revoking}
        onClose={() => setRevoking(false)}
        parent={t("infra.title")}
        title={t("infra.machine.revokeTitle")}
        description={machine.name}
        lead={
          <span className="grid h-9 w-9 place-items-center rounded-[10px] bg-err-bg text-err">
            <ShieldOff className="ic" />
          </span>
        }
        footer={
          <>
            <Button onClick={() => setRevoking(false)}>{t("common.cancel")}</Button>
            <Button variant="danger" onClick={() => void revoke()} disabled={busy}>
              {t("infra.machine.revoke")}
            </Button>
          </>
        }
      >
        <div className="rounded-xl border border-line bg-surface-2 px-3.5 py-3 text-mini text-ink-2">
          {t(isDesktop ? "infra.machine.revokeDesktopBody" : "infra.machine.revokeBody", { name: machine.name })}
        </div>
        {failure ? <InfraError failure={failure} /> : null}
      </Modal>
    </PageScaffold>
  );
}

function DetailField({ label, value, mono = false }: { label: string; value: string; mono?: boolean }) {
  return (
    <div className="min-w-0">
      <div className="text-micro text-ink-4">{label}</div>
      <div className={mono ? "truncate font-mono text-mini text-ink-2" : "truncate text-mini text-ink-2"}>{value}</div>
    </div>
  );
}

/** Rename only changes the display name in the platform; hostname, the real machine, and cluster nodes are untouched. */
export function MachineRenameDialog({
  machine,
  onClose,
  onRenamed,
}: {
  machine: Machine;
  onClose: () => void;
  onRenamed: () => void;
}) {
  const { t } = useI18n();
  const session = useSession();
  const { toast } = useToast();
  const [name, setName] = useState(machine.name);
  const [busy, setBusy] = useState(false);
  const [failure, setFailure] = useState<ApiFailure | null>(null);

  const trimmed = name.trim();
  const unchanged = trimmed === machine.name;
  const invalid = trimmed.length === 0;

  const submit = async () => {
    if (busy || invalid || unchanged) return;
    setBusy(true);
    setFailure(null);
    try {
      await renameMachine(session.config, session.config.workspaceId ?? "", machine.id, trimmed);
      toast({ message: t("infra.machine.renamed") });
      onClose();
      onRenamed();
    } catch (error) {
      setFailure(error instanceof ApiFailure ? error : null);
    } finally {
      setBusy(false);
    }
  };

  return (
    <Modal
      open
      onClose={onClose}
      parent={t("infra.title")}
      title={t("infra.machine.renameTitle")}
      footer={
        <>
          <Button onClick={onClose}>{t("common.cancel")}</Button>
          <Button variant="primary" onClick={() => void submit()} disabled={busy || invalid || unchanged}>
            {t("common.save")}
          </Button>
        </>
      }
    >
      <FormField label={t("infra.machine.renameLabel")} htmlFor="machine-rename">
        <Input
          id="machine-rename"
          value={name}
          onChange={(event) => setName(event.target.value)}
          autoComplete="off"
          autoFocus
        />
      </FormField>
      <p className="m-0 text-tiny text-ink-3">
        {t("infra.machine.renameHint", { hostname: machine.hostname || machine.name })}
      </p>
      {failure ? <InfraError failure={failure} /> : null}
    </Modal>
  );
}
