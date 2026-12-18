import { useCallback, useEffect, useMemo, useState, type ReactNode } from "react";
import {
  Activity,
  BarChart3,
  Bell,
  BookOpen,
  Bot,
  Boxes,
  Columns3,
  Compass,
  Folder,
  Gauge,
  GitBranch,
  Globe,
  KeyRound,
  Languages,
  Laptop,
  Layers,
  LayoutDashboard,
  LayoutList,
  Loader2,
  LogOut,
  MessageSquare,
  MessageSquarePlus,
  Moon,
  Package,
  Pause,
  Play,
  Plug,
  Server,
  Settings,
  ShieldCheck,
  SlidersHorizontal,
  Sparkles,
  Target,
  UserPlus,
  Users,
} from "lucide-react";

import {
  CommandDialog,
  CommandEmpty,
  CommandGroup as CommandGroupPrimitive,
  CommandInput,
  CommandItem as CommandItemPrimitive,
  CommandList,
  CommandShortcut,
} from "@/components/ui/command";
import { EmptyHint } from "@/components/ui/empty";
import { visibleNav } from "@/components/shell/nav";
import { useLocalePreference } from "@/hooks/useProfilePreference";
import { searchWorkspace, type SearchResultItem, type SearchResultKind } from "@/lib/api";
import { desktopBridge } from "@/lib/desktop";
import { useI18n } from "@/lib/i18n";
import { LOCALE_LABEL } from "@/lib/messages";
import { navigate, type SettingsSection } from "@/lib/router";
import { useSession } from "@/lib/session";
import { usePreferences } from "@/providers/preferences";
import { useOptionalOnboarding } from "@/providers/onboarding";
import { useCommandRegistry } from "@/components/shell/commandRegistry";
import type { CommandGroup, CommandItem } from "@/components/shell/commandRegistry";
export { CommandRegistryProvider, useCommands, useCommandShortcut } from "@/components/shell/commandRegistry";
export type { CommandGroup, CommandItem } from "@/components/shell/commandRegistry";

/**
 * Command palette (`⌘K` / `Ctrl+K`): searches workspace objects, pages, and actions
 * filtered by the caller's live permissions and visibility.
 */


const SETTINGS_ENTRIES: {
  key: SettingsSection;
  icon: ReactNode;
  keywords: string[];
  permissions?: string[];
  desktopOnly?: boolean;
}[] = [
  { key: "desktop", icon: <Laptop className="ic" />, keywords: ["desktop", "runtime", "update"], desktopOnly: true },
  { key: "preferences", icon: <SlidersHorizontal className="ic" />, keywords: ["preferences", "theme", "language"] },
  { key: "guides", icon: <Compass className="ic" />, keywords: ["guides", "onboarding", "tour", "help", "新手", "引导"] },
  { key: "notifications", icon: <Bell className="ic" />, keywords: ["notifications", "alerts"] },
  { key: "credentials", icon: <ShieldCheck className="ic" />, keywords: ["credentials", "tokens", "api key"] },
  {
    key: "members",
    icon: <UserPlus className="ic" />,
    keywords: ["members", "invite", "users"],
    permissions: [
      "workspace.member.invite",
      "workspace.member.grant_app",
      "workspace.member.role",
      "workspace.member.remove",
    ],
  },
  { key: "apps", icon: <KeyRound className="ic" />, keywords: ["apps", "access", "grants"], permissions: ["workspace.member.grant_app"] },
  { key: "roles", icon: <ShieldCheck className="ic" />, keywords: ["roles", "permissions"], permissions: ["workspace.role.manage"] },
  { key: "connections", icon: <Plug className="ic" />, keywords: ["connections", "secrets", "mcp"] },
  { key: "skills", icon: <Sparkles className="ic" />, keywords: ["skills"] },
  { key: "fields", icon: <LayoutList className="ic" />, keywords: ["fields", "custom"] },
  { key: "repositories", icon: <GitBranch className="ic" />, keywords: ["repositories", "repos", "git"], permissions: ["workspace.repo.read"] },
  { key: "modelService", icon: <Bot className="ic" />, keywords: ["model", "llm", "endpoint"], permissions: ["workspace.settings.update"] },
  { key: "modelUsage", icon: <Gauge className="ic" />, keywords: ["model", "usage", "quota"], permissions: ["workspace.settings.update"] },
  { key: "workspace", icon: <Boxes className="ic" />, keywords: ["workspace", "settings"], permissions: ["workspace.settings.update"] },
];

