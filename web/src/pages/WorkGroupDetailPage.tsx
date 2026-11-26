import { useMemo, useState } from "react";
import { Archive, ArchiveRestore, Brain, Copy, Pencil, Users, Workflow } from "lucide-react";

import { AgentMark } from "@/components/agents/AgentMark";
import { GroupAutomations } from "@/components/automations/GroupAutomations";
import { EntityAvatar } from "@/components/avatars/EntityAvatar";
import { GroupMark } from "@/components/avatars/EntityMarks";
import { GroupEditorSheet } from "@/components/groups/GroupEditorSheet";
import { GroupFlow } from "@/components/groups/GroupFlow";
import { ErrorNotice } from "@/components/ErrorNotice";
import { memberName } from "@/components/settings/shared";
import { BackLink, DetailHeader, DetailSplit, SectionCard } from "@/components/shell/ModulePage";
import { PagePad, PageScaffold, usePageCrumb } from "@/components/shell/AppShell";
import { Button } from "@/components/ui/button";
import { EmptyHint } from "@/components/ui/empty";
import { Pill } from "@/components/ui/pill";
import { StatePanel } from "@/components/ui/state-panel";
import { useAgents, useWorkGroups } from "@/hooks/useCatalog";
import { useMembers } from "@/hooks/useMembers";
import { useFormat } from "@/lib/useFormat";
import { useI18n } from "@/lib/i18n";
import { navigate } from "@/lib/router";
import { useSession } from "@/lib/session";
import { useToast } from "@/components/ui/toast";
import { ApiFailure } from "@/lib/errors";
import { duplicateWorkGroup, setWorkGroupArchived } from "@/lib/catalog";

/**
 * Work group detail.
 *
 * One page shows what the group is: its routing flow, its roster and its prompt. The roster
 * keeps each member's role (first handler) and current availability; every
 * change happens in the editor sheet, so the page itself stays read-only.
 */
