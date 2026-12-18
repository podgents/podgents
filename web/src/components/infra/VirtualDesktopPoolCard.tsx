import { useCallback, useEffect, useRef, useState } from "react";
import { ChevronDown, ChevronRight, Download, MoreHorizontal, Power, RotateCw, Trash2 } from "lucide-react";

import type { MetaVirtualDesktop } from "@contracts/meta";
import { AgentMark } from "@/components/agents/AgentMark";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card";
import { DropdownMenu, DropdownMenuContent, DropdownMenuItem, DropdownMenuSeparator, DropdownMenuTrigger } from "@/components/ui/dropdown-menu";
import { Input } from "@/components/ui/input";
import { StatusDot } from "@/components/ui/pill";
import { Switch } from "@/components/ui/switch";
import { useToast } from "@/components/ui/toast";
import { useVisiblePolling } from "@/hooks/usePolling";
import type { ClientConfig } from "@/lib/api";
import type { Machine } from "@/lib/catalog";
import { cn } from "@/lib/cn";
import { useI18n } from "@/lib/i18n";
import { useFormat } from "@/lib/useFormat";
import {
  getMachineVirtualDesktopPool, releaseVirtualDesktop, resetVirtualDesktop,
  saveMachineVirtualDesktopPool, stopVirtualDesktop, upgradeVirtualDesktop,
  type MachineVirtualDesktopPool, type VirtualDesktopInstance, type VirtualDesktopPoolConfig,
} from "@/lib/vdesktop";
import {
  inspectVDesktopImage, isValidVDesktopImageRef, resolveUserVDesktopImageInput,
  resolveVDesktopCatalog, selectableOfficialTags, type ResolvedVDesktopCatalog,
} from "@/lib/vdesktopImage";
import { InfraSelect, type SelectOption } from "./primitives";

const CUSTOM_IMG = "__custom__";
const RESOLUTIONS = ["1024x768", "1280x800", "1440x900", "1920x1080"].map((v) => ({ value: v, label: v.replace("x", " × ") }));
const IDLE_MINS = [15, 30, 60, 0];
const PRESETS = { light: ["1", "1024"], standard: ["2", "2048"], plus: ["4", "4096"] } as const;
const PILL_CLS = "inline-flex items-center rounded-pill px-2 py-0.5 font-mono text-[11px] font-medium";
type Preset = keyof typeof PRESETS | "custom";

interface PoolDraft {
  enabled: boolean; maxInstances: string; preset: Preset; cpus: string; memoryMiB: string;
  shmSizeMiB: string; pidsLimit: string; resolution: string; imageMode: "official" | "custom"; image: string; idleSleepMinutes: number;
}

const detectPreset = (c: number, m: number): Preset =>
  c === 1 && m === 1024 ? "light" : c === 2 && m === 2048 ? "standard" : c === 4 && m === 4096 ? "plus" : "custom";

function draftFromConfig(cfg: VirtualDesktopPoolConfig, cat: ResolvedVDesktopCatalog): PoolDraft {
  const cpus = cfg.cpus_per_desktop || 2, mem = cfg.memory_mib_per_desktop || 2048, image = cfg.image || cat.recommendedImage;
  return {
    enabled: cfg.enabled, maxInstances: String(cfg.max_instances || 2), preset: detectPreset(cpus, mem),
    cpus: String(cpus), memoryMiB: String(mem), shmSizeMiB: String(cfg.shm_size_mib || 512),
    pidsLimit: String(cfg.pids_limit || 512), resolution: cfg.resolution || "1280x800",
    imageMode: inspectVDesktopImage(image, cat).isOfficial ? "official" : "custom", image, idleSleepMinutes: cfg.idle_sleep_minutes ?? 30,
  };
}

function isDirty(cfg: VirtualDesktopPoolConfig, d: PoolDraft, cat: ResolvedVDesktopCatalog): boolean {
  const b = draftFromConfig(cfg, cat);
  return b.enabled !== d.enabled || b.maxInstances !== d.maxInstances.trim() || b.cpus !== d.cpus.trim() ||
    b.memoryMiB !== d.memoryMiB.trim() || b.shmSizeMiB !== d.shmSizeMiB.trim() || b.pidsLimit !== d.pidsLimit.trim() ||
    b.resolution !== d.resolution || b.image !== resolveUserVDesktopImageInput(d.image, cat) || b.idleSleepMinutes !== d.idleSleepMinutes;
}

const inRange = (n: number, min: number, max: number) => Number.isFinite(n) && n >= min && n <= max;
const fmtMem = (mib: number) => (mib >= 1024 && mib % 1024 === 0 ? `${mib / 1024}G` : `${mib}M`);

