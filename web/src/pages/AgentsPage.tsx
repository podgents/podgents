import { useMemo, useState } from "react";
import { Plus } from "lucide-react";

import { AgentCreateSheet } from "@/components/agents/AgentCreateSheet";
import { AgentCard } from "@/components/console/widgets/AgentWidget";
import { ModuleCreateCard, ModulePage } from "@/components/shell/ModulePage";
import { NewTopicEntry } from "@/components/shell/NewTopicButton";
import { AutoLoadMore } from "@/components/ui/auto-load-more";
import { Button } from "@/components/ui/button";
import { Segmented } from "@/components/ui/segmented";
import { useAgents, useAgentsPaged, useMachines } from "@/hooks/useCatalog";
import { useWorkspaceAgentRuns } from "@/hooks/useAgentActivity";
import { useMembers } from "@/hooks/useMembers";
import { duplicateAgent, setAgentArchived, type Agent } from "@/lib/catalog";
import { ApiFailure } from "@/lib/errors";
import { useToast } from "@/components/ui/toast";
import type { StatsBreakdownRow } from "@/lib/stats";
import { useI18n } from "@/lib/i18n";
import { useSession } from "@/lib/session";
import { memberName } from "@/components/settings/shared";
import { cn } from "@/lib/cn";

type Filter = "all" | "bot" | "mine" | "public" | "private";
type Sort = "updated" | "name" | "weekRuns" | "status";

const byUpdated = (left: Agent, right: Agent) => Date.parse(right.updated_at) - Date.parse(left.updated_at);

/**
 * Agent list.
 *
 * Each record is a portrait of one agent: identity and what it is doing now.
 * Only facts from the catalog and the stats contract are shown.
 */
