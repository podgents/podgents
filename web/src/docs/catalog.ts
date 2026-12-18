import type { Locale } from "@/lib/messages";
import { DOC_PAGES } from "./content";
import { THIRD_PARTY_NOTICES_DOC } from "./thirdPartyNotices";
import { pickLocale, type DocHeading, type DocPage, type DocSection } from "./types";

const SECTION_META: readonly [id: string, zh: string, en: string][] = [
  ["getting-started", "快速入门", "Getting Started"],
  ["collaboration", "多 Agent 协作", "Multi-Agent Collaboration"],
  ["runtimes", "运行时与执行", "Runtimes & Execution"],
  ["security", "权限与安全", "Security & Permissions"],
  ["delivery", "交付与可观测", "Delivery & Observability"],
  ["operations", "部署与参考", "Operations & Reference"],
];

export const DOC_SECTIONS: DocSection[] = SECTION_META.map(([id, zh, en]) => ({
  id,
  title: { "zh-CN": zh, en },
  pages: [...DOC_PAGES.filter((page) => page.sectionId === id), ...(id === "operations" ? [THIRD_PARTY_NOTICES_DOC] : [])],
}));

export const ALL_DOCS: DocPage[] = DOC_SECTIONS.flatMap((section) => section.pages);
export const DEFAULT_DOC_SLUG = ALL_DOCS[0]!.slug;

export const findDoc = (slug: string | null | undefined): DocPage =>
  !slug ? ALL_DOCS[0]! : ALL_DOCS.find((d) => d.slug === slug.replace(/^\/+|\/+$/g, "").toLowerCase()) ?? ALL_DOCS[0]!;

export const sectionForDoc = (doc: DocPage): DocSection | undefined => DOC_SECTIONS.find((s) => s.id === doc.sectionId);
export const slugifyHeading = (text: string): string =>
  text.trim().toLowerCase().replace(/[`*_~]/g, "").replace(/[^\p{L}\p{N}\s-]/gu, "").replace(/\s+/g, "-");

/** Extracts h2 and h3 headings outside fenced code blocks for the in-page table of contents. */
export function extractHeadings(markdown: string): DocHeading[] {
  const headings: DocHeading[] = [];
  let inFence = false;
  for (const raw of markdown.split("\n")) {
    const line = raw.trim();
    if (line.startsWith("```")) { inFence = !inFence; continue; }
    const m = !inFence ? /^(#{2,3})\s+(.+)$/.exec(line) : null;
    const text = m?.[2]!.replace(/`/g, "").trim();
    const id = text ? slugifyHeading(text) : "";
    if (m && text && id) headings.push({ id, text, level: m[1]!.length as 2 | 3 });
  }
  return headings;
}

export function searchDocs(query: string, locale: Locale): DocPage[] {
  const q = query.trim().toLowerCase();
  return !q ? ALL_DOCS : ALL_DOCS.filter((d) =>
    [pickLocale(d.title, locale), pickLocale(d.summary, locale), pickLocale(d.body, locale), d.slug].some((f) => f.toLowerCase().includes(q)),
  );
}