function useBuiltinCommands(): CommandItem[] {
  const { t } = useI18n();
  const { locale, available, setLocale } = useLocalePreference();
  const { can, workspaces, workspace, selectWorkspace, signOut } = useSession();
  const { resolvedTheme, setTheme, reduceMotion, setReduceMotion } = usePreferences();
  const onboarding = useOptionalOnboarding();
  const desktop = desktopBridge() !== null;

  return useMemo(() => {
    const allowedPages = new Set(visibleNav(can).map((item) => item.key));
    const items: CommandItem[] = [];

    if (can("collab.topic.create")) {
      items.push({
        id: "action.newTopic",
        group: "actions",
        label: t("cmdk.command.newTopic"),
        keywords: ["new topic", "create topic", "chat", "新建话题", "创建话题"],
        icon: <MessageSquarePlus className="ic" />,
        run: () => navigate("topics/new"),
      });
    }

    const pages: (CommandItem & { page?: string })[] = [
      {
        id: "page.console",
        group: "pages",
        label: t("nav.console"),
        keywords: ["console", "home", "dashboard", "overview"],
        icon: <LayoutDashboard className="ic" />,
        run: () => navigate("console"),
      },
      {
        id: "page.topics",
        group: "pages",
        page: "topics",
        label: t("nav.topics"),
        keywords: ["topics", "chat"],
        icon: <MessageSquare className="ic" />,
        run: () => navigate("topics"),
      },
      {
        id: "page.topic-plaza",
        group: "pages",
        page: "topics",
        label: t("topics.plaza.title"),
        keywords: ["plaza", "board", "kanban", "public", "topics", "广场", "看板"],
        icon: <Columns3 className="ic" />,
        run: () => navigate("topics/plaza"),
      },
      {
        id: "page.agents",
        group: "pages",
        label: t("nav.agents"),
        keywords: ["agents", "bot", "permissions"],
        icon: <Bot className="ic" />,
        run: () => navigate("agents"),
      },
      {
        id: "page.groups",
        group: "pages",
        page: "groups",
        label: t("nav.groups"),
        keywords: ["groups", "work groups", "handoff"],
        icon: <Boxes className="ic" />,
        run: () => navigate("groups"),
      },
      {
        id: "page.automations",
        group: "pages",
        page: "automations",
        label: t("nav.automations"),
        keywords: ["automations", "automation", "workflow", "schedule", "cron"],
        icon: <Sparkles className="ic" />,
        run: () => navigate("automations"),
      },
      {
        id: "page.projects",
        group: "pages",
        page: "projects",
        label: t("nav.projects"),
        keywords: ["projects"],
        icon: <Folder className="ic" />,
        run: () => navigate("projects"),
      },
      {
        id: "page.apps",
        group: "pages",
        page: "apps",
        label: t("nav.apps"),
        keywords: ["apps", "applications", "deploy", "release"],
        icon: <Package className="ic" />,
        run: () => navigate("apps"),
      },
      {
        id: "page.infra",
        group: "pages",
        page: "infra",
        label: t("nav.infra"),
        keywords: ["infra", "infrastructure", "machines", "clusters", "environments"],
        icon: <Server className="ic" />,
        run: () => navigate("infra/machines"),
      },
      {
        id: "page.monitoring",
        group: "pages",
        page: "monitoring",
        label: t("nav.monitoring"),
        keywords: ["monitoring", "alerts", "ops", "metrics", "dashboards"],
        icon: <Activity className="ic" />,
        run: () => navigate("monitoring/overview"),
      },
      {
        id: "page.stats",
        group: "pages",
        page: "stats",
        label: t("nav.stats"),
        keywords: ["stats", "statistics", "usage", "analytics"],
        icon: <BarChart3 className="ic" />,
        run: () => navigate("stats"),
      },
      {
        id: "page.settings",
        group: "pages",
        label: t("nav.settings"),
        keywords: ["settings", "preferences"],
        icon: <Settings className="ic" />,
        run: () => navigate("settings/preferences"),
      },
      {
        id: "page.docs",
        group: "pages",
        label: t("shell.docs"),
        keywords: ["docs", "documentation", "help"],
        icon: <BookOpen className="ic" />,
        searchOnly: true,
        run: () => navigate("docs"),
      },
    ];
    items.push(...pages.filter((item) => !item.page || allowedPages.has(item.page)));

    if (allowedPages.has("infra")) {
      const infraTabs: { tab: "machines" | "clusters" | "environments"; icon: ReactNode; keywords: string[] }[] = [
        { tab: "machines", icon: <Server className="ic" />, keywords: ["machines", "hosts", "daemon"] },
        { tab: "clusters", icon: <Layers className="ic" />, keywords: ["clusters", "k8s", "kubernetes"] },
        { tab: "environments", icon: <Target className="ic" />, keywords: ["environments", "ingress", "certificates"] },
      ];
      for (const entry of infraTabs) {
        items.push({
          id: `page.infra.${entry.tab}`,
          group: "pages",
          label: `${t("nav.infra")} · ${t(`infra.tab.${entry.tab}`)}`,
          keywords: entry.keywords,
          icon: entry.icon,
          searchOnly: true,
          run: () => navigate(`infra/${entry.tab}`),
        });
      }
    }

    if (allowedPages.has("monitoring")) {
      const monitoringTabs: {
        tab: "overview" | "alerts" | "ops" | "dashboards" | "configs" | "explorer";
        icon: ReactNode;
        keywords: string[];
      }[] = [
        { tab: "alerts", icon: <Bell className="ic" />, keywords: ["alerts", "rules", "silences"] },
        { tab: "ops", icon: <Bot className="ic" />, keywords: ["ops", "incidents", "auto ops"] },
        { tab: "dashboards", icon: <LayoutDashboard className="ic" />, keywords: ["dashboards", "charts"] },
        { tab: "configs", icon: <SlidersHorizontal className="ic" />, keywords: ["collectors", "categraf", "configs"] },
        { tab: "explorer", icon: <Activity className="ic" />, keywords: ["metrics", "explorer", "query"] },
      ];
      for (const entry of monitoringTabs) {
        items.push({
          id: `page.monitoring.${entry.tab}`,
          group: "pages",
          label: `${t("nav.monitoring")} · ${t(`monitoring.tab.${entry.tab}`)}`,
          keywords: entry.keywords,
          icon: entry.icon,
          searchOnly: true,
          run: () => navigate(`monitoring/${entry.tab}`),
        });
      }
    }

    for (const entry of SETTINGS_ENTRIES) {
      if (entry.desktopOnly && !desktop) continue;
      if (entry.permissions && !entry.permissions.some((point) => can(point))) continue;
      items.push({
        id: `page.settings.${entry.key}`,
        group: "pages",
        label: `${t("nav.settings")} · ${t(`settings.nav.${entry.key}`)}`,
        keywords: entry.keywords,
        icon: entry.icon,
        searchOnly: true,
        run: () => navigate(`settings/${entry.key}`),
      });
    }

    for (const other of workspaces) {
      if (other.id === workspace?.id) continue;
      items.push({
        id: `workspace.${other.id}`,
        group: "workspace",
        label: t("cmdk.command.workspace", { name: other.name }),
        keywords: [other.name],
        icon: <Folder className="ic" />,
        hint: t(`role.${other.role}`),
        run: () => selectWorkspace(other.id),
      });
    }

    items.push(
      {
        id: "pref.theme",
        group: "preferences",
        label: t("cmdk.command.theme"),
        keywords: ["theme", "dark", "light"],
        icon: resolvedTheme === "dark" ? <Moon className="ic" /> : <Sparkles className="ic" />,
        hint: t(resolvedTheme === "dark" ? "settings.theme.dark" : "settings.theme.light"),
        run: () => setTheme(resolvedTheme === "dark" ? "light" : "dark"),
      },
      {
        id: "pref.motion",
        group: "preferences",
        label: t("cmdk.command.motion"),
        keywords: ["motion", "animation"],
        icon: reduceMotion ? <Play className="ic" /> : <Pause className="ic" />,
        run: () => setReduceMotion(!reduceMotion),
      },
      {
        id: "pref.welcome",
        group: "preferences",
        label: t("guide.command.welcome"),
        keywords: ["welcome", "onboarding", "setup", "launchpad", "欢迎", "启动", "引导"],
        icon: <Compass className="ic" />,
        searchOnly: true,
        run: () => navigate("welcome"),
      },
      ...(onboarding?.currentPageGuideId
        ? [
            {
              id: "pref.replayGuide",
              group: "preferences" as const,
              label: t("guide.command.replayCurrent"),
              keywords: ["guide", "tour", "onboarding", "replay", "新手", "引导", "教程"],
              icon: <Play className="ic" />,
              searchOnly: true,
              run: () => {
                if (onboarding.currentPageGuideId) {
                  onboarding.startGuide(onboarding.currentPageGuideId);
                }
              },
            },
          ]
        : []),
      {
        id: "session.signOut",
        group: "session",
        label: t("cmdk.command.signOut"),
        keywords: ["logout", "sign out"],
        icon: <LogOut className="ic" />,
        run: () => {
          void signOut();
        },
      },
    );

    const other = available.find((candidate) => candidate !== locale);
    if (other) {
      items.push({
        id: "pref.language",
        group: "preferences",
        label: t("cmdk.command.language", { language: LOCALE_LABEL[other] }),
        keywords: ["language", "locale", other],
        icon: <Languages className="ic" />,
        run: () => {
          void setLocale(other);
        },
      });
    }

    return items;
  }, [
    t,
    locale,
    available,
    setLocale,
    can,
    workspaces,
    workspace?.id,
    selectWorkspace,
    signOut,
    resolvedTheme,
    setTheme,
    reduceMotion,
    setReduceMotion,
    onboarding,
    desktop,
  ]);
}

