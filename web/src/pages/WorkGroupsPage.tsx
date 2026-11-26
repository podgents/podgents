import { useMemo, useState } from "react";
import { Plus } from "lucide-react";

import { WorkGroupCard } from "@/components/console/widgets/OrgWidgets";
import { GroupEditorSheet } from "@/components/groups/GroupEditorSheet";
import { ModuleCreateCard, ModulePage } from "@/components/shell/ModulePage";
import { NewTopicEntry } from "@/components/shell/NewTopicButton";
import { Button } from "@/components/ui/button";
import { Segmented } from "@/components/ui/segmented";
import { useAgents, useWorkGroups } from "@/hooks/useCatalog";
import { duplicateWorkGroup, setWorkGroupArchived, type WorkGroup } from "@/lib/catalog";
import { cn } from "@/lib/cn";
import { useFormat } from "@/lib/useFormat";
import { useI18n } from "@/lib/i18n";
import { navigate } from "@/lib/router";
import { useSession } from "@/lib/session";
import { ApiFailure } from "@/lib/errors";
import { useToast } from "@/components/ui/toast";

type Filter = "all" | "mine";
type Sort = "updated" | "name" | "members";

const byUpdated = (left: WorkGroup, right: WorkGroup) => Date.parse(right.updated_at) - Date.parse(left.updated_at);

/**
 * Work group list.
 *
 * Each tile is one group at a glance: who is in it, who takes the first message, how many routing
 * reaches and whether a member is currently unavailable. The rules themselves live on the detail page.
 */
