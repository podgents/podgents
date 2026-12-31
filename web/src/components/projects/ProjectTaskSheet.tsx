import { useEffect, useMemo, useState } from "react";
import { ArrowUpRight, Check, GitBranch, GitPullRequest, MessageSquare, Play, Trash2 } from "lucide-react";

import { ErrorNotice } from "@/components/ErrorNotice";
import { MosaicSpinner } from "@/components/gent/MosaicSpinner";
import { TaskStatusIcon } from "@/components/projects/ProjectTaskCard";
import { ProjectTaskRuns } from "@/components/projects/ProjectTaskRuns";
import { ConfirmDialog, memberName } from "@/components/settings/shared";
import { EditorSheetHeader } from "@/components/shell/EditorSheetHeader";
import { Button } from "@/components/ui/button";
import { FormField } from "@/components/ui/form-field";
import { FormSection } from "@/components/ui/form-section";
import { Input } from "@/components/ui/input";
import { RichTextInput } from "@/components/ui/rich-text-input";
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select";
import { Sheet, SheetContent } from "@/components/ui/sheet";
import { useToast } from "@/components/ui/toast";
import type { ProjectEventStreamLike } from "@/hooks/useProjectTasks";
import {
  createProjectTask,
  deleteProjectTask,
  dispatchProjectTask,
  PROJECT_TASK_PRIORITIES,
  PROJECT_TASK_STATUSES,
  updateProjectTask,
  type Agent,
  type ProjectTask,
  type ProjectTaskPriority,
  type ProjectTaskStatus,
} from "@/lib/catalog";
import type { Member } from "@/lib/identity";
import { ApiFailure } from "@/lib/errors";
import { cn } from "@/lib/cn";
import { useI18n } from "@/lib/i18n";
import { useSession } from "@/lib/session";

const NONE = "__none__";

function actorValue(kind?: string, id?: string): string {
  return kind && id ? `${kind}:${id}` : NONE;
}

function splitActorValue(val: string): { kind: "agent" | "user" | ""; id: string } {
  if (!val || val === NONE) return { kind: "", id: "" };
  const idx = val.indexOf(":");
  if (idx <= 0) return { kind: "", id: "" };
  const kind = val.slice(0, idx);
  const id = val.slice(idx + 1);
  if (kind !== "agent" && kind !== "user") return { kind: "", id: "" };
  return { kind, id };
}

export interface ProjectTaskSheetProps {
  open: boolean;
  projectId: string;
  projectName: string;
  task: ProjectTask | null;
  defaultStatus?: ProjectTaskStatus;
  allTasks: ProjectTask[];
  agents: Agent[];
  members: Member[];
  stream?: ProjectEventStreamLike;
  canManage: boolean;
  onClose: () => void;
  onSaved: (task: ProjectTask) => void;
  onDeleted: (taskId: string) => void;
  onOpenTopic: (topicId: string) => void;
  onOpenRun?: (topicId: string, runId: string) => void;
}

/**
 * Create, edit, and dispatch a project task in a slide-over sheet.
 */
