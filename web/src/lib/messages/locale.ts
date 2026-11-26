export type Locale = "zh-CN" | "en";

export const SUPPORTED_LOCALES: Locale[] = ["zh-CN", "en"];
export const DEFAULT_LOCALE: Locale = "en";

export const LOCALE_LABEL: Record<Locale, string> = { "zh-CN": "简体中文", en: "English" };
export const LOCALE_SHORT: Record<Locale, string> = { "zh-CN": "中", en: "EN" };
