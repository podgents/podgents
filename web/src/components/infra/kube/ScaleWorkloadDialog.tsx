import { useEffect, useState } from "react";
import { Minus, Plus, SlidersHorizontal } from "lucide-react";

import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { useToast } from "@/components/ui/toast";
import { cn } from "@/lib/cn";
import { useI18n } from "@/lib/i18n";
import { scaleKubeWorkload } from "@/lib/kube";
import { useSession } from "@/lib/session";
import { FieldFormModal, ModalLead, useAsyncAction } from "../primitives";

export interface ScaleTarget { kind: "deployments" | "statefulsets"; namespace: string; name: string; currentReplicas: number; }
const PRESETS = [0, 1, 2, 3, 5];
const clamp = (v: number) => Math.max(0, Math.min(1000, Number.isNaN(v) ? 0 : v));

/** Compact replica stepper modal for Deployments and StatefulSets. */
export function ScaleWorkloadDialog({ clusterId, target, onClose, onScaled }: {
  clusterId: string; target: ScaleTarget | null; onClose: () => void; onScaled: () => void;
}) {
  const { t } = useI18n(), session = useSession(), { toast } = useToast();
  const [replicas, setReplicas] = useState(1);
  const action = useAsyncAction();

  useEffect(() => { if (target) { setReplicas(target.currentReplicas); action.setFailure(null); } }, [target]);

  return (
    <FieldFormModal
      open={Boolean(target)} onClose={onClose} parent={target?.namespace} title={t("infra.k8s.scaleTitle")}
      description={target?.name} lead={<ModalLead icon={<SlidersHorizontal className="ic" aria-hidden="true" />} />}
      submitLabel={t("common.confirm")} busy={action.busy} lockCloseOnBusy failure={action.failure}
      onSubmit={() => target && !action.busy && void action.run(async () => {
        await scaleKubeWorkload(session.config, session.config.workspaceId ?? "", clusterId, { ...target, replicas });
        toast({ message: t("infra.k8s.scaleDone", { count: replicas }) }); onScaled(); onClose();
      })}
    >
      <div className="flex flex-col items-center gap-4 py-2">
        <div className="flex items-center gap-3">
          <Button type="button" size="icon" variant="outline" onClick={() => setReplicas((n) => clamp(n - 1))} disabled={replicas <= 0} aria-label="-"><Minus className="h-4 w-4" aria-hidden="true" /></Button>
          <Input type="number" min={0} max={1000} aria-label={t("infra.k8s.scaleReplicas")} value={replicas}
            onChange={(e) => setReplicas(clamp(Number.parseInt(e.target.value, 10)))}
            className="h-11 w-24 text-center font-mono text-h2 font-semibold tabular-nums" />
          <Button type="button" size="icon" variant="outline" onClick={() => setReplicas((n) => clamp(n + 1))} aria-label="+"><Plus className="h-4 w-4" aria-hidden="true" /></Button>
        </div>
        <div className="flex items-center gap-1.5">
          {PRESETS.map((n) => (
            <button key={n} type="button" onClick={() => setReplicas(n)} className={cn("h-7 min-w-[36px] rounded-md border px-2 font-mono text-micro transition-colors",
              replicas === n ? "border-brand bg-brand-solid text-on-brand" : "border-line bg-surface-2 text-ink-2 hover:border-line-2 hover:text-ink")}>{n}</button>
          ))}
        </div>
      </div>
    </FieldFormModal>
  );
}