export function AgentsPage() {
  const { t, locale } = useI18n();
  const session = useSession();
  const [filter, setFilter] = useState<Filter>("all");
  const [sort, setSort] = useState<Sort>("updated");
  const [query, setQuery] = useState("");
  const [creating, setCreating] = useState(false);
  const { toast } = useToast();
  /** Archived agents are set aside, not gone: their own view keeps them one click away. */
  const [showArchived, setShowArchived] = useState(false);
  /** Client-side search, filters and sorts need every record, not just the current window. */
  const needsFullSet = filter !== "all" || sort !== "updated" || Boolean(query.trim());
  const agentState = useAgentsPaged(session.config, showArchived);
  const fullAgentState = useAgents(session.config, needsFullSet, showArchived);
  const archivedTotal = agentState.counts.archived ?? 0;
  const machineState = useMachines(session.config);
  const weekState = useWorkspaceAgentRuns(session.config);
  const { members } = useMembers(session.config);

  const agents = needsFullSet ? (fullAgentState.data ?? agentState.items) : agentState.items;
  const machines = machineState.data;
  const myId = session.user?.id;

  const weekByAgent = useMemo(() => {
    const map = new Map<string, StatsBreakdownRow>();
    for (const row of weekState.data?.rows ?? []) map.set(row.key, row);
    return map;
  }, [weekState.data]);

  const creatorName = (userId: string) => {
    const member = members.find((item) => item.user_id === userId);
    return member ? memberName(member) : userId.slice(0, 8);
  };

  // Server-declared totals label the filters even while only the first window is loaded.
  const counts = useMemo(
    () => ({
      all: agentState.counts.all ?? agents.length,
      bot: agentState.counts.bot ?? agents.filter((agent) => Boolean(agent.bot?.enabled)).length,
      mine: agentState.counts.mine ?? agents.filter((agent) => agent.created_by === myId).length,
      public: agentState.counts.public ?? agents.filter((agent) => agent.public).length,
      private: agentState.counts.private ?? agents.filter((agent) => !agent.public).length,
    }),
    [agentState.counts, agents, myId],
  );

  /** Restore happens from the archived card itself; the row keeps its place until the list reloads. */
  const [restoring, setRestoring] = useState<string | null>(null);
  const [duplicating, setDuplicating] = useState<string | null>(null);
  const [chatAgentId, setChatAgentId] = useState<string | null>(null);
  const restore = async (agent: Agent) => {
    setRestoring(agent.id);
    try {
      await setAgentArchived(session.config, session.config.workspaceId ?? "", agent.id, false);
      toast({ message: t("agent.restore.done") });
      agentState.reload();
      fullAgentState.reload();
    } catch (error) {
      const failure = error instanceof ApiFailure ? error : null;
      toast({ message: failure ? t(failure.messageKey) : t("error.internal_error"), tone: "error" });
    } finally {
      setRestoring(null);
    }
  };

  const duplicate = async (agent: Agent) => {
    setDuplicating(agent.id);
    try {
      const copy = await duplicateAgent(session.config, session.config.workspaceId ?? "", agent.id);
      toast({ message: t("common.duplicateDone", { name: copy.name }) });
      agentState.reload();
      fullAgentState.reload();
    } catch (error) {
      const failure = error instanceof ApiFailure ? error : null;
      toast({ message: failure ? t(failure.messageKey) : t("error.internal_error"), tone: "error" });
    } finally {
      setDuplicating(null);
    }
  };

  const statusRank = (agent: Agent) => {
    if (!agent.enabled) return 4;
    if (agent.runtime?.blockers.length) return 0;
    const state =
      machines?.find((machine) => machine.id === agent.machine_id)?.daemon_state ??
      agent.runtime?.machine_state;
    if (state === "offline") return 1;
    if (state === "online") return 3;
    return 2;
  };

  const visible = useMemo(() => {
    const keyword = query.trim().toLowerCase();
    return agents
      .filter((agent) => {
        if (filter === "bot") return Boolean(agent.bot?.enabled);
        if (filter === "mine") return agent.created_by === myId;
        if (filter === "public") return agent.public;
        if (filter === "private") return !agent.public;
        return true;
      })
      .filter((agent) => {
        if (!keyword) return true;
        const machine = machines?.find((item) => item.id === agent.machine_id);
        return [
          agent.name,
          agent.description ?? "",
          agent.model ?? "",
          agent.tool,
          creatorName(agent.created_by),
          machine?.name ?? "",
        ].some((value) => value.toLowerCase().includes(keyword));
      })
      .sort((left, right) => {
        if (sort === "name") return left.name.localeCompare(right.name, locale);
        if (sort === "weekRuns")
          return (weekByAgent.get(right.id)?.runs ?? -1) - (weekByAgent.get(left.id)?.runs ?? -1) || byUpdated(left, right);
        if (sort === "status") return statusRank(left) - statusRank(right) || byUpdated(left, right);
        return byUpdated(left, right);
      });
  }, [agents, filter, myId, query, sort, locale, machines, weekByAgent]);

  return (
    <>
      <ModulePage
        search={{ value: query, onChange: setQuery, placeholder: t("agents.search") }}
        filters={
          <>
            <Segmented<Filter>
              value={filter}
              onValueChange={setFilter}
              label={t("agents.filter.label")}
              options={[
                { value: "all", label: t("agents.filter.all", { count: counts.all }) },
                { value: "bot", label: t("agents.filter.bot", { count: counts.bot }) },
                { value: "mine", label: t("agents.filter.mine", { count: counts.mine }) },
                { value: "public", label: t("agents.filter.public", { count: counts.public }) },
                { value: "private", label: t("agents.filter.private", { count: counts.private }) },
              ]}
            />
            {showArchived || archivedTotal > 0 ? (
              <button
                type="button"
                onClick={() => {
                  setShowArchived((value) => !value);
                  setFilter("all");
                  setSort("updated");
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
                {t("agents.filter.archived")}
                <span className="ml-1 font-mono text-micro">{archivedTotal}</span>
              </button>
            ) : null}
          </>
        }
        sort={{
          value: sort,
          onChange: (next) => setSort(next as Sort),
          label: t("module.sort.label"),
          options: [
            { value: "updated", label: t("module.sort.updated") },
            { value: "name", label: t("module.sort.name") },
            { value: "weekRuns", label: t("module.sort.weekRuns") },
            { value: "status", label: t("module.sort.status") },
          ],
        }}
        moduleKey="agents"
        actions={
          <Button variant="primary" onClick={() => setCreating(true)}>
            <Plus className="ic" aria-hidden="true" />
            {t("agents.new")}
          </Button>
        }
        failure={needsFullSet ? (fullAgentState.failure ?? agentState.failure) : agentState.failure}
        onRetry={() => {
          agentState.reload();
          fullAgentState.reload();
        }}
        loading={needsFullSet ? fullAgentState.loading && agents.length === 0 : agentState.loading}
        total={counts.all}
        visible={needsFullSet && !fullAgentState.data ? counts.all : visible.length}
        empty={
          showArchived
            ? {
                title: t("agents.archivedEmpty.title"),
                prop: "box",
                expression: "idle",
                action: (
                  <Button size="sm" onClick={() => setShowArchived(false)}>
                    {t("agents.archivedEmpty.back")}
                  </Button>
                ),
              }
            : {
                title: t("agents.empty.title"),
                prop: "plug",
                expression: "idle",
                action: (
                  <Button variant="primary" size="sm" onClick={() => setCreating(true)}>
                    <Plus className="ic" aria-hidden="true" />
                    {t("agents.new")}
                  </Button>
                ),
              }
        }
        noMatch={{
          title: t("agents.filterEmpty.title"),
          action: (
            <Button
              size="sm"
              onClick={() => {
                setFilter("all");
                setQuery("");
              }}
            >
              {t("agents.filterEmpty.reset")}
            </Button>
          ),
        }}
        create={
          !showArchived && filter === "all" && !query ? (
            <ModuleCreateCard
              title={t("agents.newCard.title")}
              body={t("agents.newCard.body")}
              action={t("agents.new")}
              onClick={() => setCreating(true)}
            />
          ) : undefined
        }
        more={
          <AutoLoadMore
            hasMore={agentState.hasMore && !needsFullSet}
            loading={agentState.loadingMore}
            onLoadMore={agentState.loadMore}
          />
        }
      >
        {visible.map((agent) => {
          const machine = machines?.find((item) => item.id === agent.machine_id);
          return (
            <AgentCard
              key={agent.id}
              agent={agent}
              creator={creatorName(agent.created_by)}
              machineName={machine?.name}
              machineState={machine?.daemon_state}
              week={weekByAgent.get(agent.id)}
              restoring={restoring === agent.id}
              duplicating={duplicating === agent.id}
              // Same rule as the console: the creator, or a role that manages every agent.
              canRestore={agent.created_by === myId || session.can("workspace.agent.manage_any")}
              onRestore={() => void restore(agent)}
              onDuplicate={() => void duplicate(agent)}
              onStartTopic={() => setChatAgentId(agent.id)}
            />
          );
        })}
      </ModulePage>

      <AgentCreateSheet open={creating} onClose={() => setCreating(false)} />
      {chatAgentId ? <NewTopicEntry agentId={chatAgentId} onClose={() => setChatAgentId(null)} /> : null}
    </>
  );
}
