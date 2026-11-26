import { useState } from "react";
import { Pencil, Plus, RefreshCw } from "lucide-react";

import { EmptyState } from "@/components/EmptyState";
import { ErrorNotice } from "@/components/ErrorNotice";
import { ConfirmDialog } from "@/components/settings/shared";
import { MosaicSpinner } from "@/components/gent/MosaicSpinner";
import { Button } from "@/components/ui/button";
import { Checkbox } from "@/components/ui/checkbox";
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card";
import { Switch } from "@/components/ui/switch";
import { SkillDialog } from "@/components/skills/SkillDialog";
import { Pill, Tag } from "@/components/ui/pill";
import { StatePanel } from "@/components/ui/state-panel";
import { useToast } from "@/components/ui/toast";
import type { ClientConfig } from "@/lib/api";
import {
  deleteSkill,
  type AgentSkillRef,
  type AgentTool,
  type RuntimeSkill,
  type RuntimeSkillToggle,
  type Skill,
} from "@/lib/catalog";
import { ApiFailure } from "@/lib/errors";
import { useI18n } from "@/lib/i18n";
import { cn } from "@/lib/cn";

export interface SkillsPaneProps {
  config: ClientConfig;
  catalog: Skill[];
  loading: boolean;
  failure: ApiFailure | null;
  onReload: () => void;
  selected: string[];
  onChange: (ids: string[]) => void;
  disabled?: boolean;
  disabledReason?: string;
  canManage: boolean;
  boundRefs: AgentSkillRef[];
  readOnly?: boolean;
  /** The tool selected in the current draft and the runtime skills on the machine. */
  tool: AgentTool;
  runtimeSkills: RuntimeSkill[] | null;
  runtimeLoading: boolean;
  runtimeFailure: ApiFailure | null;
  onRuntimeReload: () => void;
  runtimeSelected: RuntimeSkillToggle[];
  onRuntimeChange: (next: RuntimeSkillToggle[]) => void;
}


/**
 * Skill bindings.
 *
 * Bindings are keyed by skill ID and pinned to the current version on save.
 * Skill content updates go through new catalog versions and never rewrite saved
 * agent config. Deleted skills keep a binding notice and must be removed explicitly before saving.
 */
