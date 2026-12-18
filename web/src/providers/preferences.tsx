import { createContext, useCallback, useContext, useEffect, useMemo, useState, type ReactNode } from "react";
import { isValidTimeZone } from "@/lib/format";
import { readStorage, writeStorage } from "@/lib/storage";

export type ThemePreference = "light" | "dark" | "system";
interface Preferences {
  theme: ThemePreference; resolvedTheme: "light" | "dark"; reduceMotion: boolean; systemReducedMotion: boolean;
  motion: "full" | "reduced"; timeZone: string;
  setTheme: (t: ThemePreference) => void; setReduceMotion: (v: boolean) => void; setTimeZone: (tz: string) => void;
}
const Ctx = createContext<Preferences | null>(null);
const parseTheme = (v: string | null): ThemePreference => (v === "light" || v === "dark" || v === "system" ? v : "system");

export function detectTimeZone(): string {
  try { const z = new Intl.DateTimeFormat().resolvedOptions().timeZone; return isValidTimeZone(z) ? z : "UTC"; } catch { return "UTC"; }
}

function useMediaQuery(query: string): boolean {
  const [matches, setMatches] = useState(() => typeof window !== "undefined" && typeof window.matchMedia === "function" ? window.matchMedia(query).matches : false);
  useEffect(() => {
    if (typeof window.matchMedia !== "function") return;
    const list = window.matchMedia(query), onChange = (e: MediaQueryListEvent) => setMatches(e.matches);
    setMatches(list.matches); list.addEventListener("change", onChange);
    return () => list.removeEventListener("change", onChange);
  }, [query]);
  return matches;
}

export function PreferencesProvider({ children }: { children: ReactNode }) {
  const [theme, setThemeSt] = useState<ThemePreference>(() => parseTheme(readStorage("podgents.theme")));
  const [reduceMotion, setMotionSt] = useState(() => readStorage("podgents.reduceMotion") === "true");
  const [timeZone, setTzSt] = useState(() => { const s = readStorage("podgents.timezone"); return isValidTimeZone(s) ? s : detectTimeZone(); });
  const systemDark = useMediaQuery("(prefers-color-scheme: dark)");
  const systemReducedMotion = useMediaQuery("(prefers-reduced-motion: reduce)");
  const resolvedTheme: "light" | "dark" = theme === "system" ? (systemDark ? "dark" : "light") : theme;
  const motion: "full" | "reduced" = reduceMotion || systemReducedMotion ? "reduced" : "full";

  useEffect(() => { document.documentElement.setAttribute("data-theme", resolvedTheme); }, [resolvedTheme]);
  useEffect(() => { document.documentElement.setAttribute("data-motion", motion); }, [motion]);

  const setTheme = useCallback((t: ThemePreference) => { setThemeSt(t); writeStorage("podgents.theme", t); }, []);
  const setReduceMotion = useCallback((v: boolean) => { setMotionSt(v); writeStorage("podgents.reduceMotion", String(v)); }, []);
  const setTimeZone = useCallback((tz: string) => { if (isValidTimeZone(tz)) { setTzSt(tz); writeStorage("podgents.timezone", tz); } }, []);
  const value = useMemo<Preferences>(() => ({ theme, resolvedTheme, reduceMotion, systemReducedMotion, motion, timeZone, setTheme, setReduceMotion, setTimeZone }), [theme, resolvedTheme, reduceMotion, systemReducedMotion, motion, timeZone, setTheme, setReduceMotion, setTimeZone]);
  return <Ctx.Provider value={value}>{children}</Ctx.Provider>;
}

export function usePreferences(): Preferences { const v = useContext(Ctx); if (!v) throw new Error("usePreferences must be used inside <PreferencesProvider>"); return v; }
export const useReducedMotion = (): boolean => usePreferences().motion === "reduced";
