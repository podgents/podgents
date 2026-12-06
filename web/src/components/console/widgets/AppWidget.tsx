import { Container, GitBranch, Rocket } from "lucide-react";

import { AppMark, shortSource, targetToneOf, trunkBranchOf, worstTone, type AppHealthTone } from "@/components/apps/shared";
import { EntityAvatar } from "@/components/avatars/EntityAvatar";
import { UserAvatar } from "@/components/avatars/UserAvatar";
import { useConsoleData } from "@/components/console/ConsoleDataContext";
import { ResponsibleAgentCardPill } from "@/components/ops/ResponsibleAgentControl";
import { memberName } from "@/components/settings/shared";
import { ModuleCard } from "@/components/shell/ModulePage";
import { Menu, MenuItem, MenuLabel, MenuSeparator } from "@/components/ui/menu";
import { EntityLink } from "@/components/ui/entity-link";
import { StatusDot } from "@/components/ui/pill";
import { cn } from "@/lib/cn";
import type { WidgetSize } from "@/lib/console";
import type { App } from "@/lib/delivery";
import type { Member } from "@/lib/identity";
import type { Environment } from "@/lib/infra";
import type { OpsAssignment } from "@/lib/ops";
import { useI18n } from "@/lib/i18n";
import { navigate } from "@/lib/router";
import { useSession } from "@/lib/session";
import { useFormat } from "@/lib/useFormat";

/**
 * Canonical unified App card shared between the Console desktop (2x2, 3x2, 4x2)
 * and the Apps module list page (Card and List modes).
 */
export function AppCard({
  app,
  envKnown,
  envFailed = false,
  envRows,
  environments,
  canManage,
  owner,
  responsibleAgent,
  projectName,
  embedded = false,
  wide = false,
  onDeploy,
}: {
  app: App;
  envKnown: boolean;
  envFailed?: boolean;
  envRows: { environment: Environment; tone: AppHealthTone; failed?: number }[];
  environments: Environment[];
  canManage: boolean;
  owner?: Member;
  responsibleAgent?: OpsAssignment;
  projectName?: string;
  embedded?: boolean;
  wide?: boolean;
  onDeploy: (environment: Environment) => void;
}) {
  const { t } = useI18n();
  const format = useFormat();
  const tone: AppHealthTone = envKnown ? worstTone(envRows.map((row) => row.tone)) : "off";
  const branch = app.source === "git" ? trunkBranchOf(app) : app.image?.platform;

  return (
    <ModuleCard
      href={`#/apps/${app.id}`}
      label={t("console.apps.open", { name: app.name })}
      overlay
      embedded={embedded}
      media={<EntityAvatar value={app.avatar} name={app.name} size={42} fallback={<AppMark size={42} />} />}
      title={app.name}
      badges={
        !envKnown ? (
          envFailed ? null : (
            <span className="size-2 animate-pulse-soft rounded-full bg-surface-3" aria-hidden="true" />
          )
        ) : (
          <StatusDot tone={tone === "off" ? "off" : tone} />
        )
      }
      subtitle={app.description || (app.source === "git" ? app.git?.repository : app.image?.reference) || "—"}
      meta={
        <>
          {app.source === "git" ? (
            <GitBranch className="ic h-3.5 w-3.5 flex-none text-ink-4" aria-hidden="true" />
          ) : (
            <Container className="ic h-3.5 w-3.5 flex-none text-ink-4" aria-hidden="true" />
          )}
          <span className="mono min-w-0 flex-1 truncate text-ink-3" title={app.git?.repository ?? app.image?.reference}>
            {shortSource(app.git?.repository ?? app.image?.reference ?? "")}
          </span>
          {branch ? (
            <span className="ml-auto flex-none rounded-pill bg-surface px-2 py-0.5 font-mono text-micro text-ink-3">
              {branch}
            </span>
          ) : null}
        </>
      }
      footer={
        <>
          {responsibleAgent ? (
            <ResponsibleAgentCardPill assignment={responsibleAgent} />
          ) : owner ? (
            <UserAvatar
              name={memberName(owner)}
              avatar={owner.avatar}
              color={owner.avatar_color}
              size={20}
            />
          ) : projectName ? (
            <EntityLink
              kind="project"
              id={app.project_ids?.[0]}
              name={projectName}
              variant="inline"
              className="text-ink-3"
            />
          ) : null}
          <span className="min-w-0 flex-1 truncate text-ink-4">
            {app.latest_version ? format.relative(app.latest_version.created_at) : "—"}
          </span>
        </>
      }
      footerActions={
        <AppDeployTrigger
          app={app}
          canManage={canManage}
          environments={environments}
          envRows={envRows}
          onDeploy={onDeploy}
        />
      }
    >
      <AppEnvironmentGrid
        app={app}
        envKnown={envKnown}
        envFailed={envFailed}
        envRows={envRows}
        canManage={canManage}
        wide={wide}
        branch={branch}
        onDeploy={onDeploy}
      />
    </ModuleCard>
  );
}

