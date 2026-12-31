import { useMemo, useState } from "react";
import { Check, GitBranch, Plus, X } from "lucide-react";

import { AgentMark } from "@/components/agents/AgentMark";
import { EntityAvatar } from "@/components/avatars/EntityAvatar";
import { Button } from "@/components/ui/button";
import { FormField } from "@/components/ui/form-field";
import { FormSection } from "@/components/ui/form-section";
import { Input } from "@/components/ui/input";
import { RichTextInput } from "@/components/ui/rich-text-input";
import { Segmented } from "@/components/ui/segmented";
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select";
import {
  agentUsable,
  PROJECT_STATUSES,
  type Agent,
  type ProjectDispatchMode,
  type ProjectMemberInput,
  type ProjectMemberRole,
  type ProjectRepository,
  type ProjectStatus,
} from "@/lib/catalog";
import type { WorkspaceRepository } from "@/lib/repositories";
import { cn } from "@/lib/cn";
import { useI18n } from "@/lib/i18n";

const LEAD_NONE = "__none__";

export interface ProjectEditorLeadSectionProps {
  projectKey: string;
  onProjectKeyChange: (next: string) => void;
  status: ProjectStatus;
  onStatusChange: (next: ProjectStatus) => void;
  leadAgentId: string;
  onLeadAgentIdChange: (next: string) => void;
  dispatchMode: ProjectDispatchMode;
  onDispatchModeChange: (next: ProjectDispatchMode) => void;
  maxParallel: number;
  onMaxParallelChange: (next: number) => void;
  members: ProjectMemberInput[];
  onMembersChange: (next: ProjectMemberInput[]) => void;
  brief: string;
  onBriefChange: (next: string) => void;
  repositories: ProjectRepository[];
  onRepositoriesChange: (next: ProjectRepository[]) => void;
  agents: Agent[];
  workspaceRepos: WorkspaceRepository[];
}

/**
 * Lead Agent configuration, team roster, project brief, and repository binding controls
 * inside ProjectEditorSheet.
 */