const COMMAND_GROUP_ORDER: CommandGroup[] = [
  "actions",
  "topics",
  "agents",
  "projects",
  "apps",
  "groups",
  "automations",
  "infra",
  "monitoring",
  "resources",
  "pages",
  "workspace",
  "preferences",
  "session",
];

const SEARCH_KIND_META: Record<
  SearchResultKind,
  { group: CommandGroup; icon: ReactNode; kindHintKey?: string }
> = {
  topic: { group: "topics", icon: <MessageSquare className="ic" /> },
  agent: { group: "agents", icon: <Bot className="ic" /> },
  project: { group: "projects", icon: <Folder className="ic" /> },
  app: { group: "apps", icon: <Package className="ic" /> },
  work_group: { group: "groups", icon: <Boxes className="ic" /> },
  automation: { group: "automations", icon: <Sparkles className="ic" /> },
  machine: { group: "infra", icon: <Server className="ic" />, kindHintKey: "cmdk.kind.machine" },
  cluster: { group: "infra", icon: <Layers className="ic" />, kindHintKey: "cmdk.kind.cluster" },
  environment: { group: "infra", icon: <Target className="ic" />, kindHintKey: "cmdk.kind.environment" },
  ingress: { group: "infra", icon: <Globe className="ic" />, kindHintKey: "cmdk.kind.ingress" },
  certificate: { group: "infra", icon: <ShieldCheck className="ic" />, kindHintKey: "cmdk.kind.certificate" },
  dashboard: { group: "monitoring", icon: <LayoutDashboard className="ic" />, kindHintKey: "cmdk.kind.dashboard" },
  alert_rule: { group: "monitoring", icon: <Bell className="ic" />, kindHintKey: "cmdk.kind.alert_rule" },
  alert_event: { group: "monitoring", icon: <Bell className="ic" />, kindHintKey: "cmdk.kind.alert_event" },
  ops_incident: { group: "monitoring", icon: <Activity className="ic" />, kindHintKey: "cmdk.kind.ops_incident" },
  monitoring_config: { group: "monitoring", icon: <SlidersHorizontal className="ic" />, kindHintKey: "cmdk.kind.monitoring_config" },
  skill: { group: "resources", icon: <Sparkles className="ic" />, kindHintKey: "cmdk.kind.skill" },
  repository: { group: "resources", icon: <GitBranch className="ic" />, kindHintKey: "cmdk.kind.repository" },
  connection: { group: "resources", icon: <Plug className="ic" />, kindHintKey: "cmdk.kind.connection" },
  member: { group: "resources", icon: <Users className="ic" />, kindHintKey: "cmdk.kind.member" },
  role: { group: "resources", icon: <ShieldCheck className="ic" />, kindHintKey: "cmdk.kind.role" },
  field: { group: "resources", icon: <LayoutList className="ic" />, kindHintKey: "cmdk.kind.field" },
};

