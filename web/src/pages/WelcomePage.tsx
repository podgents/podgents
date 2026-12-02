import { useMemo, useState, type ReactNode } from "react";
import {
  ArrowRight,
  Bot,
  Check,
  Columns3,
  Compass,
  Cpu,
  GitBranch,
  LayoutDashboard,
  MessageSquarePlus,
  Package,
  Plus,
  Server,
  UserPlus,
} from "lucide-react";

import { AgentCreateSheet } from "@/components/agents/AgentCreateSheet";
import { activeMachines } from "@/components/agents/runtime";
import { GentFigure } from "@/components/gent/GentFigure";
import { ConnectMachineDialog } from "@/components/infra/ConnectMachineDialog";
import { InviteMemberDialog } from "@/components/settings/InviteMemberDialog";
import { PagePad } from "@/components/shell/AppShell";
import { visibleNav } from "@/components/shell/nav";
import { NewTopicEntry } from "@/components/shell/NewTopicButton";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { useAgents, useMachines, useModelService } from "@/hooks/useCatalog";
import { useConsoleTopics } from "@/hooks/useConsole";
import { useMeta } from "@/hooks/useControlPlane";
import { cn } from "@/lib/cn";
import { localRuntimeBridge } from "@/lib/desktop";
import { useI18n } from "@/lib/i18n";
import { navigate } from "@/lib/router";
import { useSession } from "@/lib/session";
import { useOptionalOnboarding } from "@/providers/onboarding";

interface LaunchStepCardProps {
  index: number;
  icon: ReactNode;
  title: string;
  body: string;
  done: boolean;
  doneLabel?: string;
  active: boolean;
  actions: ReactNode;
}

function LaunchStepCard({ index, icon, title, body, done, doneLabel, active, actions }: LaunchStepCardProps) {
  return (
    <section
      className={cn(
        "relative flex flex-col justify-between rounded-[16px] border p-5 transition-all duration-200",
        done
          ? "border-ok-line/70 bg-surface"
          : active
            ? "border-brand-500/45 bg-surface shadow-sm"
            : "border-line bg-surface-2/70",
      )}
    >
      <div>
        <div className="flex items-center justify-between gap-2">
          <span
            className={cn(
              "grid size-9 place-items-center rounded-[10px] border transition-colors",
              done
                ? "border-ok-line bg-ok-bg text-ok"
                : active
                  ? "border-sage-200 bg-sage-50 text-brand-soft"
                  : "border-line-soft bg-surface text-ink-3",
            )}
          >
            {done ? <Check className="h-4.5 w-4.5" aria-hidden="true" /> : icon}
          </span>
          <span
            className={cn(
              "font-mono text-tiny font-medium tabular-nums",
              done ? "text-ok" : active ? "text-brand-soft" : "text-ink-4",
            )}
          >
            {String(index).padStart(2, "0")}
          </span>
        </div>

        <h2 className="m-0 mt-4 text-title font-semibold tracking-tight text-ink">{title}</h2>

        {done && doneLabel ? (
          <div className="mt-2 inline-flex items-center gap-1.5 rounded-pill bg-ok-bg px-2.5 py-0.5 text-tiny font-medium text-ok">
            <Check className="h-3 w-3" aria-hidden="true" />
            <span>{doneLabel}</span>
          </div>
        ) : (
          <p className="m-0 mt-1.5 text-small leading-[1.6] text-ink-3">{body}</p>
        )}
      </div>

      <div className="mt-5 flex flex-wrap items-center gap-2">{actions}</div>
    </section>
  );
}

interface QuickTileProps {
  icon: ReactNode;
  label: string;
  onClick: () => void;
}

function QuickTile({ icon, label, onClick }: QuickTileProps) {
  return (
    <button
      type="button"
      onClick={onClick}
      className={cn(
        "group flex items-center gap-2.5 rounded-[12px] border border-line bg-surface px-3.5 py-2.5 text-left",
        "transition-colors duration-150 hover:border-line-2 hover:bg-surface-2 focus-visible:outline-none focus-visible:shadow-ring",
      )}
    >
      <span className="grid size-7 flex-none place-items-center rounded-[8px] bg-surface-3 text-ink-2 transition-colors group-hover:bg-sage-50 group-hover:text-brand-soft">
        {icon}
      </span>
      <span className="min-w-0 flex-1 truncate text-body font-medium text-ink">{label}</span>
      <ArrowRight
        className="h-3.5 w-3.5 flex-none text-ink-4 transition-transform duration-150 group-hover:translate-x-0.5 group-hover:text-ink-2"
        aria-hidden="true"
      />
    </button>
  );
}

