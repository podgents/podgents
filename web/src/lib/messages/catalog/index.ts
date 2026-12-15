import type { Locale } from "../locale";

import { coreMessages } from "./core";
import { presenceMessages } from "./presence";
import { errorsMessages } from "./errors";
import { authMessages } from "./auth";
import { workspaceMessages } from "./workspace";
import { settingsMembersMessages } from "./settings-members";
import { settingsAgentsMessages } from "./settings-agents";
import { agentsMessages } from "./agents";
import { botMessages } from "./bot";
import { permissionsMessages } from "./permissions";
import { groupsMessages } from "./groups";
import { topicsMessages } from "./topics";
import { chatMessages } from "./chat";
import { runsMessages } from "./runs";
import { projectsMessages } from "./projects";
import { operationsMessages } from "./operations";
import { desktopMessages } from "./desktop";
import { statsMessages } from "./stats";
import { consoleMessages } from "./console";
import { automationMessages } from "./automation";
import { alertingMessages } from "./alerting";
import { monitoringMessages } from "./monitoring";
import { infraMachinesMessages } from "./infra-machines";
import { infraClustersMessages } from "./infra-clusters";
import { infraEnvironmentsMessages } from "./infra-environments";
import { infraMessages } from "./infra";
import { appsMessages } from "./apps";
import { appsConfigMessages } from "./apps-config";
import { appsDeliveryMessages } from "./apps-delivery";
import { appsBuildMessages } from "./apps-build";
import { onboardingMessages } from "./onboarding";
import { integrationsMessages } from "./integrations";
import { triageMessages } from "./triage";

/** Every message key and its Chinese copy. */
const zhCN = {
  ...coreMessages.zh,
  ...presenceMessages.zh,
  ...errorsMessages.zh,
  ...authMessages.zh,
  ...workspaceMessages.zh,
  ...settingsMembersMessages.zh,
  ...settingsAgentsMessages.zh,
  ...agentsMessages.zh,
  ...botMessages.zh,
  ...permissionsMessages.zh,
  ...groupsMessages.zh,
  ...topicsMessages.zh,
  ...chatMessages.zh,
  ...runsMessages.zh,
  ...projectsMessages.zh,
  ...operationsMessages.zh,
  ...desktopMessages.zh,
  ...statsMessages.zh,
  ...consoleMessages.zh,
  ...automationMessages.zh,
  ...alertingMessages.zh,
  ...monitoringMessages.zh,
  ...infraMachinesMessages.zh,
  ...infraClustersMessages.zh,
  ...infraEnvironmentsMessages.zh,
  ...infraMessages.zh,
  ...appsMessages.zh,
  ...appsConfigMessages.zh,
  ...appsDeliveryMessages.zh,
  ...appsBuildMessages.zh,
  ...onboardingMessages.zh,
  ...integrationsMessages.zh,
  ...triageMessages.zh,
};

/** English copy, complete for every key in `zhCN`. */
const en: Record<MessageKey, string> = {
  ...coreMessages.en,
  ...presenceMessages.en,
  ...errorsMessages.en,
  ...authMessages.en,
  ...workspaceMessages.en,
  ...settingsMembersMessages.en,
  ...settingsAgentsMessages.en,
  ...agentsMessages.en,
  ...botMessages.en,
  ...permissionsMessages.en,
  ...groupsMessages.en,
  ...topicsMessages.en,
  ...chatMessages.en,
  ...runsMessages.en,
  ...projectsMessages.en,
  ...operationsMessages.en,
  ...desktopMessages.en,
  ...statsMessages.en,
  ...consoleMessages.en,
  ...automationMessages.en,
  ...alertingMessages.en,
  ...monitoringMessages.en,
  ...infraMachinesMessages.en,
  ...infraClustersMessages.en,
  ...infraEnvironmentsMessages.en,
  ...infraMessages.en,
  ...appsMessages.en,
  ...appsConfigMessages.en,
  ...appsDeliveryMessages.en,
  ...appsBuildMessages.en,
  ...onboardingMessages.en,
  ...integrationsMessages.en,
  ...triageMessages.en,
};

export type MessageKey =
  | keyof typeof coreMessages.zh
  | keyof typeof presenceMessages.zh
  | keyof typeof errorsMessages.zh
  | keyof typeof authMessages.zh
  | keyof typeof workspaceMessages.zh
  | keyof typeof settingsMembersMessages.zh
  | keyof typeof settingsAgentsMessages.zh
  | keyof typeof agentsMessages.zh
  | keyof typeof botMessages.zh
  | keyof typeof permissionsMessages.zh
  | keyof typeof groupsMessages.zh
  | keyof typeof topicsMessages.zh
  | keyof typeof chatMessages.zh
  | keyof typeof runsMessages.zh
  | keyof typeof projectsMessages.zh
  | keyof typeof operationsMessages.zh
  | keyof typeof desktopMessages.zh
  | keyof typeof statsMessages.zh
  | keyof typeof consoleMessages.zh
  | keyof typeof automationMessages.zh
  | keyof typeof alertingMessages.zh
  | keyof typeof monitoringMessages.zh
  | keyof typeof infraMachinesMessages.zh
  | keyof typeof infraClustersMessages.zh
  | keyof typeof infraEnvironmentsMessages.zh
  | keyof typeof infraMessages.zh
  | keyof typeof appsMessages.zh
  | keyof typeof appsConfigMessages.zh
  | keyof typeof appsDeliveryMessages.zh
  | keyof typeof appsBuildMessages.zh
  | keyof typeof onboardingMessages.zh
  | keyof typeof integrationsMessages.zh
  | keyof typeof triageMessages.zh;

export const messages: Record<Locale, Record<MessageKey, string>> = { "zh-CN": zhCN, en };