export function WorkGroupsPage() {
  const { t } = useI18n();
  const session = useSession();
  const format = useFormat();
  const groupsState = useWorkGroups(session.config);
  const archivedState = useWorkGroups(session.config, true);
  const agentsState = useAgents(session.config);
  const [filter, setFilter] = useState<Filter>("all");
  const [sort, setSort] = useState<Sort>("updated");
  const [query, setQuery] = useState("");
  const [creating, setCreating] = useState(false);
  const [editingGroup, setEditingGroup] = useState<WorkGroup | null>(null);
  const [topicGroupId, setTopicGroupId] = useState<string | null>(null);
  const [duplicating, setDuplicating] = useState<string | null>(null);
  const [showArchived, setShowArchived] = useState(false);
  const [restoring, setRestoring] = useState<string | null>(null);
  const { toast } = useToast();

  const archived = archivedState.data ?? [];
  const groups = (showArchived ? archivedState.data : groupsState.data) ?? [];
  const state = showArchived ? archivedState : groupsState;
  const myId = session.user?.id;
  const mine = useMemo(() => groups.filter((group) => group.created_by === myId).length, [groups, myId]);

  const duplicate = async (group: WorkGroup) => {
    setDuplicating(group.id);
    try {
      const copy = await duplicateWorkGroup(session.config, session.config.workspaceId ?? "", group.id);
      toast({
        message: copy.skipped_rules
          ? t("groups.duplicate.skipped", { name: copy.name, count: copy.skipped_rules })
          : t("common.duplicateDone", { name: copy.name }),
      });
      groupsState.reload();
    } catch (error) {
      const failure = error instanceof ApiFailure ? error : null;
      const message = failure
        ? failure.code === "agent_usage_denied" ||
          failure.details.reason === "agent_disabled" ||
          failure.details.reason === "agent_deleted"
          ? t("groups.duplicate.agentUnavailable")
          : t(failure.messageKey)
        : t("error.internal_error");
      toast({ message, tone: "error" });
    } finally {
      setDuplicating(null);
    }
  };

  const canManage = (group: WorkGroup) =>
    group.created_by === session.user?.id || session.can("collab.work_group.manage");

  /** Restoring from the archived card keeps the user where they are; both views reload behind it. */
  const restore = async (group: WorkGroup) => {
    setRestoring(group.id);
    try {
      await setWorkGroupArchived(session.config, session.config.workspaceId ?? "", group.id, false);
      toast({ message: t("groups.restore.done", { name: group.name }) });
      groupsState.reload();
      archivedState.reload();
    } catch (error) {
      const failure = error instanceof ApiFailure ? error : null;
      toast({ message: failure ? t(failure.messageKey) : t("error.internal_error"), tone: "error" });
    } finally {
      setRestoring(null);
    }
  };

  const visible = useMemo(() => {
    const keyword = query.trim().toLowerCase();
    return groups
      .filter((group) => (showArchived || filter !== "mine" ? true : group.created_by === myId))
      .filter((group) =>
        keyword
          ? [group.name, group.description ?? "", ...group.members.map((member) => member.name)].some((value) =>
              value.toLowerCase().includes(keyword),
            )
          : true,
      )
      .sort((left, right) => {
        if (sort === "name") return left.name.localeCompare(right.name, format.locale);
        if (sort === "members") return right.members.length - left.members.length || byUpdated(left, right);
        return byUpdated(left, right);
      });
  }, [groups, showArchived, filter, myId, query, sort, format.locale]);

  return (
    <>
      <ModulePage
        search={{ value: query, onChange: setQuery, placeholder: t("groups.search") }}
        sort={{
          value: sort,
          onChange: (next) => setSort(next as Sort),
          label: t("module.sort.label"),
          options: [
            { value: "updated", label: t("module.sort.updated") },
            { value: "name", label: t("module.sort.name") },
            { value: "members", label: t("module.sort.members") },
          ],
        }}
        moduleKey="groups"
        filters={
          <>
            {showArchived ? null : (
              <Segmented<Filter>
                value={filter}
                onValueChange={setFilter}
                label={t("groups.filter.label")}
                options={[
                  { value: "all", label: t("groups.filter.all", { count: groups.length }) },
                  { value: "mine", label: t("groups.filter.mine", { count: mine }) },
                ]}
              />
            )}
            {showArchived || archived.length > 0 ? (
              <button
                type="button"
                onClick={() => {
                  setShowArchived((value) => !value);
                  setFilter("all");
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
                {t("groups.filter.archived")}
                <span className="ml-1 font-mono text-micro">{archived.length}</span>
              </button>
            ) : null}
          </>
        }
        actions={
          <Button variant="primary" onClick={() => setCreating(true)}>
            <Plus className="ic" aria-hidden="true" />
            {t("groups.new")}
          </Button>
        }
        failure={state.failure}
        onRetry={() => {
          groupsState.reload();
          archivedState.reload();
        }}
        loading={state.loading}
        total={groups.length}
        visible={visible.length}
        empty={
          showArchived
            ? {
                title: t("groups.archivedEmpty.title"),
                prop: "bubble",
                expression: "idle",
                action: (
                  <Button size="sm" onClick={() => setShowArchived(false)}>
                    {t("groups.archivedEmpty.back")}
                  </Button>
                ),
              }
            : {
                title: t("groups.empty.title"),
                prop: "bubble",
                expression: "happy",
                action: (
                  <Button variant="primary" size="sm" onClick={() => setCreating(true)}>
                    <Plus className="ic" aria-hidden="true" />
                    {t("groups.new")}
                  </Button>
                ),
              }
        }
        noMatch={{
          title: t("groups.noMatch"),
          action: (
            <Button
              size="sm"
              onClick={() => {
                setFilter("all");
                setQuery("");
              }}
            >
              {t("groups.noMatch.clear")}
            </Button>
          ),
        }}
        create={
          // The closing "new" tile only belongs to the unfiltered view, like the agent list.
          !showArchived && filter === "all" && !query ? (
            <ModuleCreateCard
              title={t("groups.newCard.title")}
              body={t("groups.newCard.body")}
              action={t("groups.new")}
              onClick={() => setCreating(true)}
            />
          ) : undefined
        }
      >
        {visible.map((group) => (
          <WorkGroupCard
            key={group.id}
            group={group}
            updated={format.relative(group.updated_at)}
            duplicating={duplicating === group.id}
            restoring={restoring === group.id}
            canManage={canManage(group)}
            copyable={group.members.every((member) => member.available)}
            onEdit={() => setEditingGroup(group)}
            onRestore={() => void restore(group)}
            onDuplicate={() => void duplicate(group)}
            onNewTopic={() => setTopicGroupId(group.id)}
          />
        ))}
      </ModulePage>

      <GroupEditorSheet
        open={creating || Boolean(editingGroup)}
        group={editingGroup}
        agents={agentsState.data ?? []}
        onClose={() => {
          setCreating(false);
          setEditingGroup(null);
        }}
        onSaved={(saved) => {
          const wasEditing = Boolean(editingGroup);
          setCreating(false);
          setEditingGroup(null);
          groupsState.reload();
          if (!wasEditing) {
            navigate(`groups/${saved.id}`);
          }
        }}
        onDeleted={() => {
          setCreating(false);
          setEditingGroup(null);
          groupsState.reload();
        }}
      />

      {topicGroupId ? (
        <NewTopicEntry groupId={topicGroupId} onClose={() => setTopicGroupId(null)} />
      ) : null}
    </>
  );
}
