import { memo, type ReactNode } from "react";
import { ArrowLeft, Bot, Lock, Menu as MenuIcon, SlidersHorizontal, X } from "lucide-react";

import { ErrorNotice } from "@/components/ErrorNotice";
import type { ConfigSection } from "@/components/agents/AgentConfigSheet";
import { AgentMark } from "@/components/agents/AgentMark";
import type { BotConfigDraftSession } from "@/components/agents/BotConfigPane";
import { EntityAvatar } from "@/components/avatars/EntityAvatar";
import { BotWorkbenchSettingsDrawer } from "@/components/bot/BotWorkbenchOverlays";
import { GentFigure } from "@/components/gent/GentFigure";
import { PagePad } from "@/components/shell/AppShell";
import { Button } from "@/components/ui/button";
import { SidebarTrigger } from "@/components/ui/sidebar";
import { StatePanel } from "@/components/ui/state-panel";
import { agentWho } from "@/lib/agentIdentity";
import type { Agent, Machine } from "@/lib/catalog";
import type { ApiFailure } from "@/lib/errors";
import { useI18n } from "@/lib/i18n";
import type { Member } from "@/lib/identity";

/** Wraps loading and access-error fallback panels in either full-page padding or a drawer header shell. */
export const BotWorkbenchFallbackShell = memo(function BotWorkbenchFallbackShell({
  isDrawer,
  title,
  onClose,
  children,
}: {
  isDrawer: boolean;
  title: string;
  onClose?: () => void;
  children: ReactNode;
}) {
  const { t } = useI18n();
  if (!isDrawer) {
    return <PagePad wide>{children}</PagePad>;
  }
  return (
    <div className="flex h-full min-h-0 flex-col bg-surface">
      <header className="flex min-h-[calc(52px+var(--safe-top))] flex-none items-center justify-between gap-2 border-b border-line-soft px-3.5 pt-[var(--safe-top)] desk:h-[52px]">
        <span className="truncate text-body font-semibold text-ink">{title}</span>
        {onClose ? (
          <Button size="icon-sm" variant="ghost" aria-label={t("common.close")} onClick={onClose}>
            <X className="ic" aria-hidden="true" />
          </Button>
        ) : null}
      </header>
      <div className="grid flex-1 place-items-center p-6">{children}</div>
    </div>
  );
});

/** Renders a centered status card inside the appropriate drawer or mobile-header chrome. */
export const BotWorkbenchCenteredCard = memo(function BotWorkbenchCenteredCard({
  isDrawer,
  title,
  onClose,
  children,
}: {
  isDrawer: boolean;
  title: string;
  onClose?: () => void;
  children: ReactNode;
}) {
  const { t } = useI18n();
  return (
    <div className="flex h-full min-h-0 flex-col bg-bg">
      {isDrawer ? (
        <div className="flex min-h-[calc(52px+var(--safe-top))] flex-none items-center justify-between gap-2 border-b border-line-soft bg-surface px-3.5 pt-[var(--safe-top)] desk:h-[52px]">
          <span className="min-w-0 flex-1 truncate text-body font-semibold text-ink">{title}</span>
          {onClose ? (
            <Button size="icon-sm" variant="ghost" aria-label={t("common.close")} onClick={onClose}>
              <X className="ic" aria-hidden="true" />
            </Button>
          ) : null}
        </div>
      ) : (
        <div className="flex h-12 flex-none items-center gap-2 border-b border-line-soft bg-surface px-3 desk:hidden">
          <SidebarTrigger aria-label={t("nav.workspace")}>
            <MenuIcon className="ic" aria-hidden="true" />
          </SidebarTrigger>
          <span className="min-w-0 flex-1 truncate text-body font-semibold text-ink">{title}</span>
        </div>
      )}
      <div className="grid flex-1 place-items-center p-6">{children}</div>
    </div>
  );
});

