import { useCallback, useMemo, useState } from "react";

import { AgentBrief, AgentChoice, AgentPicker } from "@/components/agents/AgentPicker";
import { useToast } from "@/components/ui/toast";
import { useAgents } from "@/hooks/useCatalog";
import { ApiFailure } from "@/lib/errors";
import { createTopic } from "@/lib/conversation";
import type { Agent } from "@/lib/catalog";
import type { MessageKey } from "@/lib/messages";
import { useI18n } from "@/lib/i18n";
import { navigate } from "@/lib/router";
import { useSession } from "@/lib/session";

/**
 * "Let an agent fill it in".
 *
 * The header entry point only has one path: pick an agent, then fill in the brief form;
 * submitting creates a directed topic and writes the already-filled values into the first
 * message while @-mentioning the agent, which then completes creation and replies in the topic.
 * Creation is not faked here — the real result is the reply in the topic.
 */
type DelegationStage = "manual" | "pick" | "brief";

interface DelegationField {
  /** A value already filled in the form, e.g. "name". */
  label: string;
  value: string;
}

/** Delegatable agents: enabled and either public or created by the viewer (matches the server's triggerable range). */
function delegatable(agent: Agent, viewerId: string | undefined): boolean {
  if (!agent.enabled) return false;
  return agent.public || agent.created_by === viewerId;
}

const KIND_ASK: Record<string, MessageKey> = {
  app: "create.ask.app",
  agent: "create.ask.agent",
  project: "create.ask.project",
  group: "create.ask.group",
  skill: "create.ask.skill",
  environment: "create.ask.environment",
  cluster: "create.ask.cluster",
};

interface UseAgentDelegationResult {
  stage: DelegationStage;
  /** Returns to manual entry when the dialog reopens. */
  reset: () => void;
  openPicker: () => void;
  backToManual: () => void;
  backToPick: () => void;
  choose: (agent: Agent) => void;
  brief: string;
  setBrief: (value: string) => void;
  agents: Agent[];
  loading: boolean;
  agent: Agent | null;
  ready: boolean;
  busy: boolean;
  failure: ApiFailure | null;
  submit: (input: {
    kind: "app" | "agent" | "project" | "group" | "skill" | "environment" | "cluster";
    /** Uses the "edit" wording when modifying an existing object. */
    editing?: boolean;
    /** Topic title provided by each form (e.g. "New app: checkout-api"). */
    title: string;
    fields: DelegationField[];
  }) => Promise<void>;
}

export function useAgentDelegation(): UseAgentDelegationResult {
  const { t } = useI18n();
  const session = useSession();
  const { toast } = useToast();
  const agentsState = useAgents(session.config);
  const [stage, setStage] = useState<DelegationStage>("manual");
  const [agentId, setAgentId] = useState("");
  const [brief, setBrief] = useState("");
  const [busy, setBusy] = useState(false);
  const [failure, setFailure] = useState<ApiFailure | null>(null);

  const agents = useMemo(
    () => (agentsState.data ?? []).filter((agent) => delegatable(agent, session.user?.id)),
    [agentsState.data, session.user?.id],
  );

  const agent = agents.find((item) => item.id === agentId) ?? null;

  const reset = useCallback(() => {
    setStage("manual");
    setBrief("");
    setFailure(null);
  }, []);
  const openPicker = useCallback(() => {
    setStage("pick");
    setFailure(null);
  }, []);
  const backToManual = useCallback(() => setStage("manual"), []);
  const backToPick = useCallback(() => setStage("pick"), []);
  const choose = useCallback((next: Agent) => {
    setAgentId(next.id);
    setStage("brief");
  }, []);

  const submit = useCallback<UseAgentDelegationResult["submit"]>(
    async ({ kind, editing, title, fields }) => {
      if (!agent || !brief.trim() || busy) return;
      setBusy(true);
      setFailure(null);
      const ask = t(editing ? `${KIND_ASK[kind] ?? "create.ask.app"}Edit` : (KIND_ASK[kind] ?? "create.ask.app"));
      const values = fields
        .filter((field) => field.value.trim())
        .map((field) => t("create.ask.field", { label: field.label, value: field.value.trim() }));
      // The first message is the task brief: @mention + filled values + the user's extra instructions.
      const body = [
        t("create.ask.message", { name: agent.name, ask }),
        "",
        ...(values.length > 0 ? [...values, ""] : []),
        brief.trim(),
        "",
        t("create.ask.tail"),
      ].join("\n");

      try {
        const topic = await createTopic(session.config, {
          title: title.trim() || ask,
          visibility: "public",
          // Directed mode: only the mentioned agent takes over, avoiding an open free-for-all reply flood.
          mode: "directed",
          owner: session.user?.id ? { kind: "user", id: session.user.id } : undefined,
          participants: [{ kind: "agent", id: agent.id }],
          first_message: { body_format: "markdown", body, mentions: [agent.id] },
        });
        toast({ message: t("create.queued", { name: agent.name }) });
        setBrief("");
        navigate(`topics/${topic.id}`);
      } catch (error) {
        setFailure(error instanceof ApiFailure ? error : null);
      } finally {
        setBusy(false);
      }
    },
    [agent, brief, busy, session.config, session.user?.id, t, toast],
  );

  return {
    stage,
    reset,
    openPicker,
    backToManual,
    backToPick,
    choose,
    brief,
    setBrief,
    agents,
    loading: agentsState.loading,
    agent,
    ready: Boolean(agent && brief.trim()),
    busy,
    failure,
    submit,
  };
}

/** Agent flow body: pick an agent, then write the brief; both steps share the dialog content area. */
export function AgentDelegationStage({
  state,
  fields = [],
}: {
  state: UseAgentDelegationResult;
  fields?: DelegationField[];
}) {
  const { t } = useI18n();
  const picked = fields.filter((field) => field.value.trim());

  if (state.stage === "pick") {
    return (
      <div className="flex flex-col gap-3">
        <span className="text-small text-ink-3">{t("create.agent")}</span>
        <AgentPicker agents={state.agents} selectedId={state.agent?.id} onSelect={state.choose} />
      </div>
    );
  }

  return (
    <div className="flex flex-col gap-5">
      {state.agent ? (
        <AgentChoice agent={state.agent} onChange={state.backToPick} disabled={state.busy} />
      ) : null}

      <AgentBrief value={state.brief} onChange={state.setBrief} disabled={state.busy} />

      {picked.length > 0 ? (
        <div className="flex flex-col gap-1.5 rounded-[10px] bg-surface-2 px-4 py-3">
          <span className="text-small text-ink-3">{t("create.carried")}</span>
          <ul className="m-0 flex list-none flex-col gap-1 text-small text-ink-2">
            {picked.map((field) => (
              <li key={field.label} className="truncate">
                {field.label}：{field.value.trim()}
              </li>
            ))}
          </ul>
        </div>
      ) : null}

      {state.failure ? (
        <p className="m-0 text-small text-err" role="alert">
          {t(state.failure.messageKey)}
        </p>
      ) : null}
    </div>
  );
}
