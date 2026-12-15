import { useCallback, useEffect, useRef, useState } from "react";
import { ChevronDown, ChevronRight, Download, MoreHorizontal, Power, RotateCw, Trash2 } from "lucide-react";

import type { MetaVirtualDesktop } from "@contracts/meta";
import { AgentMark } from "@/components/agents/AgentMark";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card";
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from "@/components/ui/dropdown-menu";
import { Input } from "@/components/ui/input";
import { StatusDot } from "@/components/ui/pill";
import { Select, SelectContent, SelectGroup, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select";
import { Switch } from "@/components/ui/switch";
import { useToast } from "@/components/ui/toast";
import type { ClientConfig } from "@/lib/api";
import type { Machine } from "@/lib/catalog";
import { cn } from "@/lib/cn";
import { useI18n } from "@/lib/i18n";
import { useFormat } from "@/lib/useFormat";
import {
  getMachineVirtualDesktopPool,
  releaseVirtualDesktop,
  resetVirtualDesktop,
  saveMachineVirtualDesktopPool,
  stopVirtualDesktop,
  upgradeVirtualDesktop,
  type MachineVirtualDesktopPool,
  type VirtualDesktopInstance,
  type VirtualDesktopPoolConfig,
} from "@/lib/vdesktop";
import {
  inspectVDesktopImage,
  isValidVDesktopImageRef,
  resolveUserVDesktopImageInput,
  resolveVDesktopCatalog,
  selectableOfficialTags,
  type ResolvedVDesktopCatalog,
} from "@/lib/vdesktopImage";

const CUSTOM_IMAGE_VALUE = "__custom__";
const RESOLUTION_OPTIONS = [
  { value: "1024x768", label: "1024 × 768" },
  { value: "1280x800", label: "1280 × 800" },
  { value: "1440x900", label: "1440 × 900" },
  { value: "1920x1080", label: "1920 × 1080" },
];
const IDLE_OPTIONS = [15, 30, 60, 0];

type ResourcePreset = "light" | "standard" | "plus" | "custom";

interface PoolDraft {
  enabled: boolean;
  maxInstances: string;
  preset: ResourcePreset;
  cpus: string;
  memoryMiB: string;
  shmSizeMiB: string;
  pidsLimit: string;
  resolution: string;
  imageMode: "official" | "custom";
  image: string;
  idleSleepMinutes: number;
}

function detectPreset(cpus: number, memoryMiB: number): ResourcePreset {
  if (cpus === 1 && memoryMiB === 1024) return "light";
  if (cpus === 2 && memoryMiB === 2048) return "standard";
  if (cpus === 4 && memoryMiB === 4096) return "plus";
  return "custom";
}

function draftFromConfig(cfg: VirtualDesktopPoolConfig, catalog: ResolvedVDesktopCatalog): PoolDraft {
  const cpus = cfg.cpus_per_desktop || 2;
  const mem = cfg.memory_mib_per_desktop || 2048;
  const image = cfg.image || catalog.recommendedImage;
  const info = inspectVDesktopImage(image, catalog);
  return {
    enabled: cfg.enabled,
    maxInstances: String(cfg.max_instances || 2),
    preset: detectPreset(cpus, mem),
    cpus: String(cpus),
    memoryMiB: String(mem),
    shmSizeMiB: String(cfg.shm_size_mib || 512),
    pidsLimit: String(cfg.pids_limit || 512),
    resolution: cfg.resolution || "1280x800",
    imageMode: info.isOfficial ? "official" : "custom",
    image,
    idleSleepMinutes: cfg.idle_sleep_minutes ?? 30,
  };
}

function isDraftDirty(cfg: VirtualDesktopPoolConfig, d: PoolDraft, catalog: ResolvedVDesktopCatalog): boolean {
  const base = draftFromConfig(cfg, catalog);
  const resolvedDraftImage = resolveUserVDesktopImageInput(d.image, catalog);
  return (
    base.enabled !== d.enabled ||
    base.maxInstances !== d.maxInstances.trim() ||
    base.cpus !== d.cpus.trim() ||
    base.memoryMiB !== d.memoryMiB.trim() ||
    base.shmSizeMiB !== d.shmSizeMiB.trim() ||
    base.pidsLimit !== d.pidsLimit.trim() ||
    base.resolution !== d.resolution ||
    base.image !== resolvedDraftImage ||
    base.idleSleepMinutes !== d.idleSleepMinutes
  );
}

function formatMemCompact(mib: number): string {
  if (mib >= 1024 && mib % 1024 === 0) return `${mib / 1024}G`;
  return `${mib}M`;
}

/**
 * Machine-level Docker virtual desktop pool configuration and active leased instances card.
 * Collapses to a single header row while disabled and no instances exist.
 */
export function VirtualDesktopPoolCard({
  config,
  machine,
  canEdit,
  initialData = null,
  vdesktopMeta = null,
  onChanged,
  className,
}: {
  config: ClientConfig;
  machine: Machine;
  canEdit: boolean;
  /** Optional pre-populated snapshot for deterministic previews and tests. */
  initialData?: MachineVirtualDesktopPool | null;
  /** Platform-advertised virtual desktop image metadata from /api/v1/meta. */
  vdesktopMeta?: MetaVirtualDesktop | null;
  onChanged?: () => void;
  className?: string;
}) {
  const { t } = useI18n();
  const format = useFormat();
  const { toast } = useToast();
  const catalog = resolveVDesktopCatalog(vdesktopMeta);
  const catalogRef = useRef(catalog);
  catalogRef.current = catalog;
  const [data, setData] = useState<MachineVirtualDesktopPool | null>(initialData);
  const latestConfigRef = useRef<VirtualDesktopPoolConfig | null>(initialData?.config ?? null);
  const [draft, setDraft] = useState<PoolDraft | null>(() =>
    initialData ? draftFromConfig(initialData.config, catalog) : null,
  );
  const [advancedOpen, setAdvancedOpen] = useState(false);
  const [busy, setBusy] = useState(false);
  const [busyInstanceId, setBusyInstanceId] = useState<string | null>(null);
  const [upgradingAll, setUpgradingAll] = useState(false);

  const load = useCallback(
    async (signal?: AbortSignal) => {
      try {
        const next = await getMachineVirtualDesktopPool(config, machine.id, signal);
        const prevConfig = latestConfigRef.current;
        latestConfigRef.current = next.config;
        setData(next);
        setDraft((prev) => {
          if (!prev || !prevConfig || !isDraftDirty(prevConfig, prev, catalogRef.current)) {
            return draftFromConfig(next.config, catalogRef.current);
          }
          return prev;
        });
      } catch {
        // Keep last visible state on transient poll failures.
      }
    },
    // eslint-disable-next-line react-hooks/exhaustive-deps
    [config.baseUrl, config.workspaceId, config.token, machine.id],
  );

  useEffect(() => {
    if (initialData) return;
    const ctrl = new AbortController();
    void load(ctrl.signal);
    const timer = window.setInterval(() => {
      if (document.visibilityState === "visible") void load();
    }, 15_000);
    return () => {
      ctrl.abort();
      window.clearInterval(timer);
    };
  }, [initialData, load]);

  if (!data || !draft) return null;

  const observed = data.observed;
  const dockerReady = Boolean(observed?.docker_available);
  const dockerKnown = observed !== null && observed !== undefined;
  const instances = data.instances ?? [];
  const runningCount = instances.filter((item) => item.state === "running").length;
  const activeCount = instances.length;
  const dirty = isDraftDirty(data.config, draft, catalog);
  const poolImageInfo = inspectVDesktopImage(data.config.image, catalog);
  const draftImageInfo = inspectVDesktopImage(draft.image, catalog);
  const officialTags = selectableOfficialTags(catalog, draft.image);
  const selectImageValue =
    draft.imageMode === "custom" || !draftImageInfo.isOfficial ? CUSTOM_IMAGE_VALUE : draftImageInfo.tag;
  const targetPoolImage = data.config.image || catalog.recommendedImage;
  const outdatedInstances = instances.filter((inst) => inst.image !== targetPoolImage);

  const saveSettings = async (nextDraft: PoolDraft) => {
    const maxInstances = Number.parseInt(nextDraft.maxInstances.trim(), 10);
    const cpus = Number.parseInt(nextDraft.cpus.trim(), 10);
    const memoryMiB = Number.parseInt(nextDraft.memoryMiB.trim(), 10);
    const shmSizeMiB = Number.parseInt(nextDraft.shmSizeMiB.trim(), 10);
    const pidsLimit = Number.parseInt(nextDraft.pidsLimit.trim(), 10);
    if (
      !Number.isFinite(maxInstances) ||
      maxInstances < 1 ||
      maxInstances > 64 ||
      !Number.isFinite(cpus) ||
      cpus < 1 ||
      cpus > 64 ||
      !Number.isFinite(memoryMiB) ||
      memoryMiB < 512 ||
      memoryMiB > 131072 ||
      !Number.isFinite(shmSizeMiB) ||
      shmSizeMiB < 128 ||
      shmSizeMiB > 16384 ||
      !Number.isFinite(pidsLimit) ||
      pidsLimit < 64 ||
      pidsLimit > 32768
    ) {
      toast({ message: t("infra.vdesktopPool.invalidRange"), tone: "error" });
      return;
    }
    const resolvedImage = resolveUserVDesktopImageInput(nextDraft.image, catalog) || catalog.recommendedImage;
    if (!isValidVDesktopImageRef(resolvedImage)) {
      toast({ message: t("settings.vdesktop.imageInvalid"), tone: "error" });
      return;
    }
    setBusy(true);
    try {
      const updated = await saveMachineVirtualDesktopPool(config, machine.id, {
        enabled: nextDraft.enabled,
        max_instances: maxInstances,
        cpus_per_desktop: cpus,
        memory_mib_per_desktop: memoryMiB,
        shm_size_mib: shmSizeMiB,
        pids_limit: pidsLimit,
        resolution: nextDraft.resolution,
        image: resolvedImage,
        idle_sleep_minutes: nextDraft.idleSleepMinutes,
        revision: data.config.revision,
      });
      latestConfigRef.current = updated.config;
      setData(updated);
      setDraft(draftFromConfig(updated.config, catalog));
      toast({ message: t("settings.saved") });
      onChanged?.();
    } catch {
      toast({ message: t("settings.vdesktop.saveFailed"), tone: "error" });
    } finally {
      setBusy(false);
    }
  };

  const handleToggle = (checked: boolean) => {
    const next = { ...draft, enabled: checked };
    setDraft(next);
    void saveSettings(next);
  };

  const handlePreset = (preset: ResourcePreset) => {
    if (preset === "light") setDraft({ ...draft, preset, cpus: "1", memoryMiB: "1024" });
    else if (preset === "standard") setDraft({ ...draft, preset, cpus: "2", memoryMiB: "2048" });
    else if (preset === "plus") setDraft({ ...draft, preset, cpus: "4", memoryMiB: "4096" });
    else setDraft({ ...draft, preset });
  };

  const runInstanceAction = async (
    inst: VirtualDesktopInstance,
    action: "stop" | "reset" | "release" | "upgrade",
  ) => {
    setBusyInstanceId(inst.id);
    try {
      if (action === "stop") await stopVirtualDesktop(config, inst.id);
      else if (action === "reset") await resetVirtualDesktop(config, inst.id);
      else if (action === "upgrade") {
        const forcePull =
          inst.image !== targetPoolImage ? inst.state === "running" && data.connected : data.connected;
        await upgradeVirtualDesktop(config, inst.id, { image: targetPoolImage, force_pull: forcePull });
        toast({ message: t("infra.vdesktopPool.instanceUpgraded") });
      } else await releaseVirtualDesktop(config, inst.id);
      await load();
      onChanged?.();
    } catch {
      toast({ message: t("settings.vdesktop.actionFailed"), tone: "error" });
    } finally {
      setBusyInstanceId(null);
    }
  };

  const upgradeAllOutdated = async () => {
    if (upgradingAll || outdatedInstances.length === 0) return;
    setUpgradingAll(true);
    let failed = 0;
    try {
      for (const inst of outdatedInstances) {
        try {
          await upgradeVirtualDesktop(config, inst.id, {
            image: targetPoolImage,
            force_pull: inst.state === "running" && data.connected,
          });
        } catch {
          failed += 1;
        }
      }
      await load();
      onChanged?.();
      if (failed > 0) {
        toast({ message: t("settings.vdesktop.actionFailed"), tone: "error" });
      } else {
        toast({ message: t("infra.vdesktopPool.instanceUpgraded") });
      }
    } finally {
      setUpgradingAll(false);
    }
  };

  const statusPill = !data.connected
    ? { tone: "idle" as const, text: t("bot.desktop.offline"), cls: "bg-surface-2 text-ink-3" }
    : dockerKnown && !dockerReady
      ? { tone: "warn" as const, text: t("settings.vdesktop.needDocker"), cls: "bg-warn-bg text-warn" }
      : draft.enabled
        ? {
            tone: runningCount > 0 ? ("ok" as const) : ("idle" as const),
            text: `${activeCount} / ${data.config.max_instances}`,
            cls: runningCount > 0 ? "bg-ok-bg text-ok" : "bg-surface-2 text-ink-2",
          }
        : null;

  const showBody = draft.enabled || instances.length > 0;
  const resolutionList = RESOLUTION_OPTIONS.some((item) => item.value === draft.resolution)
    ? RESOLUTION_OPTIONS
    : [...RESOLUTION_OPTIONS, { value: draft.resolution, label: draft.resolution.replace("x", " × ") }];

  return (
    <Card className={cn("overflow-hidden", className)} data-testid="vdesktop-pool-card">
      <CardHeader className={cn(!showBody && "border-b-0")}>
        <div className="flex min-w-0 items-center gap-2">
          <CardTitle>{t("infra.vdesktopPool.title")}</CardTitle>
          <span className="inline-flex items-center rounded-pill bg-surface-2 px-2 py-0.5 font-mono text-[11px] font-medium text-ink-3">
            Docker
          </span>
          {draft.enabled ? (
            <span
              className="hidden items-center rounded-pill bg-surface-2 px-2 py-0.5 font-mono text-[11px] font-medium text-ink-3 sm:inline-flex"
              title={poolImageInfo.image}
            >
              {poolImageInfo.shortLabel}
            </span>
          ) : null}
          {draft.enabled && poolImageInfo.updateAvailable ? (
            <span
              data-testid="vdesktop-pool-update-badge"
              className="inline-flex items-center rounded-pill bg-info-bg px-2 py-0.5 font-mono text-[11px] font-medium text-info"
            >
              {t("settings.vdesktop.updateAvailable", { version: catalog.recommendedTag })}
            </span>
          ) : null}
        </div>

        <div className="ml-auto flex items-center gap-2.5">
          {canEdit && draft.enabled && poolImageInfo.updateAvailable ? (
            <Button
              size="sm"
              variant="primary"
              disabled={busy}
              onClick={() =>
                void saveSettings({
                  ...draft,
                  imageMode: "official",
                  image: catalog.recommendedImage,
                })
              }
            >
              {t("settings.vdesktop.action.upgrade", { version: catalog.recommendedTag })}
            </Button>
          ) : null}
          {statusPill ? (
            <span
              className={cn(
                "inline-flex items-center gap-1.5 rounded-pill px-2 py-0.5 text-[11px] font-medium tabular-nums",
                statusPill.cls,
              )}
            >
              <StatusDot tone={statusPill.tone} className="h-1.5 w-1.5" aria-hidden="true" />
              <span>{statusPill.text}</span>
            </span>
          ) : null}

          <Switch
            checked={draft.enabled}
            disabled={!canEdit || busy}
            aria-label={t("infra.vdesktopPool.title")}
            onCheckedChange={handleToggle}
          />
        </div>
      </CardHeader>

      {showBody ? (
        <CardContent className="flex flex-col gap-4">
          {draft.enabled ? (
            <>
              <div className="grid gap-3.5 sm:grid-cols-2 desk:grid-cols-4">
                <label className="flex flex-col gap-1.5">
                  <span className="text-micro font-medium text-ink-3">{t("infra.vdesktopPool.maxInstances")}</span>
                  <Input
                    type="number"
                    min={1}
                    max={64}
                    value={draft.maxInstances}
                    disabled={!canEdit || busy}
                    aria-label={t("infra.vdesktopPool.maxInstances")}
                    onChange={(e) => setDraft({ ...draft, maxInstances: e.target.value })}
                    className="tabular-nums"
                  />
                </label>

                <div className="flex flex-col gap-1.5">
                  <span className="text-micro font-medium text-ink-3">{t("settings.vdesktop.profile")}</span>
                  <Select
                    value={draft.preset}
                    disabled={!canEdit || busy}
                    onValueChange={(val) => handlePreset(val as ResourcePreset)}
                  >
                    <SelectTrigger aria-label={t("settings.vdesktop.profile")}>
                      <SelectValue />
                    </SelectTrigger>
                    <SelectContent>
                      <SelectGroup>
                        <SelectItem value="light">{t("settings.vdesktop.profile.light")}</SelectItem>
                        <SelectItem value="standard">{t("settings.vdesktop.profile.standard")}</SelectItem>
                        <SelectItem value="plus">{t("settings.vdesktop.profile.plus")}</SelectItem>
                        <SelectItem value="custom">{t("infra.vdesktopPool.custom")}</SelectItem>
                      </SelectGroup>
                    </SelectContent>
                  </Select>
                </div>

                <div className="flex flex-col gap-1.5">
                  <span className="text-micro font-medium text-ink-3">{t("settings.vdesktop.resolution")}</span>
                  <Select
                    value={draft.resolution}
                    disabled={!canEdit || busy}
                    onValueChange={(val) => setDraft({ ...draft, resolution: val })}
                  >
                    <SelectTrigger aria-label={t("settings.vdesktop.resolution")}>
                      <SelectValue />
                    </SelectTrigger>
                    <SelectContent>
                      <SelectGroup>
                        {resolutionList.map((item) => (
                          <SelectItem key={item.value} value={item.value}>
                            {item.label}
                          </SelectItem>
                        ))}
                      </SelectGroup>
                    </SelectContent>
                  </Select>
                </div>

                <div className="flex flex-col gap-1.5">
                  <span className="text-micro font-medium text-ink-3">{t("settings.vdesktop.idleSleep")}</span>
                  <Select
                    value={String(draft.idleSleepMinutes)}
                    disabled={!canEdit || busy}
                    onValueChange={(val) => setDraft({ ...draft, idleSleepMinutes: Number(val) })}
                  >
                    <SelectTrigger aria-label={t("settings.vdesktop.idleSleep")}>
                      <SelectValue />
                    </SelectTrigger>
                    <SelectContent>
                      <SelectGroup>
                        {IDLE_OPTIONS.map((mins) => (
                          <SelectItem key={mins} value={String(mins)}>
                            {mins === 0
                              ? t("settings.vdesktop.idleNever")
                              : mins % 60 === 0
                                ? t("settings.desktop.hours", { count: mins / 60 })
                                : t("settings.desktop.minutes", { count: mins })}
                          </SelectItem>
                        ))}
                      </SelectGroup>
                    </SelectContent>
                  </Select>
                </div>
              </div>

              {draft.preset === "custom" ? (
                <div className="grid max-w-[360px] grid-cols-2 gap-3.5">
                  <label className="flex flex-col gap-1.5">
                    <span className="text-micro font-medium text-ink-3">{t("infra.vdesktopPool.cpus")}</span>
                    <Input
                      type="number"
                      min={1}
                      max={64}
                      value={draft.cpus}
                      disabled={!canEdit || busy}
                      aria-label={t("infra.vdesktopPool.cpus")}
                      onChange={(e) => setDraft({ ...draft, cpus: e.target.value })}
                      className="tabular-nums"
                    />
                  </label>
                  <label className="flex flex-col gap-1.5">
                    <span className="text-micro font-medium text-ink-3">{t("infra.vdesktopPool.memoryMiB")}</span>
                    <Input
                      type="number"
                      min={512}
                      max={131072}
                      step={256}
                      value={draft.memoryMiB}
                      disabled={!canEdit || busy}
                      aria-label={t("infra.vdesktopPool.memoryMiB")}
                      onChange={(e) => setDraft({ ...draft, memoryMiB: e.target.value })}
                      className="tabular-nums"
                    />
                  </label>
                </div>
              ) : null}

              <div className="grid gap-3.5 sm:grid-cols-2 desk:grid-cols-4">
                <div className="flex flex-col gap-1.5">
                  <span className="text-micro font-medium text-ink-3">{t("infra.vdesktopPool.image")}</span>
                  <Select
                    value={selectImageValue}
                    disabled={!canEdit || busy}
                    onValueChange={(val) => {
                      if (val === CUSTOM_IMAGE_VALUE) {
                        setDraft({ ...draft, imageMode: "custom" });
                        return;
                      }
                      setDraft({
                        ...draft,
                        imageMode: "official",
                        image: `${catalog.repository}:${val}`,
                      });
                    }}
                  >
                    <SelectTrigger aria-label={t("infra.vdesktopPool.image")}>
                      <SelectValue />
                    </SelectTrigger>
                    <SelectContent>
                      <SelectGroup>
                        {officialTags.map((tag) => (
                          <SelectItem key={tag} value={tag}>
                            {tag === catalog.recommendedTag
                              ? t("settings.vdesktop.imageRecommended", { tag })
                              : tag}
                          </SelectItem>
                        ))}
                        <SelectItem value={CUSTOM_IMAGE_VALUE}>{t("settings.vdesktop.imageCustom")}</SelectItem>
                      </SelectGroup>
                    </SelectContent>
                  </Select>
                </div>
                {selectImageValue === CUSTOM_IMAGE_VALUE ? (
                  <div className="flex flex-col justify-end sm:col-span-1 desk:col-span-3">
                    <Input
                      value={draft.image}
                      disabled={!canEdit || busy}
                      placeholder={t("settings.vdesktop.imagePlaceholder")}
                      aria-label={t("settings.vdesktop.imagePlaceholder")}
                      onChange={(e) => setDraft({ ...draft, imageMode: "custom", image: e.target.value })}
                      className="font-mono text-micro"
                    />
                  </div>
                ) : null}
              </div>

              <div className="flex flex-wrap items-center justify-between gap-2">
                <button
                  type="button"
                  onClick={() => setAdvancedOpen((prev) => !prev)}
                  className="inline-flex items-center gap-1 text-micro font-medium text-ink-3 transition-colors hover:text-ink"
                >
                  {advancedOpen ? (
                    <ChevronDown className="h-3.5 w-3.5" aria-hidden="true" />
                  ) : (
                    <ChevronRight className="h-3.5 w-3.5" aria-hidden="true" />
                  )}
                  <span>{t("infra.vdesktopPool.advanced")}</span>
                </button>

                {canEdit && dirty ? (
                  <div className="flex items-center gap-2">
                    <Button
                      size="sm"
                      variant="ghost"
                      disabled={busy}
                      onClick={() => setDraft(draftFromConfig(data.config, catalog))}
                    >
                      {t("settings.vdesktop.action.cancel")}
                    </Button>
                    <Button size="sm" variant="primary" disabled={busy} onClick={() => void saveSettings(draft)}>
                      {t("common.save")}
                    </Button>
                  </div>
                ) : null}
              </div>

              {advancedOpen ? (
                <div className="grid max-w-[320px] grid-cols-2 gap-3.5 border-t border-line-soft pt-3.5">
                  <label className="flex flex-col gap-1.5">
                    <span className="text-micro font-medium text-ink-3">SHM (MiB)</span>
                    <Input
                      type="number"
                      min={128}
                      max={16384}
                      step={128}
                      value={draft.shmSizeMiB}
                      disabled={!canEdit || busy}
                      aria-label="SHM (MiB)"
                      onChange={(e) => setDraft({ ...draft, shmSizeMiB: e.target.value })}
                      className="tabular-nums"
                    />
                  </label>
                  <label className="flex flex-col gap-1.5">
                    <span className="text-micro font-medium text-ink-3">PIDs</span>
                    <Input
                      type="number"
                      min={64}
                      max={32768}
                      step={64}
                      value={draft.pidsLimit}
                      disabled={!canEdit || busy}
                      aria-label="PIDs"
                      onChange={(e) => setDraft({ ...draft, pidsLimit: e.target.value })}
                      className="tabular-nums"
                    />
                  </label>
                </div>
              ) : null}
            </>
          ) : null}

          {instances.length > 0 ? (
            <div className={cn(draft.enabled && "border-t border-line-soft pt-3")}>
              <div className="mb-2 flex items-center justify-between gap-2">
                <span className="text-micro font-medium text-ink-3 tabular-nums">
                  {t("infra.vdesktopPool.instances")} · {instances.length}
                </span>
                {canEdit && outdatedInstances.length > 0 ? (
                  <Button
                    size="sm"
                    variant="ghost"
                    disabled={busy || upgradingAll}
                    onClick={() => void upgradeAllOutdated()}
                    className="h-7 px-2 text-micro text-info hover:text-info"
                  >
                    <Download className="mr-1.5 h-3.5 w-3.5" aria-hidden="true" />
                    {t("infra.vdesktopPool.upgradeAll")}
                  </Button>
                ) : null}
              </div>
              <div className="divide-y divide-line-soft overflow-hidden rounded-lg border border-line-soft">
                {instances.map((inst) => {
                  const tone =
                    inst.state === "running"
                      ? "ok"
                      : inst.state === "starting" || inst.state === "stopping"
                        ? "run"
                        : inst.state === "error"
                          ? "err"
                          : "idle";
                  const rowBusy = busyInstanceId === inst.id || upgradingAll;
                  const instImageInfo = inspectVDesktopImage(inst.image, catalog);
                  const differsFromPool = inst.image !== targetPoolImage;
                  return (
                    <div key={inst.id} className="flex items-center gap-3 px-3 py-2.5">
                      {inst.agent_id ? (
                        <AgentMark agentId={inst.agent_id} name={inst.agent_name || inst.agent_id} size={24} showTitle={false} />
                      ) : (
                        <StatusDot tone={tone} className="h-2 w-2" />
                      )}
                      <div className="min-w-0 flex-1">
                        {inst.agent_id ? (
                          <a
                            href={`#/agents/${inst.agent_id}/bot`}
                            className="block truncate text-small font-medium text-ink hover:underline"
                          >
                            {inst.agent_name || inst.agent_id.slice(0, 8)}
                          </a>
                        ) : (
                          <span className="block truncate font-mono text-small text-ink-2">{inst.id.slice(0, 8)}</span>
                        )}
                      </div>
                      {differsFromPool ? (
                        <span
                          className="inline-flex items-center rounded-pill bg-info-bg px-2 py-0.5 font-mono text-[11px] font-medium text-info"
                          title={inst.image}
                        >
                          {instImageInfo.shortLabel} → {poolImageInfo.shortLabel}
                        </span>
                      ) : instImageInfo.updateAvailable ? (
                        <span
                          className="hidden items-center rounded-pill bg-info-bg px-2 py-0.5 font-mono text-[11px] font-medium text-info sm:inline-flex"
                          title={inst.image}
                        >
                          {instImageInfo.shortLabel}
                        </span>
                      ) : null}
                      <span className="hidden font-mono text-tiny text-ink-3 tabular-nums sm:inline">
                        {inst.cpus}C · {formatMemCompact(inst.memory_mib)} · {inst.resolution}
                      </span>
                      <span className="hidden text-tiny text-ink-4 md:inline">
                        {format.relative(inst.last_activity_at)}
                      </span>
                      <span className="inline-flex items-center gap-1.5 text-tiny text-ink-2">
                        <StatusDot tone={tone} className="h-1.5 w-1.5" />
                        <span>
                          {t(`settings.vdesktop.state.${inst.state === "stopping" || inst.state === "removing" ? "sleeping" : inst.state}`)}
                        </span>
                      </span>
                      {canEdit ? (
                        <DropdownMenu>
                          <DropdownMenuTrigger asChild>
                            <Button
                              size="icon-sm"
                              variant="ghost"
                              disabled={rowBusy}
                              aria-label={t("settings.vdesktop.more")}
                            >
                              <MoreHorizontal className="h-4 w-4" aria-hidden="true" />
                            </Button>
                          </DropdownMenuTrigger>
                          <DropdownMenuContent align="end" className="min-w-[144px]">
                            <DropdownMenuItem onSelect={() => void runInstanceAction(inst, "upgrade")}>
                              <Download className="mr-2 h-3.5 w-3.5" aria-hidden="true" />
                              {differsFromPool
                                ? t("infra.vdesktopPool.upgradeInstance")
                                : t("infra.vdesktopPool.pullRebuild")}
                            </DropdownMenuItem>
                            {inst.state === "running" ? (
                              <DropdownMenuItem onSelect={() => void runInstanceAction(inst, "stop")}>
                                <Power className="mr-2 h-3.5 w-3.5" aria-hidden="true" />
                                {t("settings.vdesktop.action.sleep")}
                              </DropdownMenuItem>
                            ) : null}
                            <DropdownMenuItem onSelect={() => void runInstanceAction(inst, "reset")}>
                              <RotateCw className="mr-2 h-3.5 w-3.5" aria-hidden="true" />
                              {t("settings.vdesktop.action.reset")}
                            </DropdownMenuItem>
                            <DropdownMenuSeparator />
                            <DropdownMenuItem
                              className="text-err focus:text-err"
                              onSelect={() => void runInstanceAction(inst, "release")}
                            >
                              <Trash2 className="mr-2 h-3.5 w-3.5" aria-hidden="true" />
                              {t("infra.vdesktopPool.release")}
                            </DropdownMenuItem>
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
