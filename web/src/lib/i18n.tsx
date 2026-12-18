import { createContext, useCallback, useContext, useEffect, useMemo, useRef, useState, type ReactNode } from "react";

import {
  DEFAULT_LOCALE,
  SUPPORTED_LOCALES,
  isLocaleLoaded,
  loadLocaleMessages,
  messages,
  type Locale,
  type MessageKey,
} from "./messages";

const LOCALE_KEY = "podgents.locale";

type TranslateParams = Record<string, string | number>;
export type Translate = (key: MessageKey | string, params?: TranslateParams) => string;

function interpolate(template: string, params?: TranslateParams): string {
  if (!params) return template;
  return template.replace(/\{(\w+)\}/g, (match, name: string) => {
    const value = params[name];
    return value === undefined ? match : String(value);
  });
}

function isLocale(value: string): value is Locale {
  return (SUPPORTED_LOCALES as string[]).includes(value);
}

/**
 * Normalises any language tag to a supported one: zh, zh-Hans and zh-CN map to zh-CN, the rest to English.
 * Returns only languages the instance offers, falling back to English.
 */
export function resolveLocale(requested: string | null | undefined, available: readonly string[] = SUPPORTED_LOCALES): Locale {
  const offered = available.filter(isLocale);
  const usable: Locale[] = offered.length > 0 ? offered : [DEFAULT_LOCALE];
  if (requested) {
    const normalized = requested.replace("_", "-").toLowerCase();
    const exact = usable.find((locale) => locale.toLowerCase() === normalized);
    if (exact) return exact;
    if (normalized.startsWith("zh")) {
      const zh = usable.find((locale) => locale.startsWith("zh"));
      if (zh) return zh;
    }
    if (normalized.startsWith("en")) {
      const english = usable.find((locale) => locale.startsWith("en"));
      if (english) return english;
    }
  }
  return usable.includes(DEFAULT_LOCALE) ? DEFAULT_LOCALE : (usable[0] as Locale);
}

/** Resolves the initial browser locale from stored preference or navigator.language. */
export function resolveInitialLocale(available: readonly string[] = SUPPORTED_LOCALES): Locale {
  let stored: string | null = null;
  try {
    stored = typeof window !== "undefined" ? window.localStorage.getItem(LOCALE_KEY) : null;
  } catch {
    stored = null;
  }
  const preferred = typeof navigator === "undefined" ? null : navigator.language;
  return resolveLocale(stored ?? preferred, available);
}

/**
 * Looks up a message: current language first, then English; a raw key is never exposed.
 * A missing error key falls back to the generic error text; other namespaces return an empty string.
 */
export function translate(locale: Locale, key: MessageKey | string, params?: TranslateParams): string {
  const table = messages[locale];
  const english = messages[DEFAULT_LOCALE];
  // Plurals: with `count`, look up `<key>_<plural category>` first, then the base key.
  const candidates: string[] = [];
  if (params && typeof params.count === "number") {
    const category = new Intl.PluralRules(locale).select(params.count);
    candidates.push(`${key}_${category}`);
  }
  candidates.push(key);

  for (const candidate of candidates) {
    const direct = table[candidate];
    if (direct !== undefined) return interpolate(direct, params);
  }
  for (const candidate of candidates) {
    const fallback = english[candidate];
    if (fallback !== undefined) return interpolate(fallback, params);
  }
  // An unregistered error key falls back to the generic error text in the same language.
  if (key.startsWith("error.")) {
    const unknown = table["error.unknown"] ?? english["error.unknown"];
    return unknown ? interpolate(unknown, params) : "";
  }
  return "";
}

interface I18nValue {
  locale: Locale;
  available: Locale[];
  setLocale: (locale: Locale) => void;
  t: Translate;
}

const I18nContext = createContext<I18nValue | null>(null);

export function I18nProvider({
  children,
  available = SUPPORTED_LOCALES,
  preferred,
}: {
  children: ReactNode;
  available?: readonly string[];
  preferred?: string | null;
}) {
  const [locale, setLocaleState] = useState<Locale>(() => {
    let stored: string | null = null;
    try {
      stored = window.localStorage.getItem(LOCALE_KEY);
    } catch {
      stored = null;
    }
    return resolveLocale(stored ?? preferred, available);
  });
  const [catalogTick, setCatalogTick] = useState(0);
  const localeRequestSeq = useRef(0);

  useEffect(() => {
    document.documentElement.setAttribute("lang", locale);
    if (!isLocaleLoaded(locale)) {
      let alive = true;
      void loadLocaleMessages(locale)
        .then(() => {
          if (alive) setCatalogTick((tick) => tick + 1);
        })
        .catch(() => undefined);
      return () => {
        alive = false;
      };
    }
    return undefined;
  }, [locale]);

  // The instance may offer different languages than the last choice, so recompute when it is unavailable.
  useEffect(() => {
    const usable = available.filter(isLocale);
    if (usable.length > 0 && !usable.includes(locale)) {
      const next = resolveLocale(preferred, available);
      const seq = ++localeRequestSeq.current;
      if (isLocaleLoaded(next)) {
        setLocaleState(next);
      } else {
        let alive = true;
        void loadLocaleMessages(next)
          .then(() => {
            if (alive && localeRequestSeq.current === seq) {
              setLocaleState(next);
              setCatalogTick((tick) => tick + 1);
            }
          })
          .catch(() => undefined);
        return () => {
          alive = false;
        };
      }
    }
    return undefined;
  }, [available, locale, preferred]);

  const setLocale = useCallback((next: Locale) => {
    try {
      window.localStorage.setItem(LOCALE_KEY, next);
    } catch {
      /* ignore: this session only */
    }
    const seq = ++localeRequestSeq.current;
    if (isLocaleLoaded(next)) {
      setLocaleState(next);
      return;
    }
    // Keep rendering the current locale until the target locale chunk is ready; ignore stale requests.
    void loadLocaleMessages(next)
      .then(() => {
        if (localeRequestSeq.current !== seq) return;
        setLocaleState(next);
        setCatalogTick((tick) => tick + 1);
      })
      .catch(() => undefined);
  }, []);

  const value = useMemo<I18nValue>(
    () => ({
      locale,
      available: available.filter(isLocale),
      setLocale,
      t: (key, params) => translate(locale, key, params),
    }),
    // catalogTick invalidates consumers once a lazy locale chunk finishes loading.
    [locale, available, setLocale, catalogTick],
  );

  return <I18nContext.Provider value={value}>{children}</I18nContext.Provider>;
}

export function useI18n(): I18nValue {
  const value = useContext(I18nContext);
  if (!value) throw new Error("useI18n must be used inside <I18nProvider>");
  return value;
}

/**
 * Returns translations only when a provider exists.
 *
 * For base components such as `CodeBlock` that may render alone: inside the app they follow the language,
 * and in isolated rendering they fall back to the default language instead of throwing.
 */
export function useI18nOptional(): I18nValue | null {
  return useContext(I18nContext);
}