export function mapSearchResultToCommand(
  result: SearchResultItem,
  t: (key: string) => string,
): CommandItem {
  const meta = SEARCH_KIND_META[result.kind];
  let hint: string | undefined;
  if (meta.kindHintKey) {
    hint = t(meta.kindHintKey);
  } else if (result.kind === "topic") {
    if (result.subtitle === "subtopic") {
      hint = t("cmdk.status.subtopic");
    } else if (result.status) {
      hint = t(`topic.status.${result.status}`) || undefined;
    }
  } else if (result.kind === "automation" && result.status === "disabled") {
    hint = t("cmdk.status.disabled");
  }

  return {
    id: `object.${result.kind}.${result.id}`,
    group: meta.group,
    label: result.title,
    keywords: [result.id, result.subtitle ?? "", result.status ?? ""].filter(Boolean),
    icon: meta.icon,
    hint,
    run: () => navigate(result.path),
  };
}

/** Filter: matches label, extra keywords, and group name across space-separated tokens. */
export function filterCommands(
  items: CommandItem[],
  query: string,
  groupLabel: (group: CommandGroup) => string,
): CommandItem[] {
  const needle = query.trim().toLowerCase();
  if (!needle) return items.filter((item) => !item.searchOnly);
  const tokens = needle.split(/\s+/).filter(Boolean);
  return items.filter((item) => {
    const haystack = [item.label, item.hint ?? "", ...(item.keywords ?? []), groupLabel(item.group)]
      .join(" ")
      .toLowerCase();
    return tokens.every((token) => haystack.includes(token));
  });
}

