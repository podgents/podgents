import {
  createContext,
  useCallback,
  useContext,
  useEffect,
  useMemo,
  useRef,
  useState,
  type ReactNode,
} from "react";
import {
  Bot,
  Boxes,
  Columns3,
  Folder,
  GitBranch,
  KeyRound,
  Languages,
  LayoutDashboard,
  LayoutList,
  LogOut,
  MessageSquare,
  Moon,
  Package,
  Pause,
  Play,
  Settings,
  ShieldCheck,
  Sparkles,
  UserPlus,
} from "lucide-react";

import {
  CommandDialog,
  CommandEmpty,
  CommandGroup,
  CommandInput,
  CommandItem,
  CommandList,
  CommandShortcut,
} from "@/components/ui/command";
import { EmptyHint } from "@/components/ui/empty";
import { visibleNav } from "@/components/shell/nav";
import { useI18n } from "@/lib/i18n";
import { useLocalePreference } from "@/hooks/useProfilePreference";
import { LOCALE_LABEL } from "@/lib/messages";
import { navigate } from "@/lib/router";
import { useSession } from "@/lib/session";
import { usePreferences } from "@/providers/preferences";

/**
 * Command palette frame (`.cmdk` prototype, ⌘K / Ctrl+K).
 *
 * Lists only **implemented and permitted** navigations and actions: resources without data
 * and pages not yet wired up do not appear here, and no separate full index is built.
 * Later modules register their own entries via `useCommands()`; the palette handles
 * grouping, filtering, and keyboard interaction centrally.
 */

export type CommandGroup = "pages" | "workspace" | "preferences" | "session";

export interface CommandItem {
  id: string;
  group: CommandGroup;
  label: string;
  /** Extra search terms (page name, English name, error code, etc.); not displayed. */
  keywords?: string[];
  icon?: ReactNode;
  /** Right-side hint, e.g. the current language. */
  hint?: string;
  run: () => void;
}

interface CommandRegistry {
  extra: CommandItem[];
  register: (items: CommandItem[]) => () => void;
}

const RegistryContext = createContext<CommandRegistry | null>(null);

