import { useEffect, useMemo, useRef, useState, type ReactNode } from "react";
import { Check, Copy, Download, Eye, EyeOff, Lock, Pencil, Radio, RefreshCw, RotateCw, Save, ScrollText, SlidersHorizontal, TerminalSquare, Trash2, X } from "lucide-react";

import { Button } from "@/components/ui/button";
import { useOptionalToast } from "@/components/ui/toast";
import { copyTextToClipboard } from "@/lib/clipboard";
import { CodeBlock, CodeBlockActions, CodeBlockContent, CodeBlockCopyButton, CodeBlockHeader, CodeBlockTitle } from "@/components/ui/code-block";
import { StatusDot } from "@/components/ui/pill";
import { Sheet, SheetClose, SheetContent, SheetTitle } from "@/components/ui/sheet";
import { Tabs, TabsList, TabsTrigger } from "@/components/ui/tabs";
import { useToast } from "@/components/ui/toast";
import { cn } from "@/lib/cn";
import { ApiFailure, parseApiFailure } from "@/lib/errors";
import { useI18n } from "@/lib/i18n";
import { getKubePodLogs, getKubeResource, kubePodLogsStreamUrl, restartKubeWorkload, updateKubeResource, type KubeResourceDetail, type KubeResourceKind } from "@/lib/kube";
import { useSession } from "@/lib/session";
import { useFormat } from "@/lib/useFormat";
import { InfraError } from "../shared";
import { ActionIcon, CODE_EDITOR_CLS, Fact, IconBtn, LIST_BOX, MonoTag, PROTECTED_NS, SearchInput, SimpleSelect, SpinnerBox, StatusPill, toFailure, useAbortLoad, useAsyncAction } from "./kubeShared";
import type { ScaleTarget } from "./ScaleWorkloadDialog";

/** Decodes base64 Kubernetes secret values into UTF-8 text without corrupting multibyte characters. */
export function decodeBase64Utf8(raw: string): string {
  try { return new TextDecoder("utf-8", { fatal: false }).decode(Uint8Array.from(atob(raw), (ch) => ch.charCodeAt(0))); }
  catch { return raw; }
}

export interface InspectorTarget { kind: KubeResourceKind; namespace?: string; name: string; initialTab?: "summary" | "yaml" | "logs"; initialContainer?: string; }

interface Props {
  clusterId: string; target: InspectorTarget | null; refreshTick?: number;
  canManage: boolean; canReadLogs: boolean; canPodExec: boolean;
  onClose: () => void; onChanged: () => void;
  onOpenTerminal: (namespace: string, pod: string, container?: string) => void;
  onOpenScale: (target: ScaleTarget) => void;
  onRequestDelete: (target: { kind: KubeResourceKind; namespace?: string; name: string }) => void;
  onToggleCordon: (nodeName: string, unschedulable: boolean) => void;
}

type Obj = Record<string, unknown>;
const asObj = (v: unknown) => (v && typeof v === "object" ? (v as Obj) : {});
const asArr = (v: unknown) => (Array.isArray(v) ? (v as Obj[]) : []);
const HEALTHY_TRUE = new Set(["Ready", "Available", "ContainersReady", "PodScheduled", "Initialized"]);
const TAILS = ["100", "200", "500", "2000"];
const streamFailure = (detail: string) => new ApiFailure({ code: "unavailable", message_key: "error.unavailable", retryable: true, schema_version: "v1", details: { detail } });

const Section = ({ title, right, bodyClass, children }: { title: string; right?: ReactNode; bodyClass?: string; children: ReactNode }) => (
  <section className="flex flex-col gap-2">
    <div className="flex items-center justify-between"><h3 className="m-0 text-tiny font-semibold text-ink-3">{title}</h3>{right}</div>
    {bodyClass ? <div className={bodyClass}>{children}</div> : children}
  </section>
);

const TagSection = ({ title, items }: { title: string; items: ReactNode[] }) =>
  items.length ? <Section title={title} bodyClass="flex flex-wrap gap-1.5">{items}</Section> : null;

