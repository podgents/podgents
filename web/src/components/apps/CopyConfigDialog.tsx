import { useEffect, useState } from "react";

import { ErrorNotice } from "@/components/ErrorNotice";
import { MosaicSpinner } from "@/components/gent/MosaicSpinner";
import { Button } from "@/components/ui/button";
import { Checkbox } from "@/components/ui/checkbox";
import {
  Dialog,
  DialogContent,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import { FormField } from "@/components/ui/form-field";
import { Select, SelectContent, SelectGroup, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select";
import { useToast } from "@/components/ui/toast";
import { syncAppEnvConfig } from "@/lib/delivery";
import { ApiFailure } from "@/lib/errors";
import { useI18n } from "@/lib/i18n";
import type { Environment } from "@/lib/infra";
import { useSession } from "@/lib/session";

/** Dialog for copying configuration sections from another environment into the current one. */
export function CopyConfigDialog({
  open,
  appId,
  targetEnvironment,
  targetConfigVersion,
  sourceEnvironments,
  onClose,
  onSynced,
}: {
  open: boolean;
  appId: string;
  targetEnvironment: Environment;
  targetConfigVersion: number;
  sourceEnvironments: Environment[];
  onClose: () => void;
  onSynced: () => void;
}) {
  const { t } = useI18n();
  const session = useSession();
  const { toast } = useToast();
  const [sourceId, setSourceId] = useState(sourceEnvironments[0]?.id ?? "");
  const [includeEnv, setIncludeEnv] = useState(true);
  const [includeSecrets, setIncludeSecrets] = useState(false);
  const [includeRuntime, setIncludeRuntime] = useState(false);
  const [busy, setBusy] = useState(false);
  const [failure, setFailure] = useState<ApiFailure | null>(null);

  useEffect(() => {
    if (!open) return;
    setSourceId((cur) =>
      cur && sourceEnvironments.some((item) => item.id === cur) ? cur : (sourceEnvironments[0]?.id ?? ""),
    );
    setFailure(null);
  }, [open, sourceEnvironments]);

  const sections = [
    ...(includeEnv ? (["env"] as const) : []),
    ...(includeSecrets ? (["secrets"] as const) : []),
    ...(includeRuntime ? (["runtime"] as const) : []),
  ];

  const apply = async () => {
    if (!sourceId || sections.length === 0 || busy) return;
    setBusy(true);
    setFailure(null);
    try {
      await syncAppEnvConfig(session.config, session.config.workspaceId ?? "", appId, targetEnvironment.id, {
        source_environment_id: sourceId,
        expected_target_config_version: targetConfigVersion,
        sections: [...sections],
        dry_run: false,
      });
      toast({ message: t("apps.config.savedNextDeploy") });
      onSynced();
      onClose();
    } catch (error) {
      setFailure(error instanceof ApiFailure ? error : null);
    } finally {
      setBusy(false);
    }
  };

  return (
    <Dialog open={open} onOpenChange={(next) => (!next ? onClose() : undefined)}>
      <DialogContent className="max-w-[420px]">
        <DialogHeader>
          <DialogTitle>{t("apps.config.copyFromEnv")}</DialogTitle>
        </DialogHeader>
        <div className="flex flex-col gap-4 py-2">
          <FormField label={t("apps.config.sync.source")} htmlFor="sync-src-env">
            <Select value={sourceId} onValueChange={setSourceId}>
              <SelectTrigger id="sync-src-env">
                <SelectValue />
              </SelectTrigger>
              <SelectContent>
                <SelectGroup>
                  {sourceEnvironments.map((env) => (
                    <SelectItem key={env.id} value={env.id}>
                      {env.name}
                    </SelectItem>
                  ))}
                </SelectGroup>
              </SelectContent>
            </Select>
          </FormField>

          <div className="flex flex-col gap-2">
            <label className="flex cursor-pointer items-center gap-2 text-body text-ink">
              <Checkbox checked={includeEnv} onCheckedChange={(v) => setIncludeEnv(Boolean(v))} />
              {t("apps.config.vars")}
            </label>
            <label className="flex cursor-pointer items-center gap-2 text-body text-ink">
              <Checkbox checked={includeSecrets} onCheckedChange={(v) => setIncludeSecrets(Boolean(v))} />
              {t("apps.config.sensitive")}
            </label>
            <label className="flex cursor-pointer items-center gap-2 text-body text-ink">
              <Checkbox checked={includeRuntime} onCheckedChange={(v) => setIncludeRuntime(Boolean(v))} />
              {t("apps.config.runtimeParams")}
            </label>
          </div>

          {failure ? <ErrorNotice failure={failure} /> : null}
        </div>
        <DialogFooter>
          <Button variant="ghost" onClick={onClose}>
            {t("common.cancel")}
          </Button>
          <Button variant="primary" disabled={busy || !sourceId || sections.length === 0} onClick={() => void apply()}>
            {busy ? <MosaicSpinner size={14} /> : null}
            {t("common.confirm")}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
