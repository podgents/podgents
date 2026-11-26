import { createContext, useCallback, useContext, useEffect, useMemo, useState, type ReactNode } from "react";

import { isValidTimeZone } from "@/lib/format";

export type ThemePreference = "light" | "dark" | "system";
type ResolvedTheme = "light" | "dark";

interface Preferences {
  theme: ThemePreference;
  resolvedTheme: ResolvedTheme;
  /** Product setting for reduced motion. */
  reduceMotion: boolean;
  /** System prefers-reduced-motion. */
  systemReducedMotion: boolean;
  /** Effective value: reduced when either source asks for it. */
  motion: "full" | "reduced";
  /** Personal IANA time zone used for display; storage and requests stay in UTC. */
  timeZone: string;
  setTheme: (theme: ThemePreference) => void;
  setReduceMotion: (value: boolean) => void;
  setTimeZone: (timeZone: string) => void;
}

const THEME_KEY = "podgents.theme";
const MOTION_KEY = "podgents.reduceMotion";
const TIMEZONE_KEY = "podgents.timezone";

const PreferencesContext = createContext<Preferences | null>(null);

const REDUCED_QUERY = "(prefers-reduced-motion: reduce)";
const DARK_QUERY = "(prefers-color-scheme: dark)";

function read(key: string): string | null {
  try {
    return window.localStorage.getItem(key);
  } catch {
    return null;
  }
}

function write(key: string, value: string) {
  try {
    window.localStorage.setItem(key, value);
  } catch {
    /* Ignored in private mode: the preference lasts this session */
  }
}

function parseTheme(value: string | null): ThemePreference {
  return value === "light" || value === "dark" || value === "system" ? value : "system";
}

/** The browser zone is the first default; unreadable means UTC, never a guessed region. */
export function detectTimeZone(): string {
  try {
    const zone = new Intl.DateTimeFormat().resolvedOptions().timeZone;
    return isValidTimeZone(zone) ? zone : "UTC";
  } catch {
    return "UTC";
  }
}

function useMediaQuery(query: string): boolean {
  const [matches, setMatches] = useState(() =>
    typeof window !== "undefined" && typeof window.matchMedia === "function" ? window.matchMedia(query).matches : false,
  );

  useEffect(() => {
    if (typeof window.matchMedia !== "function") return;
    const list = window.matchMedia(query);
    const onChange = (event: MediaQueryListEvent) => setMatches(event.matches);
    setMatches(list.matches);
    list.addEventListener("change", onChange);
    return () => list.removeEventListener("change", onChange);
  }, [query]);

  return matches;
}

export function PreferencesProvider({ children }: { children: ReactNode }) {
  const [theme, setThemeState] = useState<ThemePreference>(() => parseTheme(read(THEME_KEY)));
  const [reduceMotion, setReduceMotionState] = useState<boolean>(() => read(MOTION_KEY) === "true");
  const [timeZone, setTimeZoneState] = useState<string>(() => {
    const stored = read(TIMEZONE_KEY);
    return isValidTimeZone(stored) ? stored : detectTimeZone();
  });
  const systemDark = useMediaQuery(DARK_QUERY);
  const systemReducedMotion = useMediaQuery(REDUCED_QUERY);

  const resolvedTheme: ResolvedTheme = theme === "system" ? (systemDark ? "dark" : "light") : theme;
  const motion: "full" | "reduced" = reduceMotion || systemReducedMotion ? "reduced" : "full";

  useEffect(() => {
    document.documentElement.setAttribute("data-theme", resolvedTheme);
  }, [resolvedTheme]);

  useEffect(() => {
    document.documentElement.setAttribute("data-motion", motion);
  }, [motion]);

  const setTheme = useCallback((next: ThemePreference) => {
    setThemeState(next);
    write(THEME_KEY, next);
  }, []);

  const setReduceMotion = useCallback((value: boolean) => {
    setReduceMotionState(value);
    write(MOTION_KEY, String(value));
  }, []);

  const setTimeZone = useCallback((next: string) => {
    if (!isValidTimeZone(next)) return;
    setTimeZoneState(next);
    write(TIMEZONE_KEY, next);
  }, []);

  const value = useMemo<Preferences>(
    () => ({
      theme,
      resolvedTheme,
      reduceMotion,
      systemReducedMotion,
      motion,
      timeZone,
      setTheme,
      setReduceMotion,
      setTimeZone,
    }),
    [theme, resolvedTheme, reduceMotion, systemReducedMotion, motion, timeZone, setTheme, setReduceMotion, setTimeZone],
  );

  return <PreferencesContext.Provider value={value}>{children}</PreferencesContext.Provider>;
}

export function usePreferences(): Preferences {
  const value = useContext(PreferencesContext);
  if (!value) throw new Error("usePreferences must be used inside <PreferencesProvider>");
  return value;
}

/** True when the system or the product setting asks for reduced motion. */
export function useReducedMotion(): boolean {
  return usePreferences().motion === "reduced";
}