import { useEffect, useMemo, useRef, useState } from "react";
import { AlertTriangle, ArrowLeft, ArrowRight, Check, Plus, Trash2 } from "lucide-react";

import { useAgentDelegation } from "@/components/create/delegation";
import { MosaicSpinner } from "@/components/gent/MosaicSpinner";
import { Button } from "@/components/ui/button";
import { FormDisclosure } from "@/components/ui/form-disclosure";
import { FormField } from "@/components/ui/form-field";
import { Modal } from "@/components/ui/modal";
import { Pill, StatusDot, Tag } from "@/components/ui/pill";
import { Segmented } from "@/components/ui/segmented";
import { useOperationTracker } from "@/hooks/useInfra";
import { ApiFailure } from "@/lib/errors";
import { useI18n } from "@/lib/i18n";
import { cn } from "@/lib/cn";
import {
  adoptCluster, createCluster, isOperationTerminal, precheckCluster,
  type Cluster, type ClusterOperation, type DistributionSupport, type PrecheckResult, type SupportMatrix,
} from "@/lib/infra";
import type { Machine } from "@/lib/catalog";
import { useSession } from "@/lib/session";
import { EmptyBox, FieldFormModal, FieldGrid, IconBtn, InfraSelect, MonoTag, RenderField, useAsyncAction, useOperationRunner } from "./primitives";
import { InfraError, OperationProgress, StatePill } from "./shared";

const BOOTSTRAP_SNIPPET = `kubectl -n kube-system create serviceaccount podgents-admin
kubectl create clusterrolebinding podgents-admin \\
  --clusterrole=cluster-admin \\
  --serviceaccount=kube-system:podgents-admin
kubectl -n kube-system create token podgents-admin --duration=87600h`;

const EMPTY_ADOPT = { name: "", apiServer: "", caPem: "", credential: "", ingressClass: "" };

/** Adopts an existing Kubernetes cluster via service-account token or agent delegation. */
export function AdoptClusterDialog({ open, onClose, onDone }: { open: boolean; onClose: () => void; onDone: (c: Cluster) => void }) {
  const { t } = useI18n();
  const session = useSession();
  const [form, setForm] = useState(EMPTY_ADOPT);
  const [operation, setOperation] = useState<ClusterOperation | null>(null);
  const [cluster, setCluster] = useState<Cluster | null>(null);
  const action = useAsyncAction();
  const delegation = useAgentDelegation();

  const tracker = useOperationTracker(session.config, operation, (s) => { if (s.state === "succeeded" && cluster) onDone(cluster); });
  useEffect(() => {
    if (!open) return;
    setForm(EMPTY_ADOPT); action.setFailure(null); setOperation(null); setCluster(null); delegation.reset();
  }, [open]);

  const set = (k: keyof typeof form) => (v: string) => setForm((c) => ({ ...c, [k]: v }));
  const ready = Boolean(form.name.trim() && form.apiServer.trim() && form.credential.trim());
  const submit = () => !action.busy && ready && void action.run(async () => {
    const res = await adoptCluster(session.config, session.config.workspaceId ?? "", {
      source: "adopted", name: form.name.trim(), api_server: form.apiServer.trim(),
      ca_cert_pem: form.caPem.trim() || undefined, credential: form.credential.trim(), ingress_class: form.ingressClass.trim() || undefined,
    });
    setCluster(res.cluster); setOperation(res.operation); onDone(res.cluster);
  });

  return (
    <FieldFormModal
      open={open} onClose={onClose} title={t("infra.cluster.adopt")} cancelLabel={t("common.close")}
      submitLabel={t("infra.cluster.adoptSubmit")} submitDisabled={!ready} busy={action.busyVisible}
      onSubmit={submit} failure={action.failure} onRetry={submit} delegation={delegation}
      onDelegateSubmit={() => void delegation.submit({
        kind: "cluster",
        title: form.name.trim() ? `${t("infra.cluster.adopt")}：${form.name.trim()}` : t("infra.cluster.adopt"),
        fields: [{ label: t("infra.cluster.name"), value: form.name }, { label: t("infra.cluster.apiServer"), value: form.apiServer }],
      }).then(onClose)}
    >
      <FieldGrid fields={[
        { kind: "input", id: "adopt-name", label: t("infra.cluster.name"), value: form.name, onChange: set("name"), placeholder: t("infra.cluster.namePlaceholder") },
        { kind: "input", id: "adopt-api", label: t("infra.cluster.apiServer"), value: form.apiServer, onChange: set("apiServer"), placeholder: t("infra.cluster.apiPlaceholder"), spellCheck: false },
      ]} />
      <FieldGrid cols={1} fields={[
        { kind: "input", id: "adopt-credential", type: "password", label: t("infra.cluster.credential"), hint: t("infra.cluster.credentialHint"), value: form.credential, onChange: set("credential") },
        { kind: "textarea", id: "adopt-ca", label: t("infra.cluster.ca"), value: form.caPem, onChange: set("caPem"), plain: true, spellCheck: false },
        { kind: "input", id: "adopt-ingress", label: t("infra.cluster.ingressClass"), hint: t("infra.cluster.ingressClassHint"), value: form.ingressClass, onChange: set("ingressClass"), spellCheck: false },
      ]} />
      <FormDisclosure label={t("infra.cluster.bootstrapCommands")}>
        <pre className="m-0 whitespace-pre-wrap break-all rounded-lg bg-surface-2 p-2.5 font-mono text-micro leading-relaxed text-ink-2">{BOOTSTRAP_SNIPPET}</pre>
      </FormDisclosure>
      {operation ? <OperationProgress operation={tracker.operation ?? operation} /> : null}
      {cluster?.id ? (
        <div className="flex items-center gap-2 text-mini text-ink-2">
          <StatePill tone={cluster.state === "ready" ? "ok" : cluster.state === "failed" ? "err" : "warn"}>{t(`infra.cluster.state.${cluster.state}`)}</StatePill>
          <span>{cluster.name}</span><span className="text-tiny text-ink-3">{t("infra.cluster.adopted")}</span>
        </div>
      ) : null}
    </FieldFormModal>
  );
}