async function streamSseLines(url: string, token: string | undefined, signal: AbortSignal, errMsg: string, onLines: (batch: string[]) => void) {
  const res = await fetch(url, { headers: { Accept: "text/event-stream", ...(token ? { Authorization: `Bearer ${token}` } : {}) }, signal });
  if (!res.ok || !res.body) throw (await res.json().then(parseApiFailure).catch(() => null)) ?? streamFailure(`${errMsg} (HTTP ${res.status})`);
  const reader = res.body.getReader(), decoder = new TextDecoder();
  let buf = "";
  for (;;) {
    const { done, value } = await reader.read();
    if (done) break;
    const frames = (buf + decoder.decode(value, { stream: true })).split("\n\n");
    buf = frames.pop() ?? "";
    const batch = frames.flatMap((f) => {
      const data = f.split("\n").find((l) => l.startsWith("data:"))?.slice(5).trim();
      try { const p = data ? (JSON.parse(data) as { line?: string }) : null; return typeof p?.line === "string" ? [p.line] : []; } catch { return []; }
    });
    if (batch.length) onLines(batch);
  }
}

/** Slide-over Kubernetes resource inspector with summary, live YAML editor, and pod logs. */
export function ResourceInspectorSheet(p: Props) {
  const { clusterId, target, refreshTick, canManage, canReadLogs, canPodExec } = p;
  const { t } = useI18n(), session = useSession(), { toast } = useToast();
  const wsId = session.config.workspaceId ?? "";

  const [tab, setTab] = useState<"summary" | "yaml" | "logs">("summary"), [preferredContainer, setPreferredContainer] = useState<string | undefined>();
  const [detail, setDetail] = useState<KubeResourceDetail | null>(null), [editing, setEditing] = useState(false), [draft, setDraft] = useState("");
  const saveOp = useAsyncAction(), restartOp = useAsyncAction(), lastTickRef = useRef(refreshTick);

  const { loading, failure, setFailure, reload } = useAbortLoad(async (signal) => {
    if (!target) return;
    const res = await getKubeResource(session.config, wsId, clusterId, { kind: target.kind, namespace: target.namespace, name: target.name }, signal);
    if (!signal.aborted) { setDetail(res); setDraft(res.yaml); }
  }, [clusterId, session.config.baseUrl, session.config.token, wsId, target], Boolean(target));

  useEffect(() => {
    setDetail(null); setPreferredContainer(target?.initialContainer); setEditing(false); setDraft(""); saveOp.setFailure(null);
    if (target) setTab(target.initialTab === "logs" && !canReadLogs ? "summary" : (target.initialTab ?? "summary"));
    lastTickRef.current = refreshTick;
  }, [target, canReadLogs]);

  useEffect(() => {
    if (refreshTick === undefined || refreshTick === lastTickRef.current) return;
    lastTickRef.current = refreshTick;
    if (target && !editing) void reload();
  }, [refreshTick, target, editing, reload]);

  const handleSaveYaml = () => target && !saveOp.busy && void saveOp.run(async () => {
    const updated = await updateKubeResource(session.config, wsId, clusterId, { kind: target.kind, namespace: target.namespace, name: target.name, yaml: draft });
    setDetail(updated); setDraft(updated.yaml); setEditing(false); toast({ message: t("infra.k8s.yamlSaved") }); p.onChanged();
  });

  const handleRestart = () => target?.namespace && !restartOp.busy && (target.kind === "deployments" || target.kind === "statefulsets" || target.kind === "daemonsets") && void restartOp.run(async () => {
    await restartKubeWorkload(session.config, wsId, clusterId, { kind: target.kind as "deployments" | "statefulsets" | "daemonsets", namespace: target.namespace!, name: target.name });
    toast({ message: t("infra.k8s.restartDone") }); p.onChanged(); void reload();
  }, (err) => setFailure(toFailure(err)));

  const containers = useMemo(() => {
    if (!detail || detail.kind !== "pods") return [] as string[];
    const spec = asObj(detail.object.spec);
    return Array.from(new Set([...asArr(spec.containers), ...asArr(spec.initContainers)].map((c) => String(c.name ?? "")).filter(Boolean)));
  }, [detail]);

  const kind = target?.kind, isPod = kind === "pods", isScalable = kind === "deployments" || kind === "statefulsets";
  const containersReady = Boolean(isPod && detail?.kind === "pods" && detail.name === target?.name && (detail.namespace ?? "") === (target?.namespace ?? ""));
  const specObj = asObj(detail?.object.spec), nodeUnschedulable = Boolean(kind === "nodes" && specObj.unschedulable === true);
  const isDeletable = Boolean(target && kind !== "nodes" && kind !== "events" && !(kind === "namespaces" && PROTECTED_NS.has(target.name)));

  return (
    <Sheet open={Boolean(target)} onOpenChange={(next) => (!next ? p.onClose() : undefined)}>
      <SheetContent side="right" showClose={false} className="flex w-full max-w-none flex-col gap-0 p-0 desk:w-[min(860px,95vw)]">
        <div className="flex min-w-0 flex-wrap items-center gap-x-2 gap-y-2 border-b border-line px-4 pb-3 pt-[calc(0.75rem+var(--safe-top))] desk:flex-nowrap desk:py-3">
          <div className="order-1 flex min-w-0 flex-1 items-center gap-2">
            {target ? <MonoTag className="flex-none">{t(`infra.k8s.kind.${target.kind}`)}</MonoTag> : null}
            <SheetTitle className="min-w-0 flex-1 truncate font-mono text-body font-semibold text-ink">{target?.namespace ? `${target.namespace}/${target.name}` : target?.name}</SheetTitle>
          </div>
          <SheetClose className="order-2 grid size-8 flex-none place-items-center rounded-[9px] text-ink-3 transition-colors duration-150 hover:bg-surface-3 hover:text-ink focus-visible:outline-none focus-visible:shadow-ring desk:order-3">
            <X className="ic" aria-hidden="true" /><span className="sr-only">{t("common.close")}</span>
          </SheetClose>
          <div className="order-3 flex w-full flex-none flex-wrap items-center gap-1.5 desk:order-2 desk:w-auto desk:flex-nowrap">
            {isPod && canPodExec && target?.namespace ? <IconBtn icon={TerminalSquare} label={t("infra.k8s.action.exec")} onClick={() => p.onOpenTerminal(target.namespace!, target.name, containers[0])} /> : null}
            {isScalable && canManage && target?.namespace ? <IconBtn icon={SlidersHorizontal} label={t("infra.k8s.action.scale")} onClick={() => p.onOpenScale({ kind: kind as "deployments" | "statefulsets", namespace: target.namespace!, name: target.name, currentReplicas: Number(specObj.replicas ?? 1) })} /> : null}
            {(isScalable || kind === "daemonsets") && canManage ? <IconBtn icon={RotateCw} label={t("infra.k8s.action.restart")} disabled={restartOp.busy} spinning={restartOp.busy} onClick={handleRestart} /> : null}
            {kind === "nodes" && canManage && target ? <Button size="sm" variant="outline" onClick={() => p.onToggleCordon(target.name, !nodeUnschedulable)}>{t(nodeUnschedulable ? "infra.k8s.action.uncordon" : "infra.k8s.action.cordon")}</Button> : null}
            {isDeletable && canManage && target ? <ActionIcon size="icon-sm" label={t("infra.k8s.action.delete")} icon={Trash2} className="text-ink-3 hover:text-err" iconClass="h-4 w-4" onClick={() => p.onRequestDelete({ kind: target.kind, namespace: target.namespace, name: target.name })} /> : null}
            <ActionIcon size="icon-sm" label={t("common.refresh")} icon={RefreshCw} iconClass={loading ? "animate-spin" : undefined} onClick={() => void reload()} />
          </div>
        </div>

        <div className="border-b border-line-soft px-4 pt-1">
          <Tabs value={tab} onValueChange={(next) => setTab(next as typeof tab)}>
            <TabsList className="border-b-0">
              <TabsTrigger value="summary">{t("infra.k8s.inspector.summary")}</TabsTrigger>
              <TabsTrigger value="yaml">{t("infra.k8s.inspector.yaml")}</TabsTrigger>
              {isPod && canReadLogs ? <TabsTrigger value="logs"><ScrollText className="h-3.5 w-3.5" aria-hidden="true" />{t("infra.k8s.inspector.logs")}</TabsTrigger> : null}
            </TabsList>
          </Tabs>
        </div>

        <div className="flex min-h-0 flex-1 flex-col overflow-auto">
          {tab === "logs" && isPod && target?.namespace ? (
            <PodLogsPane clusterId={clusterId} namespace={target.namespace} pod={target.name} containers={containers} containersReady={containersReady} initialContainer={preferredContainer} />
          ) : loading && !detail ? <SpinnerBox size={24} className="flex-1 py-12" /> : failure && !detail ? (
            <div className="p-4"><InfraError failure={failure} onRetry={() => void reload()} /></div>
          ) : tab === "yaml" && detail ? (
            <div className="flex min-h-0 flex-1 flex-col gap-3 p-4">
              {detail.secret_redacted ? <div className="flex items-center gap-2 rounded-lg border border-warn-line bg-warn-bg px-3 py-2 text-tiny text-ink-2"><Lock className="h-3.5 w-3.5 flex-none text-warn" aria-hidden="true" /><span>{t("infra.k8s.inspector.redacted")}</span></div> : null}
              {saveOp.failure ? <InfraError failure={saveOp.failure} /> : null}
              {editing ? <>
                <div className="flex items-center justify-end gap-2">
                  <Button size="sm" onClick={() => { setEditing(false); setDraft(detail.yaml); saveOp.setFailure(null); }} disabled={saveOp.busy}>{t("common.cancel")}</Button>
                  <IconBtn variant="primary" icon={Save} label={t("infra.k8s.action.saveYaml")} disabled={saveOp.busy} spinning={saveOp.busy} onClick={handleSaveYaml} />
                </div>
                <textarea value={draft} onChange={(e) => setDraft(e.target.value)} spellCheck={false} className={cn("min-h-[480px] flex-1 resize-none", CODE_EDITOR_CLS)} />
              </> : (
                <CodeBlock className="my-0 min-h-0 flex-1">
                  <CodeBlockHeader>
                    <CodeBlockTitle>{`${target?.name}.yaml`}</CodeBlockTitle>
                    <CodeBlockActions>
                      {canManage && kind !== "events" && !detail.secret_redacted ? (
                        <Button size="sm" variant="ghost" className="h-6 px-2 text-micro text-code-muted hover:bg-code-head hover:text-code-fg" onClick={() => { setEditing(true); setDraft(detail.yaml); saveOp.setFailure(null); }}>
                          <Pencil className="ic h-3 w-3" aria-hidden="true" />{t("infra.k8s.action.editYaml")}
                        </Button>
                      ) : null}
                      <CodeBlockCopyButton value={detail.yaml} />
                    </CodeBlockActions>
                  </CodeBlockHeader>
                  <CodeBlockContent className="flex-1">{detail.yaml}</CodeBlockContent>
                </CodeBlock>
              )}
            </div>
          ) : detail ? (
            <ResourceSummaryPane detail={detail} canReadLogs={canReadLogs} canPodExec={canPodExec} onOpenTerminal={p.onOpenTerminal}
              onOpenLogs={(c) => { setPreferredContainer(c); setTab("logs"); }} />
          ) : null}
        </div>
      </SheetContent>
    </Sheet>
  );
}