export function ProjectTaskSheet({
  open,
  projectId,
  projectName,
  task,
  defaultStatus = "todo",
  allTasks,
  agents,
  members,
  stream,
  canManage,
  onClose,
  onSaved,
  onDeleted,
  onOpenTopic,
  onOpenRun,
}: ProjectTaskSheetProps) {
  const { t } = useI18n();
  const session = useSession();
  const { toast } = useToast();
  const workspaceId = session.config.workspaceId ?? "";

  const [title, setTitle] = useState("");
  const [spec, setSpec] = useState("");
  const [status, setStatus] = useState<ProjectTaskStatus>(defaultStatus);
  const [priority, setPriority] = useState<ProjectTaskPriority>("medium");
  const [assignee, setAssignee] = useState(NONE);
  const [reviewer, setReviewer] = useState(NONE);
  const [dependsOn, setDependsOn] = useState<string[]>([]);
  const [branch, setBranch] = useState("");
  const [prUrl, setPrUrl] = useState("");
  const [summary, setSummary] = useState("");
  const [blockedReason, setBlockedReason] = useState("");
  const [instruction, setInstruction] = useState("");
  const [busy, setBusy] = useState(false);
  const [dispatching, setDispatching] = useState(false);
  const [deleting, setDeleting] = useState(false);
  const [confirmDelete, setConfirmDelete] = useState(false);
  const [failure, setFailure] = useState<ApiFailure | null>(null);

  useEffect(() => {
    if (!open) return;
    setTitle(task?.title ?? "");
    setSpec(task?.spec ?? "");
    setStatus(task?.status ?? defaultStatus);
    setPriority(task?.priority ?? "medium");
    setAssignee(actorValue(task?.assignee?.kind, task?.assignee?.id));
    setReviewer(actorValue(task?.reviewer?.kind, task?.reviewer?.id));
    setDependsOn(task?.depends_on ?? []);
    setBranch(task?.branch ?? "");
    setPrUrl(task?.pr_url ?? "");
    setSummary(task?.result_summary ?? "");
    setBlockedReason(task?.blocked_reason ?? "");
    setInstruction("");
    setFailure(null);
    setConfirmDelete(false);
  }, [open, task, defaultStatus]);

  const activeAgents = useMemo(() => agents.filter((a) => !a.archived_at && a.enabled), [agents]);
  const depCandidates = useMemo(() => allTasks.filter((item) => item.id !== task?.id), [allTasks, task?.id]);

  const toggleDep = (id: string) => {
    setDependsOn((cur) => (cur.includes(id) ? cur.filter((x) => x !== id) : [...cur, id]));
  };

  const save = async () => {
    if (busy || !canManage) return;
    const trimmed = title.trim();
    if (!trimmed) return;
    const a = splitActorValue(assignee);
    const r = splitActorValue(reviewer);
    setBusy(true);
    setFailure(null);
    try {
      if (!task) {
        const created = await createProjectTask(session.config, workspaceId, projectId, {
          title: trimmed,
          spec: spec.trim(),
          status,
          priority,
          ...(a.kind && a.id ? { assignee_kind: a.kind, assignee_id: a.id } : {}),
          ...(r.kind && r.id ? { reviewer_kind: r.kind, reviewer_id: r.id } : {}),
          ...(dependsOn.length > 0 ? { depends_on: dependsOn } : {}),
        });
        toast({ message: t("projects.tasks.created") });
        onSaved(created);
        return;
      }
      const updated = await updateProjectTask(
        session.config,
        workspaceId,
        projectId,
        task.id,
        {
          title: trimmed,
          spec: spec.trim(),
          status,
          priority,
          assignee_kind: a.kind,
          assignee_id: a.id,
          reviewer_kind: r.kind,
          reviewer_id: r.id,
          depends_on: dependsOn,
          branch: branch.trim(),
          pr_url: prUrl.trim(),
          result_summary: summary.trim(),
          blocked_reason: blockedReason.trim(),
        },
        task.version,
      );
      toast({ message: t("projects.tasks.saved") });
      onSaved(updated);
    } catch (error) {
      setFailure(error instanceof ApiFailure ? error : null);
    } finally {
      setBusy(false);
    }
  };

  const dispatch = async () => {
    if (!task || dispatching || !canManage) return;
    setDispatching(true);
    setFailure(null);
    try {
      const updated = await dispatchProjectTask(session.config, workspaceId, projectId, task.id, {
        ...(instruction.trim() ? { instruction: instruction.trim() } : {}),
      });
      toast({ message: t("projects.tasks.dispatched", { key: updated.key }) });
      setInstruction("");
      onSaved(updated);
    } catch (error) {
      setFailure(error instanceof ApiFailure ? error : null);
    } finally {
      setDispatching(false);
    }
  };

  const remove = async () => {
    if (!task || deleting) return;
    setDeleting(true);
    setFailure(null);
    try {
      await deleteProjectTask(session.config, workspaceId, projectId, task.id);
      toast({ message: t("projects.tasks.deleted") });
      setConfirmDelete(false);
      onDeleted(task.id);
    } catch (error) {
      setFailure(error instanceof ApiFailure ? error : null);
    } finally {
      setDeleting(false);
    }
  };

  const dirty = useMemo(() => {
    if (!task) return false;
    const origDeps = [...(task.depends_on ?? [])].sort().join(",");
    const curDeps = [...dependsOn].sort().join(",");
    return (
      title.trim() !== task.title ||
      spec.trim() !== (task.spec ?? "") ||
      status !== task.status ||
      priority !== task.priority ||
      assignee !== actorValue(task.assignee?.kind, task.assignee?.id) ||
      reviewer !== actorValue(task.reviewer?.kind, task.reviewer?.id) ||
      curDeps !== origDeps ||
      branch.trim() !== (task.branch ?? "") ||
      prUrl.trim() !== (task.pr_url ?? "") ||
      summary.trim() !== (task.result_summary ?? "") ||
      blockedReason.trim() !== (task.blocked_reason ?? "")
    );
  }, [assignee, blockedReason, branch, dependsOn, prUrl, priority, reviewer, spec, status, summary, task, title]);

  const canDispatch = Boolean(
    task &&
      canManage &&
      task.assignee?.kind === "agent" &&
      task.status !== "done" &&
      task.status !== "cancelled" &&
      task.blocked_by_count === 0,
  );

  return (
    <>
      <Sheet open={open} onOpenChange={(next) => { if (!next) onClose(); }}>
        <SheetContent side="right" aria-describedby={undefined} className="w-full gap-0 p-0 desk:w-[min(96vw,680px)]">
          <EditorSheetHeader
            parent={projectName}
            title={task ? `${task.key}` : t("projects.tasks.new")}
            action={
              task?.topic_id ? (
                <Button size="sm" variant="default" onClick={() => onOpenTopic(task.topic_id!)}>
                  <MessageSquare className="ic" aria-hidden="true" />
                  {t("projects.tasks.openExecution")}
                </Button>
              ) : undefined
            }
          />

          <div className="min-h-0 flex-1 overflow-y-auto overscroll-contain">
            <div className="sheet-form flex flex-col gap-5 px-5 pb-8 pt-5">
              <FormField label={t("projects.tasks.field.title")} htmlFor="task-title" required>
                <Input
                  id="task-title"
                  value={title}
                  disabled={!canManage}
                  maxLength={200}
                  placeholder={t("projects.tasks.field.titlePlaceholder")}
                  onChange={(e) => setTitle(e.target.value)}
                />
              </FormField>

              <div className="grid grid-cols-2 gap-3">
                <FormField label={t("projects.tasks.field.status")} htmlFor="task-status">
                  <Select value={status} disabled={!canManage} onValueChange={(v) => setStatus(v as ProjectTaskStatus)}>
                    <SelectTrigger id="task-status"><SelectValue /></SelectTrigger>
                    <SelectContent>
                      {PROJECT_TASK_STATUSES.map((st) => (
                        <SelectItem key={st} value={st}>{t(`projects.tasks.status.${st}`)}</SelectItem>
                      ))}
                    </SelectContent>
                  </Select>
                </FormField>

                <FormField label={t("projects.tasks.field.priority")} htmlFor="task-priority">
                  <Select value={priority} disabled={!canManage} onValueChange={(v) => setPriority(v as ProjectTaskPriority)}>
                    <SelectTrigger id="task-priority"><SelectValue /></SelectTrigger>
                    <SelectContent>
                      {PROJECT_TASK_PRIORITIES.map((p) => (
                        <SelectItem key={p} value={p}>{t(`projects.tasks.priority.${p}`)}</SelectItem>
                      ))}
                    </SelectContent>
                  </Select>
                </FormField>

                <FormField label={t("projects.tasks.field.assignee")} htmlFor="task-assignee">
                  <Select value={assignee} disabled={!canManage} onValueChange={setAssignee}>
                    <SelectTrigger id="task-assignee"><SelectValue /></SelectTrigger>
                    <SelectContent>
                      <SelectItem value={NONE}>{t("projects.tasks.field.unassigned")}</SelectItem>
                      {activeAgents.map((a) => (
                        <SelectItem key={a.id} value={`agent:${a.id}`}>{a.name}</SelectItem>
                      ))}
                      {members.map((m) => (
                        <SelectItem key={m.user_id} value={`user:${m.user_id}`}>{memberName(m)}</SelectItem>
                      ))}
                    </SelectContent>
                  </Select>
                </FormField>

                <FormField label={t("projects.tasks.field.reviewer")} htmlFor="task-reviewer">
                  <Select value={reviewer} disabled={!canManage} onValueChange={setReviewer}>
                    <SelectTrigger id="task-reviewer"><SelectValue /></SelectTrigger>
                    <SelectContent>
                      <SelectItem value={NONE}>{t("projects.tasks.field.unassigned")}</SelectItem>
                      {activeAgents.map((a) => (
                        <SelectItem key={a.id} value={`agent:${a.id}`}>{a.name}</SelectItem>
                      ))}
                      {members.map((m) => (
                        <SelectItem key={m.user_id} value={`user:${m.user_id}`}>{memberName(m)}</SelectItem>
                      ))}
                    </SelectContent>
                  </Select>
                </FormField>
              </div>

              <FormSection title={t("projects.tasks.field.spec")}>
                <RichTextInput
                  id="task-spec"
                  rows={5}
                  maxLength={20000}
                  value={spec}
                  disabled={!canManage}
                  onChange={setSpec}
                  placeholder={t("projects.tasks.field.specPlaceholder")}
                />
              </FormSection>

              {depCandidates.length > 0 ? (
                <FormSection title={t("projects.tasks.field.dependsOn")} count={dependsOn.length || undefined}>
                  <div className="flex flex-wrap gap-1.5">
                    {depCandidates.map((item) => {
                      const picked = dependsOn.includes(item.id);
                      return (
                        <button
                          key={item.id}
                          type="button"
                          disabled={!canManage}
                          aria-pressed={picked}
                          onClick={() => toggleDep(item.id)}
                          className={cn(
                            "inline-flex max-w-full items-center gap-1.5 rounded-pill border px-2.5 py-1 text-micro transition-colors",
                            picked
                              ? "border-brand bg-sage-100 text-ink"
                              : "border-line bg-surface text-ink-3 hover:border-sage-300 hover:text-ink",
                          )}
                        >
                          <TaskStatusIcon status={item.status} />
                          <span className="font-mono font-medium">{item.key}</span>
                          <span className="max-w-[160px] truncate">{item.title}</span>
                          {picked ? <Check className="h-3 w-3 text-brand" aria-hidden="true" /> : null}
                        </button>
                      );
                    })}
                  </div>
                </FormSection>
              ) : null}

              {task ? (
                <>
                  <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
                    <FormField label={t("projects.tasks.field.branch")} htmlFor="task-branch">
                      <div className="relative">
                        <GitBranch className="ic pointer-events-none absolute left-2.5 top-1/2 -translate-y-1/2 text-ink-4" aria-hidden="true" />
                        <Input
                          id="task-branch"
                          value={branch}
                          disabled={!canManage}
                          className="pl-8 font-mono text-mini"
                          onChange={(e) => setBranch(e.target.value)}
                        />
                      </div>
                    </FormField>

                    <FormField label={t("projects.tasks.field.prUrl")} htmlFor="task-pr">
                      <div className="flex items-center gap-1.5">
                        <div className="relative flex-1">
                          <GitPullRequest className="ic pointer-events-none absolute left-2.5 top-1/2 -translate-y-1/2 text-ink-4" aria-hidden="true" />
                          <Input
                            id="task-pr"
                            value={prUrl}
                            disabled={!canManage}
                            className="pl-8 font-mono text-mini"
                            onChange={(e) => setPrUrl(e.target.value)}
                          />
                        </div>
                        {prUrl ? (
                          <a
                            href={prUrl}
                            target="_blank"
                            rel="noreferrer noopener"
                            className="inline-flex size-9 flex-none items-center justify-center rounded-[10px] border border-line bg-surface text-ink-3 hover:border-sage-300 hover:text-ink"
                          >
                            <ArrowUpRight className="h-4 w-4" aria-hidden="true" />
                          </a>
                        ) : null}
                      </div>
                    </FormField>
                  </div>

                  {summary || canManage ? (
                    <FormField label={t("projects.tasks.field.summary")} htmlFor="task-summary">
                      <Input
                        id="task-summary"
                        value={summary}
                        disabled={!canManage}
                        onChange={(e) => setSummary(e.target.value)}
                      />
                    </FormField>
                  ) : null}

                  {status === "blocked" || blockedReason ? (
                    <FormField label={t("projects.tasks.field.blockedReason")} htmlFor="task-blocked">
                      <Input
                        id="task-blocked"
                        value={blockedReason}
                        disabled={!canManage}
                        onChange={(e) => setBlockedReason(e.target.value)}
                      />
                    </FormField>
                  ) : null}

                  {canDispatch ? (
                    <FormField label={t("projects.tasks.field.instruction")} htmlFor="task-instruction">
                      <Input
                        id="task-instruction"
                        value={instruction}
                        placeholder={t("projects.tasks.field.instructionPlaceholder")}
                        onChange={(e) => setInstruction(e.target.value)}
                      />
                    </FormField>
                  ) : null}

                  {task.topic_id && onOpenRun ? (
                    <ProjectTaskRuns
                      config={session.config}
                      topicId={task.topic_id}
                      stream={stream}
                      agents={agents}
                      members={members}
                      onOpenRun={onOpenRun}
                    />
                  ) : null}
                </>
              ) : null}

              {failure ? <ErrorNotice failure={failure} /> : null}
            </div>
          </div>

          <div className="flex flex-none flex-wrap items-center gap-2 border-t border-line bg-surface px-4 py-3 pb-[calc(0.75rem+var(--safe-bottom))] desk:px-5">
            {task && canManage ? (
              <Button variant="ghost" size="sm" className="text-err hover:bg-err-bg" onClick={() => setConfirmDelete(true)} disabled={busy || dispatching}>
                <Trash2 className="ic" aria-hidden="true" />
                {t("common.delete")}
              </Button>
            ) : null}
            <div className="ml-auto flex items-center gap-2">
              {canDispatch ? (
                <Button
                  variant="default"
                  title={dirty ? t("projects.tasks.saveBeforeDispatch") : undefined}
                  onClick={() => void dispatch()}
                  disabled={dispatching || busy || dirty}
                >
                  {dispatching ? <MosaicSpinner size={14} /> : <Play className="ic" aria-hidden="true" />}
                  {t(task?.topic_id ? "projects.tasks.redispatch" : "projects.tasks.dispatch")}
                </Button>
              ) : null}
              <Button onClick={onClose} disabled={busy || dispatching}>{t("common.cancel")}</Button>
              {canManage ? (
                <Button variant="primary" onClick={() => void save()} disabled={!title.trim() || busy || dispatching}>
                  {busy ? <MosaicSpinner size={14} /> : null}
                  {t("common.save")}
                </Button>
              ) : null}
            </div>
          </div>
        </SheetContent>
      </Sheet>

      <ConfirmDialog
        open={confirmDelete}
        onClose={() => setConfirmDelete(false)}
        parent={task?.key}
        title={t("projects.tasks.delete.title")}
        body={t("projects.tasks.delete.body", { title: task?.title ?? "" })}
        confirmLabel={t("common.delete")}
        danger
        busy={deleting}
        onConfirm={() => void remove()}
      />
    </>
  );
}