interface TargetMachine { machine_id: string; role: "control_plane" | "worker" }
type Step = "config" | "precheck" | "create";

const DEFAULT_DISTRO: DistributionSupport = {
  id: "k3s", name: "K3s", versions: ["1.29", "1.30", "1.31"], default_version: "1.30",
  ingress_classes: ["traefik"], default_ingress_class: "traefik", supports_multi_control_plane: true, status: "supported",
};
const FALLBACK_DISTROS: DistributionSupport[] = [
  DEFAULT_DISTRO, { ...DEFAULT_DISTRO, id: "rke2", name: "RKE2", ingress_classes: ["nginx"], default_ingress_class: "nginx" },
];
const INITIAL_CFG = {
  distribution: "k3s", kubernetesVersion: "1.30", podCidr: "10.42.0.0/16", serviceCidr: "10.43.0.0/16",
  ingressMode: "exclusive" as "exclusive" | "shared" | "external", ingressHttpPort: "30080", ingressHttpsPort: "30443",
  customIngressClass: "", mirror: "default" as "default" | "cn", clusterName: "", apiServer: "",
};

/** Three-step cluster creation wizard: configure machines & distro, run precheck, then create. */
export function CreateClusterDialog({ open, onClose, onStarted, onDone, onOpenCluster, machines, support, supportFailure }: {
  open: boolean; onClose: () => void; onStarted?: (c: Cluster) => void; onDone: (c: Cluster) => void;
  onOpenCluster?: (c: Cluster) => void; machines: Machine[]; support: SupportMatrix | null; supportFailure: ApiFailure | null;
}) {
  const { t } = useI18n();
  const session = useSession();
  const distributions = useMemo(() => (support?.distributions?.length ? support.distributions : FALLBACK_DISTROS), [support?.distributions]);
  const [step, setStep] = useState<Step>("config");
  const [cfg, setCfg] = useState(INITIAL_CFG);
  const [targets, setTargets] = useState<TargetMachine[]>([]);
  const [precheck, setPrecheck] = useState<PrecheckResult | null>(null);
  const [created, setCreated] = useState<{ cluster: Cluster; operation: ClusterOperation } | null>(null);
  const [failure, setFailure] = useState<ApiFailure | null>(null);
  const precheckAct = useAsyncAction(), createAct = useAsyncAction();
  const wasOpenRef = useRef(false);

  const selectedDistro = useMemo(() => distributions.find((d) => d.id === cfg.distribution) ?? distributions[0] ?? DEFAULT_DISTRO, [cfg.distribution, distributions]);
  const ingressClass = cfg.ingressMode === "external" ? cfg.customIngressClass.trim() : selectedDistro.default_ingress_class;
  const cpCount = useMemo(() => targets.filter((x) => x.role === "control_plane").length, [targets]);
  const configSig = useMemo(() => JSON.stringify({ ...cfg, distribution: selectedDistro.id, ingressClass, targets, clusterName: "", apiServer: "" }), [cfg, selectedDistro.id, ingressClass, targets]);
  const activeSigRef = useRef(configSig); activeSigRef.current = configSig;
  const openRef = useRef(open); openRef.current = open;

  const linuxMachines = useMemo(
    () => machines.filter((m) => m.os.toLowerCase() === "linux" && !m.registrations?.some((r) => r.state === "revoked"))
      .sort((a, b) => (a.daemon_state === "online" ? 0 : 1) - (b.daemon_state === "online" ? 0 : 1) || a.name.localeCompare(b.name)),
    [machines],
  );
  const machineMap = useMemo(() => new Map(linuxMachines.map((m) => [m.id, m])), [linuxMachines]);
  const precheckOp = useOperationRunner(precheck?.operation ?? null);
  const createOp = useOperationRunner(created?.operation ?? null, (s) => { if (s.state === "succeeded" && created?.cluster) onDone(created.cluster); });

  useEffect(() => {
    if (!open) { wasOpenRef.current = false; return; }
    if (wasOpenRef.current) return;
    wasOpenRef.current = true;
    const d0 = distributions[0] ?? DEFAULT_DISTRO;
    setStep("config"); setCfg({ ...INITIAL_CFG, distribution: d0.id, kubernetesVersion: d0.default_version });
    setTargets([]); setFailure(null); setPrecheck(null); setCreated(null);
  }, [open, distributions]);

  const invalidate = () => { if (precheck) { setPrecheck(null); precheckOp.replace(null); } if (failure) setFailure(null); };
  const patchCfg = <K extends keyof typeof cfg>(k: K, v: (typeof cfg)[K], inv = true) => { setCfg((c) => ({ ...c, [k]: v })); if (inv) invalidate(); };

  const selectDistro = (nextId: string) => {
    const next = distributions.find((d) => d.id === nextId);
    if (!next) return;
    setCfg((c) => ({ ...c, distribution: next.id, kubernetesVersion: next.versions.includes(c.kubernetesVersion) ? c.kubernetesVersion : next.default_version }));
    if (!next.supports_multi_control_plane) {
      setTargets((cur) => { const first = cur.findIndex((x) => x.role === "control_plane"); return cur.map((x, i) => (x.role === "control_plane" && i !== first ? { ...x, role: "worker" } : x)); });
    }
    invalidate();
  };

  const startPrecheck = () => {
    if (precheckAct.busy || targets.length === 0 || cpCount === 0) return;
    const sig = configSig;
    setStep("precheck"); setFailure(null); setPrecheck(null); precheckOp.replace(null);
    void precheckAct.run(async () => {
      const hp = Number(cfg.ingressHttpPort.trim()), hsp = Number(cfg.ingressHttpsPort.trim());
      const res = await precheckCluster(session.config, session.config.workspaceId ?? "", {
        machines: targets, distribution: selectedDistro.id, kubernetes_version: cfg.kubernetesVersion,
        pod_cidr: cfg.podCidr.trim() || undefined, service_cidr: cfg.serviceCidr.trim() || undefined,
        ingress_class: ingressClass, ingress_mode: cfg.ingressMode,
        ...(cfg.ingressMode === "shared" ? { ingress_http_port: Number.isFinite(hp) && hp > 0 ? hp : 30080, ingress_https_port: Number.isFinite(hsp) && hsp > 0 ? hsp : 30443 } : {}),
        mirror: cfg.mirror === "cn" ? "cn" : undefined,
      });
      if (openRef.current && activeSigRef.current === sig) { setPrecheck(res); precheckOp.replace(res.operation); }
    }, (e) => { if (openRef.current && activeSigRef.current === sig) setFailure(e instanceof ApiFailure ? e : null); });
  };

  const create = () => precheckOp.current && !createAct.busy && cfg.clusterName.trim() && (() => {
    setFailure(null);
    void createAct.run(async () => {
      const res = await createCluster(session.config, session.config.workspaceId ?? "", {
        source: "created", name: cfg.clusterName.trim(), precheck_id: precheckOp.current!.id, api_server: cfg.apiServer.trim() || undefined,
      });
      setCreated(res); createOp.replace(res.operation); onStarted?.(res.cluster);
    }, (e) => setFailure(e instanceof ApiFailure ? e : null));
  })();

  const op = precheckOp.current;
  const precheckOk = op?.state === "succeeded", precheckRunning = Boolean(op && !isOperationTerminal(op.state));
  const rawSteps = (precheck?.plan?.stages ?? precheck?.plan?.steps ?? op?.plan?.stages ?? op?.plan?.steps) as unknown;
  const planSteps = Array.isArray(rawSteps) ? (rawSteps as { name?: string; detail?: string }[]) : [];
  const configReady = targets.length > 0 && cpCount > 0;
  const haPill = cpCount >= 3 && cpCount % 2 === 1 ? <Pill tone="info" size="sm">HA · {cpCount}</Pill> : cpCount > 1 ? <Pill tone="warn" size="sm">{t("infra.precheck.multiCp", { count: cpCount })}</Pill> : null;
  const summaryTags = <><MonoTag className="h-[18px]">{selectedDistro.name}</MonoTag><MonoTag className="h-[18px]">{cfg.kubernetesVersion}</MonoTag><Tag className="h-[18px] text-micro">{t("infra.cluster.machineCount", { count: targets.length })}</Tag></>;

  const stepsMeta: { id: Step; label: string; enabled: boolean; done: boolean }[] = [
    { id: "config", label: t("infra.precheck.stepConfig"), enabled: !created, done: step !== "config" || precheckOk },
    { id: "precheck", label: t("infra.precheck.stepPrecheck"), enabled: !created && Boolean(op), done: precheckOk },
    { id: "create", label: t("infra.precheck.stepCreate"), enabled: precheckOk || Boolean(created), done: createOp.current?.state === "succeeded" },
  ];

  const advSummary = [
    cfg.podCidr.trim() || "10.42.0.0/16", cfg.serviceCidr.trim() || "10.43.0.0/16",
    cfg.ingressMode === "shared" ? `${t("infra.precheck.ingressMode.shared")} (${cfg.ingressHttpPort.trim() || "30080"}/${cfg.ingressHttpsPort.trim() || "30443"})`
      : cfg.ingressMode === "external" ? `${t("infra.precheck.ingressMode.external")} (${ingressClass || t("infra.precheck.ingressClassDefault")})` : ingressClass,
    cfg.mirror === "cn" ? t("infra.precheck.mirrorCnShort") : null,
  ].filter(Boolean).join(" · ");

  return (
    <Modal
      open={open} onClose={onClose} parent={t("infra.title")} title={t("infra.precheck.title")} size="wide"
      footer={
        <>
          <Button onClick={onClose}>{t("common.close")}</Button>
          {step !== "config" && !created ? <Button onClick={() => setStep(step === "create" ? "precheck" : "config")} disabled={step === "precheck" ? precheckRunning : createAct.busyVisible}><ArrowLeft className="ic" aria-hidden="true" />{t("infra.precheck.prevStep")}</Button> : null}
          {step === "config" ? (
            <Button variant="primary" onClick={startPrecheck} disabled={precheckAct.busyVisible || !configReady}>{precheckAct.busyVisible ? <MosaicSpinner size={14} /> : null}{t("infra.precheck.submit")}<ArrowRight className="ic" aria-hidden="true" /></Button>
          ) : step === "precheck" ? (
            precheckOk ? <Button variant="primary" onClick={() => setStep("create")}>{t("infra.precheck.nextStep")}<ArrowRight className="ic" aria-hidden="true" /></Button>
              : <Button variant="primary" onClick={startPrecheck} disabled={precheckAct.busyVisible || precheckRunning || !configReady}>{precheckAct.busyVisible ? <MosaicSpinner size={14} /> : null}{t(op ? "infra.precheck.recheck" : "infra.precheck.submit")}</Button>
          ) : !created ? (
            <Button variant="primary" onClick={create} disabled={createAct.busyVisible || !cfg.clusterName.trim()}>{createAct.busyVisible ? <MosaicSpinner size={14} /> : null}{t("infra.precheck.createSubmit")}</Button>
          ) : onOpenCluster ? (
            <Button variant="primary" onClick={() => onOpenCluster(created.cluster)}>{t("infra.precheck.viewCluster")}<ArrowRight className="ic" aria-hidden="true" /></Button>
          ) : null}
        </>
      }
    >
      <div className="flex items-center gap-1.5 rounded-xl bg-surface-2 p-1" role="tablist" aria-label={t("infra.precheck.title")}>
        {stepsMeta.map((s, idx) => (
          <button key={s.id} type="button" role="tab" aria-selected={step === s.id} disabled={!s.enabled} onClick={() => s.enabled && setStep(s.id)} className={cn("flex flex-1 items-center justify-center gap-1.5 rounded-[8px] px-3 py-1.5 text-mini font-medium transition-all duration-200", step === s.id ? "bg-surface text-ink shadow-xs" : s.enabled ? "text-ink-3 hover:text-ink" : "cursor-not-allowed text-ink-4 opacity-60")}>
            <span className={cn("grid h-4 w-4 place-items-center rounded-full font-mono text-[10px]", s.done ? "bg-ok-bg text-ok" : step === s.id ? "bg-brand-solid text-on-brand" : "bg-surface-3 text-ink-3")}>{s.done ? <Check className="h-2.5 w-2.5" aria-hidden="true" /> : idx + 1}</span>
            <span className="truncate">{s.label}</span>
          </button>
        ))}
      </div>

      {step === "config" ? (
        <div className="flex flex-col gap-3.5 animate-in fade-in-0 duration-150">
          <div className="grid gap-3 desk:grid-cols-[1fr_140px]">
            <FormField label={t("infra.precheck.distribution")}><Segmented value={selectedDistro.id} onValueChange={selectDistro} label={t("infra.precheck.distribution")} options={distributions.map((d) => ({ value: d.id, label: d.name }))} /></FormField>
            <RenderField field={{ kind: "select", id: "precheck-version", label: t("infra.precheck.version"), value: cfg.kubernetesVersion, onChange: (v) => patchCfg("kubernetesVersion", v), options: selectedDistro.versions.map((v) => ({ value: v, label: v })) }} />
          </div>
          <div className="flex flex-col gap-2">
            <div className="flex items-center gap-2"><span className="text-mini font-medium text-ink-2">{t("infra.precheck.machines")}</span><span className="text-tiny tabular-nums text-ink-4">{targets.length}</span>{haPill}</div>
            <div className="flex flex-col gap-1.5">
              {targets.length === 0 ? <EmptyBox title={t(linuxMachines.length === 0 ? "infra.precheck.noMachines" : "infra.precheck.selectMachine")} /> : targets.map((tgt, idx) => {
                const m = machineMap.get(tgt.machine_id), cpOk = selectedDistro.supports_multi_control_plane || tgt.role === "control_plane" || cpCount === 0;
                return (
                  <div key={tgt.machine_id} className="flex flex-wrap items-center gap-2 rounded-[10px] border border-line bg-surface px-2.5 py-2 sm:flex-nowrap">
                    <StatusDot tone={m?.daemon_state === "online" ? "ok" : "warn"} />
                    <div className="min-w-0 flex-1 basis-[140px]"><div className="truncate text-mini font-medium text-ink">{m?.name ?? tgt.machine_id.slice(0, 8)}</div><div className="text-micro text-ink-3">{m ? `${m.os} · ${m.arch}` : ""}</div></div>
                    <InfraSelect value={tgt.role} ariaLabel={t("infra.precheck.role")} className="h-8 min-w-0 flex-1 text-small sm:w-[132px] sm:flex-none" onValueChange={(v) => { setTargets((c) => c.map((x, i) => (i === idx ? { ...x, role: v as TargetMachine["role"] } : x))); invalidate(); }} options={[...(cpOk ? [{ value: "control_plane", label: t("infra.node.controlPlane") }] : []), { value: "worker", label: t("infra.node.worker") }]} />
                    <IconBtn size="icon" icon={<Trash2 className="ic h-4 w-4" aria-hidden="true" />} label={t("common.cancel")} onClick={() => { setTargets((c) => c.filter((_, i) => i !== idx)); invalidate(); }} />
                  </div>
                );
              })}
            </div>
            {linuxMachines.length > 0 ? (
              <div className="flex flex-wrap gap-1.5">
                {linuxMachines.filter((m) => !targets.some((x) => x.machine_id === m.id)).map((m) => (
                  <Button key={m.id} size="sm" onClick={() => { setTargets((c) => [...c, { machine_id: m.id, role: c.length === 0 ? "control_plane" : "worker" }]); invalidate(); }}><StatusDot tone={m.daemon_state === "online" ? "ok" : "off"} /><Plus className="ic" aria-hidden="true" />{m.name}</Button>
                ))}
              </div>
            ) : null}
            {targets.length > 0 && cpCount === 0 ? <div className="flex items-center gap-1.5 text-tiny text-warn"><AlertTriangle className="ic h-3.5 w-3.5" aria-hidden="true" />{t("infra.precheck.controlPlaneRequired")}</div> : null}
          </div>
          <FormDisclosure label={t("infra.precheck.advanced")} summary={advSummary}>
            <FieldGrid className="grid-cols-1 sm:grid-cols-2" fields={[
              { kind: "input", id: "precheck-pod", label: t("infra.precheck.podCidr"), value: cfg.podCidr, onChange: (v) => patchCfg("podCidr", v), mono: true },
              { kind: "input", id: "precheck-service", label: t("infra.precheck.serviceCidr"), value: cfg.serviceCidr, onChange: (v) => patchCfg("serviceCidr", v), mono: true },
              { kind: "select", id: "precheck-ingress-mode", label: t("infra.precheck.ingressMode"), value: cfg.ingressMode, onChange: (v) => patchCfg("ingressMode", v as typeof cfg.ingressMode), options: (["exclusive", "shared", "external"] as const).map((m) => ({ value: m, label: t(`infra.precheck.ingressMode.${m}`) })) },
              { kind: "input", id: "precheck-ingress", label: t("infra.precheck.ingressClass"), value: cfg.ingressMode === "external" ? cfg.customIngressClass : ingressClass, placeholder: cfg.ingressMode === "external" ? t("infra.precheck.ingressClassDefault") : undefined, readOnly: cfg.ingressMode !== "external", disabled: cfg.ingressMode !== "external", onChange: (v) => patchCfg("customIngressClass", v), mono: true },
              cfg.ingressMode === "shared" && { kind: "input", id: "precheck-http-port", label: t("infra.precheck.ingressHttpPort"), value: cfg.ingressHttpPort, onChange: (v) => patchCfg("ingressHttpPort", v), mono: true, inputMode: "numeric" },
              cfg.ingressMode === "shared" && { kind: "input", id: "precheck-https-port", label: t("infra.precheck.ingressHttpsPort"), value: cfg.ingressHttpsPort, onChange: (v) => patchCfg("ingressHttpsPort", v), mono: true, inputMode: "numeric" },
              { kind: "select", id: "precheck-mirror", label: t("infra.precheck.mirror"), value: cfg.mirror, onChange: (v) => patchCfg("mirror", v as typeof cfg.mirror), options: [{ value: "default", label: t("infra.precheck.mirrorOfficial") }, { value: "cn", label: t("infra.precheck.mirrorCn") }] },
            ]} />
          </FormDisclosure>
          {supportFailure ? <div className="text-tiny text-warn">{t("infra.precheck.noSupport")}</div> : null}
          {failure ? <InfraError failure={failure} onRetry={startPrecheck} /> : null}
        </div>
      ) : step === "precheck" ? (
        <div className="flex flex-col gap-3 animate-in fade-in-0 duration-150">
          <div className="flex flex-wrap items-center gap-1.5 rounded-xl border border-line bg-surface-2 px-3 py-2 text-tiny text-ink-2">
            {summaryTags}<MonoTag className="h-[18px]">{ingressClass}</MonoTag>{haPill}
            {cfg.mirror === "cn" ? <Tag className="h-[18px] text-micro">{t("infra.precheck.mirrorCnShort")}</Tag> : null}
          </div>
          {failure ? <InfraError failure={failure} onRetry={startPrecheck} /> : null}
          {op ? <OperationProgress operation={op} onRetry={() => void precheckOp.exec("retry", (n) => setPrecheck((v) => (v ? { ...v, operation: n } : v)), setFailure)} onCancel={() => void precheckOp.exec("cancel", (n) => setPrecheck((v) => (v ? { ...v, operation: n } : v)), setFailure)} cancelDisabled={precheckOp.cancelling} /> : null}
          {precheckOk && planSteps.length > 0 ? (
            <div className="rounded-xl border border-line bg-surface p-3.5">
              <div className="mb-2 text-tiny font-medium text-ink-3">{t("infra.precheck.plan")}</div>
              <ol className="m-0 flex list-none flex-col gap-1.5 p-0">
                {planSteps.map((s, i) => <li key={`${s.name}-${i}`} className="flex items-start gap-2 text-mini text-ink-2"><span className="mt-0.5 grid h-4 w-4 flex-none place-items-center rounded-xs bg-surface-3 font-mono text-micro text-ink-3">{i + 1}</span><span className="min-w-0 flex-1">{s.detail || s.name}</span></li>)}
              </ol>
            </div>
          ) : null}
        </div>
      ) : (
        <div className="flex flex-col gap-3 animate-in fade-in-0 duration-150">
          {!created ? (
            <>
              <div className="flex flex-wrap items-center gap-1.5 rounded-xl border border-ok-line bg-ok-bg/40 px-3 py-2 text-tiny text-ink-2">
                <Check className="h-3.5 w-3.5 text-ok" aria-hidden="true" /><span>{t("infra.precheck.succeeded")}</span>{summaryTags}
              </div>
              <FieldGrid cols={1} fields={[
                { kind: "input", id: "create-cluster-name", label: t("infra.precheck.createTitle"), required: true, autoFocus: true, value: cfg.clusterName, onChange: (v) => patchCfg("clusterName", v, false), placeholder: t("infra.cluster.namePlaceholder") },
                { kind: "input", id: "create-api-server", label: t("infra.precheck.apiServer"), value: cfg.apiServer, onChange: (v) => patchCfg("apiServer", v, false), placeholder: t("infra.cluster.apiPlaceholder"), mono: true },
              ]} />
            </>
          ) : (
            <div className="flex flex-col gap-2.5">
              <div className="flex flex-wrap items-center gap-2 text-mini text-ink-2"><span className="font-medium text-ink">{created.cluster.name}</span><Tag className="h-[18px] text-micro">{t("infra.cluster.origin.created")}</Tag><MonoTag className="h-[18px]">{selectedDistro.id}</MonoTag><MonoTag className="h-[18px]">{cfg.kubernetesVersion}</MonoTag></div>
              <OperationProgress operation={createOp.current ?? created.operation} onRetry={() => void createOp.exec("retry", undefined, setFailure)} onCancel={() => void createOp.exec("cancel", (n) => { setCreated((v) => (v ? { ...v, operation: n } : v)); onDone(created.cluster); }, setFailure)} cancelDisabled={createOp.cancelling} />
            </div>
          )}
          {failure ? <InfraError failure={failure} /> : null}
        </div>
      )}
    </Modal>
  );
}
