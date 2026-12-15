import { useEffect, useMemo, useState } from "react";
import { ArrowLeft, Plus } from "lucide-react";

import { AutomationEditorSheet } from "@/components/automations/AutomationEditorSheet";
import { RunPanel } from "@/components/automations/RunPanel";
import { AutomationCard } from "@/components/console/widgets/AutomationWidget";
import { AutomationDetailPage } from "@/pages/AutomationDetailPage";
import { ModuleCreateCard, ModulePage } from "@/components/shell/ModulePage";
import { usePageCrumb } from "@/components/shell/AppShell";
import { Button } from "@/components/ui/button";
import { Segmented } from "@/components/ui/segmented";
import { Select, SelectContent, SelectGroup, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select";
import { useToast } from "@/components/ui/toast";
import { useWorkGroups } from "@/hooks/useCatalog";
import { useVisiblePolling } from "@/hooks/usePolling";
import { ApiFailure } from "@/lib/errors";
import { cn } from "@/lib/cn";
import { useFormat } from "@/lib/useFormat";
import { useI18n } from "@/lib/i18n";
import { navigate, replaceHash } from "@/lib/router";
import { useSession } from "@/lib/session";
import {
  duplicateWorkflow,
  listWorkflows,
  setWorkflowArchived,
  type Workflow,
} from "@/lib/workflows";

type Filter = "all" | "enabled" | "disabled";
type Sort = "updated" | "name" | "lastRun";

const byUpdated = (left: Workflow, right: Workflow) => Date.parse(right.updated_at) - Date.parse(left.updated_at);

/**
 * Automation module entry.
 *
 * A workflow detail is its own read-only page; the gallery keeps every recipe as a card and
 * `#/automations/new` opens the editor over it, so a refresh never loses the list behind a form.
 */
export function AutomationsPage({ id, groupId }: { id: string | null; groupId?: string }) {
  if (id && id !== "new") return <AutomationDetailPage workflowId={id} />;
  return <AutomationGallery groupId={groupId} creating={id === "new"} />;
}

function AutomationGallery({ groupId, creating }: { groupId?: string; creating: boolean }) {
  const { t } = useI18n();
  const session = useSession();
  const format = useFormat();
  const workspaceId = session.config.workspaceId ?? "";
  const groupsState = useWorkGroups(session.config);
  const [items, setItems] = useState<Workflow[]>([]);
  const [archivedItems, setArchivedItems] = useState<Workflow[]>([]);
  const [showArchived, setShowArchived] = useState(false);
  const [loading, setLoading] = useState(true);
  const [failure, setFailure] = useState<ApiFailure | null>(null);
  const [query, setQuery] = useState("");
  const [filter, setFilter] = useState<Filter>("all");
  const [groupFilter, setGroupFilter] = useState("all");
  const [sort, setSort] = useState<Sort>("updated");
  const [editorOpen, setEditorOpen] = useState(false);
  const [editingWorkflow, setEditingWorkflow] = useState<Workflow | null>(null);
  const [historyWorkflow, setHistoryWorkflow] = useState<Workflow | null>(null);
  const [duplicating, setDuplicating] = useState<string | null>(null);
  const [restoring, setRestoring] = useState<string | null>(null);
  const { toast } = useToast();

  // Both views are loaded together so the archive switch can show its count.
  const loadLists = () =>
    Promise.all([
      listWorkflows(session.config, workspaceId, groupId),
      listWorkflows(session.config, workspaceId, groupId, undefined, true),
    ]);

  const load = () => {
    if (!workspaceId) return;
    loadLists()
      .then(([live, archived]) => {
        setItems(live);
        setArchivedItems(archived);
        setFailure(null);
      })
      .catch((error) => setFailure(error instanceof ApiFailure ? error : null))
      .finally(() => setLoading(false));
  };

  useEffect(() => {
    let cancelled = false;
    setLoading(true);
    loadLists()
      .then(([live, archived]) => {
        if (cancelled) return;
        setItems(live);
        setArchivedItems(archived);
        setFailure(null);
      })
      .catch((error) => {
        if (!cancelled) setFailure(error instanceof ApiFailure ? error : null);
      })
      .finally(() => {
        if (!cancelled) setLoading(false);
      });
    return () => {
      cancelled = true;
    };
  }, [session.config, workspaceId, groupId]);

  // `#/automations/new` opens the editor over the gallery instead of a separate page.
  useEffect(() => {
    if (creating) setEditorOpen(true);
  }, [creating]);

  const hasActiveRun = items.some((item) =>
    item.last_run_status === "queued" || item.last_run_status === "running" || item.last_run_status === "waiting",
  );
  useVisiblePolling(load, !showArchived && hasActiveRun, 4000);

  const group = groupsState.data?.find((item) => item.id === groupId);
  usePageCrumb(group ? [group.name] : null);
  const isAdmin = session.role === "admin" || session.role === "superadmin";
  const copyable = (item: Workflow) => {
    if (!item.work_group_id) return true;
    const owner = groupsState.data?.find((entry) => entry.id === item.work_group_id);
    return Boolean(owner && (owner.created_by === session.user?.id || isAdmin));
  };

  const duplicate = async (item: Workflow) => {
    setDuplicating(item.id);
    try {
      const copy = await duplicateWorkflow(session.config, workspaceId, item.id);
      toast({ message: t("common.duplicateDone", { name: copy.name }) });
      load();
    } catch (error) {
      const failure = error instanceof ApiFailure ? error : null;
      const message = failure
        ? failure.details.reason === "agent_unavailable" || failure.details.reason === "handoff_target_not_in_roster"
          ? t("automation.duplicate.agentUnavailable")
          : t(failure.messageKey)
        : t("error.internal_error");
      toast({ message, tone: "error" });
    } finally {
      setDuplicating(null);
    }
  };

  const counts = useMemo(
    () => ({
      all: items.length,
      enabled: items.filter((item) => item.enabled).length,
      disabled: items.filter((item) => !item.enabled).length,
    }),
    [items],
  );

  const canManage = (item: Workflow) =>
    item.created_by === session.user?.id || session.can("collab.automation.manage");

  /** Restoring from the archived card keeps the user where they are; the list reloads behind it. */
  const restore = async (item: Workflow) => {
    setRestoring(item.id);
    try {
      await setWorkflowArchived(session.config, workspaceId, item.id, false);
      toast({ message: t("automation.restore.done", { name: item.name }) });
      load();
    } catch (error) {
      const failure = error instanceof ApiFailure ? error : null;
      toast({ message: failure ? t(failure.messageKey) : t("error.internal_error"), tone: "error" });
    } finally {
      setRestoring(null);
    }
  };

  const groupNameOf = (item: Workflow) =>
    groupsState.data?.find((entry) => entry.id === item.work_group_id)?.name ?? item.work_group_name ?? "";

  const list = showArchived ? archivedItems : items;

  const visible = useMemo(() => {
    const keyword = query.trim().toLowerCase();
    return list
      .filter((item) => {
        if (showArchived) return true;
        if (filter === "enabled") return item.enabled;
        if (filter === "disabled") return !item.enabled;
        return true;
      })
      .filter((item) => (groupFilter === "all" ? true : item.work_group_id === groupFilter))
      .filter((item) =>
        keyword
          ? [item.name, item.description, groupNameOf(item)].some((value) => value.toLowerCase().includes(keyword))
          : true,
      )
      .sort((left, right) => {
        if (sort === "name") return left.name.localeCompare(right.name, format.locale);
        if (sort === "lastRun")
          return (Date.parse(right.last_run_at ?? "") || 0) - (Date.parse(left.last_run_at ?? "") || 0) || byUpdated(left, right);
        return byUpdated(left, right);
      });
  }, [list, showArchived, filter, groupFilter, query, sort, groupsState.data, format.locale]);

  const backToGallery = () => replaceHash(groupId ? `automations?group=${groupId}` : "automations");

  const closeEditor = () => {
    setEditorOpen(false);
    setEditingWorkflow(null);
    if (creating) backToGallery();
  };

  const openNew = () => {
    setEditingWorkflow(null);
    setEditorOpen(true);
  };

  return (
    <>
      <ModulePage
        search={{ value: query, onChange: setQuery, placeholder: t("automation.search") }}
        sort={{
          value: sort,
          onChange: (next) => setSort(next as Sort),
          label: t("module.sort.label"),
          options: [
            { value: "updated", label: t("module.sort.updated") },
            { value: "name", label: t("module.sort.name") },
            { value: "lastRun", label: t("module.sort.lastRun") },
          ],
        }}
        moduleKey={groupId ? `automations-${groupId}` : "automations"}
        filters={
          <>
            {showArchived ? null : (
              <Segmented<Filter>
                value={filter}
                onValueChange={setFilter}
                label={t("automation.filter.label")}
                options={[
                  { value: "all", label: t("automation.filter.all", { count: counts.all }) },
                  { value: "enabled", label: t("automation.filter.enabled", { count: counts.enabled }) },
                  { value: "disabled", label: t("automation.filter.disabled", { count: counts.disabled }) },
                ]}
              />
            )}
            {showArchived || archivedItems.length > 0 ? (
              <button
                type="button"
                onClick={() => {
                  setShowArchived((value) => !value);
                  setFilter("all");
                  setGroupFilter("all");
                  setQuery("");
                }}
                aria-pressed={showArchived}
                className={cn(
                  "h-8 flex-none rounded-sm border px-2.5 text-tiny transition-colors duration-150",
                  showArchived
                    ? "border-brand bg-brand-solid text-on-brand"
                    : "border-line bg-surface text-ink-2 hover:border-line-2 hover:text-ink",
                )}
              >
                {t("automation.filter.archived")}
                <span className="ml-1 font-mono text-micro">{archivedItems.length}</span>
              </button>
            ) : null}
            {!groupId ? (
              <Select value={groupFilter} onValueChange={setGroupFilter}>
                <SelectTrigger
                  aria-label={t("automation.filter.group")}
                  className="h-[30px] w-[150px] flex-none text-mini"
                >
                  <SelectValue />
                </SelectTrigger>
                <SelectContent>
                  <SelectGroup>
                    <SelectItem value="all">{t("automation.filter.allGroups")}</SelectItem>
                    {(groupsState.data ?? []).map((group) => (
                      <SelectItem key={group.id} value={group.id}>
                        {group.name}
                      </SelectItem>
                    ))}
                  </SelectGroup>
                </SelectContent>
              </Select>
            ) : null}
          </>
        }
        actions={
          <>
            {group ? (
              <Button size="sm" onClick={() => navigate("automations")}>
                <ArrowLeft className="ic" aria-hidden="true" />
                {t("automation.back")}
              </Button>
            ) : null}
            <Button variant="primary" onClick={openNew}>
              <Plus className="ic" aria-hidden="true" />
              {t("automation.new")}
            </Button>
          </>
        }
        failure={failure}
        onRetry={load}
        loading={loading}
        total={list.length}
        visible={visible.length}
        empty={
          showArchived
            ? {
                title: t("automation.archivedEmpty.title"),
                prop: "box",
                expression: "idle",
                action: (
                  <Button size="sm" onClick={() => setShowArchived(false)}>
                    {t("automation.archivedEmpty.back")}
                  </Button>
                ),
              }
            : {
                title: t("automation.empty.title"),
                prop: "spark",
                expression: "happy",
                action: (
                  <Button variant="primary" size="sm" onClick={openNew}>
                    <Plus className="ic" aria-hidden="true" />
                    {t("automation.empty.cta")}
                  </Button>
                ),
              }
        }
        noMatch={{
          title: t("automation.noMatch.title"),
          action: (
            <Button
              size="sm"
              onClick={() => {
                setFilter("all");
                setGroupFilter("all");
                setQuery("");
              }}
            >
              {t("automation.noMatch.clear")}
            </Button>
          ),
        }}
        create={
          !showArchived && filter === "all" && groupFilter === "all" && !query ? (
            <ModuleCreateCard
              title={t("automation.newCard.title")}
              body={t("automation.newCard.body")}
              action={t("automation.new")}
              onClick={openNew}
            />
          ) : undefined
        }
      >
        {visible.map((item) => (
          <AutomationCard
            key={item.id}
            workflow={item}
            groupName={!groupId ? groupNameOf(item) : undefined}
            canManage={canManage(item)}
            canCopy={copyable(item)}
            duplicating={duplicating === item.id}
            restoring={restoring === item.id}
            onEdit={() => {
              setEditingWorkflow(item);
              setEditorOpen(true);
            }}
            onDuplicate={() => void duplicate(item)}
            onRestore={() => void restore(item)}
            onOpenHistory={() => setHistoryWorkflow(item)}
            onReload={load}
          />
        ))}
      </ModulePage>

      <RunPanel
        key={historyWorkflow?.id ?? "closed"}
        open={Boolean(historyWorkflow)}
        onClose={() => {
          setHistoryWorkflow(null);
          load();
        }}
        config={session.config}
        workflowId={historyWorkflow?.id ?? ""}
        canManage={historyWorkflow ? canManage(historyWorkflow) : false}
        workflowName={historyWorkflow?.name || t("automation.title")}
      />

      <AutomationEditorSheet
        open={editorOpen}
        workflow={editingWorkflow}
        groupId={groupId}
        onClose={closeEditor}
        onSaved={(saved) => {
          const wasEditing = Boolean(editingWorkflow);
          setEditorOpen(false);
          setEditingWorkflow(null);
          if (wasEditing) {
            load();
          } else {
            replaceHash(`automations/${saved.id}`);
          }
        }}
        onDeleted={() => {
          setEditorOpen(false);
          setEditingWorkflow(null);
          load();
        }}
      />
    </>
  );
}
