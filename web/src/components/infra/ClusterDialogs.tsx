import { useEffect, useMemo, useRef, useState } from "react";
import { AlertTriangle, ArrowLeft, ArrowRight, Check, Plus, Send, Trash2 } from "lucide-react";
import { AgentDelegationStage, useAgentDelegation } from "@/components/create/delegation";
import { AgentFillBack, AgentFillEntry } from "@/components/agents/AgentPicker";
import { MosaicSpinner } from "@/components/gent/MosaicSpinner";
import { Button } from "@/components/ui/button";
import { Modal } from "@/components/ui/modal";
import { FormDisclosure } from "@/components/ui/form-disclosure";
import { FormField } from "@/components/ui/form-field";
import { Input } from "@/components/ui/input";
import { Segmented } from "@/components/ui/segmented";
import { Select, SelectContent, SelectGroup, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select";
import { RichTextInput } from "@/components/ui/rich-text-input";
import { Pill, StatusDot, Tag } from "@/components/ui/pill";
import { useOperationTracker } from "@/hooks/useInfra";
import { MIN_ACTION_MS, useMinimumVisible } from "@/hooks/useMinimumVisible";
import { ApiFailure } from "@/lib/errors";
import { useI18n } from "@/lib/i18n";
import { cn } from "@/lib/cn";
import {
  adoptCluster,
  cancelOperation,
  createCluster,
  isOperationTerminal,
  precheckCluster,
  retryOperation,
  type Cluster,
  type ClusterOperation,
  type DistributionSupport,
  type PrecheckResult,
  type SupportMatrix,
} from "@/lib/infra";
import type { Machine } from "@/lib/catalog";
import { useSession } from "@/lib/session";
import { InfraError, OperationProgress, StatePill } from "./shared";

/** Adopt an existing cluster: read-only precheck; on failure keep the form and entered connection info. */
export function AdoptClusterDialog({
  open,
  onClose,
  onDone,
}: {
  open: boolean;
  onClose: () => void;
  onDone: (cluster: Cluster) => void;
}) {
  const { t } = useI18n();
  const session = useSession();
  const [name, setName] = useState("");
  const [apiServer, setApiServer] = useState("");
  const [caPem, setCaPem] = useState("");
  const [credential, setCredential] = useState("");
  const [ingressClass, setIngressClass] = useState("");
  const [submitting, setSubmitting] = useState(false);
  // Minimum spinner display duration.
  const submittingVisible = useMinimumVisible(submitting, MIN_ACTION_MS);
  const [failure, setFailure] = useState<ApiFailure | null>(null);
  const [operation, setOperation] = useState<ClusterOperation | null>(null);
  const [cluster, setCluster] = useState<Cluster | null>(null);
  // Onboarding can also be delegated to an agent: pick one, then describe it and the agent completes onboarding in the topic.
  const delegation = useAgentDelegation();

  const tracker = useOperationTracker(session.config, operation, (settled) => {
    if (settled.state === "succeeded" && cluster) onDone(cluster);
  });

  useEffect(() => {
    if (!open) return;
    setName("");
    setApiServer("");
    setCaPem("");
    setCredential("");
    setIngressClass("");
    setFailure(null);
    setOperation(null);
    setCluster(null);
    delegation.reset();
  }, [open]);

  const submit = async () => {
    if (submitting || !name.trim() || !apiServer.trim() || !credential.trim()) return;
    setSubmitting(true);
    setFailure(null);
    try {
      const result = await adoptCluster(session.config, session.config.workspaceId ?? "", {
        source: "adopted",
        name: name.trim(),
        api_server: apiServer.trim(),
        ca_cert_pem: caPem.trim() || undefined,
        credential: credential.trim(),
        ingress_class: ingressClass.trim() || undefined,
      });
      setCluster(result.cluster);
      setOperation(result.operation);
      onDone(result.cluster);
    } catch (error) {
      setFailure(error instanceof ApiFailure ? error : null);
    } finally {
      setSubmitting(false);
    }
  };

  return (
    <Modal
      open={open}
      onClose={onClose}
      parent={t("infra.title")}
      title={t("infra.cluster.adopt")}
      headerAction={
        delegation.stage === "manual" ? (
          <AgentFillEntry onClick={delegation.openPicker} disabled={submitting} />
        ) : (
          <AgentFillBack onClick={delegation.backToManual} disabled={delegation.busy} />
        )
      }
      footer={
        <>
          <Button onClick={onClose}>{t("common.close")}</Button>
          {delegation.stage === "brief" ? (
            <Button
              variant="primary"
              disabled={!delegation.ready || delegation.busy}
              onClick={() =>
                void delegation.submit({
                  kind: "cluster",
                  title: name.trim() ? `${t("infra.cluster.adopt")}：${name.trim()}` : t("infra.cluster.adopt"),
                  fields: [
                    { label: t("infra.cluster.name"), value: name },
                    { label: t("infra.cluster.apiServer"), value: apiServer },
                  ],
                }).then(onClose)
              }
            >
              <Send className="ic" aria-hidden="true" />
              {t("create.submit")}
            </Button>
          ) : delegation.stage === "pick" ? null : (
            <Button variant="primary" onClick={() => void submit()} disabled={submittingVisible || !name.trim() || !apiServer.trim() || !credential.trim()}>
              {submittingVisible ? <MosaicSpinner size={14} /> : null}
              {t("infra.cluster.adoptSubmit")}
            </Button>
          )}
        </>
      }
    >
      {delegation.stage !== "manual" ? (
        <AgentDelegationStage state={delegation} />
      ) : (
        <>
      <div className="grid gap-3 desk:grid-cols-2">
        <FormField label={t("infra.cluster.name")} htmlFor="adopt-name">
          <Input id="adopt-name" value={name} onChange={(event) => setName(event.target.value)} placeholder={t("infra.cluster.namePlaceholder")} autoComplete="off" />
        </FormField>
        <FormField label={t("infra.cluster.apiServer")} htmlFor="adopt-api">
          <Input id="adopt-api" value={apiServer} onChange={(event) => setApiServer(event.target.value)} placeholder={t("infra.cluster.apiPlaceholder")} autoComplete="off" spellCheck={false} />
        </FormField>
      </div>
      <FormField label={t("infra.cluster.credential")} htmlFor="adopt-credential" hint={t("infra.cluster.credentialHint")}>
        <Input id="adopt-credential" type="password" value={credential} onChange={(event) => setCredential(event.target.value)} autoComplete="new-password" spellCheck={false} />
      </FormField>
      <FormField label={t("infra.cluster.ca")} htmlFor="adopt-ca">
        <RichTextInput id="adopt-ca" rows={3} plain spellCheck={false} value={caPem} onChange={setCaPem} />
      </FormField>
      <FormField label={t("infra.cluster.ingressClass")} htmlFor="adopt-ingress" hint={t("infra.cluster.ingressClassHint")}>
        <Input id="adopt-ingress" value={ingressClass} onChange={(event) => setIngressClass(event.target.value)} autoComplete="off" spellCheck={false} />
      </FormField>
      <FormDisclosure label={t("infra.cluster.bootstrapCommands")}>
        <pre className="m-0 whitespace-pre-wrap break-all rounded-lg bg-surface-2 p-2.5 font-mono text-micro leading-relaxed text-ink-2">
          {`kubectl -n kube-system create serviceaccount podgents-admin\nkubectl create clusterrolebinding podgents-admin \\\n  --clusterrole=cluster-admin \\\n  --serviceaccount=kube-system:podgents-admin\nkubectl -n kube-system create token podgents-admin --duration=87600h`}
        </pre>
      </FormDisclosure>

        </>
      )}

      {failure ? <InfraError failure={failure} onRetry={() => void submit()} /> : null}
      {operation ? (
        <OperationProgress operation={tracker.operation ?? operation} />
      ) : null}
      {cluster && cluster.id ? (
        <div className="flex items-center gap-2 text-mini text-ink-2">
          <StatePill tone={cluster.state === "ready" ? "ok" : cluster.state === "failed" ? "err" : "warn"}>
            {t(`infra.cluster.state.${cluster.state}`)}
          </StatePill>
          <span>{cluster.name}</span>
          <span className="text-tiny text-ink-3">{t("infra.cluster.adopted")}</span>
        </div>
      ) : null}
    </Modal>
  );
}

interface TargetMachine {
  machine_id: string;
  role: "control_plane" | "worker";
}

type CreateWizardStep = "config" | "precheck" | "create";

const DEFAULT_DISTRIBUTION: DistributionSupport = {
  id: "k3s",
  name: "K3s",
  versions: ["1.29", "1.30", "1.31"],
  default_version: "1.30",
  ingress_classes: ["traefik"],
  default_ingress_class: "traefik",
  supports_multi_control_plane: true,
  status: "supported",
};

const FALLBACK_DISTRIBUTIONS: DistributionSupport[] = [
  DEFAULT_DISTRIBUTION,
  {
    id: "rke2",
    name: "RKE2",
    versions: ["1.29", "1.30", "1.31"],
    default_version: "1.30",
    ingress_classes: ["nginx"],
    default_ingress_class: "nginx",
    supports_multi_control_plane: true,
    status: "supported",
  },
];

/** Three-step cluster creation modal: configure distribution & machines → run precheck → name & create. */
export function CreateClusterDialog({
  open,
  onClose,
  onStarted,
  onDone,
  onOpenCluster,
  machines,
  support,
  supportFailure,
}: {
  open: boolean;
  onClose: () => void;
  onStarted?: (cluster: Cluster) => void;
  onDone: (cluster: Cluster) => void;
  onOpenCluster?: (cluster: Cluster) => void;
  machines: Machine[];
  support: SupportMatrix | null;
  supportFailure: ApiFailure | null;
}) {
  const { t } = useI18n();
  const session = useSession();
  const distributions = useMemo(
    () => (support?.distributions && support.distributions.length > 0 ? support.distributions : FALLBACK_DISTRIBUTIONS),
    [support?.distributions],
  );
  const [step, setStep] = useState<CreateWizardStep>("config");
  const [distribution, setDistribution] = useState("k3s");
  const [kubernetesVersion, setKubernetesVersion] = useState("1.30");
  const [targets, setTargets] = useState<TargetMachine[]>([]);
  const [podCidr, setPodCidr] = useState("10.42.0.0/16");
  const [serviceCidr, setServiceCidr] = useState("10.43.0.0/16");
  const [ingressMode, setIngressMode] = useState<"exclusive" | "shared" | "external">("exclusive");
  const [ingressHttpPort, setIngressHttpPort] = useState("30080");
  const [ingressHttpsPort, setIngressHttpsPort] = useState("30443");
  const [customIngressClass, setCustomIngressClass] = useState("");
  const [mirror, setMirror] = useState<"default" | "cn">("default");
  const [submitting, setSubmitting] = useState(false);
  const [failure, setFailure] = useState<ApiFailure | null>(null);
  const [precheck, setPrecheck] = useState<PrecheckResult | null>(null);
  const [clusterName, setClusterName] = useState("");
  const [apiServer, setApiServer] = useState("");
  const [creating, setCreating] = useState(false);
  const [cancelling, setCancelling] = useState(false);
  const submittingVisible = useMinimumVisible(submitting, MIN_ACTION_MS);
  const creatingVisible = useMinimumVisible(creating, MIN_ACTION_MS);
  const [created, setCreated] = useState<{ cluster: Cluster; operation: ClusterOperation } | null>(null);
  const wasOpenRef = useRef(false);

  const selectedDistro = useMemo(
    () => distributions.find((item) => item.id === distribution) ?? distributions[0] ?? DEFAULT_DISTRIBUTION,
    [distribution, distributions],
  );
  const ingressClass =
    ingressMode === "external" ? customIngressClass.trim() : selectedDistro.default_ingress_class;
  const controlPlaneCount = useMemo(
    () => targets.filter((item) => item.role === "control_plane").length,
    [targets],
  );
  const isTrueHA = controlPlaneCount >= 3 && controlPlaneCount % 2 === 1;
  const configSignature = useMemo(
    () =>
      JSON.stringify({
        distribution: selectedDistro.id,
        kubernetesVersion,
        targets,
        podCidr: podCidr.trim(),
        serviceCidr: serviceCidr.trim(),
        ingressMode,
        ingressHttpPort: ingressHttpPort.trim(),
        ingressHttpsPort: ingressHttpsPort.trim(),
        ingressClass,
        mirror,
      }),
    [
      selectedDistro.id,
      kubernetesVersion,
      targets,
      podCidr,
      serviceCidr,
      ingressMode,
      ingressHttpPort,
      ingressHttpsPort,
      ingressClass,
      mirror,
    ],
  );
  const activeSignatureRef = useRef(configSignature);
  activeSignatureRef.current = configSignature;
  const openRef = useRef(open);
  openRef.current = open;

  const linuxMachines = useMemo(
    () =>
      [...machines]
        .filter(
          (machine) =>
            machine.os.toLowerCase() === "linux" &&
            !machine.registrations?.some((registration) => registration.state === "revoked"),
        )
        .sort((left, right) => {
          const leftOnline = left.daemon_state === "online" ? 0 : 1;
          const rightOnline = right.daemon_state === "online" ? 0 : 1;
          return leftOnline - rightOnline || left.name.localeCompare(right.name);
        }),
    [machines],
  );

  const precheckTracker = useOperationTracker(session.config, precheck?.operation ?? null);
  const createTracker = useOperationTracker(session.config, created?.operation ?? null, (settled) => {
    if (settled.state === "succeeded" && created?.cluster) onDone(created.cluster);
  });

  useEffect(() => {
    if (!open) {
      wasOpenRef.current = false;
      return;
    }
    if (wasOpenRef.current) return;
    wasOpenRef.current = true;
    const initialDistro = distributions[0] ?? DEFAULT_DISTRIBUTION;
    setStep("config");
    setDistribution(initialDistro.id);
    setKubernetesVersion(initialDistro.default_version);
    setTargets([]);
    setPodCidr("10.42.0.0/16");
    setServiceCidr("10.43.0.0/16");
    setIngressMode("exclusive");
    setIngressHttpPort("30080");
    setIngressHttpsPort("30443");
    setCustomIngressClass("");
    setMirror("default");
    setFailure(null);
    setPrecheck(null);
    setClusterName("");
    setApiServer("");
    setCreated(null);
  }, [open, distributions]);

  // Any edit to cluster configuration invalidates previous precheck results so stale prechecks cannot be consumed.
  const invalidatePrecheck = () => {
    if (precheck) {
      setPrecheck(null);
      precheckTracker.replace(null);
    }
    if (failure) setFailure(null);
  };

  const selectDistribution = (nextId: string) => {
    const nextDistro = distributions.find((item) => item.id === nextId);
    if (!nextDistro) return;
    setDistribution(nextDistro.id);
    if (!nextDistro.versions.includes(kubernetesVersion)) {
      setKubernetesVersion(nextDistro.default_version);
    }
    if (!nextDistro.supports_multi_control_plane) {
      setTargets((current) => {
        const primaryIndex = current.findIndex((item) => item.role === "control_plane");
        return current.map((item, idx) =>
          item.role === "control_plane" && idx !== primaryIndex ? { ...item, role: "worker" } : item,
        );
      });
    }
    invalidatePrecheck();
  };

  const addTarget = (machineId: string) => {
    if (!machineId || targets.some((target) => target.machine_id === machineId)) return;
    const role: TargetMachine["role"] = targets.length === 0 ? "control_plane" : "worker";
    setTargets((current) => [...current, { machine_id: machineId, role }]);
    invalidatePrecheck();
  };

  const startPrecheck = async () => {
    if (submitting || targets.length === 0 || controlPlaneCount === 0) return;
    const submittedSignature = configSignature;
    setStep("precheck");
    setSubmitting(true);
    setFailure(null);
    setPrecheck(null);
    precheckTracker.replace(null);
    try {
      const httpPort = Number(ingressHttpPort.trim());
      const httpsPort = Number(ingressHttpsPort.trim());
      const result = await precheckCluster(session.config, session.config.workspaceId ?? "", {
        machines: targets,
        distribution: selectedDistro.id,
        kubernetes_version: kubernetesVersion,
        pod_cidr: podCidr.trim() || undefined,
        service_cidr: serviceCidr.trim() || undefined,
        ingress_class: ingressClass,
        ingress_mode: ingressMode,
        ...(ingressMode === "shared"
          ? {
              ingress_http_port: Number.isFinite(httpPort) && httpPort > 0 ? httpPort : 30080,
              ingress_https_port: Number.isFinite(httpsPort) && httpsPort > 0 ? httpsPort : 30443,
            }
          : {}),
        mirror: mirror === "cn" ? "cn" : undefined,
      });
      // Discard responses resolved after configuration edits or modal close so stale prechecks cannot be applied.
      if (!openRef.current || activeSignatureRef.current !== submittedSignature) {
        return;
      }
      setPrecheck(result);
      precheckTracker.replace(result.operation);
    } catch (error) {
      if (openRef.current && activeSignatureRef.current === submittedSignature) {
        setFailure(error instanceof ApiFailure ? error : null);
      }
    } finally {
      setSubmitting(false);
    }
  };

  const cancelPrecheck = async () => {
    const current = precheckTracker.operation ?? precheck?.operation;
    if (!current || cancelling) return;
    setCancelling(true);
    try {
      const next = await cancelOperation(session.config, session.config.workspaceId ?? "", current.id);
      setPrecheck((value) => (value ? { ...value, operation: next } : value));
      precheckTracker.replace(next);
    } catch (error) {
      setFailure(error instanceof ApiFailure ? error : null);
    } finally {
      setCancelling(false);
    }
  };

  const cancelCreate = async () => {
    if (!created || cancelling) return;
    const current = createTracker.operation ?? created.operation;
    setCancelling(true);
    try {
      const next = await cancelOperation(session.config, session.config.workspaceId ?? "", current.id);
      setCreated((value) => (value ? { ...value, operation: next } : value));
      createTracker.replace(next);
      onDone(created.cluster);
    } catch (error) {
      setFailure(error instanceof ApiFailure ? error : null);
    } finally {
      setCancelling(false);
    }
  };

  const retryPrecheck = async () => {
    const current = precheckTracker.operation ?? precheck?.operation;
    if (!current) return;
    try {
      const next = await retryOperation(session.config, session.config.workspaceId ?? "", current.id);
      setPrecheck((value) => (value ? { ...value, operation: next } : value));
      precheckTracker.replace(next);
    } catch (error) {
      setFailure(error instanceof ApiFailure ? error : null);
    }
  };

  const create = async () => {
    const operation = precheckTracker.operation ?? precheck?.operation;
    if (!operation || creating || !clusterName.trim()) return;
    setCreating(true);
    setFailure(null);
    try {
      const result = await createCluster(session.config, session.config.workspaceId ?? "", {
        source: "created",
        name: clusterName.trim(),
        precheck_id: operation.id,
        api_server: apiServer.trim() || undefined,
      });
      setCreated(result);
      createTracker.replace(result.operation);
      onStarted?.(result.cluster);
    } catch (error) {
      setFailure(error instanceof ApiFailure ? error : null);
    } finally {
      setCreating(false);
    }
  };

  const operation = precheckTracker.operation ?? precheck?.operation ?? null;
  const precheckSucceeded = operation?.state === "succeeded";
  const precheckRunning = Boolean(operation && !isOperationTerminal(operation.state));
  const plan = precheck?.plan;
  const rawPlanSteps = (plan?.stages ?? plan?.steps ?? operation?.plan?.stages ?? operation?.plan?.steps) as unknown;
  const planSteps = Array.isArray(rawPlanSteps)
    ? (rawPlanSteps as { name?: string; detail?: string }[])
    : [];

  const stepsMeta: { id: CreateWizardStep; label: string; enabled: boolean }[] = [
    { id: "config", label: t("infra.precheck.stepConfig"), enabled: !created },
    { id: "precheck", label: t("infra.precheck.stepPrecheck"), enabled: !created && Boolean(operation) },
    { id: "create", label: t("infra.precheck.stepCreate"), enabled: precheckSucceeded || Boolean(created) },
  ];

  const advancedSummary = [
    podCidr.trim() || "10.42.0.0/16",
    serviceCidr.trim() || "10.43.0.0/16",
    ingressMode === "shared"
      ? `${t("infra.precheck.ingressMode.shared")} (${ingressHttpPort.trim() || "30080"}/${ingressHttpsPort.trim() || "30443"})`
      : ingressMode === "external"
        ? `${t("infra.precheck.ingressMode.external")} (${ingressClass || t("infra.precheck.ingressClassDefault")})`
        : ingressClass,
    mirror === "cn" ? t("infra.precheck.mirrorCnShort") : null,
  ]
    .filter(Boolean)
    .join(" · ");

  const configReady = targets.length > 0 && controlPlaneCount > 0;

  return (
    <Modal
      open={open}
      onClose={onClose}
      parent={t("infra.title")}
      title={t("infra.precheck.title")}
      size="wide"
      footer={
        <>
          <Button onClick={onClose}>{t("common.close")}</Button>
          {step === "precheck" && !created ? (
            <Button onClick={() => setStep("config")} disabled={precheckRunning}>
              <ArrowLeft className="ic" aria-hidden="true" />
              {t("infra.precheck.prevStep")}
            </Button>
          ) : null}
          {step === "create" && !created ? (
            <Button onClick={() => setStep("precheck")} disabled={creatingVisible}>
              <ArrowLeft className="ic" aria-hidden="true" />
              {t("infra.precheck.prevStep")}
            </Button>
          ) : null}
          {step === "config" ? (
            <Button
              variant="primary"
              onClick={() => void startPrecheck()}
              disabled={submittingVisible || !configReady}
            >
              {submittingVisible ? <MosaicSpinner size={14} /> : null}
              {t("infra.precheck.submit")}
              <ArrowRight className="ic" aria-hidden="true" />
            </Button>
          ) : step === "precheck" ? (
            precheckSucceeded ? (
              <Button variant="primary" onClick={() => setStep("create")}>
                {t("infra.precheck.nextStep")}
                <ArrowRight className="ic" aria-hidden="true" />
              </Button>
            ) : (
              <Button
                variant="primary"
                onClick={() => void startPrecheck()}
                disabled={submittingVisible || precheckRunning || !configReady}
              >
                {submittingVisible ? <MosaicSpinner size={14} /> : null}
                {operation ? t("infra.precheck.recheck") : t("infra.precheck.submit")}
              </Button>
            )
          ) : !created ? (
            <Button
              variant="primary"
              onClick={() => void create()}
              disabled={creatingVisible || !clusterName.trim()}
            >
              {creatingVisible ? <MosaicSpinner size={14} /> : null}
              {t("infra.precheck.createSubmit")}
            </Button>
          ) : onOpenCluster ? (
            <Button variant="primary" onClick={() => onOpenCluster(created.cluster)}>
              {t("infra.precheck.viewCluster")}
              <ArrowRight className="ic" aria-hidden="true" />
            </Button>
          ) : null}
        </>
      }
    >
      <div className="flex items-center gap-1.5 rounded-xl bg-surface-2 p-1" role="tablist" aria-label={t("infra.precheck.title")}>
        {stepsMeta.map((item, idx) => {
          const active = step === item.id;
          const completed =
            (item.id === "config" && (step !== "config" || precheckSucceeded)) ||
            (item.id === "precheck" && precheckSucceeded) ||
            (item.id === "create" && createTracker.operation?.state === "succeeded");
          return (
            <button
              key={item.id}
              type="button"
              role="tab"
              aria-selected={active}
              disabled={!item.enabled}
              onClick={() => {
                if (item.enabled) setStep(item.id);
              }}
              className={cn(
                "flex flex-1 items-center justify-center gap-1.5 rounded-[8px] px-3 py-1.5 text-mini font-medium transition-all duration-200",
                active
                  ? "bg-surface text-ink shadow-xs"
                  : item.enabled
                    ? "text-ink-3 hover:text-ink"
                    : "cursor-not-allowed text-ink-4 opacity-60",
              )}
            >
              <span
                className={cn(
                  "grid h-4 w-4 place-items-center rounded-full font-mono text-[10px] transition-colors duration-200",
                  completed
                    ? "bg-ok-bg text-ok"
                    : active
                      ? "bg-brand-solid text-on-brand"
                      : "bg-surface-3 text-ink-3",
                )}
              >
                {completed ? <Check className="h-2.5 w-2.5" aria-hidden="true" /> : idx + 1}
              </span>
              <span className="truncate">{item.label}</span>
            </button>
          );
        })}
      </div>

      {step === "config" ? (
        <div className="flex flex-col gap-3.5 animate-in fade-in-0 duration-150">
          <div className="grid gap-3 desk:grid-cols-[1fr_140px]">
            <FormField label={t("infra.precheck.distribution")}>
              <Segmented
                value={selectedDistro.id}
                onValueChange={selectDistribution}
                label={t("infra.precheck.distribution")}
                options={distributions.map((item) => ({
                  value: item.id,
                  label: item.name,
                }))}
              />
            </FormField>
            <FormField label={t("infra.precheck.version")} htmlFor="precheck-version">
              <Select
                value={kubernetesVersion}
                onValueChange={(next) => {
                  setKubernetesVersion(next);
                  invalidatePrecheck();
                }}
              >
                <SelectTrigger id="precheck-version">
                  <SelectValue />
                </SelectTrigger>
                <SelectContent>
                  <SelectGroup>
                    {selectedDistro.versions.map((ver) => (
                      <SelectItem key={ver} value={ver}>
                        {ver}
                      </SelectItem>
                    ))}
                  </SelectGroup>
                </SelectContent>
              </Select>
            </FormField>
          </div>

          <div className="flex flex-col gap-2">
            <div className="flex items-center gap-2">
              <span className="text-mini font-medium text-ink-2">{t("infra.precheck.machines")}</span>
              <span className="text-tiny tabular-nums text-ink-4">{targets.length}</span>
              {isTrueHA ? (
                <Pill tone="info" size="sm">
                  HA · {controlPlaneCount}
                </Pill>
              ) : controlPlaneCount > 1 ? (
                <Pill tone="warn" size="sm">
                  {t("infra.precheck.multiCp", { count: controlPlaneCount })}
                </Pill>
              ) : null}
            </div>
            <div className="flex flex-col gap-1.5">
              {targets.length === 0 ? (
                <div className="rounded-[10px] border border-dashed border-line-2 bg-surface-2 px-3 py-3 text-tiny text-ink-3">
                  {linuxMachines.length === 0 ? t("infra.precheck.noMachines") : t("infra.precheck.selectMachine")}
                </div>
              ) : (
                targets.map((target, index) => {
                  const machine = linuxMachines.find((item) => item.id === target.machine_id);
                  const controlPlaneAvailable =
                    selectedDistro.supports_multi_control_plane ||
                    target.role === "control_plane" ||
                    controlPlaneCount === 0;
                  return (
                    <div
                      key={target.machine_id}
                      className="flex flex-wrap items-center gap-2 rounded-[10px] border border-line bg-surface px-2.5 py-2 transition-colors duration-150 sm:flex-nowrap"
                    >
                      <StatusDot tone={machine?.daemon_state === "online" ? "ok" : "warn"} />
                      <div className="min-w-0 flex-1 basis-[140px]">
                        <div className="truncate text-mini font-medium text-ink">
                          {machine?.name ?? target.machine_id.slice(0, 8)}
                        </div>
                        <div className="text-micro text-ink-3">
                          {machine ? `${machine.os} · ${machine.arch}` : ""}
                        </div>
                      </div>
                      <Select
                        value={target.role}
                        onValueChange={(next) => {
                          setTargets((current) =>
                            current.map((item, itemIndex) =>
                              itemIndex === index ? { ...item, role: next as TargetMachine["role"] } : item,
                            ),
                          );
                          invalidatePrecheck();
                        }}
                      >
                        <SelectTrigger aria-label={t("infra.precheck.role")} className="h-8 min-w-0 flex-1 text-small sm:w-[132px] sm:flex-none">
                          <SelectValue />
                        </SelectTrigger>
                        <SelectContent>
                          <SelectGroup>
                            {controlPlaneAvailable ? (
                              <SelectItem value="control_plane">{t("infra.node.controlPlane")}</SelectItem>
                            ) : null}
                            <SelectItem value="worker">{t("infra.node.worker")}</SelectItem>
                          </SelectGroup>
                        </SelectContent>
                      </Select>
                      <Button
                        size="icon"
                        variant="ghost"
                        aria-label={t("common.cancel")}
                        onClick={() => {
                          setTargets((current) => current.filter((_, itemIndex) => itemIndex !== index));
                          invalidatePrecheck();
                        }}
                      >
                        <Trash2 className="ic h-4 w-4" aria-hidden="true" />
                      </Button>
                    </div>
                  );
                })
              )}
            </div>
            {linuxMachines.length > 0 ? (
              <div className="flex flex-wrap gap-1.5">
                {linuxMachines
                  .filter((machine) => !targets.some((target) => target.machine_id === machine.id))
                  .map((machine) => (
                    <Button key={machine.id} size="sm" onClick={() => addTarget(machine.id)}>
                      <StatusDot tone={machine.daemon_state === "online" ? "ok" : "off"} />
                      <Plus className="ic" aria-hidden="true" />
                      {machine.name}
                    </Button>
                  ))}
              </div>
            ) : null}
            {targets.length > 0 && controlPlaneCount === 0 ? (
              <div className="flex items-center gap-1.5 text-tiny text-warn">
                <AlertTriangle className="ic h-3.5 w-3.5" aria-hidden="true" />
                {t("infra.precheck.controlPlaneRequired")}
              </div>
            ) : null}
          </div>

          <FormDisclosure label={t("infra.precheck.advanced")} summary={advancedSummary}>
            <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
              <FormField label={t("infra.precheck.podCidr")} htmlFor="precheck-pod">
                <Input
                  id="precheck-pod"
                  value={podCidr}
                  onChange={(event) => {
                    setPodCidr(event.target.value);
                    invalidatePrecheck();
                  }}
                  className="font-mono text-mini"
                  spellCheck={false}
                />
              </FormField>
              <FormField label={t("infra.precheck.serviceCidr")} htmlFor="precheck-service">
                <Input
                  id="precheck-service"
                  value={serviceCidr}
                  onChange={(event) => {
                    setServiceCidr(event.target.value);
                    invalidatePrecheck();
                  }}
                  className="font-mono text-mini"
                  spellCheck={false}
                />
              </FormField>
              <FormField label={t("infra.precheck.ingressMode")} htmlFor="precheck-ingress-mode">
                <Select
                  value={ingressMode}
                  onValueChange={(next) => {
                    setIngressMode(next as "exclusive" | "shared" | "external");
                    invalidatePrecheck();
                  }}
                >
                  <SelectTrigger id="precheck-ingress-mode">
                    <SelectValue />
                  </SelectTrigger>
                  <SelectContent>
                    <SelectGroup>
                      <SelectItem value="exclusive">{t("infra.precheck.ingressMode.exclusive")}</SelectItem>
                      <SelectItem value="shared">{t("infra.precheck.ingressMode.shared")}</SelectItem>
                      <SelectItem value="external">{t("infra.precheck.ingressMode.external")}</SelectItem>
                    </SelectGroup>
                  </SelectContent>
                </Select>
              </FormField>
              <FormField label={t("infra.precheck.ingressClass")} htmlFor="precheck-ingress">
                <Input
                  id="precheck-ingress"
                  value={ingressMode === "external" ? customIngressClass : ingressClass}
                  placeholder={ingressMode === "external" ? t("infra.precheck.ingressClassDefault") : undefined}
                  readOnly={ingressMode !== "external"}
                  disabled={ingressMode !== "external"}
                  onChange={(event) => {
                    setCustomIngressClass(event.target.value);
                    invalidatePrecheck();
                  }}
                  className="font-mono text-mini"
                  spellCheck={false}
                />
              </FormField>
              {ingressMode === "shared" ? (
                <>
                  <FormField label={t("infra.precheck.ingressHttpPort")} htmlFor="precheck-http-port">
                    <Input
                      id="precheck-http-port"
                      value={ingressHttpPort}
                      onChange={(event) => {
                        setIngressHttpPort(event.target.value);
                        invalidatePrecheck();
                      }}
                      className="font-mono text-mini"
                      inputMode="numeric"
                    />
                  </FormField>
                  <FormField label={t("infra.precheck.ingressHttpsPort")} htmlFor="precheck-https-port">
                    <Input
                      id="precheck-https-port"
                      value={ingressHttpsPort}
                      onChange={(event) => {
                        setIngressHttpsPort(event.target.value);
                        invalidatePrecheck();
                      }}
                      className="font-mono text-mini"
                      inputMode="numeric"
                    />
                  </FormField>
                </>
              ) : null}
              <FormField label={t("infra.precheck.mirror")} htmlFor="precheck-mirror">
                <Select
                  value={mirror}
                  onValueChange={(next) => {
                    setMirror(next as "default" | "cn");
                    invalidatePrecheck();
                  }}
                >
                  <SelectTrigger id="precheck-mirror">
                    <SelectValue />
                  </SelectTrigger>
                  <SelectContent>
                    <SelectGroup>
                      <SelectItem value="default">{t("infra.precheck.mirrorOfficial")}</SelectItem>
                      <SelectItem value="cn">{t("infra.precheck.mirrorCn")}</SelectItem>
                    </SelectGroup>
                  </SelectContent>
                </Select>
              </FormField>
            </div>
          </FormDisclosure>

          {supportFailure ? <div className="text-tiny text-warn">{t("infra.precheck.noSupport")}</div> : null}
          {failure ? <InfraError failure={failure} onRetry={() => void startPrecheck()} /> : null}
        </div>
      ) : null}

      {step === "precheck" ? (
        <div className="flex flex-col gap-3 animate-in fade-in-0 duration-150">
          <div className="flex flex-wrap items-center gap-1.5 rounded-xl border border-line bg-surface-2 px-3 py-2 text-tiny text-ink-2">
            <Tag className="h-[18px] font-mono text-micro">{selectedDistro.name}</Tag>
            <Tag className="h-[18px] font-mono text-micro">{kubernetesVersion}</Tag>
            <Tag className="h-[18px] text-micro">{t("infra.cluster.machineCount", { count: targets.length })}</Tag>
            <Tag className="h-[18px] font-mono text-micro">{ingressClass}</Tag>
            {isTrueHA ? (
              <Pill tone="info" size="sm">HA · {controlPlaneCount}</Pill>
            ) : controlPlaneCount > 1 ? (
              <Pill tone="warn" size="sm">{t("infra.precheck.multiCp", { count: controlPlaneCount })}</Pill>
            ) : null}
            {mirror === "cn" ? <Tag className="h-[18px] text-micro">{t("infra.precheck.mirrorCnShort")}</Tag> : null}
          </div>

          {failure ? <InfraError failure={failure} onRetry={() => void startPrecheck()} /> : null}

          {operation ? (
            <OperationProgress
              operation={operation}
              onRetry={() => void retryPrecheck()}
              onCancel={() => void cancelPrecheck()}
              cancelDisabled={cancelling}
            />
          ) : null}

          {precheckSucceeded && planSteps.length > 0 ? (
            <div className="rounded-xl border border-line bg-surface p-3.5 transition-all duration-200">
              <div className="mb-2 text-tiny font-medium text-ink-3">{t("infra.precheck.plan")}</div>
              <ol className="m-0 flex list-none flex-col gap-1.5 p-0">
                {planSteps.map((planStep, index) => (
                  <li key={`${planStep.name}-${index}`} className="flex items-start gap-2 text-mini text-ink-2">
                    <span className="mt-0.5 grid h-4 w-4 flex-none place-items-center rounded-xs bg-surface-3 font-mono text-micro text-ink-3">
                      {index + 1}
                    </span>
                    <span className="min-w-0 flex-1">{planStep.detail || planStep.name}</span>
                  </li>
                ))}
              </ol>
            </div>
          ) : null}
        </div>
      ) : null}

      {step === "create" ? (
        <div className="flex flex-col gap-3 animate-in fade-in-0 duration-150">
          {!created ? (
            <>
              <div className="flex flex-wrap items-center gap-1.5 rounded-xl border border-ok-line bg-ok-bg/40 px-3 py-2 text-tiny text-ink-2">
                <Check className="h-3.5 w-3.5 text-ok" aria-hidden="true" />
                <span>{t("infra.precheck.succeeded")}</span>
                <Tag className="h-[18px] font-mono text-micro">{selectedDistro.name}</Tag>
                <Tag className="h-[18px] font-mono text-micro">{kubernetesVersion}</Tag>
                <Tag className="h-[18px] text-micro">{t("infra.cluster.machineCount", { count: targets.length })}</Tag>
              </div>
              <FormField label={t("infra.precheck.createTitle")} htmlFor="create-cluster-name" required>
                <Input
                  id="create-cluster-name"
                  data-autofocus
                  value={clusterName}
                  onChange={(event) => setClusterName(event.target.value)}
                  placeholder={t("infra.cluster.namePlaceholder")}
                  autoComplete="off"
                />
              </FormField>
              <FormField label={t("infra.precheck.apiServer")} htmlFor="create-api-server">
                <Input
                  id="create-api-server"
                  value={apiServer}
                  onChange={(event) => setApiServer(event.target.value)}
                  placeholder={t("infra.cluster.apiPlaceholder")}
                  className="font-mono text-mini"
                  autoComplete="off"
                  spellCheck={false}
                />
              </FormField>
            </>
          ) : (
            <div className="flex flex-col gap-2.5">
              <div className="flex flex-wrap items-center gap-2 text-mini text-ink-2">
                <span className="font-medium text-ink">{created.cluster.name}</span>
                <Tag className="h-[18px] text-micro">{t("infra.cluster.origin.created")}</Tag>
                <Tag className="h-[18px] font-mono text-micro">{selectedDistro.id}</Tag>
                <Tag className="h-[18px] font-mono text-micro">{kubernetesVersion}</Tag>
              </div>
              <OperationProgress
                operation={createTracker.operation ?? created.operation}
                onRetry={async () => {
                  const current = createTracker.operation ?? created.operation;
                  try {
                    const next = await retryOperation(session.config, session.config.workspaceId ?? "", current.id);
                    createTracker.replace(next);
                  } catch (error) {
                    setFailure(error instanceof ApiFailure ? error : null);
                  }
                }}
                onCancel={() => void cancelCreate()}
                cancelDisabled={cancelling}
              />
            </div>
          )}

          {failure ? <InfraError failure={failure} /> : null}
        </div>
      ) : null}
    </Modal>
  );
}