export function groupCommands(items: CommandItem[]): { group: CommandGroup; items: CommandItem[] }[] {
  return COMMAND_GROUP_ORDER.map((group) => ({ group, items: items.filter((item) => item.group === group) })).filter(
    (entry) => entry.items.length > 0,
  );
}

function useWorkspaceSearchResults(open: boolean, query: string): {
  results: SearchResultItem[];
  resolvedQuery: string;
  loading: boolean;
  failed: boolean;
  retry: () => void;
} {
  const { config } = useSession();
  const baseUrl = config.baseUrl;
  const token = config.token;
  const workspaceId = config.workspaceId ?? "";
  const ready = Boolean(open && workspaceId && token);
  const [state, setState] = useState<{ workspaceId: string; query: string; items: SearchResultItem[] }>({
    workspaceId: "",
    query: "",
    items: [],
  });
  const [loading, setLoading] = useState(false);
  const [failed, setFailed] = useState(false);
  const [retryTick, setRetryTick] = useState(0);

  const retry = useCallback(() => {
    setRetryTick((tick) => tick + 1);
  }, []);

  useEffect(() => {
    if (!ready) {
      setState({ workspaceId: "", query: "", items: [] });
      setLoading(false);
      setFailed(false);
      return;
    }
    setState((current) =>
      current.workspaceId === workspaceId ? current : { workspaceId, query: "", items: [] },
    );
    const controller = new AbortController();
    const trimmed = query.trim();
    const delay = trimmed ? 150 : 0;
    setLoading(true);
    setFailed(false);
    const timer = window.setTimeout(() => {
      searchWorkspace({ baseUrl, workspaceId, token }, workspaceId, trimmed, controller.signal)
        .then((response) => {
          if (controller.signal.aborted) return;
          setState({ workspaceId, query: trimmed, items: response.items ?? [] });
          setFailed(false);
          setLoading(false);
        })
        .catch(() => {
          if (controller.signal.aborted) return;
          setState({ workspaceId, query: trimmed, items: [] });
          setFailed(true);
          setLoading(false);
        });
    }, delay);

    return () => {
      window.clearTimeout(timer);
      controller.abort();
    };
  }, [ready, baseUrl, token, workspaceId, query, retryTick]);

  const items = state.workspaceId === workspaceId ? state.items : [];
  const resolvedQuery = state.workspaceId === workspaceId ? state.query : "";
  return { results: items, resolvedQuery, loading, failed, retry };
}

