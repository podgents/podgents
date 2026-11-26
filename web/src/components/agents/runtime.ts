import type { Agent, AgentRuntimeKind, AgentTool, Machine, Skill, ToolCapability } from "@/lib/catalog";
import type { Translate } from "@/lib/i18n";

const DESKTOP_BUILTIN_SKILL_KEYS = new Set(["agent-browser", "agent-desktop"]);

/** Reports whether the runtime target uses Desktop Pi (local runtime or desktop machine running Pi). */
export function isDesktopPiTarget(
  runtimeKind: AgentRuntimeKind | undefined,
  tool: AgentTool,
  machine: Machine | undefined,
): boolean {
  if (runtimeKind === "local") return true;
  return runtimeKind === "machine" && tool === "pi" && machine?.kind === "desktop";
}

/** Returns the system built-in skills defaulted onto Desktop Pi agents. */
export function desktopBuiltinSkills(catalog: Skill[] | null | undefined): Skill[] {
  if (!catalog) return [];
  return catalog.filter(
    (skill) => skill.is_builtin && (!skill.builtin_key || DESKTOP_BUILTIN_SKILL_KEYS.has(skill.builtin_key)),
  );
}

/**
 * Maps runtime facts about machines and tools to UI copy keys.
 * Reasons come only from stable identifiers reported by the server or machine (`reason`);
 * the UI translates the explanatory text. `note`/`detail` are raw diagnostics shown as-is,
 * without a second translation.
 */

/**
 * What an Agent executes on, named the same way in the list and the console: the platform host,
 * the desktop runtime that resolves its own device, or the machine the Agent names.
 */
export function agentRuntimeLabel(agent: Agent, machineName: string | undefined, t: Translate): string {
  if (agent.runtime_kind === "official") return t("agent.runtime.official");
  if (agent.runtime_kind === "local") {
    return machineName ? `${t("agent.runtime.local")} · ${machineName}` : t("agent.runtime.local");
  }
  return machineName ?? t("agents.card.machineMissing");
}

export function machineStateKey(state: string | undefined): string {
  switch (state) {
    case "online":
      return "machine.state.online";
    case "offline":
      return "machine.state.offline";
    case "revoked":
      return "machine.state.revoked";
    case "missing":
      return "machine.state.missing";
    default:
      return "machine.state.unknown";
  }
}

export function toolReasonKey(reason: string | undefined): string | null {
  return reason ? `machine.reason.${reason}` : null;
}

export function capabilityOf(capabilities: ToolCapability[], name: string): ToolCapability | undefined {
  return capabilities.find((item) => item.name === name);
}

export function capabilityAllows(capabilities: ToolCapability[], name: string): boolean {
  return capabilityOf(capabilities, name)?.status === "supported";
}

/**
 * Machines an Agent can be bound to. An unbound machine no longer executes work, so it stays out of
 * pickers instead of offering a choice that can only fail.
 */
export function activeMachines(machines: Machine[] | null | undefined): Machine[] {
  if (!machines) return [];
  return machines.filter(
    (machine) => !machine.registrations?.some((registration) => registration.state === "revoked"),
  );
}

/** Tools installed on the machine; uninstalled clients stay hidden since support keeps expanding. */
export function installedTools(machine: Machine | undefined) {
  if (!machine) return [];
  return machine.tools.filter((tool) => tool.installed);
}

/** Tools actually usable on the machine: installed and at or above the minimum supported version. */
export function usableTools(machine: Machine | undefined) {
  if (!machine) return [];
  return machine.tools.filter(
    (tool) => tool.installed && (tool.version_supported === undefined || tool.version_supported),
  );
}