function ResourceSummaryPane({ detail, canReadLogs, canPodExec, onOpenTerminal, onOpenLogs }: {
  detail: KubeResourceDetail; canReadLogs: boolean; canPodExec: boolean;
  onOpenTerminal: (ns: string, pod: string, c?: string) => void; onOpenLogs: (c?: string) => void;
}) {
  const { t } = useI18n(), format = useFormat(), toastCtx = useOptionalToast();
  const obj = detail.object, meta = asObj(obj.metadata), spec = asObj(obj.spec), status = asObj(obj.status);
  const labels = (meta.labels as Record<string, string> | undefined) ?? {}, nodeInfo = (status.nodeInfo as Record<string, string> | undefined) ?? {};
  const createdAt = typeof meta.creationTimestamp === "string" ? meta.creationTimestamp : undefined;
  const conditions = asArr(status.conditions), taints = asArr(spec.taints), rules = asArr(spec.rules);
  const isSecret = detail.kind === "secrets", redacted = Boolean(detail.secret_redacted);
  const [revealed, setRevealed] = useState<Record<string, boolean>>({}), [copiedKey, setCopiedKey] = useState<string | null>(null);

  const kindFacts: Record<string, [string, string, boolean?][]> = {
    pods: [["infra.k8s.col.status", String(status.phase ?? "—")], ["infra.k8s.col.node", String(spec.nodeName ?? "—"), true], ["infra.k8s.col.ip", String(status.podIP ?? "—"), true]],
    services: [["infra.k8s.col.type", String(spec.type ?? "ClusterIP")], ["infra.k8s.col.ip", String(spec.clusterIP ?? "—"), true]],
    secrets: [["infra.k8s.col.type", String(obj.type ?? "Opaque"), true]],
    pvcs: [["infra.k8s.col.status", String(status.phase ?? "Pending")], ["infra.k8s.col.storageClass", String(spec.storageClassName ?? "—"), true]],
  };
  const facts: [string, string, boolean?][] = [
    ["infra.k8s.col.name", detail.name, true],
    ...(detail.namespace ? [["infra.k8s.namespace", detail.namespace, true] as [string, string, boolean]] : []),
    ...(createdAt ? [["infra.k8s.col.age", format.relative(createdAt)] as [string, string]] : []),
    ...(kindFacts[detail.kind] ?? []),
  ];
  const containerGroups = detail.kind === "pods" ? [
    { title: t("infra.k8s.inspector.initContainers"), list: asArr(spec.initContainers), statuses: asArr(status.initContainerStatuses), exec: false },
    { title: t("infra.k8s.inspector.containers"), list: asArr(spec.containers), statuses: asArr(status.containerStatuses), exec: true },
  ].filter((g, i) => i === 1 || g.list.length > 0) : [];
  const dataEntries = detail.kind === "configmaps" || isSecret ? Object.entries((obj.data as Record<string, string> | undefined) ?? {}) : null;

  return (
    <div className="flex flex-col gap-5 p-4">
      <div className="grid grid-cols-2 gap-3 rounded-xl border border-line bg-surface-2 p-3.5 sm:grid-cols-3">
        {facts.map(([k, val, mono]) => <Fact key={k} label={t(k)} value={val} mono={mono} valueClass="font-medium text-ink" />)}
      </div>

      {containerGroups.map((g) => {
        const map = new Map(g.statuses.map((s) => [String(s.name ?? ""), s]));
        return (
          <Section key={g.title} title={g.title} bodyClass={LIST_BOX}>
            {g.list.map((c) => {
              const cname = String(c.name ?? ""), image = String(c.image ?? ""), cs = map.get(cname);
              const st = (cs?.state as Record<string, Obj> | undefined) ?? {}, restarts = Number(cs?.restartCount ?? 0);
              const stateText = st.running ? "Running" : st.waiting ? String(st.waiting.reason ?? "Waiting") : st.terminated ? String(st.terminated.reason ?? "Terminated") : "Pending";
              const ok = Boolean(cs?.ready) || (Boolean(st.terminated) && Number(st.terminated?.exitCode ?? 1) === 0);
              return (
                <div key={cname} className="flex flex-wrap items-center gap-2.5 px-3.5 py-2.5">
                  <StatusDot tone={ok ? "ok" : st.waiting || st.terminated ? "err" : "warn"} />
                  <div className="min-w-0 flex-1">
                    <div className="flex items-center gap-2"><span className="font-mono text-mini font-semibold text-ink">{cname}</span><MonoTag>{stateText}</MonoTag>{restarts > 0 ? <StatusPill tone="warn">{`↻ ${restarts}`}</StatusPill> : null}</div>
                    <div className="truncate font-mono text-micro text-ink-4" title={image}>{image}</div>
                  </div>
                  <div className="flex flex-none items-center gap-1">
                    {canReadLogs ? <IconBtn variant="ghost" icon={ScrollText} label={t("infra.k8s.action.logs")} onClick={() => onOpenLogs(cname)} /> : null}
                    {g.exec && canPodExec ? <IconBtn variant="ghost" icon={TerminalSquare} label={t("infra.k8s.action.exec")} onClick={() => onOpenTerminal(detail.namespace ?? "default", detail.name, cname)} /> : null}
                  </div>
                </div>
              );
            })}
          </Section>
        );
      })}

      {detail.kind === "nodes" ? <>
        <Section title={t("infra.k8s.inspector.system")} bodyClass="grid grid-cols-2 gap-3 rounded-xl border border-line bg-surface p-3.5">
          {([["Kubelet", nodeInfo.kubeletVersion, true], ["OS", nodeInfo.osImage, false], ["Kernel", nodeInfo.kernelVersion, true], ["Runtime", nodeInfo.containerRuntimeVersion, true]] as const)
            .map(([l, v, m]) => <Fact key={l} label={l} value={v || "—"} mono={m} valueClass="font-medium text-ink" />)}
        </Section>
        <TagSection title={t("infra.k8s.inspector.taints")} items={taints.map((tt, i) => <MonoTag key={i}>{String(tt.key ?? "")}{tt.value ? `=${String(tt.value)}` : ""}:{String(tt.effect ?? "")}</MonoTag>)} />
      </> : null}

      {detail.kind === "ingresses" && rules.length ? (
        <Section title={t("infra.k8s.inspector.rules")} bodyClass={LIST_BOX}>
          {rules.flatMap((rule, rIdx) => asArr(asObj(rule.http).paths).map((p, pIdx) => {
            const svc = asObj(asObj(p.backend).service), port = asObj(svc.port);
            return <div key={`${rIdx}-${pIdx}`} className="flex items-center gap-2 px-3.5 py-2.5 font-mono text-mini"><span className="truncate text-ink">{String(rule.host ?? "*")}{String(p.path ?? "/")}</span><span className="text-ink-4">→</span><MonoTag>{String(svc.name ?? "—")}:{String(port.number ?? port.name ?? "")}</MonoTag></div>;
          }))}
        </Section>
      ) : null}

      {dataEntries ? (
        <Section title={`${t("infra.k8s.inspector.data")} (${dataEntries.length})`} right={redacted ? <span className="inline-flex items-center gap-1 text-micro text-warn"><Lock className="h-3 w-3" aria-hidden="true" />{t("infra.k8s.inspector.redacted")}</span> : null} bodyClass={dataEntries.length ? LIST_BOX : undefined}>
          {dataEntries.map(([key, rawVal]) => {
            const shown = !isSecret || Boolean(revealed[key]), decoded = isSecret && !redacted ? decodeBase64Utf8(rawVal) : rawVal;
            return (
              <div key={key} className="flex flex-col gap-1 px-3.5 py-2.5">
                <div className="flex items-center justify-between gap-2">
                  <span className="font-mono text-mini font-medium text-ink">{key}</span>
                  <div className="flex items-center gap-1">
                    {isSecret && !redacted ? <ActionIcon label={t(shown ? "infra.k8s.inspector.hide" : "infra.k8s.inspector.reveal")} icon={shown ? EyeOff : Eye} onClick={() => setRevealed((cur) => ({ ...cur, [key]: !cur[key] }))} /> : null}
                    {!redacted ? <ActionIcon label={t("common.copy")} icon={copiedKey === key ? Check : Copy} iconClass={copiedKey === key ? "text-ok" : undefined} onClick={() => void copyTextToClipboard(decoded).then((ok) => { if (ok) { setCopiedKey(key); window.setTimeout(() => setCopiedKey(null), 1500); } else { toastCtx?.toast({ message: t("common.copyFailed"), tone: "error" }); } })} /> : null}
                  </div>
                </div>
                <pre className="m-0 max-h-40 overflow-auto whitespace-pre-wrap break-all rounded-lg bg-surface-2 px-2.5 py-1.5 font-mono text-micro text-ink-2">{redacted ? "••••••••" : shown ? decoded : "••••••••••••"}</pre>
              </div>
            );
          })}
        </Section>
      ) : null}

      <TagSection title={t("infra.k8s.inspector.conditions")} items={conditions.map((c, idx) => {
        const type = String(c.type ?? ""), st = String(c.status ?? "");
        return <MonoTag key={`${type}-${idx}`} className="h-[24px] gap-1.5" title={String(c.message ?? "")}><StatusDot tone={(HEALTHY_TRUE.has(type) ? st === "True" : st === "False") ? "ok" : "warn"} /><span>{type}</span><span className="text-ink-4">{st}</span></MonoTag>;
      })} />
      <TagSection title={t("infra.k8s.col.labels")} items={Object.entries(labels).map(([k, v]) => <MonoTag key={k} className="max-w-full"><span className="text-ink-3">{k}=</span><span className="truncate text-ink">{v}</span></MonoTag>)} />

      {detail.kind !== "events" ? (
        <Section title={`${t("infra.k8s.inspector.events")} (${detail.events.length})`} bodyClass={detail.events.length ? LIST_BOX : undefined}>
          {detail.events.length === 0 ? <div className="rounded-xl border border-dashed border-line px-3.5 py-4 text-center text-tiny text-ink-4">{t("infra.k8s.inspector.noEvents")}</div>
            : detail.events.map((ev, idx) => (
              <div key={`${ev.name}-${idx}`} className="flex items-start gap-2.5 px-3 py-2.5 text-mini">
                <StatusPill tone={ev.type === "Warning" ? "warn" : "neutral"} className="mt-0.5 flex-none">{ev.reason || ev.type}</StatusPill>
                <div className="min-w-0 flex-1">
                  <div className="text-ink-2">{ev.message}</div>
                  <div className="mt-0.5 font-mono text-micro text-ink-4">{ev.count > 1 ? `×${ev.count} · ` : ""}{ev.last_timestamp ? format.relative(ev.last_timestamp) : ""}</div>
                </div>
              </div>
            ))}
        </Section>
      ) : null}
    </div>
  );
}