export function CommandPalette({
  open,
  onClose,
  value,
  onValueChange,
  onReady,
}: {
  open: boolean;
  onClose: () => void;
  value?: string;
  onValueChange?: (value: string) => void;
  onReady?: () => void;
}) {
  const { t } = useI18n();
  const registry = useCommandRegistry();
  const builtin = useBuiltinCommands();
  const [internalQuery, setInternalQuery] = useState("");
  const query = value ?? internalQuery;
  const setQuery = onValueChange ?? setInternalQuery;

  useEffect(() => {
    onReady?.();
  }, [onReady]);

  useEffect(() => {
    if (!open && value === undefined) setInternalQuery("");
  }, [open, value]);

  const { results, resolvedQuery, loading, failed, retry } = useWorkspaceSearchResults(open, query);
  const groupLabel = useCallback((group: CommandGroup) => t(`cmdk.group.${group}`), [t]);

  const localItems = useMemo(
    () => filterCommands([...builtin, ...(registry?.extra ?? [])], query, groupLabel),
    [builtin, registry?.extra, query, groupLabel],
  );
  const remoteItems = useMemo(() => {
    const mapped = results.map((item) => mapSearchResultToCommand(item, t));
    if (resolvedQuery === query.trim()) return mapped;
    return filterCommands(mapped, query, groupLabel);
  }, [results, resolvedQuery, query, t, groupLabel]);
  const grouped = useMemo(() => groupCommands([...remoteItems, ...localItems]), [remoteItems, localItems]);

  const run = useCallback(
    (item: CommandItem) => {
      onClose();
      item.run();
    },
    [onClose],
  );

  return (
    <CommandDialog
      open={open}
      onOpenChange={(next) => {
        if (!next) onClose();
      }}
      title={t("cmdk.title")}
    >
      <CommandInput
        autoFocus
        value={query}
        onValueChange={setQuery}
        placeholder={t("cmdk.placeholder")}
        aria-label={t("cmdk.title")}
        trailing={loading ? <Loader2 className="ic flex-none animate-spin text-ink-3" aria-hidden="true" /> : null}
      />
      <CommandList>
        <CommandEmpty>
          {loading ? (
            <div className="flex items-center justify-center gap-2 py-6 text-mini text-ink-3">
              <Loader2 className="ic animate-spin" aria-hidden="true" />
              <span>{t("state.loading.title")}</span>
            </div>
          ) : failed ? (
            <div className="flex items-center justify-center gap-3 py-6 text-mini text-ink-3">
              <span>{t("state.error.title")}</span>
              <button
                type="button"
                onClick={retry}
                className="font-medium text-ink underline-offset-4 hover:underline"
              >
                {t("error.retry")}
              </button>
            </div>
          ) : (
            <EmptyHint className="py-6" title={t("cmdk.empty.title")} />
          )}
        </CommandEmpty>
        {grouped.map((entry) => (
          <CommandGroupPrimitive key={entry.group} heading={t(`cmdk.group.${entry.group}`)}>
            {entry.items.map((item) => (
              <CommandItemPrimitive
                key={item.id}
                value={item.id}
                keywords={[item.label, ...(item.keywords ?? [])]}
                onSelect={() => run(item)}
              >
                <span className="flex-none text-ink-3">{item.icon ?? <Bot className="ic" />}</span>
                <span className="min-w-0 flex-1 truncate">{item.label}</span>
                {item.hint ? <CommandShortcut>{item.hint}</CommandShortcut> : null}
              </CommandItemPrimitive>
            ))}
          </CommandGroupPrimitive>
        ))}
      </CommandList>
      {failed && grouped.length > 0 ? (
        <div className="flex items-center justify-between border-t border-line-soft px-[18px] py-2 text-tiny text-ink-3">
          <span>{t("state.error.title")}</span>
          <button
            type="button"
            onClick={retry}
            className="font-medium text-ink underline-offset-4 hover:underline"
          >
            {t("error.retry")}
          </button>
        </div>
      ) : null}
      {/* Keyboard hints appear only with a physical keyboard. */}
      <div className="hidden items-center gap-2 border-t border-line-soft px-[18px] py-2.5 text-tiny text-ink-4 desk:flex">
        <kbd>↑</kbd>
        <kbd>↓</kbd>
        <span>{t("cmdk.hint")}</span>
        <span className="ml-auto flex items-center gap-1">
          <kbd>Enter</kbd>
        </span>
      </div>
    </CommandDialog>
  );
}
