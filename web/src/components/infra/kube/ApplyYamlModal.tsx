import { useEffect, useState } from "react";
import { CheckCircle2, FileCode2, XCircle } from "lucide-react";

import { MosaicSpinner } from "@/components/gent/MosaicSpinner";
import { Button } from "@/components/ui/button";
import { Modal } from "@/components/ui/modal";
import { useToast } from "@/components/ui/toast";
import { cn } from "@/lib/cn";
import { useI18n } from "@/lib/i18n";
import { applyKubeYAML, type KubeApplyItemResult } from "@/lib/kube";
import { useSession } from "@/lib/session";
import { InfraError } from "../shared";
import { CODE_EDITOR_CLS, LIST_BOX, ModalLead, MonoTag, SimpleSelect, StatusPill, useAsyncAction } from "./kubeShared";

const YAML_TEMPLATES = [
  ["deployment", "Deployment", "apiVersion: apps/v1\nkind: Deployment\nmetadata:\n  name: nginx-demo\nspec:\n  replicas: 2\n  selector:\n    matchLabels:\n      app: nginx-demo\n  template:\n    metadata:\n      labels:\n        app: nginx-demo\n    spec:\n      containers:\n        - name: nginx\n          image: nginx:1.27-alpine\n          ports:\n            - containerPort: 80\n"],
  ["service", "Service", "apiVersion: v1\nkind: Service\nmetadata:\n  name: nginx-demo\nspec:\n  selector:\n    app: nginx-demo\n  ports:\n    - port: 80\n      targetPort: 80\n"],
  ["configmap", "ConfigMap", 'apiVersion: v1\nkind: ConfigMap\nmetadata:\n  name: app-config\ndata:\n  LOG_LEVEL: info\n  FEATURE_FLAG: "true"\n'],
  ["cronjob", "CronJob", 'apiVersion: batch/v1\nkind: CronJob\nmetadata:\n  name: nightly-cleanup\nspec:\n  schedule: "0 2 * * *"\n  jobTemplate:\n    spec:\n      template:\n        spec:\n          restartPolicy: OnFailure\n          containers:\n            - name: cleanup\n              image: busybox:1.36\n              command: ["sh", "-c", "echo cleanup complete"]\n'],
] as const;

const resolveNs = (ns: string) => (ns === "_all" ? "default" : ns || "default");

/** Multi-document Kubernetes YAML apply modal with quick starter templates. */
export function ApplyYamlModal({ clusterId, clusterName, namespaces, defaultNamespace, open, onClose, onApplied }: {
  clusterId: string; clusterName: string; namespaces: string[]; defaultNamespace: string; open: boolean; onClose: () => void; onApplied: () => void;
}) {
  const { t } = useI18n(), session = useSession(), { toast } = useToast();
  const [yaml, setYaml] = useState(""), [namespace, setNamespace] = useState(() => resolveNs(defaultNamespace));
  const [mode, setMode] = useState<"apply" | "dry_run">("apply"), [results, setResults] = useState<KubeApplyItemResult[] | null>(null);
  const action = useAsyncAction();

  useEffect(() => { if (open) { setNamespace(resolveNs(defaultNamespace)); action.setFailure(null); setResults(null); } }, [open, defaultNamespace]);

  const submit = (dryRun: boolean) => {
    if (action.busy || !yaml.trim()) return;
    setMode(dryRun ? "dry_run" : "apply"); setResults(null);
    void action.run(async () => {
      const { results: list = [] } = await applyKubeYAML(session.config, session.config.workspaceId ?? "", clusterId, { yaml, default_namespace: namespace, dry_run: dryRun || undefined });
      setResults(list);
      const ok = list.filter((i) => i.action !== "error").length;
      if (ok > 0) { toast({ message: t(dryRun ? "infra.k8s.applyDryRunDone" : "infra.k8s.applyDone", { ok, total: list.length }) }); if (!dryRun) onApplied(); }
      if (!dryRun && ok === list.length && list.length > 0) { onClose(); setYaml(""); }
    });
  };

  const disabled = action.busy || !yaml.trim();
  return (
    <Modal open={open} onClose={onClose} parent={clusterName} title={t("infra.k8s.applyTitle")} size="wide"
      lead={<ModalLead icon={<FileCode2 className="ic" aria-hidden="true" />} />}
      footer={<>
        <Button onClick={onClose} disabled={action.busy}>{t("common.cancel")}</Button>
        {([["dry_run", "outline", true, "infra.k8s.applyDryRun"], ["apply", "primary", false, "infra.k8s.applySubmit"]] as const).map(([m, v, dry, k]) => (
          <Button key={m} variant={v} onClick={() => submit(dry)} disabled={disabled}>{action.busy && mode === m ? <MosaicSpinner size={14} /> : null}{t(k)}</Button>
        ))}
      </>}>
      <div className="flex flex-wrap items-center justify-between gap-3">
        <div className="flex flex-wrap items-center gap-1.5">
          <span className="text-micro font-medium text-ink-3">{t("infra.k8s.template")}</span>
          {YAML_TEMPLATES.map(([id, label, body]) => (
            <Button key={id} type="button" size="sm" variant="outline" className="h-7 px-2.5 text-micro"
              onClick={() => { setYaml((cur) => (cur.trim() ? `${cur.trimEnd()}\n---\n${body}` : body)); setResults(null); }}>{label}</Button>
          ))}
        </div>
        <div className="flex items-center gap-2">
          <span className="text-micro text-ink-3">{t("infra.k8s.applyDefaultNs")}</span>
          <SimpleSelect value={namespace} onValueChange={setNamespace} options={namespaces.length ? namespaces : ["default"]} className="h-8 w-[148px] text-mini" ariaLabel={t("infra.k8s.applyDefaultNs")} mono />
        </div>
      </div>
      <textarea value={yaml} onChange={(e) => setYaml(e.target.value)} placeholder={t("infra.k8s.applyPlaceholder")} spellCheck={false} rows={16}
        className={cn("w-full resize-y placeholder:text-code-muted/60", CODE_EDITOR_CLS)} />
      {action.failure ? <InfraError failure={action.failure} /> : null}
      {results?.length ? (
        <div className={cn("flex flex-col bg-surface-2", LIST_BOX)}>
          {results.map((item, idx) => (
            <div key={`${item.kind}-${item.name}-${idx}`} className="flex items-center gap-2 px-3 py-2 text-mini">
              {item.action === "error" ? <XCircle className="h-4 w-4 flex-none text-err" aria-hidden="true" /> : <CheckCircle2 className="h-4 w-4 flex-none text-ok" aria-hidden="true" />}
              <MonoTag>{item.kind || "?"}</MonoTag>
              <span className="truncate font-mono font-medium text-ink">{item.namespace ? `${item.namespace}/${item.name}` : item.name || "—"}</span>
              <div className="ml-auto flex items-center gap-1.5">
                {item.dry_run ? <MonoTag>{t("infra.k8s.applyDryRunTag")}</MonoTag> : null}
                <StatusPill tone={item.action === "error" ? "err" : "ok"}>{t(`infra.k8s.applyAction.${item.action}`)}</StatusPill>
              </div>
              {item.error ? <span className="max-w-[280px] truncate text-tiny text-err">{item.error}</span> : null}
            </div>
          ))}
        </div>
      ) : null}
    </Modal>
  );
}