/** Machine-level Docker virtual desktop pool configuration and active leased instances card. */
export function VirtualDesktopPoolCard({ config, machine, canEdit, initialData = null, vdesktopMeta = null, onChanged, className }: {
  config: ClientConfig; machine: Machine; canEdit: boolean; initialData?: MachineVirtualDesktopPool | null;
  vdesktopMeta?: MetaVirtualDesktop | null; onChanged?: () => void; className?: string;
}) {
  const { t } = useI18n();
  const format = useFormat();
  const { toast } = useToast();
  const catalog = resolveVDesktopCatalog(vdesktopMeta);
  const catRef = useRef(catalog); catRef.current = catalog;
  const [data, setData] = useState<MachineVirtualDesktopPool | null>(initialData);
  const latestCfg = useRef<VirtualDesktopPoolConfig | null>(initialData?.config ?? null);
  const [draft, setDraft] = useState<PoolDraft | null>(() => (initialData ? draftFromConfig(initialData.config, catalog) : null));
  const [advancedOpen, setAdvancedOpen] = useState(false);
  const [busy, setBusy] = useState(false);
  const [busyId, setBusyId] = useState<string | null>(null);
  const [upgradingAll, setUpgradingAll] = useState(false);

  const load = useCallback(async (signal?: AbortSignal) => {
    try {
      const next = await getMachineVirtualDesktopPool(config, machine.id, signal);
      const prevCfg = latestCfg.current;
      latestCfg.current = next.config;
      setData(next);
      setDraft((prev) => (!prev || !prevCfg || !isDirty(prevCfg, prev, catRef.current) ? draftFromConfig(next.config, catRef.current) : prev));
    } catch { /* retain previous snapshot on poll error */ }
  }, [config.baseUrl, config.workspaceId, config.token, machine.id]);

  useEffect(() => {
    if (initialData) return;
    const ctrl = new AbortController();
    void load(ctrl.signal);
    return () => ctrl.abort();
  }, [initialData, load]);
  useVisiblePolling(() => void load(), !initialData, 15_000);

  if (!data || !draft) return null;

  const instances = data.instances ?? [], runningCount = instances.filter((x) => x.state === "running").length;
  const dirty = isDirty(data.config, draft, catalog);
  const poolImg = inspectVDesktopImage(data.config.image, catalog), draftImg = inspectVDesktopImage(draft.image, catalog);
  const selectImgVal = draft.imageMode === "custom" || !draftImg.isOfficial ? CUSTOM_IMG : draftImg.tag;
  const targetImg = data.config.image || catalog.recommendedImage;
  const outdated = instances.filter((i) => i.image !== targetImg);

  const saveSettings = async (d: PoolDraft) => {
    const pInt = (s: string) => Number.parseInt(s.trim(), 10);
    const maxInst = pInt(d.maxInstances), cpus = pInt(d.cpus), mem = pInt(d.memoryMiB), shm = pInt(d.shmSizeMiB), pids = pInt(d.pidsLimit);
    if (!inRange(maxInst, 1, 64) || !inRange(cpus, 1, 64) || !inRange(mem, 512, 131072) || !inRange(shm, 128, 16384) || !inRange(pids, 64, 32768)) {
      toast({ message: t("infra.vdesktopPool.invalidRange"), tone: "error" }); return;
    }
    const image = resolveUserVDesktopImageInput(d.image, catalog) || catalog.recommendedImage;
    if (!isValidVDesktopImageRef(image)) { toast({ message: t("settings.vdesktop.imageInvalid"), tone: "error" }); return; }
    setBusy(true);
    try {
      const updated = await saveMachineVirtualDesktopPool(config, machine.id, {
        enabled: d.enabled, max_instances: maxInst, cpus_per_desktop: cpus, memory_mib_per_desktop: mem,
        shm_size_mib: shm, pids_limit: pids, resolution: d.resolution, image, idle_sleep_minutes: d.idleSleepMinutes, revision: data.config.revision,
      });
      latestCfg.current = updated.config; setData(updated); setDraft(draftFromConfig(updated.config, catalog));
      toast({ message: t("settings.saved") }); onChanged?.();
    } catch { toast({ message: t("settings.vdesktop.saveFailed"), tone: "error" }); }
    finally { setBusy(false); }
  };

  const runInst = async (inst: VirtualDesktopInstance, action: "stop" | "reset" | "release" | "upgrade") => {
    setBusyId(inst.id);
    try {
      if (action === "upgrade") {
        await upgradeVirtualDesktop(config, inst.id, { image: targetImg, force_pull: inst.image !== targetImg ? inst.state === "running" && data.connected : data.connected });
        toast({ message: t("infra.vdesktopPool.instanceUpgraded") });
      } else {
        await ({ stop: stopVirtualDesktop, reset: resetVirtualDesktop, release: releaseVirtualDesktop }[action])(config, inst.id);
      }
      await load(); onChanged?.();
    } catch { toast({ message: t("settings.vdesktop.actionFailed"), tone: "error" }); }
    finally { setBusyId(null); }
  };

  const upgradeAll = async () => {
    if (upgradingAll || outdated.length === 0) return;
    setUpgradingAll(true);
    let failed = 0;
    try {
      for (const inst of outdated) {
        try { await upgradeVirtualDesktop(config, inst.id, { image: targetImg, force_pull: inst.state === "running" && data.connected }); }
        catch { failed += 1; }
      }
      await load(); onChanged?.();
      toast(failed > 0 ? { message: t("settings.vdesktop.actionFailed"), tone: "error" } : { message: t("infra.vdesktopPool.instanceUpgraded") });
    } finally { setUpgradingAll(false); }
  };

  const statusPill = !data.connected ? { tone: "idle" as const, text: t("bot.desktop.offline"), cls: "bg-surface-2 text-ink-3" }
    : data.observed != null && !data.observed.docker_available ? { tone: "warn" as const, text: t("settings.vdesktop.needDocker"), cls: "bg-warn-bg text-warn" }
    : draft.enabled ? { tone: runningCount > 0 ? ("ok" as const) : ("idle" as const), text: `${instances.length} / ${data.config.max_instances}`, cls: runningCount > 0 ? "bg-ok-bg text-ok" : "bg-surface-2 text-ink-2" } : null;

  const showBody = draft.enabled || instances.length > 0;
  const resolutions = RESOLUTIONS.some((r) => r.value === draft.resolution) ? RESOLUTIONS : [...RESOLUTIONS, { value: draft.resolution, label: draft.resolution.replace("x", " × ") }];

  const numBox = (label: string, key: "maxInstances" | "cpus" | "memoryMiB" | "shmSizeMiB" | "pidsLimit", min: number, max: number, step?: number) => (
    <label className="flex flex-col gap-1.5">
      <span className="text-micro font-medium text-ink-3">{label}</span>
      <Input type="number" min={min} max={max} step={step} value={draft[key]} disabled={!canEdit || busy} aria-label={label} onChange={(e) => setDraft({ ...draft, [key]: e.target.value })} className="tabular-nums" />
    </label>
  );
  const selBox = (label: string, value: string, onChange: (v: string) => void, options: SelectOption[]) => (
    <div className="flex flex-col gap-1.5">
      <span className="text-micro font-medium text-ink-3">{label}</span>
      <InfraSelect value={value} disabled={!canEdit || busy} ariaLabel={label} onValueChange={onChange} options={options} />
    </div>
  );

  return (
    <Card className={cn("overflow-hidden", className)} data-testid="vdesktop-pool-card">
      <CardHeader className={cn(!showBody && "border-b-0")}>
        <div className="flex min-w-0 items-center gap-2">
          <CardTitle>{t("infra.vdesktopPool.title")}</CardTitle>
          <span className={cn(PILL_CLS, "bg-surface-2 text-ink-3")}>Docker</span>
          {draft.enabled ? <span className={cn(PILL_CLS, "hidden bg-surface-2 text-ink-3 sm:inline-flex")} title={poolImg.image}>{poolImg.shortLabel}</span> : null}
          {draft.enabled && poolImg.updateAvailable ? <span data-testid="vdesktop-pool-update-badge" className={cn(PILL_CLS, "bg-info-bg text-info")}>{t("settings.vdesktop.updateAvailable", { version: catalog.recommendedTag })}</span> : null}
        </div>
        <div className="ml-auto flex items-center gap-2.5">
          {canEdit && draft.enabled && poolImg.updateAvailable ? (
            <Button size="sm" variant="primary" disabled={busy} onClick={() => void saveSettings({ ...draft, imageMode: "official", image: catalog.recommendedImage })}>{t("settings.vdesktop.action.upgrade", { version: catalog.recommendedTag })}</Button>
          ) : null}
          {statusPill ? (
            <span className={cn("inline-flex items-center gap-1.5 rounded-pill px-2 py-0.5 text-[11px] font-medium tabular-nums", statusPill.cls)}>
              <StatusDot tone={statusPill.tone} className="h-1.5 w-1.5" aria-hidden="true" /><span>{statusPill.text}</span>
            </span>
          ) : null}
          <Switch checked={draft.enabled} disabled={!canEdit || busy} aria-label={t("infra.vdesktopPool.title")} onCheckedChange={(c) => { const next = { ...draft, enabled: c }; setDraft(next); void saveSettings(next); }} />
        </div>
      </CardHeader>

      {showBody ? (
        <CardContent className="flex flex-col gap-4">
          {draft.enabled ? (
            <>
              <div className="grid gap-3.5 sm:grid-cols-2 desk:grid-cols-4">
                {numBox(t("infra.vdesktopPool.maxInstances"), "maxInstances", 1, 64)}
                {selBox(t("settings.vdesktop.profile"), draft.preset, (v) => { const p = v as Preset; setDraft(p === "custom" ? { ...draft, preset: p } : { ...draft, preset: p, cpus: PRESETS[p][0], memoryMiB: PRESETS[p][1] }); }, [
                  ...(["light", "standard", "plus"] as const).map((p) => ({ value: p, label: t(`settings.vdesktop.profile.${p}`) })),
                  { value: "custom", label: t("infra.vdesktopPool.custom") },
                ])}
                {selBox(t("settings.vdesktop.resolution"), draft.resolution, (v) => setDraft({ ...draft, resolution: v }), resolutions)}
                {selBox(t("settings.vdesktop.idleSleep"), String(draft.idleSleepMinutes), (v) => setDraft({ ...draft, idleSleepMinutes: Number(v) }), IDLE_MINS.map((m) => ({
                  value: String(m), label: m === 0 ? t("settings.vdesktop.idleNever") : m % 60 === 0 ? t("settings.desktop.hours", { count: m / 60 }) : t("settings.desktop.minutes", { count: m }),
                })))}
              </div>
              {draft.preset === "custom" ? <div className="grid max-w-[360px] grid-cols-2 gap-3.5">{numBox(t("infra.vdesktopPool.cpus"), "cpus", 1, 64)}{numBox(t("infra.vdesktopPool.memoryMiB"), "memoryMiB", 512, 131072, 256)}</div> : null}
              <div className="grid gap-3.5 sm:grid-cols-2 desk:grid-cols-4">
                {selBox(t("infra.vdesktopPool.image"), selectImgVal, (v) => setDraft(v === CUSTOM_IMG ? { ...draft, imageMode: "custom" } : { ...draft, imageMode: "official", image: `${catalog.repository}:${v}` }), [
                  ...selectableOfficialTags(catalog, draft.image).map((tag) => ({ value: tag, label: tag === catalog.recommendedTag ? t("settings.vdesktop.imageRecommended", { tag }) : tag })),
                  { value: CUSTOM_IMG, label: t("settings.vdesktop.imageCustom") },
                ])}
                {selectImgVal === CUSTOM_IMG ? (
                  <div className="flex flex-col justify-end sm:col-span-1 desk:col-span-3">
                    <Input value={draft.image} disabled={!canEdit || busy} placeholder={t("settings.vdesktop.imagePlaceholder")} aria-label={t("settings.vdesktop.imagePlaceholder")} onChange={(e) => setDraft({ ...draft, imageMode: "custom", image: e.target.value })} className="font-mono text-micro" />
                  </div>
                ) : null}
              </div>
              <div className="flex flex-wrap items-center justify-between gap-2">
                <button type="button" onClick={() => setAdvancedOpen((p) => !p)} className="inline-flex items-center gap-1 text-micro font-medium text-ink-3 transition-colors hover:text-ink">
                  {advancedOpen ? <ChevronDown className="h-3.5 w-3.5" aria-hidden="true" /> : <ChevronRight className="h-3.5 w-3.5" aria-hidden="true" />}<span>{t("infra.vdesktopPool.advanced")}</span>
                </button>
                {canEdit && dirty ? (
                  <div className="flex items-center gap-2">
                    <Button size="sm" variant="ghost" disabled={busy} onClick={() => setDraft(draftFromConfig(data.config, catalog))}>{t("settings.vdesktop.action.cancel")}</Button>
                    <Button size="sm" variant="primary" disabled={busy} onClick={() => void saveSettings(draft)}>{t("common.save")}</Button>
                  </div>
                ) : null}
              </div>
              {advancedOpen ? <div className="grid max-w-[320px] grid-cols-2 gap-3.5 border-t border-line-soft pt-3.5">{numBox("SHM (MiB)", "shmSizeMiB", 128, 16384, 128)}{numBox("PIDs", "pidsLimit", 64, 32768, 64)}</div> : null}
            </>
          ) : null}

          {instances.length > 0 ? (
            <div className={cn(draft.enabled && "border-t border-line-soft pt-3")}>
              <div className="mb-2 flex items-center justify-between gap-2">
                <span className="text-micro font-medium text-ink-3 tabular-nums">{t("infra.vdesktopPool.instances")} · {instances.length}</span>
                {canEdit && outdated.length > 0 ? (
                  <Button size="sm" variant="ghost" disabled={busy || upgradingAll} onClick={() => void upgradeAll()} className="h-7 px-2 text-micro text-info hover:text-info">
                    <Download className="mr-1.5 h-3.5 w-3.5" aria-hidden="true" />{t("infra.vdesktopPool.upgradeAll")}
                  </Button>
                ) : null}
              </div>
              <div className="divide-y divide-line-soft overflow-hidden rounded-lg border border-line-soft">
                {instances.map((inst) => {
                  const tone = inst.state === "running" ? "ok" : inst.state === "starting" || inst.state === "stopping" ? "run" : inst.state === "error" ? "err" : "idle";
                  const instImg = inspectVDesktopImage(inst.image, catalog), differs = inst.image !== targetImg;
                  return (
                    <div key={inst.id} className="flex items-center gap-3 px-3 py-2.5">
                      {inst.agent_id ? <AgentMark agentId={inst.agent_id} name={inst.agent_name || inst.agent_id} size={24} showTitle={false} /> : <StatusDot tone={tone} className="h-2 w-2" />}
                      <div className="min-w-0 flex-1">
                        {inst.agent_id ? <a href={`#/agents/${inst.agent_id}/bot`} className="block truncate text-small font-medium text-ink hover:underline">{inst.agent_name || inst.agent_id.slice(0, 8)}</a> : <span className="block truncate font-mono text-small text-ink-2">{inst.id.slice(0, 8)}</span>}
                      </div>
                      {differs ? <span className={cn(PILL_CLS, "bg-info-bg text-info")} title={inst.image}>{instImg.shortLabel} → {poolImg.shortLabel}</span> : instImg.updateAvailable ? <span className={cn(PILL_CLS, "hidden bg-info-bg text-info sm:inline-flex")} title={inst.image}>{instImg.shortLabel}</span> : null}
                      <span className="hidden font-mono text-tiny text-ink-3 tabular-nums sm:inline">{inst.cpus}C · {fmtMem(inst.memory_mib)} · {inst.resolution}</span>
                      <span className="hidden text-tiny text-ink-4 md:inline">{format.relative(inst.last_activity_at)}</span>
                      <span className="inline-flex items-center gap-1.5 text-tiny text-ink-2"><StatusDot tone={tone} className="h-1.5 w-1.5" /><span>{t(`settings.vdesktop.state.${inst.state === "stopping" || inst.state === "removing" ? "sleeping" : inst.state}`)}</span></span>
                      {canEdit ? (
                        <DropdownMenu>
                          <DropdownMenuTrigger asChild><Button size="icon-sm" variant="ghost" disabled={busyId === inst.id || upgradingAll} aria-label={t("settings.vdesktop.more")}><MoreHorizontal className="h-4 w-4" aria-hidden="true" /></Button></DropdownMenuTrigger>
                          <DropdownMenuContent align="end" className="min-w-[144px]">
                            <DropdownMenuItem onSelect={() => void runInst(inst, "upgrade")}><Download className="mr-2 h-3.5 w-3.5" aria-hidden="true" />{t(differs ? "infra.vdesktopPool.upgradeInstance" : "infra.vdesktopPool.pullRebuild")}</DropdownMenuItem>
                            {inst.state === "running" ? <DropdownMenuItem onSelect={() => void runInst(inst, "stop")}><Power className="mr-2 h-3.5 w-3.5" aria-hidden="true" />{t("settings.vdesktop.action.sleep")}</DropdownMenuItem> : null}
                            <DropdownMenuItem onSelect={() => void runInst(inst, "reset")}><RotateCw className="mr-2 h-3.5 w-3.5" aria-hidden="true" />{t("settings.vdesktop.action.reset")}</DropdownMenuItem>
                            <DropdownMenuSeparator />
                            <DropdownMenuItem className="text-err focus:text-err" onSelect={() => void runInst(inst, "release")}><Trash2 className="mr-2 h-3.5 w-3.5" aria-hidden="true" />{t("infra.vdesktopPool.release")}</DropdownMenuItem>
                          </DropdownMenuContent>
                        </DropdownMenu>
                      ) : null}
                    </div>
                  );
                })}
              </div>
            </div>
          ) : null}
        </CardContent>
      ) : null}
    </Card>
  );
}