export function SkillsPane({
  config,
  catalog,
  loading,
  failure,
  onReload,
  selected,
  onChange,
  disabled,
  disabledReason,
  canManage,
  boundRefs,
  readOnly,
  tool,
  runtimeSkills,
  runtimeLoading,
  runtimeFailure,
  onRuntimeReload,
  runtimeSelected,
  onRuntimeChange,
}: SkillsPaneProps) {
  const { t } = useI18n();
  const { toast } = useToast();
  const [editing, setEditing] = useState<Skill | "new" | null>(null);
  const [deleting, setDeleting] = useState<Skill | null>(null);
  const selectedSet = new Set(selected);
  const catalogIds = new Set(catalog.map((skill) => skill.id));
  const missing = boundRefs.filter((ref) => !catalogIds.has(ref.id));

  const toggle = (id: string) => {
    const next = new Set(selectedSet);
    if (next.has(id)) next.delete(id);
    else next.add(id);
    onChange([...next]);
  };

  return (
    <>
      <div className="flex flex-col gap-4">
        {disabled && !readOnly ? (
          <div className="flex items-start gap-2.5 rounded-xl border border-warn-line bg-warn-bg px-3.5 py-2.5 text-mini text-ink-2">
            <span className="mt-0.5 font-semibold text-warn">{t("agent.skills.unsupported")}</span>
            {disabledReason ? <span className="text-ink-2">{disabledReason}</span> : null}
          </div>
        ) : null}

        <Card>
          <CardHeader>
            <CardTitle>{t("agent.skills.title")}</CardTitle>
            <span className="text-mini text-ink-3">{t("agent.skills.hint")}</span>
            {canManage ? (
              <Button size="sm" className="ml-auto" onClick={() => setEditing("new")}>
                <Plus className="ic" aria-hidden="true" />
                {t("agent.skills.create")}
              </Button>
            ) : null}
          </CardHeader>
          <CardContent className="p-0">
            {failure ? (
              <div className="p-4">
                <ErrorNotice failure={failure} onRetry={onReload} />
              </div>
            ) : loading ? (
              <StatePanel kind="loading" title={t("common.loading")} />
            ) : catalog.length === 0 && missing.length === 0 ? (
              <EmptyState
                title={t("agent.skills.empty")}
                prop="tile"
                expression="idle"
                size="sm"
                className="py-8"
                action={
                  canManage ? (
                    <Button size="sm" variant="primary" onClick={() => setEditing("new")}>
                      <Plus className="ic" aria-hidden="true" />
                      {t("agent.skills.create")}
                    </Button>
                  ) : undefined
                }
              />
            ) : (
              <ul className="m-0 flex list-none flex-col p-0">
                {catalog.map((skill) => {
                  const checked = selectedSet.has(skill.id);
                  return (
                    <li key={skill.id} className="border-b border-line-soft last:border-b-0">
                      <div className="flex items-center gap-3 px-4 py-3">
                        <label
                          className={cn(
                            "flex min-w-0 flex-1 cursor-pointer items-center gap-3 rounded-xs text-left focus-within:shadow-ring",
                            (disabled || readOnly) && "cursor-not-allowed opacity-60",
                          )}
                        >
                          <Checkbox
                            checked={checked}
                            aria-label={skill.name}
                            onCheckedChange={() => toggle(skill.id)}
                            disabled={disabled || readOnly}
                          />
                          <span className="min-w-0 flex-1">
                            <span className="flex items-center gap-2">
                              <b className="truncate text-body font-semibold text-ink">{skill.name}</b>
                              {skill.is_builtin ? <Tag>{t("settings.skills.source.builtin")}</Tag> : null}
                            </span>
                            {skill.description ? (
                              <span className="block truncate text-tiny text-ink-3">{skill.description}</span>
                            ) : null}
                          </span>
                        </label>
                        {canManage ? (
                          <Button
                            size="icon"
                            variant="ghost"
                            aria-label={t("common.edit")}
                            title={t("common.edit")}
                            onClick={() => setEditing(skill)}
                          >
                            <Pencil className="ic" aria-hidden="true" />
                          </Button>
                        ) : null}
                      </div>
                    </li>
                  );
                })}
                {missing.map((ref) => (
                  <li key={ref.id} className="border-b border-line-soft last:border-b-0">
                    <div className="flex items-center gap-3 bg-err-bg/40 px-4 py-3">
                      <span className="min-w-0 flex-1">
                        <b className="block truncate text-body font-semibold text-ink">{ref.name || ref.id}</b>
                        <span className="block text-tiny text-err">{t("agent.skills.unavailable")}</span>
                      </span>
                      <Pill tone="err" size="sm">
                        {t("agent.skills.removed")}
                      </Pill>
                      <Button size="sm" onClick={() => onChange(selected.filter((id) => id !== ref.id))}>
                        {t("agent.skills.remove")}
                      </Button>
                    </div>
                  </li>
                ))}
              </ul>
            )}
          </CardContent>
        </Card>
        <RuntimeSkillsCard
          tool={tool}
          skills={runtimeSkills}
          loading={runtimeLoading}
          failure={runtimeFailure}
          onReload={onRuntimeReload}
          selected={runtimeSelected}
          onChange={onRuntimeChange}
          readOnly={Boolean(disabled || readOnly)}
        />
      </div>

      {editing ? (
        <SkillDialog
          config={config}
          skill={editing === "new" ? null : editing}
          onClose={() => setEditing(null)}
          onSaved={(saved) => {
            setEditing(null);
            onReload();
            if (editing === "new" && !selectedSet.has(saved.id)) onChange([...selectedSet, saved.id]);
            toast({ message: t(editing === "new" ? "agent.skills.created" : "agent.skills.saved") });
          }}
          onDelete={(skill) => {
            setEditing(null);
            setDeleting(skill);
          }}
        />
      ) : null}

      <ConfirmDialog
        open={Boolean(deleting)}
        onClose={() => setDeleting(null)}
        title={t("agent.skills.deleteTitle")}
        body={t("agent.skills.deleteBody", { name: deleting?.name ?? "" })}
        confirmLabel={t("common.delete")}
        danger
        onConfirm={async () => {
          if (!deleting) return;
          try {
            await deleteSkill(config, config.workspaceId ?? "", deleting.id, deleting.version);
            setDeleting(null);
            onReload();
            toast({ message: t("agent.skills.deleted"), tone: "default" });
          } catch (error) {
            toast({
              message: error instanceof ApiFailure ? t(error.messageKey) : t("error.unavailable"),
              tone: "error",
            });
          }
        }}
      />
    </>
  );
}

