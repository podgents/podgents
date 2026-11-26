import type { Locale } from "@/lib/messages";

export interface LocalizedText {
  "zh-CN": string;
  en: string;
}

export interface DocPage {
  slug: string;
  sectionId: string;
  title: LocalizedText;
  summary: LocalizedText;
  body: LocalizedText;
  repoPath?: string;
}

export interface DocSection {
  id: string;
  title: LocalizedText;
  pages: DocPage[];
}

export interface DocHeading {
  id: string;
  text: string;
  level: 2 | 3;
}

export function pickLocale(text: LocalizedText, locale: Locale): string {
  return locale === "zh-CN" ? text["zh-CN"] : text.en;
}