export function CommandRegistryProvider({ children }: { children: ReactNode }) {
  const [entries, setEntries] = useState<{ owner: number; items: CommandItem[] }[]>([]);
  const nextOwner = useRef(1);

  const register = useCallback((items: CommandItem[]) => {
    const owner = nextOwner.current++;
    setEntries((current) => [...current, { owner, items }]);
    return () => setEntries((current) => current.filter((entry) => entry.owner !== owner));
  }, []);

  const value = useMemo<CommandRegistry>(
    () => ({ extra: entries.flatMap((entry) => entry.items), register }),
    [entries, register],
  );

  return <RegistryContext.Provider value={value}>{children}</RegistryContext.Provider>;
}
function useBuiltinCommands(): CommandItem[] {
  const { t } = useI18n();
  const { locale, available, setLocale } = useLocalePreference();
  const { can, workspaces, workspace, selectWorkspace, signOut } = useSession();
  const { resolvedTheme, setTheme, reduceMotion, setReduceMotion } = usePreferences();

  return useMemo(() => {
    // Page entries mirror the sidebar: an entry the role cannot open never reaches the palette.
    const allowedPages = new Set(visibleNav(can).map((item) => item.key));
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
        keywords: ["projects", "apps"],
        icon: <Folder className="ic" />,
        run: () => navigate("projects"),
      },
      {
        id: "page.settings",
        group: "pages",
        label: t("shell.settings"),
        keywords: ["settings", "preferences"],
        icon: <Settings className="ic" />,
        run: () => navigate("settings/preferences"),
      },
    ];
    const items: CommandItem[] = pages.filter((item) => !item.page || allowedPages.has(item.page));

    if (can("workspace.repo.read")) {
      items.push({
        id: "page.repositories",
        group: "pages",
        label: t("settings.nav.repositories"),
        keywords: ["repositories", "repos", "git", "clone", "worktree"],
        icon: <GitBranch className="ic" />,
        run: () => navigate("settings/repositories"),
      });
    }

    const canManageMembers =
      can("workspace.member.invite") ||
      can("workspace.member.grant_app") ||
      can("workspace.member.role") ||
      can("workspace.member.remove");
    if (canManageMembers) {
      items.push({
        id: "page.members",
        group: "pages",
        label: t("settings.nav.members"),
        keywords: ["members", "roles"],
        icon: <UserPlus className="ic" />,
        run: () => navigate("settings/members"),
      });
    }
    if (can("workspace.member.grant_app")) {
      items.push({
        id: "page.apps",
        group: "pages",
        label: t("settings.nav.apps"),
        keywords: ["apps", "access"],
        icon: <Package className="ic" />,
        run: () => navigate("settings/apps"),
      });
    }
    if (can("workspace.role.manage")) {
      items.push({
        id: "page.roles",
        group: "pages",
        label: t("settings.nav.roles"),
        keywords: ["roles", "permissions"],
        icon: <ShieldCheck className="ic" />,
        run: () => navigate("settings/roles"),
      });
    }
    items.push({
      id: "page.connections",
      group: "pages",
      label: t("settings.nav.connections"),
      keywords: ["connections", "secrets"],
      icon: <KeyRound className="ic" />,
      run: () => navigate("settings/connections"),
    });
    items.push({
      id: "page.fields",
      group: "pages",
      label: t("settings.nav.fields"),
      keywords: ["fields", "custom"],
      icon: <LayoutList className="ic" />,
      run: () => navigate("settings/fields"),
    });
    if (can("workspace.settings.update")) {
      items.push({
        id: "page.workspace",
        group: "pages",
        label: t("settings.nav.workspace"),
        keywords: ["workspace", "settings"],
        icon: <Boxes className="ic" />,
        run: () => navigate("settings/workspace"),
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
  ]);
}

const COMMAND_GROUP_ORDER: CommandGroup[] = ["pages", "workspace", "preferences", "session"];

/** Filter: matches label, extra keywords, and group name (e.g. "settings" finds the workspace group). */
export function filterCommands(items: CommandItem[], query: string, groupLabel: (group: CommandGroup) => string): CommandItem[] {
  const needle = query.trim().toLowerCase();
  if (!needle) return items;
  return items.filter((item) =>
    [item.label, ...(item.keywords ?? []), groupLabel(item.group)].join(" ").toLowerCase().includes(needle),
  );
}

export function groupCommands(items: CommandItem[]): { group: CommandGroup; items: CommandItem[] }[] {
  return COMMAND_GROUP_ORDER.map((group) => ({ group, items: items.filter((item) => item.group === group) })).filter(
    (entry) => entry.items.length > 0,
  );
}

export function CommandPalette({ open, onClose }: { open: boolean; onClose: () => void }) {
  const { t } = useI18n();
  const registry = useContext(RegistryContext);
  const builtin = useBuiltinCommands();
  const [query, setQuery] = useState("");

  const items = useMemo(
    () => filterCommands([...builtin, ...(registry?.extra ?? [])], query, (group) => t(`cmdk.group.${group}`)),
    [builtin, registry?.extra, query, t],
  );
  const grouped = useMemo(() => groupCommands(items), [items]);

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
        value={query}
        onValueChange={setQuery}
        placeholder={t("cmdk.placeholder")}
        aria-label={t("cmdk.title")}
      />
      <CommandList>
        <CommandEmpty>
          <EmptyHint className="py-6" title={t("cmdk.empty.title")} />
        </CommandEmpty>
        {grouped.map((entry) => (
          <CommandGroup key={entry.group} heading={t(`cmdk.group.${entry.group}`)}>
            {entry.items.map((item) => (
              <CommandItem
                key={item.id}
                value={item.id}
                keywords={[item.label, ...(item.keywords ?? [])]}
                onSelect={() => run(item)}
              >
                <span className="flex-none text-ink-3">{item.icon ?? <Bot className="ic" />}</span>
                <span className="min-w-0 flex-1 truncate">{item.label}</span>
                {item.hint ? <CommandShortcut>{item.hint}</CommandShortcut> : null}
              </CommandItem>
            ))}
          </CommandGroup>
        ))}
      </CommandList>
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

/** Shortcut to open the palette: ⌘K / Ctrl+K; also works inside input fields. */
export function useCommandShortcut(onOpen: () => void) {
  useEffect(() => {
    const onKeyDown = (event: KeyboardEvent) => {
      if ((event.metaKey || event.ctrlKey) && event.key.toLowerCase() === "k") {
        event.preventDefault();
        onOpen();
      }
    };
    document.addEventListener("keydown", onKeyDown);
    return () => document.removeEventListener("keydown", onKeyDown);
  }, [onOpen]);
}
