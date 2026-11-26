import { useState, type ReactNode } from "react";
import { Layers, Plug, Target, UserPlus, Workflow } from "lucide-react";

import { PagePad, } from "@/components/shell/AppShell";
import { ConnectMachineDialog } from "@/components/infra/ConnectMachineDialog";
import { InviteMemberDialog } from "@/components/settings/InviteMemberDialog";
import { Gent } from "@/components/gent/Gent";
import { GentFigure } from "@/components/gent/GentFigure";
import { Button } from "@/components/ui/button";
import { Card } from "@/components/ui/card";
import { Pill } from "@/components/ui/pill";
import { useI18n } from "@/lib/i18n";
import { useSession } from "@/lib/session";
import { cn } from "@/lib/cn";

const TOOLS = [
  { id: "claude-code", label: "Claude Code", color: "#D36B49" },
  { id: "codex", label: "Codex", color: "#13201C" },
  { id: "pi", label: "Pi", color: "#3A7FC2" },
  { id: "qoder", label: "Qoder CLI", color: "#5B5BD6" },
  { id: "cursor", label: "Cursor Agent", color: "#111827" },
] as const;

/**
 * Empty workspace onboarding.
 *
 * Connecting a machine reuses the infrastructure dialog and the same success rule; members see
 * "an admin must generate the command" instead of the command itself. Later steps state
 * what they need and when, with no sample commands, tokens or fake progress.
 */
export function WelcomePage() {
  const { t } = useI18n();
  const session = useSession();
  const [inviteOpen, setInviteOpen] = useState(false);
  const [connectOpen, setConnectOpen] = useState(false);
  const canManage = session.can("infra.machine.connect");
  const name = session.user?.display_name ?? "";

  return (
    <>
      <PagePad wide className="max-w-[1200px]">
        <section className="grid items-center gap-5 overflow-hidden rounded-lg border border-line bg-surface px-9 py-7 desk:grid-cols-[minmax(0,1fr)_260px]">
          <div>
            <Pill tone="run" className="mb-3">
              {t("welcome.badge")}
            </Pill>
            <h1 className="m-0 mb-2 text-display font-bold tracking-[-0.01em] text-ink">
              {t("welcome.title", { name })}
            </h1>
            <p className="m-0 max-w-[540px] text-base-lg leading-[1.7] text-ink-3">{t("welcome.body")}</p>
            <div className="mt-5.5 flex flex-wrap items-center gap-2.5">
              <Button
                variant="primary"
                size="lg"
                onClick={() => setConnectOpen(true)}
                disabled={!canManage}
                title={canManage ? undefined : t("welcome.connectPermission")}
              >
                <Plug className="ic" aria-hidden="true" />
                {t("welcome.connect")}
              </Button>
              <Button size="lg" onClick={() => setInviteOpen(true)} disabled={!canManage}>
                <UserPlus className="ic" aria-hidden="true" />
                {t("welcome.invite")}
              </Button>
            </div>
            {!canManage ? <p className="m-0 mt-2 text-small text-ink-3">{t("welcome.connectPermission")}</p> : null}
          </div>
          <GentFigure expression="happy" prop="laptop" pose="wave" width={230} className="hidden justify-self-end desk:block" />
        </section>

        <div className="mt-5 grid gap-4 desk:grid-cols-3">
          <Card className="flex animate-rise flex-col gap-3 border-terra p-5">
            <div className="flex items-center gap-2.5">
              <span className="grid h-[30px] w-[30px] place-items-center rounded-[10px] bg-terra font-mono text-body font-bold text-white">
                1
              </span>
              <h3 className="m-0 text-title font-bold text-ink">{t("welcome.step1.title")}</h3>
              <Pill tone="run" className="ml-auto">
                <i className="h-1.5 w-1.5 rounded-full bg-current" />
                {t("welcome.stepState.current")}
              </Pill>
            </div>
            <p className="m-0 text-body leading-[1.65] text-ink-3">{t("welcome.step1.body")}</p>
            {canManage ? (
              <button
                type="button"
                onClick={() => setConnectOpen(true)}
                className="flex items-center gap-2.5 rounded-lg border border-dashed border-line-2 bg-surface-2 px-3 py-2.5 text-left text-mini text-ink-2 transition-colors duration-150 hover:border-line"
              >
                <Plug className="ic h-3.5 w-3.5 flex-none text-brand-500" aria-hidden="true" />
                <span className="flex-1">{t("welcome.connect")}</span>
              </button>
            ) : (
              <div className="flex items-center gap-2.5 rounded-lg border border-dashed border-line-2 bg-surface-2 px-3 py-2.5 text-mini text-ink-3">
                <Plug className="ic h-3.5 w-3.5 flex-none" aria-hidden="true" />
                <span className="flex-1">{t("welcome.connectPermission")}</span>
              </div>
            )}
          </Card>

          <Card className="flex flex-col gap-3 p-5">
            <div className="flex items-center gap-2.5">
              <span className="grid h-[30px] w-[30px] place-items-center rounded-[10px] bg-surface-3 font-mono text-body font-bold text-ink-3">
                2
              </span>
              <h3 className="m-0 text-title font-bold text-ink">{t("welcome.step2.title")}</h3>
            </div>
            <p className="m-0 text-body leading-[1.65] text-ink-3">{t("welcome.step2.body")}</p>
            <div className="grid grid-cols-3 gap-2">
              {TOOLS.map((tool) => (
                <div key={tool.id} className="flex flex-col items-center gap-1.5 rounded-lg border border-line px-2.5 py-2.5 text-center">
                  <i className="h-6 w-6 rounded-sm" style={{ background: tool.color }} aria-hidden="true" />
                  <b className="text-mini font-semibold text-ink">{tool.label}</b>
                  <span className="text-micro text-ink-4">{t("nav.unavailable")}</span>
                </div>
              ))}
            </div>
          </Card>

          <Card className="flex flex-col gap-3 p-5">
            <div className="flex items-center gap-2.5">
              <span className="grid h-[30px] w-[30px] place-items-center rounded-[10px] bg-surface-3 font-mono text-body font-bold text-ink-3">
                3
              </span>
              <h3 className="m-0 text-title font-bold text-ink">{t("welcome.step3.title")}</h3>
            </div>
            <p className="m-0 text-body leading-[1.65] text-ink-3">{t("welcome.step3.body")}</p>
            <div className="flex items-center gap-3 rounded-lg border border-line-soft bg-surface-2 px-3 py-2.5">
              <Gent expression="idle" className="w-10 flex-none" />
              <span className="text-small leading-[1.6] text-ink-2">{t("welcome.sample")}</span>
            </div>
          </Card>
        </div>

        <h2 className="mb-3.5 mt-7 text-title font-bold text-ink">{t("welcome.deployLater")}</h2>
        <div className="grid gap-4 desk:grid-cols-4">
          <DeployCard
            icon={<UserPlus className="ic" aria-hidden="true" />}
            title={t("welcome.card.members")}
            body={t("welcome.card.membersBody")}
            onClick={() => setInviteOpen(true)}
            disabled={!canManage}
          />
          <DeployCard
            icon={<Workflow className="ic" aria-hidden="true" />}
            title={t("welcome.card.git")}
            body={t("welcome.card.gitBody")}
            unavailable
          />
          <DeployCard
            icon={<Layers className="ic" aria-hidden="true" />}
            title={t("welcome.card.cluster")}
            body={t("welcome.card.clusterBody")}
            unavailable
          />
          <DeployCard
            icon={<Target className="ic" aria-hidden="true" />}
            title={t("welcome.card.env")}
            body={t("welcome.card.envBody")}
            unavailable
          />
        </div>

      </PagePad>

      <InviteMemberDialog open={inviteOpen} onClose={() => setInviteOpen(false)} />
      <ConnectMachineDialog open={connectOpen} onClose={() => setConnectOpen(false)} onConnected={() => undefined} />
    </>
  );
}