/**
 * Single-app desktop widget across 1x1, 2x1, 2x2, 3x2 and 4x2 proportions.
 * Shows clickable per-environment health tiles and a tactile bottom deploy pill.
 */
export function AppWidget({ app, size }: { app: App; size: WidgetSize }) {
  const { t } = useI18n();
  const session = useSession();
  const { environments, envIndex, projectsById, openDeploy } = useConsoleData();

  const perEnv = envIndex.data?.byApp.get(app.id);
  const envKnown = Boolean(envIndex.data) || environments.length === 0;
  const envRows = environments
    .filter((environment) => perEnv?.has(environment.id))
    .map((environment) => ({
      environment,
      tone: targetToneOf(perEnv?.get(environment.id)?.states ?? []),
    }));
  const tone: AppHealthTone | null = envKnown ? worstTone(envRows.map((row) => row.tone)) : null;
  const canManage = app.owner_id === session.user?.id || session.can("app.config.save");
  const branch = app.source === "git" ? app.git?.branch ?? app.git?.commit : app.image?.platform;
  const projectNames = (app.project_ids ?? [])
    .map((id) => projectsById.get(id)?.name)
    .filter((name): name is string => Boolean(name));

  if (size === "1x1") {
    return (
      <div className="relative flex h-full flex-col justify-between p-3">
        <a
          href={`#/apps/${app.id}`}
          aria-label={t("console.apps.open", { name: app.name })}
          className="absolute inset-0 z-0 rounded-[20px] focus-visible:outline-none focus-visible:shadow-ring"
        />
        <div className="pointer-events-none relative z-10 flex items-start justify-between">
          <EntityAvatar value={app.avatar} name={app.name} size={38} fallback={<AppMark size={38} />} />
          {tone ? <StatusDot tone={tone === "off" ? "off" : tone} className="mt-1" /> : null}
        </div>
        <b className="pointer-events-none relative z-10 line-clamp-2 text-tiny font-semibold leading-snug text-ink">
          {app.name}
        </b>
      </div>
    );
  }

  if (size === "2x1") {
    return (
      <div className="relative flex h-full items-center gap-3 px-3.5 py-2.5">
        <a
          href={`#/apps/${app.id}`}
          aria-label={t("console.apps.open", { name: app.name })}
          className="absolute inset-0 z-0 rounded-[20px] focus-visible:outline-none focus-visible:shadow-ring"
        />
        <EntityAvatar
          value={app.avatar}
          name={app.name}
          size={38}
          fallback={<AppMark size={38} />}
          className="pointer-events-none relative z-10"
        />
        <div className="pointer-events-none relative z-10 min-w-0 flex-1">
          <div className="flex min-w-0 items-center gap-1.5">
            <b className="min-w-0 truncate text-body font-semibold text-ink">{app.name}</b>
            {tone ? <StatusDot tone={tone === "off" ? "off" : tone} /> : null}
          </div>
          <div className="mt-0.5 flex min-w-0 items-center gap-1 text-micro text-ink-3">
            {envRows.length > 0 ? (
              <span className="truncate">{envRows.map((row) => row.environment.name).join(" · ")}</span>
            ) : (
              <span className="truncate text-ink-4">{branch || t("console.apps.noEnv")}</span>
            )}
          </div>
        </div>
        <div className="pointer-events-auto relative z-20 flex-none">
          <AppDeployTrigger
            app={app}
            canManage={canManage}
            environments={environments}
            envRows={envRows}
            compact
            onDeploy={(environment) => openDeploy(app, environment)}
          />
        </div>
      </div>
    );
  }

  return (
    <AppCard
      app={app}
      envKnown={envKnown}
      envRows={envRows}
      environments={environments}
      canManage={canManage}
      projectName={projectNames[0]}
      embedded
      wide={size === "3x2" || size === "4x2"}
      onDeploy={(environment) => openDeploy(app, environment)}
    />
  );
}

/**
 * Shared per-environment interactive health tiles used in both the Console AppWidget
 * and the Apps module list cards.
 */