function PodLogsPane({ clusterId, namespace, pod, containers, containersReady, initialContainer }: {
  clusterId: string; namespace: string; pod: string; containers: string[]; containersReady: boolean; initialContainer?: string;
}) {
  const { t } = useI18n(), session = useSession();
  const [container, setContainer] = useState(initialContainer || containers[0] || ""), [filter, setFilter] = useState("");
  const [opts, setOpts] = useState({ tail: "200", previous: false, timestamps: true, following: false });
  const [lines, setLines] = useState<string[]>([]), prevInitialRef = useRef(initialContainer), scrollerRef = useRef<HTMLDivElement | null>(null);
  const stickToBottomRef = useRef(true);

  useEffect(() => {
    if (initialContainer && initialContainer !== prevInitialRef.current) { prevInitialRef.current = initialContainer; setContainer(initialContainer); return; }
    const first = containers[0];
    if (first) setContainer((cur) => (cur && containers.includes(cur) ? cur : initialContainer && containers.includes(initialContainer) ? initialContainer : first));
  }, [containers, initialContainer]);

  // Wait for pod metadata so multi-container pods always specify a valid container name.
  const canQueryLogs = containersReady && (containers.length === 0 || containers.includes(container));
  const baseQuery = useMemo(() => ({ namespace, pod, container: container || undefined, tail: Number(opts.tail) || 200, timestamps: opts.timestamps }), [namespace, pod, container, opts.tail, opts.timestamps]);
  const { loading, failure, setFailure, reload } = useAbortLoad(async (signal) => {
    const res = await getKubePodLogs(session.config, session.config.workspaceId ?? "", clusterId, { ...baseQuery, previous: opts.previous }, signal);
    if (!signal.aborted) setLines(res.lines ?? []);
  }, [clusterId, baseQuery, opts.previous, session.config.baseUrl, session.config.token, session.config.workspaceId], !opts.following && canQueryLogs);

  useEffect(() => {
    if (!opts.following || !canQueryLogs || !session.config.workspaceId) return;
    const ctrl = new AbortController();
    setLines([]); setFailure(null);
    void streamSseLines(kubePodLogsStreamUrl(session.config, session.config.workspaceId, clusterId, baseQuery), session.config.token, ctrl.signal, t("infra.k8s.logs.streamError"), (b) => setLines((cur) => [...cur, ...b].slice(-3000)))
      .catch((err) => { if (!ctrl.signal.aborted) { setFailure(toFailure(err) ?? streamFailure(err instanceof Error ? err.message : t("infra.k8s.logs.streamError"))); setOpts((o) => ({ ...o, following: false })); } });
    return () => ctrl.abort();
  }, [canQueryLogs, opts.following, baseQuery, clusterId, session.config.baseUrl, session.config.token, session.config.workspaceId, setFailure, t]);

  useEffect(() => {
    stickToBottomRef.current = true;
  }, [namespace, pod, container, opts.previous, opts.following]);

  useEffect(() => {
    const el = scrollerRef.current;
    if (!el || !stickToBottomRef.current) return;
    el.scrollTop = el.scrollHeight;
  }, [lines]);

  const handleLogScroll = () => {
    const el = scrollerRef.current;
    if (!el) return;
    stickToBottomRef.current = el.scrollHeight - el.scrollTop - el.clientHeight <= 40;
  };

  const keyword = filter.trim().toLowerCase();
  const visibleLines = useMemo(() => (keyword ? lines.filter((l) => l.toLowerCase().includes(keyword)) : lines), [lines, keyword]);
  const downloadLogs = () => {
    const href = URL.createObjectURL(new Blob([visibleLines.join("\n")], { type: "text/plain;charset=utf-8" }));
    Object.assign(document.createElement("a"), { href, download: `${pod}${container ? `-${container}` : ""}.log` }).click();
    URL.revokeObjectURL(href);
  };

  return (
    <div className="flex min-h-0 flex-1 flex-col">
      <div className="flex flex-wrap items-center gap-2 border-b border-line-soft bg-surface-2/60 px-4 py-2.5">
        {containers.length > 1 ? <SimpleSelect value={container} onValueChange={setContainer} options={containers} className="h-8 w-[148px] text-mini" placeholder={t("infra.k8s.logs.container")} mono /> : null}
        <SimpleSelect value={opts.tail} onValueChange={(tail) => setOpts((o) => ({ ...o, tail }))} options={TAILS} className="h-8 w-[88px] font-mono text-mini" />
        <SearchInput value={filter} onChange={setFilter} placeholder={t("infra.k8s.logs.search")} className="min-w-[140px] flex-1" />
        {([["timestamps", false], ["previous", opts.following]] as const).map(([key, dis]) => (
          <Button key={key} size="sm" variant={opts[key] ? "secondary" : "ghost"} className="h-8 px-2.5 text-micro" disabled={dis} onClick={() => setOpts((o) => ({ ...o, [key]: !o[key] }))}>{t(`infra.k8s.logs.${key}`)}</Button>
        ))}
        <Button size="sm" variant={opts.following ? "primary" : "outline"} className="h-8" onClick={() => setOpts((o) => ({ ...o, previous: false, following: !o.following }))}>
          <Radio className={cn("ic h-3.5 w-3.5", opts.following && "animate-pulse")} aria-hidden="true" />{t(opts.following ? "infra.k8s.logs.following" : "infra.k8s.logs.follow")}
        </Button>
        <ActionIcon size="icon-sm" label={t("infra.k8s.logs.download")} icon={Download} onClick={downloadLogs} />
      </div>
      {failure ? <div className="p-4"><InfraError failure={failure} onRetry={() => void reload()} /></div> : null}
      <div ref={scrollerRef} onScroll={handleLogScroll} className="min-h-0 flex-1 overflow-auto bg-code-bg px-3.5 py-3 font-mono text-[12px] leading-[1.65] text-code-fg">
        {(loading || !canQueryLogs) && lines.length === 0 ? <SpinnerBox size={20} className="h-full" /> : visibleLines.length === 0 ? (
          <div className="grid h-full place-items-center text-small text-code-muted">{t("infra.k8s.logs.empty")}</div>
        ) : visibleLines.map((line, i) => <div key={i} className="whitespace-pre-wrap break-all hover:bg-code-head/70">{line}</div>)}
      </div>
    </div>
  );
}
