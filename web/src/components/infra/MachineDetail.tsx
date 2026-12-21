import { useMemo, useState, type ReactNode } from "react";
import { Download, MoreHorizontal, Pencil, RotateCcw, ShieldOff, TerminalSquare } from "lucide-react";

import { AgentMark } from "@/components/agents/AgentMark";
import { EmbeddedAlertingSection } from "@/components/alerting/EmbeddedAlertingSection";
import { SectionCard } from "@/components/shell/ModulePage";
import { Button } from "@/components/ui/button";
import { Menu, MenuItem } from "@/components/ui/menu";
import { Pill, StatusDot, Tag } from "@/components/ui/pill";
import { useToast } from "@/components/ui/toast";
import { useMeta } from "@/hooks/useControlPlane";
import { useI18n } from "@/lib/i18n";
import { renameMachine, restoreMachine, revokeMachine, type Cluster, type ClusterNode } from "@/lib/infra";
import { TOOL_META, type Agent, type Machine, type MachineTool } from "@/lib/catalog";
import { useFormat } from "@/lib/useFormat";
import { useSession } from "@/lib/session";
import { inspectVDesktopImage, resolveVDesktopCatalog } from "@/lib/vdesktopImage";
import { installedTools } from "@/components/agents/runtime";
import { cn } from "@/lib/cn";
import { TerminalSheet } from "@/components/terminal/TerminalSheet";
import { RuntimeLogo } from "@/components/brand/RuntimeLogo";
import { QuotaCompactStrip } from "@/components/quota/QuotaSummary";
import { DaemonUpdateDialog, isBelow, managesOwnDaemon } from "./DaemonUpdate";
import { MachinePlate } from "./MachineTools";
import { RuntimeDetailDialog, runtimeStatusKey, runtimeTone } from "./RuntimeDetail";
import { VirtualDesktopPoolCard } from "./VirtualDesktopPoolCard";
import { ConfirmActionModal, DetailField, FieldFormModal, InfraDetailShell, ModalLead, RenderField, SectionListCard, useAsyncAction } from "./primitives";
import { daemonTone } from "./shared";

const ROW_CLS = "group flex w-full items-center gap-3 px-[18px] py-3 text-left transition-colors duration-150 hover:bg-surface-2 focus-visible:outline-none focus-visible:shadow-ring-inset";

const ItemRow = ({ href, onClick, lead, title, sub, tail }: { href?: string; onClick?: () => void; lead: ReactNode; title: string; sub: string; tail: ReactNode }) => {
  const inner = (
    <>
      {lead}
      <span className="min-w-0 flex-1">
        <span className="block truncate text-body font-medium text-ink">{title}</span>
        <span className="block truncate text-micro text-ink-3">{sub}</span>
      </span>
      {tail}
    </>
  );
  return href ? <a href={href} className={ROW_CLS}>{inner}</a> : <button type="button" onClick={onClick} className={ROW_CLS}>{inner}</button>;
};

