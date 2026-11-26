import { useEffect, useMemo, useState } from "react";
import { ShieldCheck } from "lucide-react";

import { AgentSaveBar } from "@/components/agents/AgentSaveBar";
import { PermissionMatrix } from "@/components/agents/PermissionMatrix";
import { Card } from "@/components/ui/card";
import { Pill } from "@/components/ui/pill";
import { useToast } from "@/components/ui/toast";
import { setAgentPermissionGrant, type Agent } from "@/lib/catalog";
import { ApiFailure } from "@/lib/errors";
import { useI18n } from "@/lib/i18n";
import { PERMISSION_ITEMS } from "@/lib/permissions";
import { useSession } from "@/lib/session";

export interface PermissionGrantPaneProps {
  agent: Agent;
  /** Refreshes the agent after a successful save so the page sees the server-normalized grants. */
  onSaved: () => void;
}

/**
 * My operation grants.
 *
 * Grants follow the user: this reads and writes the current user's own copy for
 * the current agent, which is neither shared with nor visible to other users.
 * Saving uses the same save bar as config drafts, but submits only the user's
 * own grants and does not create a new config version.
 */
export function PermissionGrantPane({ agent, onSaved }: PermissionGrantPaneProps) {
  const { t } = useI18n();
  const session = useSession();
  const { toast } = useToast();
  const [selected, setSelected] = useState<string[]>(agent.my_permission_points);
  const [saving, setSaving] = useState(false);
  const [failure, setFailure] = useState<ApiFailure | null>(null);

  useEffect(() => {
    setSelected(agent.my_permission_points);
    setFailure(null);
  }, [agent.id, agent.my_permission_points]);

  // Points beyond the user's own role are disabled: grants cannot exceed what the user can do directly.
  const disabledPoints = useMemo(() => {
    const grantable = new Set(agent.grantable_permission_points);
    return new Set(PERMISSION_ITEMS.map((item) => item.point).filter((point) => !grantable.has(point)));
  }, [agent.grantable_permission_points]);

  // Additions and removals both count as changes: revoking a grant also requires saving.
  const changes = useMemo(() => {
    const before = new Set(agent.my_permission_points);
    const after = new Set(selected);
    let count = 0;
    for (const point of after) if (!before.has(point)) count += 1;
    for (const point of before) if (!after.has(point)) count += 1;
    return count;
  }, [agent.my_permission_points, selected]);

  const save = async () => {
    if (!session.config.workspaceId) return;
    setSaving(true);
    setFailure(null);
    try {
      await setAgentPermissionGrant(session.config, session.config.workspaceId, agent.id, selected);
      toast({ message: t("agent.perm.saved") });
      onSaved();
    } catch (error) {
      setFailure(error instanceof ApiFailure ? error : null);
    } finally {
      setSaving(false);
    }
  };

  const discard = () => {
    setSelected(agent.my_permission_points);
    setFailure(null);
  };

  return (
    <>
      <Card className="p-5">
        <div className="mb-4 flex flex-wrap items-center gap-2.5">
          <ShieldCheck className="ic h-4 w-4 text-brand-500" aria-hidden="true" />
          <b className="text-base font-semibold text-ink">{t("agent.perm.scope.title")}</b>
          <Pill tone={selected.length > 0 ? "brand" : "neutral"} size="sm">
            {selected.length > 0
              ? t("agent.perm.scope.count", { count: selected.length })
              : t("agent.perm.scope.none")}
          </Pill>
        </div>

        {!agent.can_use ? (
          <div className="mb-3 rounded-[10px] border border-line-soft bg-surface-2 px-3.5 py-2.5 text-mini text-ink-2">
            {t("agent.perm.scope.usageDenied")}
          </div>
        ) : null}

        <PermissionMatrix
          selected={selected}
          onChange={setSelected}
          disabledPoints={disabledPoints}
          readOnly={!agent.can_use}
        />
      </Card>

      {agent.can_use ? (
        <AgentSaveBar
          changes={changes}
          saving={saving}
          failure={failure}
          hint={t("agent.perm.save.hint")}
          onSave={() => void save()}
          onDiscard={discard}
        />
      ) : null}
    </>
  );
}