/**
 * Runtime skill toggles.
 *
 * All three tools support disabling skills individually through their own
 * mechanisms: Pi uses --no-skills + --skill, Claude Code uses a per-run private
 * --settings (skillOverrides), and Codex uses -c skills.config keyed by SKILL.md
 * path. The UI presents them uniformly per item.
 */
function RuntimeSkillsCard({
  tool,
  skills,
  loading,
  failure,
  onReload,
  selected,
  onChange,
  readOnly,
}: {
  tool: AgentTool;
  skills: RuntimeSkill[] | null;
  loading: boolean;
  failure: ApiFailure | null;
  onReload: () => void;
  selected: RuntimeSkillToggle[];
  onChange: (next: RuntimeSkillToggle[]) => void;
  readOnly: boolean;
}) {
  const { t } = useI18n();
  const items = (skills ?? []).filter((item) => item.tool === tool);
  const disabled = selected.filter((item) => !item.enabled);
  const disabledPaths = new Set(disabled.map((item) => item.path));
  const disabledNames = new Set(disabled.map((item) => item.name));
  // A saved toggle follows its skill when the path changes (for example, the skill moved
  // to the shared library); the next toggle writes the current path.
  const isDisabled = (item: RuntimeSkill) => disabledPaths.has(item.path) || disabledNames.has(item.name);

  const setItemEnabled = (item: RuntimeSkill, enabled: boolean) => {
    const rest = selected.filter((entry) => entry.path !== item.path && entry.name !== item.name);
    onChange(enabled ? rest : [...rest, { tool: item.tool, name: item.name, path: item.path, enabled: false }]);
  };

  return (
    <Card>
      <CardHeader>
        <CardTitle>{t("agent.runtimeSkills.title")}</CardTitle>
        <span className="text-mini text-ink-3">{t("agent.runtimeSkills.hint")}</span>
        <Button
          size="icon"
          variant="ghost"
          className="ml-auto"
          aria-label={t("common.refresh")}
          title={t("common.refresh")}
          onClick={onReload}
          disabled={loading}
        >
          {loading ? <MosaicSpinner size={14} /> : <RefreshCw className="ic" aria-hidden="true" />}
        </Button>
      </CardHeader>
      <CardContent className="p-0">
        {failure ? (
          <div className="p-4">
            <ErrorNotice failure={failure} onRetry={onReload} />
          </div>
        ) : loading ? (
          <StatePanel kind="loading" title={t("common.loading")} />
        ) : items.length === 0 ? (
          <p className="m-0 px-4 py-3 text-mini text-ink-3">{t("agent.runtimeSkills.empty")}</p>
        ) : (
          <ul className="m-0 flex list-none flex-col p-0">
            {items.map((item) => (
              <li key={item.path} className="border-b border-line-soft last:border-b-0">
                <div className="flex items-center gap-3 px-4 py-3">
                  <span className="min-w-0 flex-1">
                    <b className="block truncate text-body font-semibold text-ink">{item.name}</b>
                    {item.description ? (
                      <span className="block truncate text-tiny text-ink-3">{item.description}</span>
                    ) : null}
                  </span>
                  <Switch
                    checked={!isDisabled(item)}
                    aria-label={item.name}
                    onCheckedChange={(next) => setItemEnabled(item, Boolean(next))}
                    disabled={readOnly}
                  />
                </div>
              </li>
            ))}
          </ul>
        )}
      </CardContent>
    </Card>
  );
}