/** Machine detail view showing host metadata, runtimes, cluster nodes, bound agents, and virtual desktop pool. */
export function MachineDetailPage({ machine, agents, nodes, clusters, updateTarget, onBack, onChanged }: {
  machine: Machine; agents: Agent[]; nodes: ClusterNode[]; clusters: Cluster[];
  updateTarget?: { target_version: string; min_daemon_version?: string; artifact_available: boolean } | null;
  onBack: () => void; onChanged: () => void;
}) {
  const { t } = useI18n();
  const format = useFormat();
  const session = useSession();
  const { toast } = useToast();
  const metaState = useMeta(session.config);
  const vdCatalog = resolveVDesktopCatalog(metaState.meta?.virtual_desktop);
  const localVd = machine.virtual_desktop?.enabled && machine.virtual_desktop.backend !== "xvfb" ? inspectVDesktopImage(machine.virtual_desktop.running_image || machine.virtual_desktop.image, vdCatalog) : null;
  const poolVd = machine.virtual_desktop_pool?.enabled ? inspectVDesktopImage(machine.virtual_desktop_pool.image, vdCatalog) : null;

  const [modal, setModal] = useState<null | "rename" | "terminal" | "revoke" | "update">(null);
  const [detailTool, setDetailTool] = useState<MachineTool | null>(null);
  const action = useAsyncAction();

  const canRename = session.can("infra.machine.rename"), canShell = session.can("infra.machine.shell");
  const canUpdateMachine = session.can("infra.machine.update"), canRevoke = session.can("infra.machine.revoke"), canReadAlerts = session.can("infra.read");
  const revoked = machine.registrations?.some((r) => r.state === "revoked") ?? false;
  const isDesktop = machine.kind === "desktop";
  const canRestoreDesktop = canRevoke && revoked && isDesktop && machine.revocation_reason === "admin_revoked";
  const tools = installedTools(machine), targetVersion = updateTarget?.target_version;
  const canUpdate = canUpdateMachine && !revoked && Boolean(targetVersion) && updateTarget?.artifact_available !== false && managesOwnDaemon(machine) && isBelow(machine.daemon_version, targetVersion);

  const machineAgents = useMemo(() => agents.filter((a) => a.machine_id === machine.id), [agents, machine.id]);
  const machineNodes = useMemo(() => nodes.filter((n) => n.machine_id === machine.id), [nodes, machine.id]);
  const clusterNames = useMemo(() => new Map(clusters.map((c) => [c.id, c.name])), [clusters]);
  const otherRegs = Math.max(0, (machine.registrations?.length ?? 1) - 1);

  const revokeHintKey = isDesktop && machine.revocation_reason === "admin_revoked" ? "infra.machine.revokedDesktopHint"
    : isDesktop && machine.revocation_reason === "restored" ? "infra.machine.restoredDesktopHint"
      : isDesktop && machine.revocation_reason === "user_disconnected" ? "infra.machine.disconnectedDesktopHint" : "infra.machine.revokedHint";

  const overviewFields: [string, string, boolean?][] = [
    [t("infra.machine.detail.hostname"), machine.hostname || "—", true],
    [t("infra.machine.detail.registeredAt"), format.dateTime(machine.created_at)],
    [t("infra.machine.os"), `${machine.os} · ${machine.arch}`],
    [t("infra.machine.daemon"), machine.daemon_version || "—", true],
    ...(isDesktop && machine.owner_name ? [[t("infra.machine.detail.owner"), machine.owner_name] as [string, string]] : []),
    [t("infra.machine.detail.workspaces"), otherRegs > 0 ? `${t("infra.machine.thisWorkspace")} · ${t("infra.machine.otherWorkspaces", { count: otherRegs })}` : t("infra.machine.thisWorkspace")],
    [t("infra.machine.lastSeenLabel"), machine.last_seen_at ? format.relative(machine.last_seen_at) : t("infra.machine.neverSeen")],
  ];

  const vdPill = (dotCls: string, text: string, update?: boolean) => (
    <span className="inline-flex items-center gap-1 rounded-pill bg-surface-2 px-2 py-0.5 text-tiny text-ink-2 tabular-nums">
      <span className={cn("h-1.5 w-1.5 rounded-full", dotCls)} aria-hidden="true" />{text}
      {update ? <span className="font-mono text-info">· {t("settings.vdesktop.updateAvailable", { version: vdCatalog.recommendedTag })}</span> : null}
    </span>
  );

  return (
    <InfraDetailShell
      backLabel={t("infra.machine.back")} onBack={onBack} wash={!revoked}
      media={<MachinePlate machine={machine} revoked={revoked} size={52} />}
      title={machine.name} subtitle={machine.hostname && machine.hostname !== machine.name ? machine.hostname : `${machine.os} · ${machine.arch}`}
      scopeKind="machine" scopeId={machine.id} scopeName={machine.name}
      showControls={!revoked && !canRestoreDesktop && canReadAlerts} canManageOwner={session.can("infra.machine.collector.configure")}
      badges={<>
        <Pill tone={revoked ? "neutral" : daemonTone(machine.daemon_state) === "ok" ? "ok" : "warn"} size="sm">{revoked ? t("machine.state.revoked") : t(`machine.state.${machine.daemon_state}`)}</Pill>
        {isDesktop ? <Tag className="h-[18px] text-micro">{t("infra.machine.desktopDevice")}</Tag> : null}
      </>}
      meta={<>
        <span className="font-mono text-tiny text-ink-3">{machine.os} · {machine.arch}</span>
        <span>{machine.last_seen_at ? t("infra.machine.lastSeen", { time: format.relative(machine.last_seen_at) }) : t("infra.machine.neverSeen")}</span>
        {machine.daemon_version ? <span className="font-mono text-tiny text-ink-3">Daemon {machine.daemon_version}</span> : null}
        {machine.virtual_desktop?.enabled ? vdPill(machine.virtual_desktop.state === "running" ? "bg-ok" : machine.virtual_desktop.state === "error" ? "bg-err" : "bg-[#8b7cf6]", `${t("settings.vdesktop.title")} · ${t(`settings.vdesktop.state.${machine.virtual_desktop.state === "preparing" ? "starting" : machine.virtual_desktop.state}`)}`, localVd?.updateAvailable) : null}
        {machine.virtual_desktop_pool?.enabled ? vdPill(!machine.virtual_desktop_pool.docker_available ? "bg-warn" : machine.virtual_desktop_pool.running_instances > 0 ? "bg-ok" : "bg-[#8b7cf6]", `${t("infra.vdesktopPool.title")} · ${machine.virtual_desktop_pool.active_instances}/${machine.virtual_desktop_pool.max_instances}`, poolVd?.updateAvailable) : null}
      </>}
      actions={canRestoreDesktop ? (
        <Button size="sm" variant="primary" disabled={action.busy} onClick={() => !action.busy && void action.run(async () => { await restoreMachine(session.config, session.config.workspaceId ?? "", machine.id); toast({ message: t("infra.machine.restored") }); onChanged(); }, () => toast({ message: t("infra.machine.restoreFailed"), tone: "error" }))}>
          <RotateCcw className="ic" aria-hidden="true" />{t("infra.machine.restore")}
        </Button>
      ) : !revoked ? (
        <>
          {canShell ? <Button size="sm" onClick={() => setModal("terminal")}><TerminalSquare className="ic" aria-hidden="true" />{t("terminal.open")}</Button> : null}
          {canRename ? <Button size="sm" onClick={() => setModal("rename")}><Pencil className="ic" aria-hidden="true" />{t("infra.machine.rename")}</Button> : null}
          {canUpdate ? <Button size="sm" variant="primary" onClick={() => setModal("update")}><Download className="ic" aria-hidden="true" />{t("infra.machine.update.action")}</Button> : null}
          {canRevoke ? (
            <Menu align="end" trigger={() => <Button size="icon" variant="ghost" aria-label={t("common.more")}><MoreHorizontal className="ic" aria-hidden="true" /></Button>}>
              {({ close }) => <MenuItem icon={<ShieldOff className="ic h-4 w-4" aria-hidden="true" />} onSelect={() => { close(); action.setFailure(null); setModal("revoke"); }}>{t("infra.machine.revoke")}</MenuItem>}
            </Menu>
          ) : null}
        </>
      ) : null}
      footer={<>
        <span className="text-micro text-ink-3">{t("infra.machine.detail.tools")} · {tools.length}</span>
        <span className="text-micro text-ink-3">{t("infra.machine.detail.nodes")} · {machineNodes.length}</span>
        <span className="text-micro text-ink-3">{t("infra.machine.agents")} · {machineAgents.length}</span>
      </>}
    >
      {revoked ? <div className="mt-4 rounded-xl border border-line bg-surface-2 px-3.5 py-2.5 text-mini text-ink-3">{t(revokeHintKey)}</div> : null}

      <div data-section-grid="" className="mt-4 grid gap-4 desk:auto-rows-[360px] desk:grid-cols-2">
        <SectionCard scroll title={t("infra.machine.overview")} bodyClassName="grid grid-cols-2 content-start gap-x-4 gap-y-3 p-[18px]">
          {overviewFields.map(([lbl, val, mono]) => <DetailField key={lbl} label={lbl} value={val} mono={mono} />)}
        </SectionCard>

        <SectionListCard scroll title={t("infra.machine.detail.tools")} items={tools} emptyText={t("infra.machine.noTools")} renderItem={(tool) => {
          const tone = runtimeTone(tool);
          return <ItemRow key={tool.tool} onClick={() => setDetailTool(tool)} lead={<span className={cn("runtime-tile", tone !== "ok" && tone)}><RuntimeLogo tool={tool.tool} /></span>} title={TOOL_META[tool.tool].name} sub={tool.version || t("infra.machine.tool.versionUnknown")} tail={<>{tool.quota ? <QuotaCompactStrip quota={tool.quota} className="hidden sm:inline-flex" /> : null}<StatusDot tone={tone} /><span className="text-tiny text-ink-3">{t(runtimeStatusKey(tool))}</span></>} />;
        }} />

        <SectionListCard scroll title={t("infra.machine.detail.nodes")} items={machineNodes} emptyText={t("infra.machine.detail.noNodes")} renderItem={(node) => (
          <ItemRow key={node.id} href={`#/infra/clusters/${node.cluster_id}`} lead={<StatusDot tone={node.ready ? "ok" : "warn"} />} title={node.name} sub={clusterNames.get(node.cluster_id) ?? node.cluster_id.slice(0, 8)} tail={<><Tag className="h-[18px] text-micro">{t(node.role === "control_plane" ? "infra.node.roleShort.controlPlane" : "infra.node.roleShort.worker")}</Tag><span className="text-tiny text-ink-3">{t(`infra.node.state.${node.state}`)}</span></>} />
        )} />

        <SectionListCard scroll title={t("infra.machine.agents")} items={machineAgents} emptyText={t("infra.machine.noAgents")} renderItem={(agent) => (
          <ItemRow key={agent.id} href={`#/agents/${agent.id}`} lead={<AgentMark agentId={agent.id} name={agent.name} size={28} showTitle={false} />} title={agent.name} sub={`${agent.tool ? TOOL_META[agent.tool]?.name : ""}${agent.model ? ` · ${agent.model}` : ""}`} tail={<><StatusDot tone={agent.enabled ? "ok" : "off"} /><span className="text-tiny text-ink-3">{t(agent.enabled ? "agent.status.enabled" : "agent.status.disabled")}</span></>} />
        )} />
      </div>

      {!revoked ? <VirtualDesktopPoolCard config={session.config} machine={machine} canEdit={session.can("infra.machine.vdesktop.configure")} vdesktopMeta={metaState.meta?.virtual_desktop} onChanged={onChanged} className="mt-4" /> : null}
      {canReadAlerts && !revoked ? <EmbeddedAlertingSection scopeKind="machine" scopeId={machine.id} scopeName={machine.name} className="mt-4" /> : null}

      <TerminalSheet open={modal === "terminal"} onOpenChange={(o) => !o && setModal(null)} target={`machine/${machine.id}`} label={machine.name} />
      {modal === "rename" ? <MachineRenameDialog machine={machine} onClose={() => setModal(null)} onRenamed={onChanged} /> : null}
      {modal === "update" && targetVersion ? <DaemonUpdateDialog machines={[machine]} targetVersion={targetVersion} canForce={canUpdateMachine} onClose={() => setModal(null)} onDone={onChanged} /> : null}
      {detailTool ? <RuntimeDetailDialog machine={machine} tool={detailTool} onClose={() => setDetailTool(null)} /> : null}

      <ConfirmActionModal
        open={modal === "revoke"} onClose={() => setModal(null)} title={t("infra.machine.revokeTitle")} description={machine.name}
        lead={<ModalLead icon={<ShieldOff className="ic" />} tone="err" />}
        body={t(isDesktop ? "infra.machine.revokeDesktopBody" : "infra.machine.revokeBody", { name: machine.name })}
        confirmLabel={t("infra.machine.revoke")} busy={action.busy} failure={action.failure}
        onConfirm={() => !action.busy && void action.run(async () => { await revokeMachine(session.config, session.config.workspaceId ?? "", machine.id); toast({ message: t("infra.machine.revoked") }); setModal(null); onChanged(); })}
      />
    </InfraDetailShell>
  );
}

/** Updates a machine's display name in the platform without altering the remote host. */
export function MachineRenameDialog({ machine, onClose, onRenamed }: { machine: Machine; onClose: () => void; onRenamed: () => void }) {
  const { t } = useI18n();
  const session = useSession();
  const { toast } = useToast();
  const [name, setName] = useState(machine.name);
  const action = useAsyncAction();
  const trimmed = name.trim(), disabled = !trimmed || trimmed === machine.name;

  return (
    <FieldFormModal
      open onClose={onClose} title={t("infra.machine.renameTitle")} submitLabel={t("common.save")}
      submitDisabled={disabled} busy={action.busy} failure={action.failure}
      onSubmit={() => !action.busy && !disabled && void action.run(async () => {
        await renameMachine(session.config, session.config.workspaceId ?? "", machine.id, trimmed);
        toast({ message: t("infra.machine.renamed") }); onClose(); onRenamed();
      })}
    >
      <RenderField field={{ kind: "input", id: "machine-rename", label: t("infra.machine.renameLabel"), value: name, onChange: setName, autoFocus: true }} />
      <p className="m-0 text-tiny text-ink-3">{t("infra.machine.renameHint", { hostname: machine.hostname || machine.name })}</p>
    </FieldFormModal>
  );
}
