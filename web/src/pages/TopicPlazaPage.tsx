import {
  useCallback,
  useEffect,
  useMemo,
  useRef,
  useState,
  type CSSProperties,
  type DragEvent,
} from "react";
import { ArrowLeft, ChevronLeft, ChevronRight, Folder, Search, X } from "lucide-react";

import { ErrorNotice } from "@/components/ErrorNotice";
import { EmptyState } from "@/components/EmptyState";
import { MosaicSpinner } from "@/components/gent/MosaicSpinner";
import { TopicStatusIcon } from "@/components/projects/TopicStatusIcon";
import { memberName } from "@/components/settings/shared";
import { PlazaCard, type PlazaMemberMeta } from "@/components/topics/PlazaCard";
import { PlazaPeekSheet } from "@/components/topics/PlazaPeekSheet";
import { Button } from "@/components/ui/button";
import { SidebarTrigger } from "@/components/ui/sidebar";
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select";
import { StatePanel } from "@/components/ui/state-panel";
import { useToast } from "@/components/ui/toast";
import { useAgents, useProjects } from "@/hooks/useCatalog";
import { useEventStream, useMeta } from "@/hooks/useControlPlane";
import { useMembers } from "@/hooks/useMembers";
import { useMinimumVisible } from "@/hooks/useMinimumVisible";
import { cn } from "@/lib/cn";
import { listTopics, updateTopic, type Topic, type TopicStatus } from "@/lib/conversation";
import { ApiFailure } from "@/lib/errors";
import { useI18n } from "@/lib/i18n";
import { errorReasonKey } from "@/lib/messages";
import { navigate } from "@/lib/router";
import { useSession } from "@/lib/session";
import { eventStreamStallTimeoutMs } from "@/lib/streamHealth";
import {
  canManagePlazaTopic,
  DEFAULT_PLAZA_FILTERS,
  filterPlazaTopics,
  groupPlazaTopics,
  PLAZA_ALL_LANES,
  PLAZA_PRIMARY_LANES,
  type PlazaFilterState,
  type PlazaScope,
} from "@/lib/topicPlaza";
import { useUnread } from "@/providers/unread";

const PLAZA_PAGE_SIZE = 200;
const SCOPE_OPTIONS: readonly PlazaScope[] = ["public", "mine", "all"];

/**
 * Topic Plaza Kanban page (`#/topics/plaza`).
 *
 * Secondary view under Topics focused on workspace-wide collaboration: defaults to all public
 * workspace topics grouped into interactive status lanes with drag-and-drop transitions,
 * live agent indicators, and a slide-over quick-peek drawer.
 */
