import { useMemo } from "react";
import { ArrowUpRight, Bot, ChevronDown, CornerDownRight, Folder, Globe, Lock, MessagesSquare, ShieldCheck, UserPlus } from "lucide-react";

import { UserAvatar } from "@/components/avatars/UserAvatar";
import { AgentAvatar } from "@/components/gent/AgentPresence";
import { EntityLink } from "@/components/ui/entity-link";
import { Menu, MenuItem, MenuLabel, MenuSeparator } from "@/components/ui/menu";
import { Button } from "@/components/ui/button";
import { TopicStatusIcon } from "@/components/projects/TopicStatusIcon";
import { entityPath } from "@/lib/entityRoutes";
import { useI18n } from "@/lib/i18n";
import { navigate } from "@/lib/router";
import { agentWho } from "@/lib/agentIdentity";
import { formatTokens, usageShares, usageTotal } from "@/lib/conversationFormat";
import type { ParticipantKind, Run, Topic, TopicDecision, TopicMode, TopicStatus, TopicVisibility } from "@/lib/conversation";
import type { MessageAttachment } from "@/lib/conversation";
import type { DirectModelConfig, DirectModelInput, Machine, ModelService } from "@/lib/catalog";
import type { ClientConfig } from "@/lib/api";
import type { TopicDecisionsState } from "@/hooks/useTopicDecisions";
import type { TopicResourcesState } from "@/hooks/useTopicResources";
import { cn } from "@/lib/cn";
import type { TopicRunHistory as RunHistoryState } from "@/hooks/useTopicRunHistory";
import { DirectModelAvatar } from "./DirectModelAvatar";
import { DirectModelToolbarControl } from "./DirectModelToolbarControl";
import { draftFromTopicDirectModel, toDirectModelInput } from "./directModelResolve";
import { TopicChanges } from "./TopicChanges";
import { TopicDecisions } from "./TopicDecisions";
import { TopicRunHistory } from "./TopicRunHistory";
import { TopicResources } from "./TopicResources";
import { TopicStatusMenu } from "./TopicStatusMenu";
import type { Directory } from "./directory";

const VISIBILITIES: TopicVisibility[] = ["public", "private"];
const MODES: TopicMode[] = ["directed", "free"];

/** People assignable as topic owner (agents and members). */
interface DetailPerson {
  kind: ParticipantKind;
  id: string;
  name: string;
  avatar?: string | null;
}

export interface TopicDetailProps {
  topic: Topic;
  directory: Directory;
  runs: Run[];
  runHistory: RunHistoryState;
  onOpenRun: (runId: string) => void;
  projectName?: string;
  statusBusy?: boolean;
  /** Whether the current user can conclude: false is a known denial, undefined is unknown (stays clickable, decided by the server). */
  canConclude?: boolean;
  /** Whether the current user can edit topic info (participant or creator of an agent-owned topic); undefined means unknown (stays clickable). */
  canManage?: boolean;
  /** Owner candidates from workspace agents and members. */
  people?: DetailPerson[];
  /** Project candidates; when omitted, no project change entry is shown. */
  projects?: Array<{ id: string; name: string }>;
  onStatusChange: (status: TopicStatus) => void;
  onOwnerChange?: (owner: { kind: ParticipantKind; id: string }) => void;
  /** Recorded decisions in this topic's ledger; when omitted, no decisions section. */
  decisions?: TopicDecisionsState;
  onCreateDecision?: () => void;
  onEditDecision?: (decision: TopicDecision) => void;
  onOpenDecisions?: () => void;
  onJumpToDecisionSource?: (decision: TopicDecision) => void;
  /** Files and links the topic produced; when omitted, no resources section. */
  resources?: TopicResourcesState;
  config?: ClientConfig;
  onPreviewAttachment?: (attachment: MessageAttachment, gallery?: MessageAttachment[]) => void;
  onDownloadAttachment?: (attachment: MessageAttachment) => void;
  /** Opens the dialog with every resource, grouped by kind. */
  onOpenResources?: () => void;
  onVisibilityChange?: (visibility: TopicVisibility) => void;
  onModeChange?: (mode: TopicMode) => void;
  onProjectChange?: (projectId: string) => void;
  directModels?: DirectModelConfig | null;
  machines?: Machine[];
  modelService?: ModelService | null;
  onDirectModelChange?: (directModel: DirectModelInput) => Promise<void> | void;
  onOpenSubtopic: (topicId: string) => void;
  onInvite: () => void;
  onConclusion: () => void;
  onQuoteToDraft?: (snippet: { text: string; mentionName?: string }) => void;
  onReviewed?: () => void;
  className?: string;
}

