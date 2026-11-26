import { useState } from "react";
import { ArrowLeft, Check } from "lucide-react";

import { AgentAvatar } from "@/components/gent/AgentPresence";
import { Gent } from "@/components/gent/Gent";
import { Button } from "@/components/ui/button";
import { EmptyHint } from "@/components/ui/empty";
import { FormHero } from "@/components/ui/form-hero";
import { RichTextInput } from "@/components/ui/rich-text-input";
import { agentWho } from "@/lib/agentIdentity";
import type { Agent } from "@/lib/catalog";
import { useI18n } from "@/lib/i18n";
import { cn } from "@/lib/cn";

/**
 * Shared header entry: fill the form yourself or delegate to an agent.
 *
 * Pinned to the right of the title row and consistent across dialogs: pick an
 * agent first, then reach "brief + submit". No tabs — a single entry button
 * turns into back once inside. Gent floats gently, smiles and floats faster on
 * hover; all motion stops under reduced motion.
 */
export function AgentFillEntry({
  onClick,
  disabled,
  label,
}: {
  onClick: () => void;
  disabled?: boolean;
  /** Edit mode label: "let the agent modify". */
  label?: string;
}) {
  const { t } = useI18n();
  const [hovered, setHovered] = useState(false);

  return (
    <button
      type="button"
      onClick={onClick}
      disabled={disabled}
      onMouseEnter={() => setHovered(true)}
      onMouseLeave={() => setHovered(false)}
      onFocus={() => setHovered(true)}
      onBlur={() => setHovered(false)}
      className={cn(
        "ai-entry group inline-flex h-8 items-center gap-1.5 rounded-pill px-2.5 text-mini",
        "text-ink-3 transition-colors duration-200",
        "hover:bg-surface-2 hover:text-ink",
        "focus-visible:outline-none focus-visible:shadow-ring",
        "disabled:pointer-events-none disabled:opacity-50",
      )}
    >
      <Gent className="ai-entry-gent h-[20px] w-[20px] flex-none" expression={hovered ? "happy" : "idle"} small />
      <span className="whitespace-nowrap">{label ?? t("create.agentEntry")}</span>
    </button>
  );
}

/** Shown inside the agent flow: same header slot, back to filling it yourself. */
export function AgentFillBack({ onClick, disabled }: { onClick: () => void; disabled?: boolean }) {
  const { t } = useI18n();
  return (
    <button
      type="button"
      onClick={onClick}
      disabled={disabled}
      className={cn(
        "inline-flex h-7 items-center gap-1.5 rounded-pill px-2.5 text-mini text-ink-3",
        "transition-colors duration-150 hover:bg-surface-2 hover:text-ink",
        "focus-visible:outline-none focus-visible:shadow-ring disabled:pointer-events-none disabled:opacity-50",
      )}
    >
      <ArrowLeft className="ic h-3.5 w-3.5" aria-hidden="true" />
      {t("create.fillMyself")}
    </button>
  );
}

/**
 * Agent picker: a row list with avatars, styled like picking participants in a
 * topic. Selecting an agent advances immediately, with no extra confirmation.
 */
export function AgentPicker({
  agents,
  onSelect,
  selectedId,
  emptyLabel,
  className,
}: {
  agents: Agent[];
  onSelect: (agent: Agent) => void;
  selectedId?: string;
  emptyLabel?: string;
  className?: string;
}) {
  const { t } = useI18n();
  return (
    <div className={cn("flex max-h-[300px] flex-col gap-0.5 overflow-auto rounded-[10px] bg-surface-2 p-1.5", className)}>
      {agents.length === 0 ? (
        <EmptyHint className="px-2.5 py-6" title={emptyLabel ?? t("create.agentEmpty")} />
      ) : null}
      {agents.map((agent) => {
        const active = agent.id === selectedId;
        return (
          <button
            key={agent.id}
            type="button"
            aria-pressed={active}
            onClick={() => onSelect(agent)}
            className={cn(
              "flex items-center gap-2.5 rounded-sm px-2.5 py-2 text-left text-base transition-colors duration-150",
              active ? "bg-sage-50 text-ink" : "text-ink-2 hover:bg-surface-3 hover:text-ink",
            )}
          >
            <AgentAvatar who={agentWho(agent.id)} size={26} name={agent.name} />
            <span className="min-w-0 flex-1 truncate">{agent.name}</span>
            {agent.public ? null : (
              <span className="text-tiny text-ink-4">{t("agents.private")}</span>
            )}
            {active ? <Check className="ic text-brand-500" aria-hidden="true" /> : null}
          </button>
        );
      })}
    </div>
  );
}

/** One-line summary of the chosen agent: avatar, name, and change. */
export function AgentChoice({ agent, onChange, disabled }: { agent: Agent; onChange: () => void; disabled?: boolean }) {
  const { t } = useI18n();
  return (
    <div className="flex items-center gap-2.5 rounded-[10px] bg-surface-2 px-3 py-2">
      <AgentAvatar who={agentWho(agent.id)} size={26} name={agent.name} />
      <span className="min-w-0 flex-1 truncate text-base text-ink">{agent.name}</span>
      <Button variant="ghost" size="sm" onClick={onChange} disabled={disabled}>
        {t("create.changeAgent")}
      </Button>
    </div>
  );
}

/** Brief input in the agent flow: a canvas matching the topic's first-post input. */
export function AgentBrief({
  value,
  onChange,
  disabled,
}: {
  value: string;
  onChange: (value: string) => void;
  disabled?: boolean;
}) {
  const { t } = useI18n();
  return (
    <FormHero>
      <RichTextInput
        id="delegation-brief"
        rows={5}
        frame="none"
        value={value}
        onChange={onChange}
        disabled={disabled}
        ariaLabel={t("create.brief")}
        placeholder={t("create.briefPlaceholder")}
        textareaClassName="min-h-[132px] px-0.5 text-base-lg"
      />
    </FormHero>
  );
}

