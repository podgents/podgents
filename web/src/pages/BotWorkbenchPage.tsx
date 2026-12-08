import { BotWorkbench } from "@/components/bot/BotWorkbench";

/**
 * Dedicated always-on Bot workbench route (`#/agents/{id}/bot`).
 */
export function BotWorkbenchPage({ agentId }: { agentId: string }) {
  return <BotWorkbench agentId={agentId} mode="page" />;
}
