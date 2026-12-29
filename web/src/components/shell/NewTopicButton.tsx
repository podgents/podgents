import { lazy, Suspense, useState } from "react";
import { Plus } from "lucide-react";

import { Button } from "@/components/ui/button";
import { useToast } from "@/components/ui/toast";
import { useAgents, useDirectModels, useMachines, useModelService, useProjects, useWorkGroups } from "@/hooks/useCatalog";
import { useMembers } from "@/hooks/useMembers";
import { canManageProject } from "@/lib/catalog";
import { useI18n } from "@/lib/i18n";
import { navigate, useRoute } from "@/lib/router";
import { useOptionalSession, useSession } from "@/lib/session";
import { cn } from "@/lib/cn";

/**
 * The dialog owns the markdown composer and its CodeMirror editor, which together are the heaviest part
 * of the shell's static graph. Loading it on demand keeps that weight off first paint (and out of the
 * entry's preload list) while an unused button still costs nothing.
 */
const NewTopicDialog = lazy(() =>
  import("@/components/topics/NewTopicDialog").then((module) => ({ default: module.NewTopicDialog })),
);

/**
 * Global new-topic entry point in the top bar.
 *
 * Every page creates a topic from the same place and lands on it right after creation.
 * Catalogs are read only once the dialog is opened, so an unused button costs no requests.
 *
 * Rendered as a quiet text control with a pale plus marker: it sits next to the search field
 * without competing with it, and only fills the marker on hover or focus.
 */
export function NewTopicButton({
  iconOnly = false,
  className,
  projectId,
}: {
  iconOnly?: boolean;
  className?: string;
  /** Preselect the project whose page opened the dialog, so the topic starts in the right place. */
  projectId?: string;
}) {
  const { t } = useI18n();
  const route = useRoute();
  // Without a session (signed out, or the shell rendered alone) there is nobody to create a topic for.
  const session = useOptionalSession();
  const [open, setOpen] = useState(false);
  if (!session) return null;

  // On the topics section, open the centered 1-page new-topic canvas instead of a modal.
  const onTopicsSection = !projectId && (route.name === "topics" || route.name === "run");
  const handleClick = () => {
    if (onTopicsSection) {
      navigate("topics/new");
      return;
    }
    setOpen(true);
  };

  return (
    <>
      <Button
        variant="ghost"
        size={iconOnly ? "icon" : "default"}
        aria-label={t("topics.new")}
        title={iconOnly ? t("topics.new") : undefined}
        onClick={handleClick}
        className={cn(
          "group gap-1.5 text-ink-2 hover:bg-sage-50 hover:text-brand-soft active:scale-[0.98]",
          "transition-[background-color,color,transform] duration-200 ease-ease",
          iconOnly ? "size-8 rounded-[10px]" : "h-[34px] rounded-[10px] pl-1 pr-2.5",
          className,
        )}
      >
        {/* Marker: a pale disc that turns solid on hover, with the plus swinging a quarter turn. */}
        <span className="grid size-6 flex-none place-items-center rounded-full bg-sage-100 text-brand-soft transition-colors duration-200 group-hover:bg-brand-solid group-hover:text-on-brand">
          <Plus className="ic transition-transform duration-300 ease-spring group-hover:rotate-90" aria-hidden="true" />
        </span>
        {iconOnly ? null : t("topics.new")}
      </Button>
      {open ? <NewTopicEntry projectId={projectId} onClose={() => setOpen(false)} /> : null}
    </>
  );
}

export function NewTopicEntry({
  projectId,
  agentId,
  groupId,
  onClose,
}: {
  projectId?: string;
  agentId?: string;
  groupId?: string;
  onClose: () => void;
}) {
  const { t } = useI18n();
  const session = useSession();
  const { toast } = useToast();
  const agents = useAgents(session.config);
  const machines = useMachines(session.config);
  const directModels = useDirectModels(session.config);
  const modelService = useModelService(
    session.config,
    session.can("agent.manage.own") || session.can("agent.manage.all"),
  );
  const groups = useWorkGroups(session.config);
  const projects = useProjects(session.config);
  const { members } = useMembers(session.config);

  const manageableProjects = (projects.data ?? []).filter((project) => canManageProject(session, project));

  return (
    <Suspense fallback={null}>
      <NewTopicDialog
        open
        config={session.config}
        currentUserId={session.user?.id ?? null}
        agents={agents.data ?? []}
        members={members}
        machines={machines.data ?? []}
        directModels={directModels.data ?? null}
        directModelsLoading={directModels.loading}
        modelService={modelService.data ?? null}
        groups={groups.data ?? []}
        projects={manageableProjects}
        initialProjectId={projectId}
        initialAgentId={agentId}
        initialGroupId={groupId}
        onClose={onClose}
        onCreated={(created) => {
          onClose();
          toast({ message: t("topic.new.created") });
          navigate(`topics/${created.id}`);
        }}
      />
    </Suspense>
  );
}
