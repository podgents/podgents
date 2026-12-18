import { zh as agents } from "./zh/agents";
import { zh as alerting } from "./zh/alerting";
import { zh as appsBuild } from "./zh/apps-build";
import { zh as appsConfig } from "./zh/apps-config";
import { zh as appsDelivery } from "./zh/apps-delivery";
import { zh as apps } from "./zh/apps";
import { zh as auth } from "./zh/auth";
import { zh as automation } from "./zh/automation";
import { zh as bot } from "./zh/bot";
import { zh as chat } from "./zh/chat";
import { zh as console } from "./zh/console";
import { zh as core } from "./zh/core";
import { zh as desktop } from "./zh/desktop";
import { zh as errors } from "./zh/errors";
import { zh as groups } from "./zh/groups";
import { zh as infraClusters } from "./zh/infra-clusters";
import { zh as infraEnvironments } from "./zh/infra-environments";
import { zh as infraMachines } from "./zh/infra-machines";
import { zh as infra } from "./zh/infra";
import { zh as integrations } from "./zh/integrations";
import { zh as monitoring } from "./zh/monitoring";
import { zh as onboarding } from "./zh/onboarding";
import { zh as operations } from "./zh/operations";
import { zh as permissions } from "./zh/permissions";
import { zh as presence } from "./zh/presence";
import { zh as projects } from "./zh/projects";
import { zh as runs } from "./zh/runs";
import { zh as settingsAgents } from "./zh/settings-agents";
import { zh as settingsMembers } from "./zh/settings-members";
import { zh as stats } from "./zh/stats";
import { zh as topics } from "./zh/topics";
import { zh as triage } from "./zh/triage";
import { zh as workspace } from "./zh/workspace";

/** Complete Chinese message table, loaded on demand in its own chunk. */
export const zhCN = {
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
};