export function ProjectEditorLeadSection({
  projectKey,
  onProjectKeyChange,
  status,
  onStatusChange,
  leadAgentId,
  onLeadAgentIdChange,
  dispatchMode,
  onDispatchModeChange,
  maxParallel,
  onMaxParallelChange,
  members,
  onMembersChange,
  brief,
  onBriefChange,
  repositories,
  onRepositoriesChange,
  agents,
  workspaceRepos,
}: ProjectEditorLeadSectionProps) {
  const { t } = useI18n();
  const [customRepoUrl, setCustomRepoUrl] = useState("");
  const [customRepoBranch, setCustomRepoBranch] = useState("");

  const activeAgents = useMemo(() => agents.filter((a) => !a.archived_at && a.enabled), [agents]);
  const leadCandidates = useMemo(() => activeAgents.filter(agentUsable), [activeAgents]);
  const memberMap = useMemo(() => new Map(members.map((m) => [m.agent_id, m.role ?? "worker"])), [members]);
  const linkedRepoUrls = useMemo(() => new Set(repositories.map((r) => r.url)), [repositories]);
  const suggestedRepos = useMemo(
    () => workspaceRepos.filter((r) => !linkedRepoUrls.has(r.url)),
    [workspaceRepos, linkedRepoUrls],
  );

  const toggleMember = (agentId: string) => {
    if (memberMap.has(agentId)) {
      onMembersChange(members.filter((m) => m.agent_id !== agentId));
    } else {
      onMembersChange([...members, { agent_id: agentId, role: "worker" }]);
    }
  };

  const toggleMemberRole = (agentId: string) => {
    onMembersChange(
      members.map((m) =>
        m.agent_id === agentId
          ? { ...m, role: (m.role === "reviewer" ? "worker" : "reviewer") as ProjectMemberRole }
          : m,
      ),
    );
  };

  const addCustomRepo = () => {
    const url = customRepoUrl.trim();
    if (!url || linkedRepoUrls.has(url)) return;
    onRepositoriesChange([
      ...repositories,
      { url, ...(customRepoBranch.trim() ? { default_branch: customRepoBranch.trim() } : {}) },
    ]);
    setCustomRepoUrl("");
    setCustomRepoBranch("");
  };

  const addSuggestedRepo = (repo: WorkspaceRepository) => {
    if (linkedRepoUrls.has(repo.url)) return;
    onRepositoriesChange([
      ...repositories,
      { name: repo.name, url: repo.url, ...(repo.default_branch ? { default_branch: repo.default_branch } : {}) },
    ]);
  };

  const removeRepo = (url: string) => {
    onRepositoriesChange(repositories.filter((r) => r.url !== url));
  };

  return (
    <>
      <div className="grid grid-cols-1 gap-4 sm:grid-cols-[120px_minmax(0,1fr)]">
        <FormField label={t("projects.field.key")} htmlFor="project-key">
          <Input
            id="project-key"
            value={projectKey}
            maxLength={12}
            placeholder={t("projects.field.keyPlaceholder")}
            className="font-mono uppercase"
            onChange={(e) => onProjectKeyChange(e.target.value.toUpperCase().replace(/[^A-Z0-9]/g, ""))}
          />
        </FormField>

        <FormField label={t("projects.field.status")} htmlFor="project-status">
          <Select value={status} onValueChange={(v) => onStatusChange(v as ProjectStatus)}>
            <SelectTrigger id="project-status">
              <SelectValue />
            </SelectTrigger>
            <SelectContent>
              {PROJECT_STATUSES.map((st) => (
                <SelectItem key={st} value={st}>
                  {t(`projects.status.${st}`)}
                </SelectItem>
              ))}
            </SelectContent>
          </Select>
        </FormField>
      </div>

      <FormSection title={t("projects.field.lead")}>
        <div className="grid grid-cols-1 gap-3 sm:grid-cols-[minmax(0,1fr)_auto_96px] sm:items-end">
          <FormField label={t("projects.field.lead")} htmlFor="project-lead-agent" labelHidden={!leadAgentId}>
            <Select value={leadAgentId || LEAD_NONE} onValueChange={(v) => onLeadAgentIdChange(v === LEAD_NONE ? "" : v)}>
              <SelectTrigger id="project-lead-agent" aria-label={t("projects.field.lead")}>
                <SelectValue placeholder={t("projects.field.leadNone")} />
              </SelectTrigger>
              <SelectContent>
                <SelectItem value={LEAD_NONE}>{t("projects.field.leadNone")}</SelectItem>
                {leadCandidates.map((agent) => (
                  <SelectItem key={agent.id} value={agent.id}>
                    {agent.name}
                  </SelectItem>
                ))}
              </SelectContent>
            </Select>
          </FormField>

          {leadAgentId ? (
            <>
              <FormField label={t("projects.field.dispatchMode")}>
                <Segmented<ProjectDispatchMode>
                  size="sm"
                  value={dispatchMode}
                  onValueChange={onDispatchModeChange}
                  label={t("projects.field.dispatchMode")}
                  options={[
                    { value: "review_before_dispatch", label: t("projects.dispatch.review_before_dispatch") },
                    { value: "autonomous", label: t("projects.dispatch.autonomous") },
                  ]}
                />
              </FormField>
              <FormField label={t("projects.field.maxParallel")} htmlFor="project-max-parallel">
                <Input
                  id="project-max-parallel"
                  type="number"
                  min={1}
                  max={16}
                  value={maxParallel}
                  onChange={(e) => {
                    const n = Number(e.target.value);
                    if (Number.isFinite(n)) onMaxParallelChange(Math.max(1, Math.min(16, Math.round(n))));
                  }}
                  className="text-center font-mono"
                />
              </FormField>
            </>
          ) : null}
        </div>
      </FormSection>

      {leadAgentId && activeAgents.length > 0 ? (
        <FormSection title={t("projects.field.team")} count={members.length || undefined}>
          <div className="grid grid-cols-1 gap-2 sm:grid-cols-2">
            {activeAgents
              .filter((a) => a.id !== leadAgentId)
              .map((agent) => {
                const role = memberMap.get(agent.id);
                const selected = Boolean(role);
                return (
                  <div
                    key={agent.id}
                    className={cn(
                      "flex min-w-0 items-center gap-2 rounded-[10px] border px-2.5 py-1.5 transition-colors duration-150",
                      selected ? "border-brand bg-sage-100/70" : "border-line bg-surface hover:border-sage-300",
                    )}
                  >
                    <button
                      type="button"
                      aria-pressed={selected}
                      onClick={() => toggleMember(agent.id)}
                      className="flex min-w-0 flex-1 items-center gap-2 text-left focus-visible:outline-none"
                    >
                      <EntityAvatar
                        value={agent.avatar}
                        name={agent.name}
                        size={24}
                        fallback={<AgentMark agentId={agent.id} name={agent.name} size={24} />}
                      />
                      <span className="min-w-0 flex-1 truncate text-mini font-medium text-ink">{agent.name}</span>
                      <span
                        aria-hidden="true"
                        className={cn(
                          "grid size-4 flex-none place-items-center rounded-full border",
                          selected
                            ? "border-brand-solid bg-brand-solid text-on-brand"
                            : "border-line-2 text-transparent",
                        )}
                      >
                        <Check className="h-2.5 w-2.5" />
                      </span>
                    </button>
                    {selected ? (
                      <button
                        type="button"
                        onClick={() => toggleMemberRole(agent.id)}
                        className="flex-none rounded-pill border border-line bg-surface px-2 py-0.5 text-micro text-ink-2 hover:border-sage-300 hover:text-ink"
                      >
                        {t(`projects.field.role.${role}`)}
                      </button>
                    ) : null}
                  </div>
                );
              })}
          </div>
        </FormSection>
      ) : null}

      <FormSection title={t("projects.field.brief")}>
        <RichTextInput
          id="project-brief"
          ariaLabel={t("projects.field.brief")}
          rows={3}
          maxLength={20000}
          value={brief}
          onChange={onBriefChange}
          placeholder={t("projects.field.briefPlaceholder")}
        />
      </FormSection>

      <FormSection title={t("projects.field.repositories")} count={repositories.length || undefined}>
        <div className="flex flex-col gap-2">
          {repositories.map((repo) => (
            <div
              key={repo.url}
              className="flex min-w-0 items-center gap-2 rounded-[10px] border border-line bg-surface-2 px-3 py-1.5"
            >
              <GitBranch className="h-3.5 w-3.5 flex-none text-ink-4" aria-hidden="true" />
              <span className="min-w-0 flex-1 truncate font-mono text-[11.5px] text-ink">{repo.url}</span>
              {repo.default_branch ? (
                <span className="flex-none rounded-pill border border-line-soft bg-surface px-2 py-0.5 font-mono text-micro text-ink-3">
                  {repo.default_branch}
                </span>
              ) : null}
              <button
                type="button"
                aria-label={t("common.remove")}
                onClick={() => removeRepo(repo.url)}
                className="flex-none rounded p-0.5 text-ink-4 hover:text-err"
              >
                <X className="h-3.5 w-3.5" aria-hidden="true" />
              </button>
            </div>
          ))}
          <div className="flex flex-wrap items-center gap-2">
            <Input
              value={customRepoUrl}
              onChange={(e) => setCustomRepoUrl(e.target.value)}
              placeholder={t("projects.field.repoPlaceholder")}
              className="h-8 min-w-[200px] flex-1 font-mono text-mini"
              onKeyDown={(e) => {
                if (e.key === "Enter") {
                  e.preventDefault();
                  addCustomRepo();
                }
              }}
            />
            <Input
              value={customRepoBranch}
              onChange={(e) => setCustomRepoBranch(e.target.value)}
              placeholder="main"
              className="h-8 w-24 font-mono text-mini"
            />
            <Button type="button" size="sm" variant="ghost" onClick={addCustomRepo} disabled={!customRepoUrl.trim()}>
              <Plus className="ic" aria-hidden="true" />
              {t("projects.addRepo")}
            </Button>
          </div>
          {suggestedRepos.length > 0 ? (
            <div className="flex flex-wrap gap-1.5">
              {suggestedRepos.slice(0, 6).map((repo) => (
                <button
                  key={repo.id}
                  type="button"
                  onClick={() => addSuggestedRepo(repo)}
                  className="inline-flex items-center gap-1 rounded-pill border border-line-soft bg-surface px-2.5 py-1 text-micro text-ink-3 transition-colors hover:border-sage-300 hover:text-ink"
                >
                  <Plus className="h-3 w-3" aria-hidden="true" />
                  <span className="max-w-[160px] truncate">{repo.name}</span>
                </button>
              ))}
            </div>
          ) : null}
        </div>
      </FormSection>
    </>
  );
}