export function WorkGroupDetailPage({ groupId }: { groupId: string }) {
  const { t } = useI18n();
  const session = useSession();
  const format = useFormat();
  const groupsState = useWorkGroups(session.config);
  // An archived group leaves the default list, so its detail page reads both views.
  const archivedState = useWorkGroups(session.config, true);
  const agentsState = useAgents(session.config);
  const { members } = useMembers(session.config);
  const { toast } = useToast();
  const [editing, setEditing] = useState(false);
  const [duplicating, setDuplicating] = useState(false);
  const [archiving, setArchiving] = useState(false);

  const groups = [...(groupsState.data ?? []), ...(archivedState.data ?? [])];
  const group = groups.find((item) => item.id === groupId) ?? null;
  const failure = groupsState.failure ?? archivedState.failure;
  usePageCrumb(group ? [group.name] : null);

  const creator = useMemo(() => {
    const member = members.find((item) => item.user_id === group?.created_by);
    if (!member) return group?.created_by.slice(0, 8) ?? "";
    return memberName(member);
  }, [members, group?.created_by]);

  const canManage = Boolean(group && (group.created_by === session.user?.id || session.can("collab.work_group.manage")));
  const membersAvailable = Boolean(group?.members.every((member) => member.available));
  const back = () => navigate("groups");
  const reload = () => {
    groupsState.reload();
    archivedState.reload();
  };

  /** Archive keeps the roster, rules and existing topics; a restore brings the group back as it was. */
  const toggleArchived = async () => {
    if (!group || !canManage || archiving) return;
    setArchiving(true);
    try {
      const saved = await setWorkGroupArchived(
        session.config,
        session.config.workspaceId ?? "",
        group.id,
        !group.archived_at,
      );
      toast({ message: t(saved.archived_at ? "groups.archive.done" : "groups.restore.done", { name: saved.name }) });
      reload();
    } catch (error) {
      const failure = error instanceof ApiFailure ? error : null;
      toast({ message: failure ? t(failure.messageKey) : t("error.internal_error"), tone: "error" });
    } finally {
      setArchiving(false);
    }
  };

  const duplicate = async () => {
    if (!group || duplicating || !membersAvailable) return;
    setDuplicating(true);
    try {
      const copy = await duplicateWorkGroup(session.config, session.config.workspaceId ?? "", group.id);
      toast({
        message: copy.skipped_rules
          ? t("groups.duplicate.skipped", { name: copy.name, count: copy.skipped_rules })
          : t("common.duplicateDone", { name: copy.name }),
      });
      navigate(`groups/${copy.id}`);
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
      setDuplicating(false);
    }
  };

  if ((groupsState.loading || archivedState.loading) && !group) {
    return (
      <PagePad wide>
        <StatePanel kind="loading" title={t("common.loading")} />
      </PagePad>
    );
  }

  if (failure && !group) {
    return (
      <PagePad wide>
        <ErrorNotice failure={failure} onRetry={reload} />
      </PagePad>
    );
  }

  if (!group) {
    return (
      <PagePad wide>
        <StatePanel
          kind="notFound"
          title={t("groups.notFound.title")}
          body={t("groups.notFound.body")}
          action={
            <Button size="sm" variant="primary" onClick={back}>
              {t("groups.back")}
            </Button>
          }
        />
      </PagePad>
    );
  }


  return (
    <>
      <PageScaffold
        wide
        fill
        header={
          <>
            <div className="mb-3 flex items-center gap-2">
              <BackLink label={t("groups.back")} onClick={back} />
            </div>

            <DetailHeader
              wash
              media={<EntityAvatar value={group.avatar} name={group.name} size={60} fallback={<GroupMark size={60} />} />}
              title={group.name}
              badges={
                <>
                  <Pill size="sm">{t("groups.count", { count: group.members.length })}</Pill>
                  {group.archived_at ? (
                    <Pill tone="neutral" size="sm">
                      {t("groups.status.archived")}
                    </Pill>
                  ) : null}
                </>
              }
              subtitle={group.description || undefined}
              meta={t("groups.meta", { creator, time: format.relative(group.updated_at) })}
              actions={
                canManage ? (
                  group.archived_at ? (
                    <Button onClick={() => void toggleArchived()} disabled={archiving}>
                      <ArchiveRestore className="ic" aria-hidden="true" />
                      {t("common.restore")}
                    </Button>
                  ) : (
                    <>
                      <Button
                        onClick={() => void duplicate()}
                        disabled={duplicating || !membersAvailable}
                        title={membersAvailable ? undefined : t("groups.duplicate.unavailable")}
                      >
                        <Copy className="ic" aria-hidden="true" />
                        {t("common.duplicate")}
                      </Button>
                      <Button onClick={() => setEditing(true)}>
                        <Pencil className="ic" aria-hidden="true" />
                        {t("common.edit")}
                      </Button>
                      <Button
                        size="icon"
                        variant="ghost"
                        aria-label={t("common.archive")}
                        title={t("common.archive")}
                        onClick={() => void toggleArchived()}
                        disabled={archiving}
                      >
                        <Archive className="ic" aria-hidden="true" />
                      </Button>
                    </>
                  )
                ) : null
              }
            />

            {failure ? <ErrorNotice failure={failure} onRetry={reload} className="mt-3" /> : null}
          </>
        }
      >
        <DetailSplit
          main={
            <div className="flex min-w-0 flex-col gap-4">
              <SectionCard
                title={t("groups.section.flow")}
                icon={
                  <span className="grid size-7 flex-none place-items-center rounded-[8px] bg-sage-100 text-brand-500">
                    <Workflow className="ic" aria-hidden="true" />
                  </span>
                }
                bodyClassName="p-3"
              >
                <GroupFlow group={group} />
              </SectionCard>

              <SectionCard
                title={t("groups.prompt")}
                icon={
                  <span className="grid size-7 flex-none place-items-center rounded-[8px] bg-sage-100 text-brand-500">
                    <Brain className="ic" aria-hidden="true" />
                  </span>
                }
                bodyClassName="px-[18px] py-4"
              >
                <div className="whitespace-pre-wrap text-body leading-relaxed text-ink-2">
                  {group.group_prompt || <span className="text-ink-4">{t("groups.promptEmpty")}</span>}
                </div>
              </SectionCard>

              <GroupAutomations groupId={group.id} readOnly={Boolean(group.archived_at)} />
            </div>
          }
          rail={
            <div className="flex min-w-0 flex-col gap-4">
              <SectionCard
                title={t("groups.section.roster")}
                count={group.members.length}
                icon={
                  <span className="grid size-7 flex-none place-items-center rounded-[8px] bg-sage-100 text-brand-500">
                    <Users className="ic" aria-hidden="true" />
                  </span>
                }
                bodyClassName="p-0"
              >
                <ul className="m-0 list-none p-0">
                  {group.members.length === 0 ? (
                    <li>
                      <EmptyHint className="py-4" title={t("groups.flow.noMembers")} />
                    </li>
                  ) : null}
                  {group.members.map((member) => {
                    const first = member.id === group.first_handler_agent_id;
                    return (
                      <li key={member.id} className="border-b border-line-soft last:border-b-0">
                        <a
                          href={`#/agents/${member.id}`}
                          className="flex min-w-0 items-center gap-2.5 px-4 py-2.5 transition-colors duration-150 hover:bg-surface-2 focus-visible:outline-none focus-visible:shadow-ring"
                        >
                          <AgentMark agentId={member.id} name={member.name} size={28} />
                          <span className="min-w-0 flex-1">
                            <b className="block truncate text-body font-medium text-ink">{member.name}</b>
                            {member.available ? null : (
                              <span className="block truncate text-tiny text-ink-3">
                                {t("groups.member.unavailable")}
                              </span>
                            )}
                          </span>
                          {first ? (
                            <Pill tone="brand" size="sm">
                              {t("groups.member.first")}
                            </Pill>
                          ) : null}
                        </a>
                      </li>
                    );
                  })}
                </ul>
              </SectionCard>
            </div>
          }
        />
      </PageScaffold>

      <GroupEditorSheet
        open={editing}
        group={group}
        agents={agentsState.data ?? []}
        onClose={() => setEditing(false)}
        onSaved={() => {
          setEditing(false);
          reload();
        }}
        onDeleted={() => {
          setEditing(false);
          reload();
          navigate("groups");
        }}
      />
    </>
  );
}
