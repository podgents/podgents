import { agents } from "./pairs/agents";
import { alerting } from "./pairs/alerting";
import { appsBuild } from "./pairs/apps-build";
import { appsConfig } from "./pairs/apps-config";
import { appsDelivery } from "./pairs/apps-delivery";
import { apps } from "./pairs/apps";
import { auth } from "./pairs/auth";
import { automation } from "./pairs/automation";
import { bot } from "./pairs/bot";
import { chat } from "./pairs/chat";
import { console } from "./pairs/console";
import { core } from "./pairs/core";
import { desktop } from "./pairs/desktop";
import { errors } from "./pairs/errors";
import { groups } from "./pairs/groups";
import { infraClusters } from "./pairs/infra-clusters";
import { infraEnvironments } from "./pairs/infra-environments";
import { infraMachines } from "./pairs/infra-machines";
import { infra } from "./pairs/infra";
import { integrations } from "./pairs/integrations";
import { monitoring } from "./pairs/monitoring";
import { onboarding } from "./pairs/onboarding";
import { operations } from "./pairs/operations";
import { permissions } from "./pairs/permissions";
import { presence } from "./pairs/presence";
import { projects } from "./pairs/projects";
import { runs } from "./pairs/runs";
import { settingsAgents } from "./pairs/settings-agents";
import { settingsMembers } from "./pairs/settings-members";
import { stats } from "./pairs/stats";
import { topics } from "./pairs/topics";
import { triage } from "./pairs/triage";
import { workspace } from "./pairs/workspace";

export const messagePairs = {
  ...agents,
  ...alerting,
  ...appsBuild,
  ...appsConfig,
  ...appsDelivery,
  ...apps,
  ...auth,
  ...automation,
  ...bot,
  ...chat,
  ...console,
  ...core,
  ...desktop,
  ...errors,
  ...groups,
  ...infraClusters,
  ...infraEnvironments,
  ...infraMachines,
  ...infra,
  ...integrations,
  ...monitoring,
  ...onboarding,
  ...operations,
  ...permissions,
  ...presence,
  ...projects,
  ...runs,
  ...settingsAgents,
  ...settingsMembers,
  ...stats,
  ...topics,
  ...triage,
  ...workspace,
} as const;
