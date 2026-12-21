import type { MessageKey } from "./catalog/types";
import type { Locale } from "./locale";

export type MessageTable = Partial<Record<MessageKey, string>> & Record<string, string | undefined>;

/**
 * Runtime locale registry populated on demand in production (one chunk per locale)
 * and pre-registered synchronously in tests.
 */
export const messages: Record<Locale, MessageTable> = {
  "zh-CN": {},
  en: {},
};

const loaded = new Set<Locale>();
const inflight = new Map<Locale, Promise<void>>();

export function registerLocaleMessages(locale: Locale, table: Record<string, string>): void {
  Object.assign(messages[locale], table);
  loaded.add(locale);
}

export function isLocaleLoaded(locale: Locale): boolean {
  return loaded.has(locale);
}

/** Dynamically loads the single requested locale chunk and caches it in `messages`. */
export function loadLocaleMessages(locale: Locale): Promise<void> {
  if (loaded.has(locale)) return Promise.resolve();
  const existing = inflight.get(locale);
  if (existing) return existing;
  const pending = (
    locale === "zh-CN"
      ? import("virtual:podgents-locale/zh-CN").then((mod) => registerLocaleMessages("zh-CN", mod.zhCN))
      : import("virtual:podgents-locale/en").then((mod) => registerLocaleMessages("en", mod.en))
  ).finally(() => {
    inflight.delete(locale);
  });
  inflight.set(locale, pending);
  return pending;
}
