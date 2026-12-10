import { useEffect, useState } from "react";
import { CheckCircle2, FileCode2, XCircle } from "lucide-react";

import { MosaicSpinner } from "@/components/gent/MosaicSpinner";
import { Button } from "@/components/ui/button";
import { Modal } from "@/components/ui/modal";
import { Pill, Tag } from "@/components/ui/pill";
import { Select, SelectContent, SelectGroup, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select";
import { useToast } from "@/components/ui/toast";
import { ApiFailure } from "@/lib/errors";
import { useI18n } from "@/lib/i18n";
import { applyKubeYAML, type KubeApplyItemResult } from "@/lib/kube";
import { useSession } from "@/lib/session";
import { InfraError } from "../shared";

const YAML_TEMPLATES: { id: string; label: string; yaml: string }[] = [
  {
    id: "deployment",
    label: "Deployment",
    yaml: `apiVersion: apps/v1
kind: Deployment
metadata:
  name: nginx-demo
spec:
  replicas: 2
  selector:
    matchLabels:
      app: nginx-demo
  template:
    metadata:
      labels:
        app: nginx-demo
    spec:
      containers:
        - name: nginx
          image: nginx:1.27-alpine
          ports:
            - containerPort: 80
`,
  },
  {
    id: "service",
    label: "Service",
    yaml: `apiVersion: v1
kind: Service
metadata:
  name: nginx-demo
spec:
  selector:
    app: nginx-demo
  ports:
    - port: 80
      targetPort: 80
`,
  },
  {
    id: "configmap",
    label: "ConfigMap",
    yaml: `apiVersion: v1
kind: ConfigMap
metadata:
  name: app-config
data:
  LOG_LEVEL: info
  FEATURE_FLAG: "true"
`,
  },
  {
    id: "cronjob",
    label: "CronJob",
    yaml: `apiVersion: batch/v1
kind: CronJob
metadata:
  name: nightly-cleanup
spec:
  schedule: "0 2 * * *"
  jobTemplate:
    spec:
      template:
        spec:
          restartPolicy: OnFailure
          containers:
            - name: cleanup
              image: busybox:1.36
              command: ["sh", "-c", "echo cleanup complete"]
`,
  },
];

/** Multi-document Kubernetes YAML apply modal with quick starter templates. */
export function ApplyYamlModal({
  clusterId,
  clusterName,
  namespaces,
  defaultNamespace,
  open,
  onClose,
  onApplied,
}: {
  clusterId: string;
  clusterName: string;
  namespaces: string[];
  defaultNamespace: string;
  open: boolean;
  onClose: () => void;
  onApplied: () => void;
}) {
  const { t } = useI18n();
  const session = useSession();
  const { toast } = useToast();
  const [yaml, setYaml] = useState("");
  const [namespace, setNamespace] = useState(defaultNamespace === "_all" ? "default" : defaultNamespace || "default");
  const [busyMode, setBusyMode] = useState<"apply" | "dry_run" | null>(null);
  const [failure, setFailure] = useState<ApiFailure | null>(null);
  const [results, setResults] = useState<KubeApplyItemResult[] | null>(null);

  useEffect(() => {
    if (!open) return;
    setNamespace(defaultNamespace === "_all" ? "default" : defaultNamespace || "default");
    setFailure(null);
    setResults(null);
  }, [open, defaultNamespace]);

  const nsOptions = namespaces.length > 0 ? namespaces : ["default"];

  const submit = async (dryRun: boolean) => {
    if (busyMode !== null || !yaml.trim()) return;
    setBusyMode(dryRun ? "dry_run" : "apply");
    setFailure(null);
    setResults(null);
    try {
      const response = await applyKubeYAML(session.config, session.config.workspaceId ?? "", clusterId, {
        yaml,
        default_namespace: namespace,
        dry_run: dryRun || undefined,
      });
      const list = response.results ?? [];
      setResults(list);
      const okCount = list.filter((item) => item.action !== "error").length;
      if (dryRun) {
        if (okCount > 0) {
          toast({ message: t("infra.k8s.applyDryRunDone", { ok: okCount, total: list.length }) });
        }
        return;
      }
      if (okCount > 0) {
        toast({ message: t("infra.k8s.applyDone", { ok: okCount, total: list.length }) });
        onApplied();
      }
      if (okCount === list.length && list.length > 0) {
        onClose();
        setYaml("");
      }
    } catch (error) {
      setFailure(error instanceof ApiFailure ? error : null);
    } finally {
      setBusyMode(null);
    }
  };

  return (
    <Modal
      open={open}
      onClose={onClose}
      parent={clusterName}
      title={t("infra.k8s.applyTitle")}
      size="wide"
      lead={
        <span className="grid h-9 w-9 place-items-center rounded-[10px] bg-sage-100 text-brand-500">
          <FileCode2 className="ic" aria-hidden="true" />
        </span>
      }
      footer={
        <>
          <Button onClick={onClose} disabled={busyMode !== null}>
            {t("common.cancel")}
          </Button>
          <Button variant="outline" onClick={() => void submit(true)} disabled={busyMode !== null || !yaml.trim()}>
            {busyMode === "dry_run" ? <MosaicSpinner size={14} /> : null}
            {t("infra.k8s.applyDryRun")}
          </Button>
          <Button variant="primary" onClick={() => void submit(false)} disabled={busyMode !== null || !yaml.trim()}>
            {busyMode === "apply" ? <MosaicSpinner size={14} /> : null}
            {t("infra.k8s.applySubmit")}
          </Button>
        </>
      }
    >
      <div className="flex flex-wrap items-center justify-between gap-3">
        <div className="flex flex-wrap items-center gap-1.5">
          <span className="text-micro font-medium text-ink-3">{t("infra.k8s.template")}</span>
          {YAML_TEMPLATES.map((tpl) => (
            <Button
              key={tpl.id}
              type="button"
              size="sm"
              variant="outline"
              className="h-7 px-2.5 text-micro"
              onClick={() => {
                setYaml((cur) => (cur.trim() ? `${cur.trimEnd()}\n---\n${tpl.yaml}` : tpl.yaml));
                setResults(null);
              }}
            >
              {tpl.label}
            </Button>
          ))}
        </div>

        <div className="flex items-center gap-2">
          <span className="text-micro text-ink-3">{t("infra.k8s.applyDefaultNs")}</span>
          <Select value={namespace} onValueChange={setNamespace}>
            <SelectTrigger aria-label={t("infra.k8s.applyDefaultNs")} className="h-8 w-[148px] text-mini">
              <SelectValue />
            </SelectTrigger>
            <SelectContent>
              <SelectGroup>
                {nsOptions.map((ns) => (
                  <SelectItem key={ns} value={ns}>
                    <span className="font-mono">{ns}</span>
                  </SelectItem>
                ))}
              </SelectGroup>
            </SelectContent>
          </Select>
        </div>
      </div>

      <textarea
        value={yaml}
        onChange={(event) => setYaml(event.target.value)}
        placeholder={t("infra.k8s.applyPlaceholder")}
        spellCheck={false}
        rows={16}
        className="w-full resize-y rounded-xl border border-code-line bg-code-bg p-3.5 font-mono text-[16px] leading-[1.6] text-code-fg placeholder:text-code-muted/60 focus-visible:outline-none focus-visible:shadow-ring desk:text-[12.5px]"
      />

      {failure ? <InfraError failure={failure} /> : null}

      {results && results.length > 0 ? (
        <div className="flex flex-col divide-y divide-line-soft rounded-xl border border-line bg-surface-2">
          {results.map((item, index) => (
            <div key={`${item.kind}-${item.name}-${index}`} className="flex items-center gap-2 px-3 py-2 text-mini">
              {item.action === "error" ? (
                <XCircle className="h-4 w-4 flex-none text-err" aria-hidden="true" />
              ) : (
                <CheckCircle2 className="h-4 w-4 flex-none text-ok" aria-hidden="true" />
              )}
              <Tag className="font-mono text-micro">{item.kind || "?"}</Tag>
              <span className="truncate font-mono font-medium text-ink">
                {item.namespace ? `${item.namespace}/${item.name}` : item.name || "—"}
              </span>
              <div className="ml-auto flex items-center gap-1.5">
                {item.dry_run ? (
                  <Tag className="font-mono text-micro">{t("infra.k8s.applyDryRunTag")}</Tag>
                ) : null}
                <Pill tone={item.action === "error" ? "err" : "ok"} size="sm">
                  {t(`infra.k8s.applyAction.${item.action}`)}
                </Pill>
              </div>
              {item.error ? <span className="max-w-[280px] truncate text-tiny text-err">{item.error}</span> : null}
            </div>
          ))}
        </div>
      ) : null}
    </Modal>
  );
}
