import { useEffect, useState } from "react";
import { Minus, Plus, SlidersHorizontal } from "lucide-react";

import { MosaicSpinner } from "@/components/gent/MosaicSpinner";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Modal } from "@/components/ui/modal";
import { useToast } from "@/components/ui/toast";
import { ApiFailure } from "@/lib/errors";
import { useI18n } from "@/lib/i18n";
import { scaleKubeWorkload } from "@/lib/kube";
import { useSession } from "@/lib/session";
import { InfraError } from "../shared";

export interface ScaleTarget {
  kind: "deployments" | "statefulsets";
  namespace: string;
  name: string;
  currentReplicas: number;
}

const PRESETS = [0, 1, 2, 3, 5];

/** Compact visual replica stepper modal for Deployments and StatefulSets. */
export function ScaleWorkloadDialog({
  clusterId,
  target,
  onClose,
  onScaled,
}: {
  clusterId: string;
  target: ScaleTarget | null;
  onClose: () => void;
  onScaled: () => void;
}) {
  const { t } = useI18n();
  const session = useSession();
  const { toast } = useToast();
  const [replicas, setReplicas] = useState(1);
  const [busy, setBusy] = useState(false);
  const [failure, setFailure] = useState<ApiFailure | null>(null);

  useEffect(() => {
    if (!target) return;
    setReplicas(target.currentReplicas);
    setFailure(null);
  }, [target]);

  const submit = async () => {
    if (!target || busy) return;
    setBusy(true);
    setFailure(null);
    try {
      await scaleKubeWorkload(session.config, session.config.workspaceId ?? "", clusterId, {
        kind: target.kind,
        namespace: target.namespace,
        name: target.name,
        replicas,
      });
      toast({ message: t("infra.k8s.scaleDone", { count: replicas }) });
      onScaled();
      onClose();
    } catch (error) {
      setFailure(error instanceof ApiFailure ? error : null);
    } finally {
      setBusy(false);
    }
  };

  return (
    <Modal
      open={Boolean(target)}
      onClose={onClose}
      parent={target?.namespace}
      title={t("infra.k8s.scaleTitle")}
      description={target?.name}
      lead={
        <span className="grid h-9 w-9 place-items-center rounded-[10px] bg-sage-100 text-brand-500">
          <SlidersHorizontal className="ic" aria-hidden="true" />
        </span>
      }
      footer={
        <>
          <Button onClick={onClose} disabled={busy}>
            {t("common.cancel")}
          </Button>
          <Button variant="primary" onClick={() => void submit()} disabled={busy}>
            {busy ? <MosaicSpinner size={14} /> : null}
            {t("common.confirm")}
          </Button>
        </>
      }
    >
      <div className="flex flex-col items-center gap-4 py-2">
        <div className="flex items-center gap-3">
          <Button
            type="button"
            size="icon"
            variant="outline"
            onClick={() => setReplicas((n) => Math.max(0, n - 1))}
            disabled={replicas <= 0}
            aria-label="-"
          >
            <Minus className="h-4 w-4" aria-hidden="true" />
          </Button>
          <Input
            type="number"
            min={0}
            max={1000}
            aria-label={t("infra.k8s.scaleReplicas")}
            value={replicas}
            onChange={(event) => {
              const next = Number.parseInt(event.target.value, 10);
              setReplicas(Number.isNaN(next) ? 0 : Math.max(0, Math.min(1000, next)));
            }}
            className="h-11 w-24 text-center font-mono text-h2 font-semibold tabular-nums"
          />
          <Button
            type="button"
            size="icon"
            variant="outline"
            onClick={() => setReplicas((n) => Math.min(1000, n + 1))}
            aria-label="+"
          >
            <Plus className="h-4 w-4" aria-hidden="true" />
          </Button>
        </div>

        <div className="flex items-center gap-1.5">
          {PRESETS.map((preset) => (
            <button
              key={preset}
              type="button"
              onClick={() => setReplicas(preset)}
              className={`h-7 min-w-[36px] rounded-md border px-2 font-mono text-micro transition-colors ${
                replicas === preset
                  ? "border-brand bg-brand-solid text-on-brand"
                  : "border-line bg-surface-2 text-ink-2 hover:border-line-2 hover:text-ink"
              }`}
            >
              {preset}
            </button>
          ))}
        </div>
      </div>

      {failure ? <InfraError failure={failure} /> : null}
    </Modal>
  );
}
