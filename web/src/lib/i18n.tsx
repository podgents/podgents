import { createContext, useCallback, useContext, useEffect, useMemo, useRef, useState, type ReactNode } from "react";
import { DEFAULT_LOCALE, SUPPORTED_LOCALES, isLocaleLoaded, loadLocaleMessages, messages, type Locale, type MessageKey } from "./messages";
import { readStorage, writeStorage } from "./storage";

const LOCALE_KEY = "podgents.locale";
type TranslateParams = Record<string, string | number>;
export type Translate = (key: MessageKey | string, params?: TranslateParams) => string;

const pluralCache = new Map<Locale, Intl.PluralRules>();
const pluralCategory = (l: Locale, n: number) => (pluralCache.get(l) ?? pluralCache.set(l, new Intl.PluralRules(l)).get(l)!).select(n);
const interpolate = (tpl: string, p?: TranslateParams) => p ? tpl.replace(/\{(\w+)\}/g, (m, k: string) => (p[k] === undefined ? m : String(p[k]))) : tpl;
const isLocale = (v: string): v is Locale => (SUPPORTED_LOCALES as string[]).includes(v);

export function resolveLocale(requested: string | null | undefined, available: readonly string[] = SUPPORTED_LOCALES): Locale {
  const offered = available.filter(isLocale), usable: Locale[] = offered.length ? offered : [DEFAULT_LOCALE];
  if (requested) {
    const n = requested.replace("_", "-").toLowerCase();
    const hit = usable.find((l) => l.toLowerCase() === n) ?? (n.startsWith("zh") ? usable.find((l) => l.startsWith("zh")) : n.startsWith("en") ? usable.find((l) => l.startsWith("en")) : undefined);
    if (hit) return hit;
  }
  return usable.includes(DEFAULT_LOCALE) ? DEFAULT_LOCALE : usable[0]!;
}
export const resolveInitialLocale = (available: readonly string[] = SUPPORTED_LOCALES) =>
  resolveLocale(readStorage(LOCALE_KEY) ?? (typeof navigator === "undefined" ? null : navigator.language), available);

export function translate(locale: Locale, key: MessageKey | string, params?: TranslateParams): string {
  const table = messages[locale], english = messages[DEFAULT_LOCALE];
  const pk = params && typeof params.count === "number" ? `${key}_${pluralCategory(locale, params.count)}` : null;
  const hit = (pk && table[pk]) ?? table[key] ?? (pk && english[pk]) ?? english[key];
  if (hit !== undefined) return interpolate(hit, params);
  if (key.startsWith("error.")) { const unk = table["error.unknown"] ?? english["error.unknown"]; return unk ? interpolate(unk, params) : ""; }
  return "";
}

interface I18nValue { locale: Locale; available: Locale[]; setLocale: (locale: Locale) => void; t: Translate }
const I18nContext = createContext<I18nValue | null>(null);

export function I18nProvider({ children, available = SUPPORTED_LOCALES, preferred }: { children: ReactNode; available?: readonly string[]; preferred?: string | null }) {
  const [locale, setLocaleState] = useState<Locale>(() => resolveLocale(readStorage(LOCALE_KEY) ?? preferred, available));
  const [tick, setTick] = useState(0);
  const reqSeq = useRef(0);

  const switchLocale = useCallback((next: Locale, isAlive?: () => boolean) => {
    const seq = ++reqSeq.current;
    if (isLocaleLoaded(next)) { setLocaleState(next); return; }
    void loadLocaleMessages(next).then(() => { if (reqSeq.current === seq && (!isAlive || isAlive())) { setLocaleState(next); setTick((n) => n + 1); } }).catch(() => undefined);
  }, []);

  useEffect(() => {
    document.documentElement.setAttribute("lang", locale);
    if (isLocaleLoaded(locale)) return;
    let alive = true;
    void loadLocaleMessages(locale).then(() => { if (alive) setTick((n) => n + 1); }).catch(() => undefined);
    return () => { alive = false; };
  }, [locale]);

  useEffect(() => {
    const usable = available.filter(isLocale);
    if (!usable.length || usable.includes(locale)) return;
    let alive = true;
    switchLocale(resolveLocale(preferred, available), () => alive);
    return () => { alive = false; };
  }, [available, locale, preferred, switchLocale]);

  const setLocale = useCallback((next: Locale) => { writeStorage(LOCALE_KEY, next); switchLocale(next); }, [switchLocale]);
  const value = useMemo<I18nValue>(() => ({ locale, available: available.filter(isLocale), setLocale, t: (k, p) => translate(locale, k, p) }), [locale, available, setLocale, tick]);
  return <I18nContext.Provider value={value}>{children}</I18nContext.Provider>;
}
export function useI18n(): I18nValue { const v = useContext(I18nContext); if (!v) throw new Error("useI18n must be used inside <I18nProvider>"); return v; }
export const useI18nOptional = () => useContext(I18nContext);