export function TopicPlazaPage() {
  const { t } = useI18n();
  const session = useSession();
  const { toast } = useToast();
  const metaState = useMeta(session.config);
  const stream = useEventStream(
    session.config,
    Boolean(session.config.workspaceId && session.config.token),
    { stallTimeoutMs: eventStreamStallTimeoutMs(metaState.meta) },
  );

  const [filters, setFilters] = useState<PlazaFilterState>(DEFAULT_PLAZA_FILTERS);
  const [topics, setTopics] = useState<Topic[]>([]);
  const [loading, setLoading] = useState(false);
  const [loadingMore, setLoadingMore] = useState(false);
  const [hasMore, setHasMore] = useState(false);
  const [failure, setFailure] = useState<ApiFailure | null>(null);
  const nextCursorRef = useRef<string | null>(null);
  const requestRef = useRef(0);
  const streamCursorRef = useRef(0);

  const [cancelledOpen, setCancelledOpen] = useState(false);
  const [peekTopicId, setPeekTopicId] = useState<string | null>(null);
  const [draggingId, setDraggingId] = useState<string | null>(null);
  const [dropLane, setDropLane] = useState<TopicStatus | null>(null);
  const [landedId, setLandedId] = useState<string | null>(null);
  const [celebrateId, setCelebrateId] = useState<string | null>(null);
  const [mobileLane, setMobileLane] = useState<TopicStatus>("todo");
  const laneRefs = useRef<Partial<Record<TopicStatus, HTMLElement | null>>>({});
  const landedTimerRef = useRef<number | null>(null);
  const celebrateTimerRef = useRef<number | null>(null);

  useEffect(() => {
    return () => {
      if (landedTimerRef.current !== null) window.clearTimeout(landedTimerRef.current);
      if (celebrateTimerRef.current !== null) window.clearTimeout(celebrateTimerRef.current);
    };
  }, []);

  const agentsState = useAgents(session.config);
  const projectsState = useProjects(session.config);
  const archivedProjectsState = useProjects(session.config, true);
  const { members } = useMembers(session.config);
  const { observe: observeTopics } = useUnread();

  const currentUserId = session.user?.id ?? null;
  const serverVisibility = filters.scope === "public" ? "public" : undefined;
  const serverParticipantId = filters.scope === "mine" && currentUserId ? currentUserId : undefined;

  const reload = useCallback(async () => {
    if (!session.config.workspaceId || !session.config.token) return;
    const request = ++requestRef.current;
    setLoading(true);
    try {
      const page = await listTopics(session.config, {
        limit: PLAZA_PAGE_SIZE,
        archived: false,
        visibility: serverVisibility,
        participant_id: serverParticipantId,
      });
      if (request !== requestRef.current) return;
      setTopics(page.items);
      setHasMore(page.has_more);
      nextCursorRef.current = page.next_cursor ?? null;
      setFailure(null);
    } catch (error) {
      if (request !== requestRef.current) return;
      setFailure(error instanceof ApiFailure ? error : null);
    } finally {
      if (request === requestRef.current) setLoading(false);
    }
  }, [session.config.baseUrl, session.config.workspaceId, session.config.token, serverVisibility, serverParticipantId]);

  const loadMore = useCallback(async () => {
    const cursor = nextCursorRef.current;
    if (!cursor || !session.config.workspaceId || !session.config.token || loadingMore) return;
    const request = requestRef.current;
    setLoadingMore(true);
    try {
      const page = await listTopics(session.config, {
        limit: PLAZA_PAGE_SIZE,
        archived: false,
        visibility: serverVisibility,
        participant_id: serverParticipantId,
        cursor,
      });
      if (request !== requestRef.current) return;
      setTopics((current) => {
        const seen = new Set(current.map((item) => item.id));
        return [...current, ...page.items.filter((item) => !seen.has(item.id))];
      });
      setHasMore(page.has_more);
      nextCursorRef.current = page.next_cursor ?? null;
      setFailure(null);
    } catch (error) {
      if (request !== requestRef.current) return;
      setFailure(error instanceof ApiFailure ? error : null);
    } finally {
      setLoadingMore(false);
    }
  }, [session.config.baseUrl, session.config.workspaceId, session.config.token, serverVisibility, serverParticipantId, loadingMore]);

  useEffect(() => {
    void reload();
  }, [reload]);

  useEffect(() => {
    observeTopics(topics);
  }, [topics, observeTopics]);

  // Refresh the board when topic or run events arrive over SSE, debouncing bursts.
  useEffect(() => {
    if (stream.cursor <= streamCursorRef.current) return;
    streamCursorRef.current = stream.cursor;
    if (!stream.events.some((event) => event.subject?.topic_id)) return;
    const timer = window.setTimeout(() => void reload(), 600);
    return () => window.clearTimeout(timer);
  }, [stream.events, stream.cursor, reload]);

  const allProjects = useMemo(
    () => [...(projectsState.data ?? []), ...(archivedProjectsState.data ?? [])],
    [projectsState.data, archivedProjectsState.data],
  );
  const projectMap = useMemo(
    () => new Map(allProjects.map((project) => [project.id, project.name])),
    [allProjects],
  );
  const projectName = useCallback((id: string) => projectMap.get(id), [projectMap]);

  const memberMap = useMemo(() => {
    const map = new Map<string, PlazaMemberMeta>();
    for (const member of members) {
      map.set(member.user_id, {
        name: memberName(member),
        avatar: member.avatar,
        color: member.avatar_color,
      });
    }
    return map;
  }, [members]);
  const memberLookup = useCallback((userId: string) => memberMap.get(userId), [memberMap]);

  const agentMap = useMemo(
    () => new Map((agentsState.data ?? []).map((agent) => [agent.id, agent])),
    [agentsState.data],
  );
  const agentLookup = useCallback((agentId: string) => agentMap.get(agentId)?.name, [agentMap]);
  const agentAvatarLookup = useCallback((agentId: string) => agentMap.get(agentId)?.avatar, [agentMap]);

  const projectOptions = useMemo(() => {
    const seen = new Map<string, string>();
    for (const topic of topics) {
      if (!topic.project_id || seen.has(topic.project_id)) continue;
      const name = projectMap.get(topic.project_id);
      if (name) seen.set(topic.project_id, name);
    }
    return [...seen.entries()].map(([id, name]) => ({ id, name }));
  }, [topics, projectMap]);

  const scopedTopics = useMemo(
    () => filterPlazaTopics(topics, { ...filters, runningOnly: false }, currentUserId, projectName),
    [topics, filters, currentUserId, projectName],
  );
  const runningCount = useMemo(
    () => scopedTopics.filter((topic) => (topic.running_agents?.length ?? 0) > 0).length,
    [scopedTopics],
  );
  const filteredTopics = useMemo(
    () => (filters.runningOnly ? scopedTopics.filter((topic) => (topic.running_agents?.length ?? 0) > 0) : scopedTopics),
    [scopedTopics, filters.runningOnly],
  );
  const grouped = useMemo(() => groupPlazaTopics(filteredTopics), [filteredTopics]);

  const canManage = useCallback(
    (topic: Topic) => canManagePlazaTopic(topic, currentUserId, agentsState.data ?? []),
    [currentUserId, agentsState.data],
  );

  const peekTopic = useMemo(
    () => (peekTopicId ? topics.find((item) => item.id === peekTopicId) ?? null : null),
    [peekTopicId, topics],
  );

  const moveTopicStatus = useCallback(
    async (topic: Topic, nextStatus: TopicStatus) => {
      if (topic.status === nextStatus) return;
      const previousStatus = topic.status;
      // Optimistic lane transition with tactile landing feedback.
      setTopics((current) =>
        current.map((item) =>
          item.id === topic.id
            ? { ...item, status: nextStatus, updated_at: new Date().toISOString() }
            : item,
        ),
      );
      setLandedId(topic.id);
      if (landedTimerRef.current !== null) window.clearTimeout(landedTimerRef.current);
      landedTimerRef.current = window.setTimeout(() => {
        landedTimerRef.current = null;
        setLandedId((current) => (current === topic.id ? null : current));
      }, 520);

      if (nextStatus === "done") {
        setCelebrateId(topic.id);
        if (celebrateTimerRef.current !== null) window.clearTimeout(celebrateTimerRef.current);
        celebrateTimerRef.current = window.setTimeout(() => {
          celebrateTimerRef.current = null;
          setCelebrateId((current) => (current === topic.id ? null : current));
        }, 760);
      }

      try {
        const updated = await updateTopic(session.config, topic.id, { status: nextStatus }, topic.version);
        setTopics((current) =>
          current.map((item) =>
            item.id === topic.id
              ? {
                  ...item,
                  ...updated,
                  last_message: item.last_message,
                  running_agents: item.running_agents,
                }
              : item,
          ),
        );
        toast({ message: t("topics.plaza.statusChanged", { status: t(`topic.status.${nextStatus}`) }) });
      } catch (error) {
        // Roll back the optimistic move on failure and surface the server reason.
        setTopics((current) =>
          current.map((item) => (item.id === topic.id ? { ...item, status: previousStatus } : item)),
        );
        const apiFailure = error instanceof ApiFailure ? error : null;
        const reason = apiFailure ? errorReasonKey(apiFailure.code, apiFailure.details?.reason) : null;
        toast({ message: t(reason ?? apiFailure?.messageKey ?? "topics.plaza.statusFailed"), tone: "error" });
      }
    },
    [session.config, t, toast],
  );

  const handleDragStart = (event: DragEvent<HTMLElement>, topic: Topic) => {
    event.dataTransfer.effectAllowed = "move";
    event.dataTransfer.setData("text/plain", topic.id);
    setDraggingId(topic.id);
  };

  const handleLaneDragOver = (event: DragEvent<HTMLElement>, status: TopicStatus) => {
    if (!draggingId) return;
    const dragged = topics.find((item) => item.id === draggingId);
    if (!dragged || dragged.status === status) return;
    event.preventDefault();
    event.dataTransfer.dropEffect = "move";
    if (dropLane !== status) setDropLane(status);
  };

  const handleLaneDrop = (event: DragEvent<HTMLElement>, status: TopicStatus) => {
    event.preventDefault();
    const id = draggingId || event.dataTransfer.getData("text/plain");
    setDraggingId(null);
    setDropLane(null);
    if (!id) return;
    const target = topics.find((item) => item.id === id);
    if (!target || target.status === status || !canManage(target)) return;
    void moveTopicStatus(target, status);
  };

  const handleDragEnd = () => {
    setDraggingId(null);
    setDropLane(null);
  };

  const loadingVisible = useMinimumVisible(loading);
  const scopeIndex = Math.max(0, SCOPE_OPTIONS.indexOf(filters.scope));
  const hasFilters = Boolean(filters.query.trim() || filters.projectId || filters.runningOnly);
  const cancelledTopics = grouped.cancelled;

  const openFullTopic = (id: string) => {
    setPeekTopicId(null);
    navigate(`topics/${id}`);
  };

  const openCancelledLane = () => {
    setCancelledOpen(true);
    window.requestAnimationFrame(() => {
      laneRefs.current.cancelled?.scrollIntoView({ behavior: "smooth", inline: "center", block: "nearest" });
    });
  };

  const closeCancelledLane = () => {
    setCancelledOpen(false);
    setMobileLane("todo");
    window.requestAnimationFrame(() => {
      laneRefs.current.todo?.scrollIntoView({ behavior: "smooth", inline: "nearest", block: "nearest" });
    });
  };

  const handleCanvasScroll = (event: React.UIEvent<HTMLElement>) => {
    const container = event.currentTarget;
    if (container.clientWidth > 760) return;
    const center = container.scrollLeft + container.clientWidth / 2;
    let closest: TopicStatus = mobileLane;
    let bestDist = Number.POSITIVE_INFINITY;
    for (const status of PLAZA_ALL_LANES) {
      const node = laneRefs.current[status];
      if (!node) continue;
      const laneCenter = node.offsetLeft + node.offsetWidth / 2;
      const dist = Math.abs(laneCenter - center);
      if (dist < bestDist) {
        bestDist = dist;
        closest = status;
      }
    }
    if (closest !== mobileLane) setMobileLane(closest);
  };

  const scrollToMobileLane = (status: TopicStatus) => {
    setMobileLane(status);
    if (status === "cancelled" && !cancelledOpen) {
      openCancelledLane();
      return;
    }
    laneRefs.current[status]?.scrollIntoView({ behavior: "smooth", inline: "center", block: "nearest" });
  };

  return (
    <div className="plaza-page">
      <header className="plaza-head">
        <div className="plaza-title-group">
          <SidebarTrigger className="desk:hidden" aria-label={t("nav.workspace")} />
          <button
            type="button"
            className="plaza-back"
            onClick={() => navigate("topics")}
            aria-label={t("topics.plaza.back")}
          >
            <ArrowLeft className="h-3.5 w-3.5" aria-hidden="true" />
            <span className="hidden sm:inline">{t("topics.plaza.back")}</span>
          </button>
          <span className="h-4 w-px bg-line" aria-hidden="true" />
          <h1 className="plaza-title">{t("topics.plaza.title")}</h1>
          {runningCount > 0 ? (
            <button
              type="button"
              className="plaza-live-pill"
              aria-pressed={filters.runningOnly}
              onClick={() => setFilters((current) => ({ ...current, runningOnly: !current.runningOnly }))}
            >
              <span className="plaza-live-dot" aria-hidden="true" />
              {t("topics.plaza.runningBadge", { count: runningCount })}
            </button>
          ) : null}
        </div>

        <div
          className="plaza-scope"
          data-guide="plaza-filters"
          role="group"
          aria-label={t("topics.plaza.scope.label")}
          style={{ "--scope-idx": scopeIndex } as CSSProperties}
        >
          <span className="plaza-scope-thumb" aria-hidden="true" />
          {SCOPE_OPTIONS.map((scope) => (
            <button
              key={scope}
              type="button"
              className="plaza-scope-btn"
              aria-pressed={filters.scope === scope}
              onClick={() => setFilters((current) => ({ ...current, scope }))}
            >
              {t(`topics.plaza.scope.${scope}`)}
            </button>
          ))}
        </div>

        <div className="plaza-controls">
          <div className="plaza-search">
            <Search className="h-3.5 w-3.5 flex-none text-ink-4" aria-hidden="true" />
            <input
              value={filters.query}
              onChange={(event) => setFilters((current) => ({ ...current, query: event.target.value }))}
              placeholder={t("topics.plaza.search")}
              aria-label={t("topics.plaza.search")}
            />
            {filters.query ? (
              <button
                type="button"
                className="text-ink-4 transition-colors hover:text-ink"
                aria-label={t("common.clear")}
                onClick={() => setFilters((current) => ({ ...current, query: "" }))}
              >
                <X className="h-3.5 w-3.5" aria-hidden="true" />
              </button>
            ) : null}
          </div>

          {projectOptions.length > 0 ? (
            <Select
              value={filters.projectId ?? "__all__"}
              onValueChange={(value) =>
                setFilters((current) => ({ ...current, projectId: value === "__all__" ? null : value }))
              }
            >
              <SelectTrigger
                aria-label={t("topics.filter.project")}
                className="h-8 w-auto min-w-[122px] max-w-[180px] gap-1.5 rounded-[9px] bg-surface px-2.5 text-mini"
              >
                <span className="inline-flex min-w-0 items-center gap-1.5">
                  <Folder className="h-3.5 w-3.5 flex-none text-ink-3" aria-hidden="true" />
                  <SelectValue />
                </span>
              </SelectTrigger>
              <SelectContent>
                <SelectItem value="__all__">{t("topics.plaza.projectAll")}</SelectItem>
                {projectOptions.map((project) => (
                  <SelectItem key={project.id} value={project.id}>
                    {project.name}
                  </SelectItem>
                ))}
              </SelectContent>
            </Select>
          ) : null}

          {hasFilters ? (
            <Button
              size="sm"
              variant="ghost"
              className="h-8 px-2.5 text-mini"
              onClick={() =>
                setFilters((current) => ({
                  ...current,
                  query: "",
                  projectId: null,
                  runningOnly: false,
                }))
              }
            >
              {t("topics.filter.clear")}
            </Button>
          ) : null}

          {hasMore ? (
            <Button
              size="sm"
              variant="secondary"
              disabled={loadingMore}
              onClick={() => void loadMore()}
              className="h-8 gap-1.5 rounded-[9px] px-2.5 text-mini"
            >
              {loadingMore ? <MosaicSpinner size={12} /> : null}
              {t("topics.plaza.loadMore")}
            </Button>
          ) : null}
        </div>
      </header>

      <div className="plaza-mobile-tabs" role="tablist" aria-label={t("topics.plaza.lanes")}>
        {PLAZA_ALL_LANES.map((status) => (
          <button
            key={status}
            type="button"
            role="tab"
            aria-selected={mobileLane === status}
            className={cn("chip", mobileLane === status && "on")}
            onClick={() => scrollToMobileLane(status)}
          >
            <TopicStatusIcon status={status} />
            <span>{t(`topic.status.${status}`)}</span>
            <span className="n">{grouped[status].length}</span>
          </button>
        ))}
      </div>

      {failure ? (
        <div className="px-5 pt-3">
          <ErrorNotice failure={failure} onRetry={() => void reload()} />
        </div>
      ) : null}

      {loadingVisible && topics.length === 0 ? (
        <div className="grid flex-1 place-items-center px-6">
          <StatePanel kind="loading" title={t("common.loading")} className="w-full max-w-[440px]" />
        </div>
      ) : topics.length === 0 && !failure ? (
        <div className="grid flex-1 place-items-center px-6">
          <EmptyState
            title={t("topics.plaza.empty.title")}
            prop="flag"
            expression="idle"
            action={
              session.can("collab.topic.create") ? (
                <Button size="sm" variant="primary" onClick={() => navigate("topics/new")}>
                  {t("topics.new")}
                </Button>
              ) : undefined
            }
          />
        </div>
      ) : (
        <main className="plaza-canvas" data-guide="plaza-board" aria-label={t("topics.plaza.lanes")} onScroll={handleCanvasScroll}>
          <div className="plaza-board">
            <div className="plaza-primary-grid">
              {PLAZA_PRIMARY_LANES.map((status, laneIndex) => {
                const items = grouped[status];
                const isDropTarget = dropLane === status;
                return (
                  <section
                    key={status}
                    ref={(node) => {
                      laneRefs.current[status] = node;
                    }}
                    className="plaza-lane"
                    data-status={status}
                    data-drop-target={isDropTarget ? "true" : undefined}
                    style={{ "--lane-i": laneIndex } as CSSProperties}
                    aria-label={t(`topic.status.${status}`)}
                    onDragOver={(event) => handleLaneDragOver(event, status)}
                    onDragLeave={(event) => {
                      if (!event.currentTarget.contains(event.relatedTarget as Node | null)) {
                        setDropLane((current) => (current === status ? null : current));
                      }
                    }}
                    onDrop={(event) => handleLaneDrop(event, status)}
                  >
                    <div className="plaza-lane-head">
                      <TopicStatusIcon status={status} />
                      <h2 className="plaza-lane-title m-0">{t(`topic.status.${status}`)}</h2>
                      <span key={`${status}-${items.length}`} className="plaza-count">
                        {items.length}
                      </span>
                    </div>

                    <div className="plaza-lane-list">
                      {isDropTarget ? (
                        <div className="plaza-drop-slot">{t("topics.plaza.dropHere")}</div>
                      ) : null}

                      {items.length === 0 && !isDropTarget ? (
                        <div className="plaza-lane-empty">{t("topics.plaza.emptyLane")}</div>
                      ) : (
                        items.map((topic, index) => (
                          <PlazaCard
                            key={topic.id}
                            topic={topic}
                            index={index}
                            selected={peekTopicId === topic.id}
                            manageable={canManage(topic)}
                            dragging={draggingId === topic.id}
                            landed={landedId === topic.id}
                            celebrate={celebrateId === topic.id}
                            currentUserId={currentUserId}
                            projectLabel={topic.project_id ? projectName(topic.project_id) : undefined}
                            memberLookup={memberLookup}
                            agentAvatarLookup={agentAvatarLookup}
                            onPeek={(item) => setPeekTopicId(item.id)}
                            onOpen={openFullTopic}
                            onStatusChange={(item, next) => void moveTopicStatus(item, next)}
                            onDragStart={handleDragStart}
                            onDragEnd={handleDragEnd}
                          />
                        ))
                      )}
                    </div>
                  </section>
                );
              })}
            </div>

            {cancelledOpen ? (
              <section
                ref={(node) => {
                  laneRefs.current.cancelled = node;
                }}
                className="plaza-lane plaza-cancelled-expanded"
                data-status="cancelled"
                data-drop-target={dropLane === "cancelled" ? "true" : undefined}
                aria-label={t("topic.status.cancelled")}
                onDragOver={(event) => handleLaneDragOver(event, "cancelled")}
                onDragLeave={(event) => {
                  if (!event.currentTarget.contains(event.relatedTarget as Node | null)) {
                    setDropLane((current) => (current === "cancelled" ? null : current));
                  }
                }}
                onDrop={(event) => handleLaneDrop(event, "cancelled")}
              >
                <div className="plaza-lane-head">
                  <TopicStatusIcon status="cancelled" />
                  <h2 className="plaza-lane-title m-0">{t("topic.status.cancelled")}</h2>
                  <span key={`cancelled-${cancelledTopics.length}`} className="plaza-count">
                    {cancelledTopics.length}
                  </span>
                  <button
                    type="button"
                    className="plaza-act-btn ml-auto"
                    aria-label={t("common.collapse")}
                    title={t("common.collapse")}
                    onClick={closeCancelledLane}
                  >
                    <ChevronRight className="h-3.5 w-3.5" aria-hidden="true" />
                  </button>
                </div>
                <div className="plaza-lane-list">
                  {dropLane === "cancelled" ? (
                    <div className="plaza-drop-slot">{t("topics.plaza.dropHere")}</div>
                  ) : null}
                  {cancelledTopics.length === 0 && dropLane !== "cancelled" ? (
                    <div className="plaza-lane-empty">{t("topics.plaza.emptyLane")}</div>
                  ) : (
                    cancelledTopics.map((topic, index) => (
                      <PlazaCard
                        key={topic.id}
                        topic={topic}
                        index={index}
                        selected={peekTopicId === topic.id}
                        manageable={canManage(topic)}
                        dragging={draggingId === topic.id}
                        landed={landedId === topic.id}
                        celebrate={false}
                        currentUserId={currentUserId}
                        projectLabel={topic.project_id ? projectName(topic.project_id) : undefined}
                        memberLookup={memberLookup}
                        agentAvatarLookup={agentAvatarLookup}
                        onPeek={(item) => setPeekTopicId(item.id)}
                        onOpen={openFullTopic}
                        onStatusChange={(item, next) => void moveTopicStatus(item, next)}
                        onDragStart={handleDragStart}
                        onDragEnd={handleDragEnd}
                      />
                    ))
                  )}
                </div>
              </section>
            ) : (
              <button
                type="button"
                className="plaza-cancelled-rail"
                data-drop-target={dropLane === "cancelled" ? "true" : undefined}
                aria-label={t("topics.plaza.cancelledToggle")}
                aria-expanded={false}
                onClick={openCancelledLane}
                onDragOver={(event) => handleLaneDragOver(event, "cancelled")}
                onDragLeave={() => setDropLane((current) => (current === "cancelled" ? null : current))}
                onDrop={(event) => handleLaneDrop(event, "cancelled")}
              >
                <ChevronLeft className="h-3.5 w-3.5 flex-none" aria-hidden="true" />
                <TopicStatusIcon status="cancelled" />
                <span className="plaza-count">{cancelledTopics.length}</span>
                <span className="plaza-cancelled-vertical">{t("topic.status.cancelled")}</span>
              </button>
            )}
          </div>
        </main>
      )}

      <PlazaPeekSheet
        topic={peekTopic}
        config={session.config}
        currentUserId={currentUserId}
        canManage={peekTopic ? canManage(peekTopic) : false}
        canReply={Boolean(peekTopic && session.can("collab.topic.message"))}
        projectLabel={peekTopic?.project_id ? projectName(peekTopic.project_id) : undefined}
        memberLookup={memberLookup}
        agentLookup={agentLookup}
        agentAvatarLookup={agentAvatarLookup}
        onClose={() => setPeekTopicId(null)}
        onOpenFull={openFullTopic}
        onStatusChange={(item, next) => void moveTopicStatus(item, next)}
        onReplied={() => void reload()}
      />
    </div>
  );
}