export function AppEnvironmentGrid({
  app,
  envKnown,
  envFailed = false,
  envRows,
  canManage,
  wide = false,
  branch,
  onDeploy,
}: {
  app: App;
  envKnown: boolean;
  envFailed?: boolean;
  envRows: { environment: Environment; tone: AppHealthTone; failed?: number }[];
  canManage: boolean;
  wide?: boolean;
  branch?: string;
  onDeploy: (environment: Environment) => void;
}) {
  const { t } = useI18n();
  const visible = wide ? 6 : 4;

  if (!envKnown) {
    if (envFailed) {
      return <span className="text-tiny text-ink-4">—</span>;
    }
    return (
      <div className="grid grid-cols-2 gap-1.5">
        <span className="h-8 animate-pulse-soft rounded-xl bg-surface-3/60" aria-hidden="true" />
        <span className="h-8 animate-pulse-soft rounded-xl bg-surface-3/40" aria-hidden="true" />
      </div>
    );
  }

  if (envRows.length === 0) {
    return (
      <div className="flex items-center justify-between gap-2 rounded-xl bg-surface/70 px-2.5 py-1.5">
        <span className="truncate font-mono text-micro text-ink-3">
          {branch || app.latest_version?.commit_sha?.slice(0, 7) || t("apps.card.envNone")}
        </span>
        <span className="flex-none font-mono text-micro text-ink-4">:{app.service_port}</span>
      </div>
    );
  }

  return (
    <div className={cn("grid gap-1.5", wide ? "grid-cols-2 desk:grid-cols-3" : "grid-cols-2")}>
      {envRows.slice(0, visible).map((row) =>
        canManage ? (
          <button
            key={row.environment.id}
            type="button"
            onClick={(event) => {
              event.stopPropagation();
              onDeploy(row.environment);
            }}
            className="console-inset-tile-interactive pointer-events-auto relative z-20 flex min-w-0 items-center gap-2 rounded-xl bg-surface/85 px-2.5 py-1.5 text-left transition-all duration-150 hover:bg-surface focus-visible:outline-none focus-visible:shadow-ring"
          >
            <StatusDot tone={row.tone === "off" ? "off" : row.tone} />
            <span className="min-w-0 flex-1 truncate text-tiny font-medium text-ink">
              {row.environment.name}
            </span>
            {row.failed && row.failed > 0 ? (
              <b className="flex-none font-medium text-micro text-err">{t("apps.card.failed", { count: row.failed })}</b>
            ) : null}
          </button>
        ) : (
          <EntityLink
            key={row.environment.id}
            kind="environment"
            id={row.environment.id}
            name={row.environment.name}
            variant="plain"
            className="console-inset-tile-interactive flex min-w-0 items-center gap-2 rounded-xl bg-surface/75 px-2.5 py-1.5 text-left hover:bg-surface"
          >
            <StatusDot tone={row.tone === "off" ? "off" : row.tone} />
            <span className="min-w-0 flex-1 truncate text-tiny font-medium text-ink">
              {row.environment.name}
            </span>
            {row.failed && row.failed > 0 ? (
              <b className="flex-none font-medium text-micro text-err">{t("apps.card.failed", { count: row.failed })}</b>
            ) : null}
          </EntityLink>
        ),
      )}
      {envRows.length > visible ? (
        <span className="console-inset-tile inline-flex items-center justify-center rounded-xl px-2.5 py-1.5 font-mono text-micro tabular-nums text-ink-4">
          +{envRows.length - visible}
        </span>
      ) : null}
    </div>
  );
}

export function AppDeployTrigger({
  app,
  canManage,
  environments,
  envRows,
  compact = false,
  onDeploy,
}: {
  app: App;
  canManage: boolean;
  environments: Environment[];
  envRows: { environment: Environment; tone: AppHealthTone }[];
  compact?: boolean;
  onDeploy: (environment: Environment) => void;
}) {
  const { t } = useI18n();
  const pillClass = cn(
    "console-action-pill inline-flex items-center justify-center gap-1 rounded-pill font-medium focus-visible:outline-none focus-visible:shadow-ring",
    compact ? "size-7" : "h-7 px-2.5 text-micro",
  );

  if (!canManage) {
    return (
      <a
        href={`#/apps/${app.id}/deploy`}
        aria-label={t("console.apps.release")}
        title={t("console.apps.release")}
        className={pillClass}
      >
        <Rocket className="h-3.5 w-3.5" aria-hidden="true" />
        {compact ? null : <span>{t("console.action.deploy")}</span>}
      </a>
    );
  }

  return (
    <Menu
      align="end"
      trigger={({ open }) => (
        <button
          type="button"
          className={pillClass}
          aria-label={t("console.apps.deploy", { name: app.name })}
          title={t("console.apps.deploy", { name: app.name })}
          aria-expanded={open}
        >
          <Rocket className="h-3.5 w-3.5" aria-hidden="true" />
          {compact ? null : <span>{t("console.action.deploy")}</span>}
        </button>
      )}
    >
      {({ close }) => (
        <>
          <MenuLabel>{t("console.apps.deployEnv")}</MenuLabel>
          {environments.map((environment) => {
            const envTone = envRows.find((item) => item.environment.id === environment.id)?.tone;
            return (
              <MenuItem
                key={environment.id}
                icon={<StatusDot tone={envTone && envTone !== "off" ? envTone : "off"} />}
                onSelect={() => {
                  close();
                  onDeploy(environment);
                }}
              >
                {environment.name}
              </MenuItem>
            );
          })}
          {environments.length === 0 ? (
            <div className="px-2 py-1.5 text-micro text-ink-3">{t("console.apps.deployNoEnv")}</div>
          ) : null}
          <MenuSeparator />
          <MenuItem
            icon={<Rocket className="h-3.5 w-3.5" />}
            onSelect={() => {
              close();
              navigate(`apps/${app.id}/deploy`);
            }}
          >
            {t("console.apps.release")}
          </MenuItem>
        </>
      )}
    </Menu>
  );
}