/**
 * Workspace first-screen onboarding launchpad (`#/welcome`).
 *
 * Detects live readiness across runtime, agents, and topics, offering direct in-place setup dialogs
 * for new workspaces and clean entry shortcuts when joining an already active workspace.
 */
export function WelcomePage() {
  const { t } = useI18n();
  const session = useSession();
  const onboarding = useOptionalOnboarding();

  const canConnectMachine = session.can("infra.machine.connect");
  const canManageSettings = session.can("workspace.settings.update");
  const canCreateTopic = session.can("collab.topic.create");
  const canReadTopics = session.can("collab.topic.message");
  const canInvite = session.can("workspace.member.invite");
  const canManageConnections = session.can("workspace.connection.manage");
  const canReadApps = session.can("app.read");
  const canReadInfra = session.can("infra.read");

  const metaState = useMeta(session.config);
  const machinesState = useMachines(session.config);
  const modelServiceState = useModelService(session.config);
  const agentsState = useAgents(session.config);
  const topicsState = useConsoleTopics(session.config);

  const [connectOpen, setConnectOpen] = useState(false);
  const [createAgentOpen, setCreateAgentOpen] = useState(false);
  const [newTopicOpen, setNewTopicOpen] = useState(false);
  const [inviteOpen, setInviteOpen] = useState(false);

  const machines = useMemo(() => activeMachines(machinesState.data), [machinesState.data]);
  const officialRuntimeEnabled = metaState.meta?.features.official_runtime !== false;
  const officialRuntimeReady = Boolean(
    officialRuntimeEnabled &&
      modelServiceState.data?.api_key_configured &&
      modelServiceState.data.models.length > 0,
  );
  const localRuntimeAvailable = Boolean(localRuntimeBridge()) && session.can("infra.runtime.local");

  const runtimeDone = machines.length > 0 || officialRuntimeReady || localRuntimeAvailable;
  const runtimeDoneLabel =
    machines.length > 0
      ? t("launchpad.step.runtime.doneMachines", { count: machines.length })
      : officialRuntimeReady
        ? t("launchpad.step.runtime.doneOfficial")
        : localRuntimeAvailable
          ? t("launchpad.step.runtime.doneLocal")
          : undefined;

  const activeAgents = useMemo(
    () => (agentsState.data ?? []).filter((agent) => !agent.archived_at),
    [agentsState.data],
  );
  const agentDone = activeAgents.length > 0;

  const activeTopics = useMemo(
    () => (topicsState.data ?? []).filter((topic) => !topic.archived_at),
    [topicsState.data],
  );
  const topicDone = activeTopics.length > 0;

  const completedSteps = [runtimeDone, agentDone, topicDone].filter(Boolean).length;
  const allReady = completedSteps === 3;
  const currentStep = !runtimeDone ? 1 : !agentDone ? 2 : !topicDone ? 3 : 0;

  const workspaceId = session.workspace?.id ?? "";
  const workspaceName = session.workspace?.name ?? t("app.name");
  const displayName = session.user?.display_name?.trim() || "";

  const enterWorkspace = () => {
    if (workspaceId) onboarding?.markWorkspaceWelcomed(workspaceId);
    const entries = visibleNav(session.can);
    const target = entries.some((item) => item.key === "topics") ? "topics" : entries[0]?.key ?? "console";
    navigate(target);
  };

  const quickTiles: QuickTileProps[] = [];
  if (canInvite) {
    quickTiles.push({
      icon: <UserPlus className="h-3.5 w-3.5" aria-hidden="true" />,
      label: t("launchpad.more.invite"),
      onClick: () => setInviteOpen(true),
    });
  }
  if (canReadTopics) {
    quickTiles.push({
      icon: <Columns3 className="h-3.5 w-3.5" aria-hidden="true" />,
      label: t("launchpad.more.plaza"),
      onClick: () => {
        if (workspaceId) onboarding?.markWorkspaceWelcomed(workspaceId);
        navigate("topics/plaza");
      },
    });
  }
  quickTiles.push({
    icon: <LayoutDashboard className="h-3.5 w-3.5" aria-hidden="true" />,
    label: t("launchpad.more.console"),
    onClick: () => {
      if (workspaceId) onboarding?.markWorkspaceWelcomed(workspaceId);
      navigate("console");
    },
  });
  if (canManageConnections) {
    quickTiles.push({
      icon: <GitBranch className="h-3.5 w-3.5" aria-hidden="true" />,
      label: t("launchpad.more.connections"),
      onClick: () => navigate("settings/connections"),
    });
  }
  if (canReadApps) {
    quickTiles.push({
      icon: <Package className="h-3.5 w-3.5" aria-hidden="true" />,
      label: t("launchpad.more.apps"),
      onClick: () => navigate("apps"),
    });
  }
  if (canReadInfra) {
    quickTiles.push({
      icon: <Server className="h-3.5 w-3.5" aria-hidden="true" />,
      label: t("launchpad.more.infra"),
      onClick: () => navigate("infra/clusters"),
    });
  }

  return (
    <PagePad className="max-w-[980px] py-6 desk:py-10">
      <div className="flex flex-col gap-7 animate-rise">
        {/* Greeting header with live readiness strip */}
        <header className="relative overflow-hidden rounded-[20px] border border-line bg-surface px-6 py-6 desk:px-8 desk:py-7">
          <div
            aria-hidden="true"
            className="pointer-events-none absolute -right-14 -top-16 h-48 w-48 rounded-full bg-sage-100/70 blur-3xl"
          />
          <div className="relative flex flex-col gap-5 desk:flex-row desk:items-center desk:justify-between">
            <div className="flex items-center gap-4">
              <div className="hidden flex-none desk:block">
                <GentFigure
                  who="gent"
                  expression={allReady ? "happy" : "wink"}
                  pose={allReady ? "wave" : "idle"}
                  width={84}
                />
              </div>
              <div className="min-w-0">
                <div className="flex flex-wrap items-center gap-2">
                  <Badge variant="neutral">{workspaceName}</Badge>
                  {allReady ? (
                    <Badge variant="ok">
                      <Check className="h-3 w-3" aria-hidden="true" />
                      {t("launchpad.readyBadge")}
                    </Badge>
                  ) : null}
                </div>
                <h1 className="m-0 mt-2 text-heading font-semibold tracking-tight text-ink">
                  {displayName ? t("launchpad.greeting", { name: displayName }) : t("launchpad.greetingDefault")}
                </h1>

                <div className="mt-3 flex items-center gap-3">
                  <div className="flex items-center gap-1.5" aria-hidden="true">
                    {[runtimeDone, agentDone, topicDone].map((done, idx) => (
                      <span
                        key={idx}
                        className={cn(
                          "h-1.5 w-10 rounded-full transition-colors duration-300",
                          done ? "bg-brand-500" : "bg-line",
                        )}
                      />
                    ))}
                  </div>
                  <span className="font-mono text-tiny text-ink-3 tabular-nums">
                    {t("launchpad.progress", { done: completedSteps, total: 3 })}
                  </span>
                </div>
              </div>
            </div>

            <div className="flex flex-none items-center gap-2">
              <Button variant={allReady ? "primary" : "outline"} onClick={enterWorkspace}>
                {allReady ? t("launchpad.startUsing") : t("launchpad.enterWorkspace")}
                <ArrowRight className="h-4 w-4" aria-hidden="true" />
              </Button>
            </div>
          </div>
        </header>

        {/* Three live launchpad milestones */}
        <div className="grid grid-cols-1 gap-4 desk:grid-cols-3">
          <LaunchStepCard
            index={1}
            icon={<Cpu className="h-4.5 w-4.5" aria-hidden="true" />}
            title={t("launchpad.step.runtime.title")}
            body={t("launchpad.step.runtime.body")}
            done={runtimeDone}
            doneLabel={runtimeDoneLabel}
            active={currentStep === 1}
            actions={
              runtimeDone ? (
                canReadInfra ? (
                  <Button size="sm" variant="ghost" onClick={() => navigate("infra/machines")}>
                    {t("nav.infra")}
                    <ArrowRight className="h-3.5 w-3.5" aria-hidden="true" />
                  </Button>
                ) : null
              ) : (
                <>
                  {canConnectMachine ? (
                    <Button
                      size="sm"
                      variant={currentStep === 1 ? "primary" : "outline"}
                      onClick={() => setConnectOpen(true)}
                    >
                      <Plus className="h-3.5 w-3.5" aria-hidden="true" />
                      {t("launchpad.step.runtime.connect")}
                    </Button>
                  ) : null}
                  {canManageSettings && officialRuntimeEnabled ? (
                    <Button size="sm" variant="ghost" onClick={() => navigate("settings/modelService")}>
                      {t("launchpad.step.runtime.modelService")}
                    </Button>
                  ) : null}
                  {!canConnectMachine && !canManageSettings ? (
                    <span className="text-tiny text-ink-3">{t("launchpad.step.runtime.waitAdmin")}</span>
                  ) : null}
                </>
              )
            }
          />

          <LaunchStepCard
            index={2}
            icon={<Bot className="h-4.5 w-4.5" aria-hidden="true" />}
            title={t("launchpad.step.agent.title")}
            body={t("launchpad.step.agent.body")}
            done={agentDone}
            doneLabel={agentDone ? t("launchpad.step.agent.done", { count: activeAgents.length }) : undefined}
            active={currentStep === 2}
            actions={
              agentDone ? (
                <>
                  <Button size="sm" variant="ghost" onClick={() => navigate("agents")}>
                    {t("launchpad.step.agent.browse")}
                    <ArrowRight className="h-3.5 w-3.5" aria-hidden="true" />
                  </Button>
                  <Button size="sm" variant="ghost" onClick={() => setCreateAgentOpen(true)}>
                    <Plus className="h-3.5 w-3.5" aria-hidden="true" />
                    {t("launchpad.step.agent.action")}
                  </Button>
                </>
              ) : (
                <Button
                  size="sm"
                  variant={currentStep === 2 ? "primary" : "outline"}
                  onClick={() => setCreateAgentOpen(true)}
                >
                  <Plus className="h-3.5 w-3.5" aria-hidden="true" />
                  {t("launchpad.step.agent.action")}
                </Button>
              )
            }
          />

          <LaunchStepCard
            index={3}
            icon={<MessageSquarePlus className="h-4.5 w-4.5" aria-hidden="true" />}
            title={t("launchpad.step.topic.title")}
            body={t("launchpad.step.topic.body")}
            done={topicDone}
            doneLabel={topicDone ? t("launchpad.step.topic.done", { count: activeTopics.length }) : undefined}
            active={currentStep === 3}
            actions={
              topicDone ? (
                <>
                  <Button size="sm" variant="ghost" onClick={enterWorkspace}>
                    {t("launchpad.step.topic.open")}
                    <ArrowRight className="h-3.5 w-3.5" aria-hidden="true" />
                  </Button>
                  {canCreateTopic ? (
                    <Button size="sm" variant="ghost" onClick={() => setNewTopicOpen(true)}>
                      <Plus className="h-3.5 w-3.5" aria-hidden="true" />
                      {t("launchpad.step.topic.action")}
                    </Button>
                  ) : null}
                </>
              ) : canCreateTopic ? (
                <Button
                  size="sm"
                  variant={currentStep === 3 ? "primary" : "outline"}
                  onClick={() => setNewTopicOpen(true)}
                >
                  <Plus className="h-3.5 w-3.5" aria-hidden="true" />
                  {t("launchpad.step.topic.action")}
                </Button>
              ) : (
                <Button size="sm" variant="outline" onClick={enterWorkspace}>
                  {t("launchpad.step.topic.open")}
                </Button>
              )
            }
          />
        </div>

        {/* Permission-aware exploration strip */}
        {quickTiles.length > 0 ? (
          <section className="flex flex-col gap-3">
            <div className="flex items-center justify-between gap-2">
              <h2 className="m-0 text-small font-medium text-ink-3">{t("launchpad.more.title")}</h2>
              <button
                type="button"
                onClick={() => navigate("settings/guides")}
                className="inline-flex items-center gap-1.5 rounded-sm px-2 py-1 text-tiny text-ink-3 transition-colors hover:bg-surface-3 hover:text-ink"
              >
                <Compass className="h-3.5 w-3.5" aria-hidden="true" />
                <span>{t("launchpad.more.guides")}</span>
              </button>
            </div>
            <div className="grid grid-cols-1 gap-2.5 sm:grid-cols-2 desk:grid-cols-3">
              {quickTiles.map((tile) => (
                <QuickTile key={tile.label} {...tile} />
              ))}
            </div>
          </section>
        ) : null}
      </div>

      {canConnectMachine ? (
        <ConnectMachineDialog
          open={connectOpen}
          onClose={() => setConnectOpen(false)}
          onConnected={() => {
            machinesState.reload();
          }}
        />
      ) : null}

      <AgentCreateSheet
        open={createAgentOpen}
        onClose={() => {
          setCreateAgentOpen(false);
          agentsState.reload();
        }}
      />

      {newTopicOpen ? (
        <NewTopicEntry
          onClose={() => {
            setNewTopicOpen(false);
            topicsState.reload();
          }}
        />
      ) : null}

      {canInvite ? (
        <InviteMemberDialog
          open={inviteOpen}
          onClose={() => setInviteOpen(false)}
        />
      ) : null}
    </PagePad>
  );
}
