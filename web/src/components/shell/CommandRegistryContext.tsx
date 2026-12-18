import { createContext, useCallback, useContext, useEffect, useMemo, useRef, useState, type ReactNode } from "react";

export type CommandGroup =
  | "actions"
  | "topics"
  | "agents"
  | "projects"
  | "apps"
  | "groups"
  | "automations"
  | "infra"
  | "monitoring"
  | "resources"
  | "pages"
  | "workspace"
  | "preferences"
  | "session";

export interface CommandItem {
  id: string;
  group: CommandGroup;
  label: string;
  /** Extra search terms (page name, English name, error code, etc.); not displayed. */
  keywords?: string[];
  icon?: ReactNode;
  /** Right-side hint, e.g. the current language or entity sub-type. */
  hint?: string;
  /** Hidden when the search box is empty; shown once the user starts typing. */
  searchOnly?: boolean;
  run: () => void;
}

export interface CommandRegistry {
  extra: CommandItem[];
  register: (items: CommandItem[]) => () => void;
}

const RegistryContext = createContext<CommandRegistry | null>(null);

/** Lightweight registry context so pages can register commands without eagerly importing `cmdk`. */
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

/** Reads registered page commands inside the lazy-loaded command palette. */
export function useCommandRegistry(): CommandRegistry | null {
  return useContext(RegistryContext);
}

/** Registers page-specific commands while the caller is mounted. */
export function useCommands(items: CommandItem[]) {
  const registry = useContext(RegistryContext);
  const register = registry?.register;
  useEffect(() => {
    if (!register || items.length === 0) return;
    return register(items);
  }, [register, items]);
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