/** Renders access denials and missing private bots as calm state panels instead of raw alerts. */
export const BotWorkbenchAccessFailure = memo(function BotWorkbenchAccessFailure({
  isDrawer,
  title,
  failure,
  onRetry,
  onNavigateAgents,
  onClose,
}: {
  isDrawer: boolean;
  title: string;
  failure: ApiFailure;
  onRetry: () => void;
  onNavigateAgents: () => void;
  onClose?: () => void;
}) {
  const { t } = useI18n();
  let content: ReactNode;
  if (failure.code === "forbidden") {
    content = (
      <StatePanel
        kind="permission"
        title={t("bot.workbench.noAccessTitle")}
        body={t("bot.workbench.noAccessBody")}
        action={
          <Button size="sm" variant="default" onClick={onNavigateAgents}>
            {t("agent.back")}
          </Button>
        }
      />
    );
  } else if (failure.code === "not_found") {
    content = (
      <StatePanel
        kind="notFound"
        title={t("bot.workbench.unavailableTitle")}
        body={t("bot.workbench.unavailableBody")}
        action={
          <Button size="sm" variant="default" onClick={onNavigateAgents}>
            {t("agent.back")}
          </Button>
        }
      />
    );
  } else {
    content = <ErrorNotice failure={failure} onRetry={onRetry} />;
  }
  return (
    <BotWorkbenchFallbackShell isDrawer={isDrawer} title={title} onClose={onClose}>
      {content}
    </BotWorkbenchFallbackShell>
  );
});

/** Renders the restricted private-Bot gate with optional management drawer when `agent.can_use` is false. */
export const BotWorkbenchRestrictedState = memo(function BotWorkbenchRestrictedState({
  agent,
  isDrawer,
  canManage,
  creatorDisplayName,
  members,
  machines,
  configOpen,
  configSection,
  botConfigDraft,
  onConfigOpenChange,
  onConfigSectionChange,
  onBotConfigDraftChange,
  onAgentDraftChangesChange,
  onReloadAgent,
  onInvalidateCaches,
  onNavigateOut,
  onClose,
}: {
  agent: Agent;
  isDrawer: boolean;
  canManage: boolean;
  creatorDisplayName: string | null;
  members: Member[];
  machines: Machine[];
  configOpen: boolean;
  configSection: ConfigSection;
  botConfigDraft: BotConfigDraftSession | null;
  onConfigOpenChange: (open: boolean) => void;
  onConfigSectionChange: (section: ConfigSection) => void;
  onBotConfigDraftChange: (draft: BotConfigDraftSession | null) => void;
  onAgentDraftChangesChange: (count: number) => void;
  onReloadAgent: () => void;
  onInvalidateCaches: () => void;
  onNavigateOut: (path: string) => void;
  onClose?: () => void;
}) {
  const { t } = useI18n();
  const isUnifiedBot = Boolean(agent.bot?.enabled && !agent.archived_at);
  const restrictionLabel = !agent.public
    ? creatorDisplayName
      ? t("bot.workbench.privateByCreator", { name: creatorDisplayName })
      : t("bot.workbench.privateOnly")
    : t("bot.workbench.noAccessTitle");

  return (
    <>
      <BotWorkbenchCenteredCard isDrawer={isDrawer} title={agent.name} onClose={onClose}>
        <div className="flex w-full max-w-[360px] flex-col items-center gap-4 rounded-xl border border-line bg-surface p-7 text-center shadow-xs">
          <div className="relative">
            {agent.avatar ? (
              <EntityAvatar
                value={agent.avatar}
                name={agent.name}
                size={68}
                fallback={<AgentMark agentId={agent.id} name={agent.name} size={68} />}
              />
            ) : (
              <GentFigure who={agentWho(agent.id)} expression="calm" width={72} />
            )}
            <span
              aria-hidden="true"
              className="absolute -bottom-1 -right-1 grid size-6 place-items-center rounded-full border border-line bg-surface text-ink-3 shadow-xs"
            >
              <Lock className="h-3.5 w-3.5" />
            </span>
          </div>
          <div className="flex flex-col items-center gap-1.5">
            <h1 className="m-0 text-heading-sm font-semibold text-ink">{agent.name}</h1>
            <span className="text-small text-ink-3">{restrictionLabel}</span>
          </div>
          <div className="flex flex-wrap items-center justify-center gap-2 pt-1">
            {isUnifiedBot ? (
              <>
                {canManage ? (
                  <Button variant="default" onClick={() => onConfigOpenChange(true)}>
                    <SlidersHorizontal className="ic" aria-hidden="true" />
                    {t("agent.studio.configure")}
                  </Button>
                ) : null}
                {!isDrawer ? (
                  <Button variant={canManage ? "ghost" : "default"} onClick={() => onNavigateOut("agents")}>
                    <ArrowLeft className="ic" aria-hidden="true" />
                    {t("agent.back")}
                  </Button>
                ) : null}
              </>
            ) : (
              <>
                <Button variant="default" onClick={() => onNavigateOut(`agents/${agent.id}`)}>
                  <ArrowLeft className="ic" aria-hidden="true" />
                  {t("bot.openAgentDetail")}
                </Button>
                {!isDrawer ? (
                  <Button variant="ghost" onClick={() => onNavigateOut("agents")}>
                    {t("agent.back")}
                  </Button>
                ) : null}
              </>
            )}
          </div>
        </div>
      </BotWorkbenchCenteredCard>
      {canManage && configOpen ? (
        <BotWorkbenchSettingsDrawer
          agent={agent}
          isDrawer={isDrawer}
          members={members}
          machines={machines}
          canManage={canManage}
          open={configOpen}
          section={configSection}
          onOpenChange={onConfigOpenChange}
          onSectionChange={onConfigSectionChange}
          botConfigDraft={botConfigDraft}
          onBotConfigDraftChange={onBotConfigDraftChange}
          onAgentDraftChangesChange={onAgentDraftChangesChange}
          onReloadAgent={onReloadAgent}
          onInvalidateCaches={onInvalidateCaches}
          onNavigateOut={onNavigateOut}
          onClose={onClose}
        />
      ) : null}
    </>
  );
});

