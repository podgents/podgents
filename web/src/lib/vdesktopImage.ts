import type { MetaVirtualDesktop } from "@contracts/meta";

export const DEFAULT_VDESKTOP_REPOSITORY = "ghcr.io/podgents/podgents-vdesktop", DEFAULT_VDESKTOP_TAG = "0.1.0.1", DEFAULT_VDESKTOP_IMAGE = `${DEFAULT_VDESKTOP_REPOSITORY}:${DEFAULT_VDESKTOP_TAG}`;
export interface ResolvedVDesktopCatalog { repository: string; recommendedTag: string; recommendedImage: string; availableTags: string[] }
export interface ParsedVDesktopImage { raw: string; repository: string; tag: string; digest: string }
export interface VDesktopImageAssessment { image: string; repository: string; tag: string; digest: string; isOfficial: boolean; isRecommended: boolean; updateAvailable: boolean; shortLabel: string }

export function resolveVDesktopCatalog(meta?: MetaVirtualDesktop | null): ResolvedVDesktopCatalog {
  const repository = (meta?.repository || DEFAULT_VDESKTOP_REPOSITORY).trim().replace(/\/+$/, "");
  const recommendedTag = (meta?.recommended_tag || DEFAULT_VDESKTOP_TAG).trim();
  return {
    repository, recommendedTag, recommendedImage: (meta?.recommended_image || `${repository}:${recommendedTag}`).trim(),
    availableTags: [...new Set([recommendedTag, ...(meta?.available_tags ?? []).map((t) => t.trim()).filter(Boolean)])],
  };
}
export function parseVDesktopImage(raw?: string | null): ParsedVDesktopImage {
  const trimmed = (raw ?? "").trim();
  if (!trimmed) return { raw: "", repository: "", tag: "", digest: "" };
  const at = trimmed.indexOf("@"), digest = at >= 0 ? trimmed.slice(at + 1).trim() : "", noDigest = at >= 0 ? trimmed.slice(0, at) : trimmed;
  const colon = noDigest.lastIndexOf(":"), hasTag = colon > noDigest.lastIndexOf("/");
  return { raw: trimmed, digest, repository: hasTag ? noDigest.slice(0, colon) : noDigest, tag: hasTag ? noDigest.slice(colon + 1) : "" };
}
function parseNumericTag(raw?: string) {
  const clean = raw?.trim().replace(/^v/, "") ?? "", dash = clean.indexOf("-");
  const [core, pre] = dash >= 0 ? [clean.slice(0, dash), clean.slice(dash + 1)] : [clean, ""];
  const parts = core.split(".");
  return clean && !(dash >= 0 && !pre) && parts.length >= 2 && parts.length <= 4 && parts.every((p) => /^\d{1,9}$/.test(p)) ? { nums: parts.map(Number), pre } : null;
}
export function compareVDesktopTags(left?: string, right?: string): number | null {
  const [a, b] = [parseNumericTag(left), parseNumericTag(right)];
  if (!a || !b) return null;
  for (let i = 0; i < Math.max(a.nums.length, b.nums.length); i++) {
    const [av, bv] = [a.nums[i] ?? 0, b.nums[i] ?? 0];
    if (av !== bv) return av < bv ? -1 : 1;
  }
  return a.pre === b.pre ? 0 : !a.pre ? 1 : !b.pre ? -1 : a.pre < b.pre ? -1 : 1;
}
export const isOfficialVDesktopRepo = (repo: string, catalogRepo: string) => { const c = repo.trim().replace(/\/+$/, ""); return Boolean(c && (c === catalogRepo || c === DEFAULT_VDESKTOP_REPOSITORY)); };

export function inspectVDesktopImage(rawImage: string | undefined | null, catalog: ResolvedVDesktopCatalog): VDesktopImageAssessment {
  const image = (rawImage || "").trim() || catalog.recommendedImage, { repository, tag, digest } = parseVDesktopImage(image);
  const isOfficial = isOfficialVDesktopRepo(repository, catalog.repository) && !digest && Boolean(tag);
  const cmp = isOfficial ? compareVDesktopTags(tag, catalog.recommendedTag) : null, last = repository.split("/").pop() || repository;
  return {
    image, repository, tag, digest, isOfficial,
    isRecommended: image === catalog.recommendedImage || (isOfficial && tag === catalog.recommendedTag),
    updateAvailable: cmp !== null && cmp < 0,
    shortLabel: isOfficial ? tag : tag ? `${last}:${tag}` : digest ? `${last}@${digest.slice(0, 12)}` : image,
  };
}
export const selectableOfficialTags = (catalog: ResolvedVDesktopCatalog, currentImage?: string | null) => {
  const { isOfficial, tag } = inspectVDesktopImage(currentImage, catalog);
  return isOfficial && tag && !catalog.availableTags.includes(tag) ? [...catalog.availableTags, tag] : [...catalog.availableTags];
};
export const resolveUserVDesktopImageInput = (input: string, catalog: ResolvedVDesktopCatalog) => { const t = input.trim(); return !t ? "" : /[/:@]/.test(t) ? t : `${catalog.repository}:${t}`; };
export const isValidVDesktopImageRef = (raw: string) => { const t = raw.trim(); return t.length > 0 && t.length <= 256 && !/\s/.test(t) && !t.startsWith("-"); };
