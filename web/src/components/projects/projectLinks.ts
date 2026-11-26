/**
 * Client-side validation for project public links.
 *
 * Mirrors the server's `normalizeProjectLinks`: only absolute http/https URLs, blank rows
 * dropped, duplicates removed, at most 10 links. The same rules live here to give immediate
 * feedback before saving; the server remains the sole authority and final validation source.
 */

export const MAX_PROJECT_LINKS = 10;

type ProjectLinksResult =
  | { ok: true; links: string[] }
  | { ok: false; reason: "invalid" | "too_many"; index: number };

function isAbsoluteHTTP(value: string): boolean {
  try {
    const parsed = new URL(value);
    return (parsed.protocol === "http:" || parsed.protocol === "https:") && parsed.host !== "";
  } catch {
    return false;
  }
}

/** Validates link rows from the editor; returns the deduplicated URLs or the first invalid row. */
export function normalizeProjectLinkRows(rows: string[]): ProjectLinksResult {
  const links: string[] = [];
  const seen = new Set<string>();
  for (let index = 0; index < rows.length; index += 1) {
    const link = (rows[index] ?? "").trim();
    if (!link) continue;
    if (!isAbsoluteHTTP(link)) return { ok: false, reason: "invalid", index };
    if (seen.has(link)) continue;
    seen.add(link);
    links.push(link);
  }
  if (links.length > MAX_PROJECT_LINKS) return { ok: false, reason: "too_many", index: MAX_PROJECT_LINKS };
  return { ok: true, links };
}

/** Host name shown for an external link; falls back to the raw URL when unparsable. */
export function linkHost(url: string): string {
  try {
    return new URL(url).host;
  } catch {
    return url;
  }
}

/** Drops the protocol and trailing slash, leaving only the human-readable path. */
export function linkPath(url: string): string {
  try {
    const parsed = new URL(url);
    const path = `${parsed.pathname}${parsed.search}${parsed.hash}`;
    return path === "/" ? "" : path.replace(/\/$/, "");
  } catch {
    return url;
  }
}