function DeployCard({
  icon,
  title,
  body,
  unavailable,
  onClick,
  disabled,
}: {
  icon: ReactNode;
  title: string;
  body: string;
  unavailable?: boolean;
  onClick?: () => void;
  disabled?: boolean;
}) {
  const { t } = useI18n();
  const interactive = Boolean(onClick) && !disabled;
  const content = (
    <>
      <div className="flex items-center gap-3">
        <span className="grid h-9 w-9 flex-none place-items-center rounded-[11px] bg-sage-100 text-brand-500">{icon}</span>
        <b className="min-w-0 text-body-lg font-semibold text-ink">{title}</b>
      </div>
      <span className="block text-small leading-[1.6] text-ink-3">{body}</span>
      {unavailable ? (
        <Pill tone="outline" className="self-start text-micro">
          {t("nav.unavailable")}
        </Pill>
      ) : null}
    </>
  );

  if (!interactive) {
    return (
      <div className={cn("flex flex-col gap-2 rounded-lg border border-line bg-surface p-4", !onClick && "hover:border-sage-300")}>
        {content}
      </div>
    );
  }

  return (
    <button
      type="button"
      onClick={onClick}
      className="flex flex-col gap-2 rounded-lg border border-line bg-surface p-4 text-left transition-colors duration-150 hover:border-sage-300 focus-visible:outline-none focus-visible:shadow-ring"
    >
      {content}
    </button>
  );
}