/**
 * Right-side detail panel (prototype `.detail`).
 *
 * The topic's own facts read in two steps: the status and the owner as the identity row,
 * then project, visibility and mode as one quiet meta line. Each value opens its own menu
 * in place, so the panel carries values instead of a label column, and the arrow only shows
 * up when the pointer is on it. Participants render as compact chips with avatars and names.
 * Subtopics report progress as a bar rather than a sentence, usage as one stacked bar.
 * Run history closes the panel and opens each run's detail dialog.
 */
export function TopicDetail({
  topic,
  directory,
  runs,
  runHistory,
  onOpenRun,
  projectName,
  statusBusy,
  canConclude,
  canManage,
  people = [],
  projects,
  onStatusChange,
  onOwnerChange,
  decisions,
  onCreateDecision,
  onEditDecision,
  onOpenDecisions,
  onJumpToDecisionSource,
  resources,
  config,
  onPreviewAttachment,
  onDownloadAttachment,
  onOpenResources,
  onVisibilityChange,
  onModeChange,
  onProjectChange,
  directModels = null,
  machines = [],
  modelService = null,
  onDirectModelChange,
  onOpenSubtopic,
  onInvite,
  onConclusion,
  onQuoteToDraft,
  onReviewed,
  className,
}: TopicDetailProps) {
  const { t } = useI18n();
  const owner = directory.get(topic.owner.kind, topic.owner.id);
  const ownerAvatar = topic.owner.avatar || owner.avatar;
  const progress = topic.subtopic_progress;

  const usage = useMemo(() => {
    const totals = { input_tokens: 0, output_tokens: 0, cache_read_tokens: 0, cache_creation_tokens: 0 };
    for (const run of runs) {
      totals.input_tokens += run.usage?.input_tokens ?? 0;
      totals.output_tokens += run.usage?.output_tokens ?? 0;
      totals.cache_read_tokens += run.usage?.cache_read_tokens ?? 0;
      totals.cache_creation_tokens += run.usage?.cache_creation_tokens ?? 0;
    }
    return usageTotal(totals);
  }, [runs]);
  const shares = usageShares([usage.cacheRead, Math.max(usage.input - usage.cacheRead, 0), usage.output]);
  // In-place editing: false is a known denial; undefined is unknown, stays clickable and is decided by the server.
  const canEdit = canManage !== false;
  const directModelDraft = useMemo(
    () => (topic.direct_model ? draftFromTopicDirectModel(topic.direct_model, directModels) : null),
    [topic.direct_model, directModels],
  );
  const localDirectModel = topic.direct_model?.runtime_kind === "local";

  return (
    <aside data-slot="topic-detail" className={cn("detail", className)} aria-label={t("chat.detail")}>
      <section className="detail-sec detail-who">
        <div className="detail-chips">
          {canEdit ? (
            <TopicStatusMenu
              status={topic.status}
              onSelect={onStatusChange}
              trigger={({ open }) => (
                <button
                  type="button"
                  aria-label={`${t("detail.status")} ${t(`topic.status.${topic.status}`)}`}
                  aria-expanded={open}
                  disabled={statusBusy}
                  className="detail-chip is-status"
                >
                  <TopicStatusIcon status={topic.status} />
                  <span>{t(`topic.status.${topic.status}`)}</span>
                  <ChevronDown className="chev" aria-hidden="true" />
                </button>
              )}
            />
          ) : (
            <span className="detail-chip is-status">
              <TopicStatusIcon status={topic.status} />
              <span>{t(`topic.status.${topic.status}`)}</span>
            </span>
          )}

          {canEdit && onOwnerChange ? (
            <Menu
              align="start"
              panelClassName="max-h-[300px] overflow-auto"
              trigger={({ open }) => (
                <button
                  type="button"
                  className="detail-chip"
                  aria-label={`${t("detail.owner")} ${owner.name}`}
                  aria-expanded={open}
                >
                  <PersonAvatar kind={topic.owner.kind} id={owner.id} name={owner.name} avatar={ownerAvatar} size={20} />
                  <span className="truncate">{owner.name}</span>
                  <ChevronDown className="chev" aria-hidden="true" />
                </button>
              )}
            >
              {({ close }) => (
                <>
                  <MenuLabel>{t("detail.owner")}</MenuLabel>
                  {(people.length > 0 ? people : [{ kind: topic.owner.kind, id: topic.owner.id, name: owner.name, avatar: ownerAvatar || undefined }]).map(
                    (person) => (
                      <MenuItem
                        key={`${person.kind}:${person.id}`}
                        active={person.kind === topic.owner.kind && person.id === topic.owner.id}
                        icon={<PersonAvatar kind={person.kind} id={person.id} name={person.name} avatar={person.avatar} size={20} />}
                        onSelect={() => {
                          close();
                          if (person.kind !== topic.owner.kind || person.id !== topic.owner.id) {
                            onOwnerChange({ kind: person.kind, id: person.id });
                          }
                        }}
                      >
                        {person.name}
                      </MenuItem>
                    ),
                  )}
                  <MenuSeparator />
                  {topic.owner.kind === "agent" && !owner.isDirectModel ? (
                    <MenuItem
                      icon={<ArrowUpRight className="ic" aria-hidden="true" />}
                      onSelect={() => {
                        close();
                        const path = entityPath("agent", owner.id);
                        if (path) navigate(path);
                      }}
                    >
                      {owner.name}
                    </MenuItem>
                  ) : null}
                  <MenuItem
                    icon={<UserPlus className="ic" aria-hidden="true" />}
                    onSelect={() => {
                      close();
                      onInvite();
                    }}
                  >
                    {t("detail.invite")}
                  </MenuItem>
                </>
              )}
            </Menu>
          ) : topic.owner.kind === "agent" && !owner.isDirectModel ? (
            <EntityLink kind="agent" id={owner.id} name={owner.name} variant="plain" className="detail-chip hover:border-brand-400/50">
              <PersonAvatar kind={topic.owner.kind} id={owner.id} name={owner.name} avatar={ownerAvatar} size={20} />
              <span className="truncate">{owner.name}</span>
            </EntityLink>
          ) : (
            <span className="detail-chip">
              {owner.isDirectModel ? (
                <DirectModelAvatar tool={owner.directModelTool} name={owner.name} size={20} />
              ) : (
                <PersonAvatar kind={topic.owner.kind} id={owner.id} name={owner.name} avatar={ownerAvatar} size={20} />
              )}
              <span className="truncate">{owner.name}</span>
            </span>
          )}
        </div>

        {topic.direct_model ? (
          <div className="mt-2 flex flex-wrap items-center gap-1.5">
            {canEdit && onDirectModelChange ? (
              <DirectModelToolbarControl
                variant="detail"
                allowClear={false}
                allowLocalRuntime={topic.visibility === "private"}
                config={directModels}
                machines={machines}
                modelService={modelService}
                currentUserId={topic.created_by}
                value={directModelDraft}
                onCommit={async (next) => {
                  const payload = toDirectModelInput(next);
                  if (payload) await onDirectModelChange(payload);
                }}
              />
            ) : (
              <span className="detail-chip max-w-full">
                <DirectModelAvatar tool={topic.direct_model.tool} name={topic.direct_model.label} size={18} />
                <span className="truncate">{topic.direct_model.label}</span>
                {topic.direct_model.thinking_level ? (
                  <span className="flex-none font-mono text-micro text-ink-3">{topic.direct_model.thinking_level}</span>
                ) : null}
              </span>
            )}
          </div>
        ) : null}

        <div className="detail-meta">
          {projectName || projects ? (
            canEdit && projects && onProjectChange ? (
              <Menu
                align="start"
                panelClassName="max-h-[280px] overflow-auto"
                trigger={({ open }) => (
                  <button
                    type="button"
                    className="detail-meta-item"
                    aria-label={`${t("detail.project")} ${projectName ?? t("detail.projectNone")}`}
                    aria-expanded={open}
                  >
                    <span className="sr-only">{t("detail.project")}</span>
                    <Folder className="meta-ic" aria-hidden="true" />
                    <span className="truncate">{projectName ?? t("detail.projectNone")}</span>
                  </button>
                )}
              >
                {({ close }) => (
                  <>
                    <MenuLabel>{t("detail.project")}</MenuLabel>
                    <MenuItem
                      active={!topic.project_id}
                      onSelect={() => {
                        close();
                        if (topic.project_id) onProjectChange("");
                      }}
                    >
                      {t("detail.projectNone")}
                    </MenuItem>
                    {projects.map((project) => (
                      <MenuItem
                        key={project.id}
                        active={project.id === topic.project_id}
                        onSelect={() => {
                          close();
                          if (project.id !== topic.project_id) onProjectChange(project.id);
                        }}
                      >
                        {project.name}
                      </MenuItem>
                    ))}
                    {topic.project_id && projectName ? (
                      <>
                        <MenuSeparator />
                        <MenuItem
                          icon={<ArrowUpRight className="ic" aria-hidden="true" />}
                          onSelect={() => {
                            close();
                            const path = entityPath("project", topic.project_id);
                            if (path) navigate(path);
                          }}
                        >
                          {projectName}
                        </MenuItem>
                      </>
                    ) : null}
                  </>
                )}
              </Menu>
            ) : topic.project_id && projectName ? (
              <EntityLink kind="project" id={topic.project_id} name={projectName} variant="plain" className="detail-meta-item hover:text-brand-soft">
                <Folder className="meta-ic" aria-hidden="true" />
                <span className="truncate">{projectName}</span>
              </EntityLink>
            ) : (
              <span className="detail-meta-item" title={t("detail.project")}>
                <Folder className="meta-ic" aria-hidden="true" />
                <span className="truncate">{projectName ?? t("detail.projectNone")}</span>
              </span>
            )
          ) : null}

          {topic.parent_topic_id ? (
            <span className="detail-meta-item is-static" title={t("detail.privateSame")}>
              <ShieldCheck className="meta-ic" aria-hidden="true" />
              <span>{t("detail.privateSame")}</span>
            </span>
          ) : canEdit && onVisibilityChange && !localDirectModel ? (
            <Menu
              align="start"
              trigger={({ open }) => (
                <button
                  type="button"
                  className="detail-meta-item"
                  aria-label={`${t("detail.visibility")} ${t(`topic.visibility.${topic.visibility}`)}`}
                  aria-expanded={open}
                >
                  {topic.visibility === "public" ? (
                    <Globe className="meta-ic" aria-hidden="true" />
                  ) : (
                    <Lock className="meta-ic" aria-hidden="true" />
                  )}
                  <span>{t(`topic.visibility.${topic.visibility}`)}</span>
                </button>
              )}
            >
              {({ close }) => (
                <>
                  <MenuLabel>{t("detail.visibility")}</MenuLabel>
                  {VISIBILITIES.map((visibility) => (
                    <MenuItem
                      key={visibility}
                      active={visibility === topic.visibility}
                      icon={visibility === "public" ? <Globe className="ic" aria-hidden="true" /> : <Lock className="ic" aria-hidden="true" />}
                      onSelect={() => {
                        close();
                        if (visibility !== topic.visibility) onVisibilityChange(visibility);
                      }}
                    >
                      {t(`topic.visibility.${visibility}`)}
                    </MenuItem>
                  ))}
                </>
              )}
            </Menu>
          ) : (
            <span className="detail-meta-item" title={t("detail.visibility")}>
              {topic.visibility === "public" ? (
                <Globe className="meta-ic" aria-hidden="true" />
              ) : (
                <Lock className="meta-ic" aria-hidden="true" />
              )}
              <span>{t(`topic.visibility.${topic.visibility}`)}</span>
            </span>
          )}

          {!topic.kind || topic.kind === "standard" ? (
            canEdit && onModeChange ? (
              <Menu
                align="start"
                trigger={({ open }) => (
                  <button
                    type="button"
                    className="detail-meta-item"
                    aria-label={`${t("detail.mode")} ${t(`topic.mode.${topic.mode}`)}`}
                    aria-expanded={open}
                  >
                    <MessagesSquare className="meta-ic" aria-hidden="true" />
                    <span>{t(`topic.mode.${topic.mode}`)}</span>
                  </button>
                )}
              >
                {({ close }) => (
                  <>
                    <MenuLabel>{t("detail.mode")}</MenuLabel>
                    {MODES.map((mode) => (
                      <MenuItem
                        key={mode}
                        active={mode === topic.mode}
                        onSelect={() => {
                          close();
                          if (mode !== topic.mode) onModeChange(mode);
                        }}
                      >
                        {t(`topic.mode.${mode}`)}
                      </MenuItem>
                    ))}
                  </>
                )}
              </Menu>
            ) : (
              <span className="detail-meta-item" title={t("detail.mode")}>
                <MessagesSquare className="meta-ic" aria-hidden="true" />
                <span>{t(`topic.mode.${topic.mode}`)}</span>
              </span>
            )
          ) : null}
        </div>

        {topic.parent_topic_id ? (
          <div className="detail-conclude">
            <Button
              size="sm"
              className="w-full"
              onClick={onConclusion}
              disabled={canConclude === false}
              aria-describedby={canConclude === false ? "conclusion-denied" : undefined}
            >
              <CornerDownRight className="ic" aria-hidden="true" />
              {t("subtopic.conclusion")}
            </Button>
            {canConclude === false ? (
              <p id="conclusion-denied" className="m-0 text-tiny text-ink-3">
                {t("subtopic.conclusionDenied")}
              </p>
            ) : null}
          </div>
        ) : null}
      </section>

      <section className="detail-sec">
        <h4>
          {t("detail.participants", { count: topic.participants.length })}
          <span className="right">
            <button type="button" className="detail-link" onClick={onInvite}>
              <UserPlus className="h-3 w-3" aria-hidden="true" />
              {t("detail.invite")}
            </button>
          </span>
        </h4>
        <div className="ppl-stack">
          {topic.participants.map((participant) => {
            const entry = directory.get(participant.kind, participant.id);
            const isOwner = participant.role === "owner";
            const isBot = entry.kind === "agent" && Boolean(entry.isBot);
            const roleName =
              participant.role === "owner"
                ? t("detail.role.owner")
                : entry.kind === "agent"
                  ? isBot
                    ? t("bot.badge")
                    : "Agent"
                  : t("detail.role.member");
            const body = (
              <>
                {entry.isDirectModel ? (
                  <DirectModelAvatar tool={entry.directModelTool} name={entry.name} size={20} className="ppl-ava" />
                ) : entry.kind === "agent" && entry.who ? (
                  <AgentAvatar who={entry.who} avatar={entry.avatar} size={20} name={entry.name} className="ppl-ava" />
                ) : (
                  <UserAvatar name={entry.name} avatar={entry.avatar} size={20} className="ppl-ava" />
                )}
                <span className="ppl-name">{entry.name}</span>
                {isBot ? <Bot className="ppl-bot-ic" aria-hidden="true" /> : null}
                <span className="sr-only">{roleName}</span>
              </>
            );
            if (entry.kind === "agent" && !entry.isDirectModel) {
              return (
                <EntityLink
                  key={`${participant.kind}:${participant.id}`}
                  kind="agent"
                  id={participant.id}
                  name={entry.name}
                  variant="plain"
                  interactive={false}
                  className={cn("ppl-chip", isOwner && "is-owner", isBot && "is-bot")}
                >
                  {body}
                </EntityLink>
              );
            }
            return (
              <div
                key={`${participant.kind}:${participant.id}`}
                className={cn("ppl-chip", isOwner && "is-owner")}
                data-owner={isOwner ? "true" : undefined}
                title={entry.name}
              >
                {body}
              </div>
            );
          })}
        </div>
      </section>

      {decisions ? (
        <TopicDecisions
          state={decisions}
          directory={directory}
          onCreate={onCreateDecision}
          onEdit={onEditDecision}
          onOpenAll={onOpenDecisions}
          onJumpToSource={onJumpToDecisionSource}
        />
      ) : null}

      <section className="detail-sec">
        <h4>
          {t("detail.subtopics")}
          {progress && progress.total > 0 ? (
            <span className="right small mono">
              {t("detail.subtopicsProgress", { done: progress.done, total: progress.total })}
            </span>
          ) : null}
        </h4>
        {progress && progress.total > 0 ? (
          <>
            <div className="progress mb-3" aria-hidden="true">
              <i style={{ width: `${(progress.done / progress.total) * 100}%`, background: "var(--ok)" }} />
              <i style={{ width: `${(progress.in_progress / progress.total) * 100}%`, background: "var(--terra)" }} />
              <i style={{ width: `${(progress.awaiting_feedback / progress.total) * 100}%`, background: "var(--amber)" }} />
            </div>
            {topic.subtopics.map((subtopic) => {
              const dormant = !subtopic.started_at && subtopic.status === "todo";
              return (
                <button key={subtopic.id} type="button" className="sub-it" onClick={() => onOpenSubtopic(subtopic.id)}>
                  <TopicStatusIcon status={subtopic.status} />
                  <span className="grow truncate text-left">{subtopic.title}</span>
                  {dormant ? (
                    <span className="flex-none text-micro text-ink-4">{t("subtopic.notStarted")}</span>
                  ) : null}
                  {(() => {
                    const ownerEntry = directory.get(subtopic.owner.kind, subtopic.owner.id);
                    const ownerAvatar = subtopic.owner.avatar || ownerEntry.avatar;
                    return ownerEntry.kind === "agent" && ownerEntry.who ? (
                      <AgentAvatar who={ownerEntry.who} avatar={ownerAvatar} size={20} name={ownerEntry.name} />
                    ) : (
                      <UserAvatar name={ownerEntry.name} avatar={ownerAvatar} size={20} />
                    );
                  })()}
                </button>
              );
            })}
          </>
        ) : (
          <p className="m-0 text-small text-ink-3">{t("detail.subtopicsEmpty")}</p>
        )}
      </section>

      {resources && onPreviewAttachment && onDownloadAttachment ? (
        <TopicResources
          state={resources}
          config={config}
          onPreview={onPreviewAttachment}
          onDownload={onDownloadAttachment}
          onOpenAll={onOpenResources}
        />
      ) : null}

      <section className="detail-sec">
        <h4 title={t("detail.usage.note")}>
          {t("detail.usage")}
          <span className="right small mono">{usage.total > 0 ? formatTokens(usage.total) : "—"}</span>
        </h4>
        {usage.total > 0 ? (
          <>
            <div className="token-bar" aria-hidden="true">
              <i style={{ width: `${shares[0]}%`, background: "var(--chart-1)" }} />
              <i style={{ width: `${shares[1]}%`, background: "var(--chart-2)" }} />
              <i style={{ width: `${shares[2]}%`, background: "var(--chart-3)" }} />
            </div>
            <div className="legend">
              <span>
                <i style={{ background: "var(--chart-1)" }} />
                {t("detail.usage.cacheRead")} {formatTokens(usage.cacheRead)}
              </span>
              <span>
                <i style={{ background: "var(--chart-2)" }} />
                {t("detail.usage.input")} {formatTokens(Math.max(usage.input - usage.cacheRead, 0))}
              </span>
              <span>
                <i style={{ background: "var(--chart-3)" }} />
                {t("detail.usage.output")} {formatTokens(usage.output)}
              </span>
            </div>
          </>
        ) : (
          <p className="m-0 text-small text-ink-3">{t("detail.usage.empty")}</p>
        )}
      </section>

      {topic.fields && topic.fields.length > 0 ? (
        <section className="detail-sec">
          <h4>{t("detail.fields")}</h4>
          <dl className="kv">
            {topic.fields.map((field) => (
              <div key={field.field_id} className="contents">
                <dt>{field.label}</dt>
                <dd className="min-w-0">
                  <span className="truncate">{formatFieldValue(field.value)}</span>
                  {field.definition_removed ? <span className="tag">{t("common.notAvailable")}</span> : null}
                </dd>
              </div>
            ))}
          </dl>
        </section>
      ) : null}

      <TopicChanges
        topicId={topic.id}
        workspaceId={config?.workspaceId}
        runs={runs}
        directory={directory}
        hasMoreHistory={runHistory.hasMore}
        loadingMoreHistory={runHistory.loading}
        onLoadMoreHistory={() => void runHistory.loadMore()}
        onOpenRun={onOpenRun}
        onQuoteToDraft={onQuoteToDraft}
        onReviewed={onReviewed}
      />

      <TopicRunHistory history={runHistory} directory={directory} onOpenRun={onOpenRun} />
    </aside>
  );
}

function formatFieldValue(value: unknown): string {
  if (value === null || value === undefined || value === "") return "—";
  if (typeof value === "boolean") return value ? "✓" : "—";
  if (Array.isArray(value)) return value.join("、");
  return String(value);
}

/** Shared by owner candidates and display: agents use their avatar, members use their initial. */
function PersonAvatar({ kind, id, name, avatar, size }: { kind: ParticipantKind; id: string; name: string; avatar?: string | null; size: number }) {
  return kind === "agent" ? (
    <AgentAvatar who={agentWho(id)} avatar={avatar} size={size} name={name} />
  ) : (
    <UserAvatar name={name} avatar={avatar} size={size} />
  );
}
