import type { Locale } from "@/lib/messages";
import { COLLABORATION_DOCS } from "./collaboration";
import { DELIVERY_AND_OPS_DOCS } from "./deliveryAndOps";
import { GETTING_STARTED_DOCS } from "./gettingStarted";
import { RUNTIMES_AND_SECURITY_DOCS } from "./runtimesAndSecurity";
import { THIRD_PARTY_NOTICES_DOC } from "./thirdPartyNotices";
import { pickLocale, type DocHeading, type DocPage, type DocSection } from "./types";

export const DOC_SECTIONS: DocSection[] = [
  {
    id: "getting-started",
    title: { "zh-CN": "快速入门", en: "Getting Started" },
    pages: GETTING_STARTED_DOCS,
  },
  {
    id: "collaboration",
    title: { "zh-CN": "多 Agent 协作", en: "Multi-Agent Collaboration" },
    pages: COLLABORATION_DOCS,
  },
  {
    id: "runtimes",
    title: { "zh-CN": "运行时与执行", en: "Runtimes & Execution" },
    pages: RUNTIMES_AND_SECURITY_DOCS.filter((item) => item.sectionId === "runtimes"),
  },
  {
    id: "security",
    title: { "zh-CN": "权限与安全", en: "Security & Permissions" },
    pages: RUNTIMES_AND_SECURITY_DOCS.filter((item) => item.sectionId === "security"),
  },
  {
    id: "delivery",
    title: { "zh-CN": "交付与可观测", en: "Delivery & Observability" },
    pages: DELIVERY_AND_OPS_DOCS.filter((item) => item.sectionId === "delivery"),
  },
  {
    id: "operations",
    title: { "zh-CN": "部署与参考", en: "Operations & Reference" },
    pages: [
      ...DELIVERY_AND_OPS_DOCS.filter((item) => item.sectionId === "operations"),
      THIRD_PARTY_NOTICES_DOC,
    ],
  },
];

export const ALL_DOCS: DocPage[] = DOC_SECTIONS.flatMap((section) => section.pages);

export const DEFAULT_DOC_SLUG = ALL_DOCS[0]!.slug;

export function findDoc(slug: string | null | undefined): DocPage {
  if (!slug) return ALL_DOCS[0]!;
  const normalized = slug.replace(/^\/+|\/+$/g, "").toLowerCase();
  return ALL_DOCS.find((doc) => doc.slug === normalized) ?? ALL_DOCS[0]!;
}

export function sectionForDoc(doc: DocPage): DocSection | undefined {
  return DOC_SECTIONS.find((section) => section.id === doc.sectionId);
}

export function slugifyHeading(text: string): string {
  return text
    .trim()
    .toLowerCase()
    .replace(/[`*_~]/g, "")
    .replace(/[^\p{L}\p{N}\s-]/gu, "")
    .replace(/\s+/g, "-");
}

/** Extracts h2 and h3 headings outside fenced code blocks for the in-page table of contents. */
export function extractHeadings(markdown: string): DocHeading[] {
  const headings: DocHeading[] = [];
  let inFence = false;
  for (const rawLine of markdown.split("\n")) {
    const line = rawLine.trim();
    if (line.startsWith("```")) {
      inFence = !inFence;
      continue;
    }
    if (inFence) continue;
    const match = /^(#{2,3})\s+(.+)$/.exec(line);
    if (!match) continue;
    const level = match[1]!.length as 2 | 3;
    const text = match[2]!.replace(/`/g, "").trim();
    const id = slugifyHeading(text);
    if (id) headings.push({ id, text, level });
  }
  return headings;
}

export function searchDocs(query: string, locale: Locale): DocPage[] {
  const normalized = query.trim().toLowerCase();
  if (!normalized) return ALL_DOCS;
  return ALL_DOCS.filter((doc) => {
    const title = pickLocale(doc.title, locale).toLowerCase();
    const summary = pickLocale(doc.summary, locale).toLowerCase();
    const body = pickLocale(doc.body, locale).toLowerCase();
    return title.includes(normalized) || summary.includes(normalized) || body.includes(normalized) || doc.slug.includes(normalized);
  });
}
