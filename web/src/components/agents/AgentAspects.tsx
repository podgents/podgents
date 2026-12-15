import type { ReactNode } from "react";
import { Brain, ChevronRight, Plug, ShieldCheck, Sparkles, Wrench } from "lucide-react";

import { StatusDot } from "@/components/ui/pill";
import { useI18n } from "@/lib/i18n";
import { PERMISSION_CATEGORIES, PERMISSION_ITEMS } from "@/lib/permissions";
import type { Agent } from "@/lib/catalog";
import { cn } from "@/lib/cn";

type Aspect = "prompt" | "skills" | "extensions" | "permissions" | "integrations";

function Chip({ children, muted }: { children: ReactNode; muted?: boolean }) {
  return (
    <span
      className={cn(
        "inline-flex max-w-full items-center gap-1 truncate rounded-[6px] px-1.5 py-0.5 text-micro",
        muted ? "border border-dashed border-line-2 text-ink-4" : "bg-surface-3 text-ink-2",
      )}
    >
      {children}
    </span>
  );
}

/** One clickable part of the agent: its icon, a preview of what is configured, and the way into settings. */
function AspectRow({
  icon,
  chips,
  empty,
  onOpen,
  label,
}: {
  icon: ReactNode;
  chips: ReactNode[];
  empty: string;
  onOpen: () => void;
  label: string;
}) {
  return (
    <button
      type="button"
      onClick={onOpen}
      aria-label={label}
      className="group flex w-full items-start gap-2 rounded-[8px] px-1.5 py-1 text-left transition-colors duration-150 hover:bg-surface-2 focus-visible:outline-none focus-visible:shadow-ring"
    >
      <span className="mt-0.5 flex-none text-ink-4 transition-colors duration-150 group-hover:text-terra">{icon}</span>
      <span className="flex min-w-0 flex-1 flex-wrap gap-1">
        {chips.length === 0 ? <span className="text-micro text-ink-4">{empty}</span> : chips}
      </span>
      <ChevronRight
        className="ic mt-0.5 h-3.5 w-3.5 flex-none text-ink-4 opacity-0 transition-opacity duration-150 group-hover:opacity-100"
        aria-hidden="true"
      />
    </button>
  );
}

/**
 * The agent at a glance: its prompt, and everything it can reach and do.
 *
 * Each row previews what is configured and opens that section of the settings directly,
 * so the most-edited parts are one gesture away instead of buried behind tabs.
 */
export function AgentAspects({
  agent,
  editable,
  onEdit,
}: {
  agent: Agent;
  editable: boolean;
  onEdit: (aspect: Aspect) => void;
}) {
  const { t } = useI18n();
  const prompt = agent.role_prompt?.trim() ?? "";
  const skills = agent.skills ?? [];
  const connections = agent.mcp_servers ?? [];
  const integrations = agent.integrations ?? [];
  const permissionCategories = PERMISSION_CATEGORIES.filter((category) =>
    agent.my_permission_points.some((point) => PERMISSION_ITEMS.find((item) => item.point === point)?.category === category.key),
  );

  return (
    <div className="flex flex-col gap-4">
      <section className="rounded-xl border border-line bg-surface" aria-label={t("agent.studio.prompt.title")}>
        <header className="flex items-center gap-2.5 px-4 pt-3.5">
          <span className="grid size-7 place-items-center rounded-[8px] bg-sage-100 text-brand-500">
            <Brain className="ic" aria-hidden="true" />
          </span>
          <h2 className="m-0 text-base-lg font-semibold text-ink">{t("agent.studio.prompt.title")}</h2>
        </header>
        {prompt ? (
          <button
            type="button"
            disabled={!editable}
            onClick={() => onEdit("prompt")}
            aria-label={t("agent.studio.prompt.edit")}
            className="block w-full px-4 pb-4 pt-2 text-left focus-visible:outline-none focus-visible:shadow-ring disabled:cursor-default"
          >
            <span className="line-clamp-5 whitespace-pre-wrap text-mini leading-relaxed text-ink-2">{prompt}</span>
          </button>
        ) : editable ? (
          <button
            type="button"
            onClick={() => onEdit("prompt")}
            className="mx-4 mb-4 mt-2 w-[calc(100%-2rem)] rounded-lg border border-dashed border-line-2 px-3 py-3 text-left text-mini text-ink-3 transition-colors duration-150 hover:border-sage-300 hover:text-ink focus-visible:outline-none focus-visible:shadow-ring"
          >
            {t("agent.studio.prompt.empty")}
          </button>
        ) : (
          <p className="m-0 px-4 pb-4 pt-2 text-mini text-ink-4">{t("agent.studio.prompt.empty")}</p>
        )}
      </section>

      <section className="rounded-xl border border-line bg-surface" aria-label={t("agent.studio.tools.title")}>
        <header className="flex items-center gap-2.5 px-4 pb-1 pt-3.5">
          <span className="grid size-7 place-items-center rounded-[8px] bg-terra-100 text-terra-600">
            <Wrench className="ic" aria-hidden="true" />
          </span>
          <h2 className="m-0 text-base-lg font-semibold text-ink">{t("agent.studio.tools.title")}</h2>
        </header>

        <div className="flex flex-col gap-0.5 px-2.5 pb-3 pt-1">
          <AspectRow
            label={t("agent.studio.tools.edit")}
            icon={<Wrench className="ic h-3.5 w-3.5" />}
            empty={t("agent.studio.tools.noMcp")}
            onOpen={() => editable && onEdit("extensions")}
            chips={[
              ...connections.slice(0, 5).map((connection) => (
                <Chip key={connection.connection_id} muted={!connection.available}>
                  {connection.name || connection.connection_id.slice(0, 8)}
                </Chip>
              )),
              ...(connections.length > 5 ? [<Chip key="more" muted>+{connections.length - 5}</Chip>] : []),
            ]}
          />

          <AspectRow
            label={t("agent.studio.section.skills")}
            icon={<Sparkles className="ic h-3.5 w-3.5" />}
            empty={t("agent.studio.tools.noSkills")}
            onOpen={() => editable && onEdit("skills")}
            chips={[
              ...skills.slice(0, 5).map((skill) => (
                <Chip key={skill.id} muted={!skill.available}>
                  {skill.name}
                </Chip>
              )),
              ...(skills.length > 5 ? [<Chip key="more" muted>+{skills.length - 5}</Chip>] : []),
            ]}
          />

          <AspectRow
            label={t("agent.studio.permissions.edit")}
            icon={<ShieldCheck className="ic h-3.5 w-3.5" />}
            empty={t("agents.card.noPermissions")}
            onOpen={() => editable && onEdit("permissions")}
            chips={permissionCategories.map((category) => (
              <Chip key={category.key}>{t(category.labelKey)}</Chip>
            ))}
          />

          <AspectRow
            label={t("integrations.title")}
            icon={<Plug className="ic h-3.5 w-3.5" />}
            empty={t("integrations.aspect.empty")}
            onOpen={() => editable && onEdit("integrations")}
            chips={integrations.slice(0, 5).map((item) => (
              <Chip key={item.id} muted={!item.enabled}>
                <StatusDot
                  tone={!item.enabled ? "off" : item.status === "connected" ? "ok" : item.status === "error" ? "err" : "warn"}
                />
                {item.name}
              </Chip>
            ))}
          />
        </div>
      </section>
    </div>
  );
}