/** Renders the empty onboarding card when an agent has not enabled 7x24 Bot mode yet. */
export const BotWorkbenchDisabledState = memo(function BotWorkbenchDisabledState({
  agent,
  isDrawer,
  canManage,
  enabling,
  onEnable,
  onOpenAgentDetail,
  onClose,
}: {
  agent: Agent;
  isDrawer: boolean;
  canManage: boolean;
  enabling: boolean;
  onEnable: () => void;
  onOpenAgentDetail: () => void;
  onClose?: () => void;
}) {
  const { t } = useI18n();
  const unavailable = !agent.enabled || Boolean(agent.archived_at);
  const privateRequired = agent.public;

  return (
    <BotWorkbenchCenteredCard isDrawer={isDrawer} title={agent.name} onClose={onClose}>
      <div className="flex w-full max-w-[360px] flex-col items-center gap-4 rounded-xl border border-line bg-surface p-7 text-center shadow-xs">
        {agent.avatar ? (
          <EntityAvatar
            value={agent.avatar}
            name={agent.name}
            size={68}
            fallback={<AgentMark agentId={agent.id} name={agent.name} size={68} />}
          />
        ) : (
          <GentFigure who={agentWho(agent.id)} expression="sleepy" width={72} />
        )}
        <div className="flex flex-col items-center gap-1.5">
          <h1 className="m-0 text-heading-sm font-semibold text-ink">{agent.name}</h1>
          <span className="text-small text-ink-3">{t("bot.workbench.notEnabled")}</span>
          {unavailable ? (
            <span className="text-micro text-warn">{t("bot.config.agentUnavailable")}</span>
          ) : privateRequired ? (
            <span className="text-micro text-warn">{t("bot.config.privateOnly")}</span>
          ) : null}
          {!canManage && !unavailable && !privateRequired ? (
            <span className="text-micro text-ink-4">{t("bot.workbench.readOnlyEnable")}</span>
          ) : null}
        </div>
        <div className="flex flex-wrap items-center justify-center gap-2 pt-1">
          {canManage ? (
            <Button
              variant="primary"
              disabled={enabling || unavailable || privateRequired}
              onClick={onEnable}
            >
              <Bot className="ic" aria-hidden="true" />
              {t("bot.action.enable")}
            </Button>
          ) : null}
          <Button variant="default" onClick={onOpenAgentDetail}>
            <ArrowLeft className="ic" aria-hidden="true" />
            {t("bot.openAgentDetail")}
          </Button>
        </div>
      </div>
    </BotWorkbenchCenteredCard>
  );
});
