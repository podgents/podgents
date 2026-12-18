import type { MessageKey } from "./types";
import { en as agents } from "./en/agents";
import { en as alerting } from "./en/alerting";
import { en as appsBuild } from "./en/apps-build";
import { en as appsConfig } from "./en/apps-config";
import { en as appsDelivery } from "./en/apps-delivery";
import { en as apps } from "./en/apps";
import { en as auth } from "./en/auth";
import { en as automation } from "./en/automation";
import { en as bot } from "./en/bot";
import { en as chat } from "./en/chat";
import { en as console } from "./en/console";
import { en as core } from "./en/core";
import { en as desktop } from "./en/desktop";
import { en as errors } from "./en/errors";
import { en as groups } from "./en/groups";
import { en as infraClusters } from "./en/infra-clusters";
import { en as infraEnvironments } from "./en/infra-environments";
import { en as infraMachines } from "./en/infra-machines";
import { en as infra } from "./en/infra";
import { en as integrations } from "./en/integrations";
import { en as monitoring } from "./en/monitoring";
import { en as onboarding } from "./en/onboarding";
import { en as operations } from "./en/operations";
import { en as permissions } from "./en/permissions";
import { en as presence } from "./en/presence";
import { en as projects } from "./en/projects";
import { en as runs } from "./en/runs";
import { en as settingsAgents } from "./en/settings-agents";
import { en as settingsMembers } from "./en/settings-members";
import { en as stats } from "./en/stats";
import { en as topics } from "./en/topics";
import { en as triage } from "./en/triage";
import { en as workspace } from "./en/workspace";

/** Complete English message table, loaded on demand in its own chunk. */
export const en = {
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
} as Record<MessageKey, string>;
