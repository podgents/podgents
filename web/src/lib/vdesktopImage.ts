import type { MetaVirtualDesktop } from "@contracts/meta";

/** Default official virtual desktop OCI repository and tag fallback before /api/v1/meta loads. */
export const DEFAULT_VDESKTOP_REPOSITORY = "ghcr.io/podgents/podgents-vdesktop";
export const DEFAULT_VDESKTOP_TAG = "0.1.0.1";
export const DEFAULT_VDESKTOP_IMAGE = `${DEFAULT_VDESKTOP_REPOSITORY}:${DEFAULT_VDESKTOP_TAG}`;

export interface ResolvedVDesktopCatalog {
  repository: string;
  recommendedTag: string;
  recommendedImage: string;
  availableTags: string[];
}

export interface ParsedVDesktopImage {
  raw: string;
  repository: string;
  tag: string;
  digest: string;
}

export interface VDesktopImageAssessment {
  image: string;
  repository: string;
  tag: string;
  digest: string;
  isOfficial: boolean;
  isRecommended: boolean;
  updateAvailable: boolean;
  /** Compact human-readable version or custom image label. */
  shortLabel: string;
}

/** Resolves platform-advertised virtual desktop image metadata with safe built-in defaults. */
export function resolveVDesktopCatalog(meta?: MetaVirtualDesktop | null): ResolvedVDesktopCatalog {
  const repository = (meta?.repository || DEFAULT_VDESKTOP_REPOSITORY).trim().replace(/\/+$/, "");
  const recommendedTag = (meta?.recommended_tag || DEFAULT_VDESKTOP_TAG).trim();
  const recommendedImage = (meta?.recommended_image || `${repository}:${recommendedTag}`).trim();
  const seen = new Set<string>([recommendedTag]);
  const availableTags = [recommendedTag];
  for (const tag of meta?.available_tags ?? []) {
    const trimmed = tag.trim();
    if (!trimmed || seen.has(trimmed)) continue;
    seen.add(trimmed);
    availableTags.push(trimmed);
  }
  return {
    repository,
    recommendedTag,
    recommendedImage,
    availableTags,
  };
}

/** Splits an OCI image reference into repository, tag, and digest components. */
export function parseVDesktopImage(raw?: string | null): ParsedVDesktopImage {
  const trimmed = (raw ?? "").trim();
  if (!trimmed) {
    return { raw: "", repository: "", tag: "", digest: "" };
  }
  let withoutDigest = trimmed;
  let digest = "";
  const atIndex = trimmed.indexOf("@");
  if (atIndex >= 0) {
    digest = trimmed.slice(atIndex + 1).trim();
    withoutDigest = trimmed.slice(0, atIndex);
  }
  const lastSlash = withoutDigest.lastIndexOf("/");
  const lastColon = withoutDigest.lastIndexOf(":");
  if (lastColon > lastSlash) {
    return {
      raw: trimmed,
      repository: withoutDigest.slice(0, lastColon),
      tag: withoutDigest.slice(lastColon + 1),
      digest,
    };
  }
  return {
    raw: trimmed,
    repository: withoutDigest,
    tag: "",
    digest,
  };
}

interface ParsedTagVersion {
  nums: number[];
  pre: string;
}

function parseNumericTag(raw?: string): ParsedTagVersion | null {
  if (!raw) return null;
  const cleaned = raw.trim().replace(/^v/, "");
  if (!cleaned) return null;
  const dash = cleaned.indexOf("-");
  const core = dash >= 0 ? cleaned.slice(0, dash) : cleaned;
  const pre = dash >= 0 ? cleaned.slice(dash + 1) : "";
  if (dash >= 0 && !pre) return null;
  const parts = core.split(".");
  if (parts.length < 2 || parts.length > 4) return null;
  if (parts.some((p) => !/^\d{1,9}$/.test(p))) return null;
  return { nums: parts.map(Number), pre };
}

/** Compares dotted numeric image tags (e.g. 0.1.0 vs 0.2.0); returns null when non-comparable. */
export function compareVDesktopTags(left?: string, right?: string): number | null {
  const a = parseNumericTag(left);
  const b = parseNumericTag(right);
  if (!a || !b) return null;
  const len = Math.max(a.nums.length, b.nums.length);
  for (let i = 0; i < len; i += 1) {
    const av = a.nums[i] ?? 0;
    const bv = b.nums[i] ?? 0;
    if (av !== bv) return av < bv ? -1 : 1;
  }
  if (a.pre === b.pre) return 0;
  if (!a.pre) return 1;
  if (!b.pre) return -1;
  return a.pre < b.pre ? -1 : 1;
}

/** Reports whether repository matches the configured official repository or default GHCR path. */
export function isOfficialVDesktopRepo(repository: string, catalogRepo: string): boolean {
  const clean = repository.trim().replace(/\/+$/, "");
  return clean !== "" && (clean === catalogRepo || clean === DEFAULT_VDESKTOP_REPOSITORY);
}

/** Inspects a configured or running image reference against the platform's recommended release. */
export function inspectVDesktopImage(
  rawImage: string | undefined | null,
  catalog: ResolvedVDesktopCatalog,
): VDesktopImageAssessment {
  const effective = (rawImage || "").trim() || catalog.recommendedImage;
  const parsed = parseVDesktopImage(effective);
  const isOfficial = isOfficialVDesktopRepo(parsed.repository, catalog.repository) && !parsed.digest && Boolean(parsed.tag);
  const cmp = isOfficial ? compareVDesktopTags(parsed.tag, catalog.recommendedTag) : null;
  const updateAvailable = cmp !== null && cmp < 0;
  const isRecommended =
    effective === catalog.recommendedImage || (isOfficial && parsed.tag === catalog.recommendedTag);

  let shortLabel = effective;
  if (isOfficial) {
    shortLabel = parsed.tag;
  } else {
    const lastSeg = parsed.repository.split("/").pop() || parsed.repository;
    if (parsed.tag) shortLabel = `${lastSeg}:${parsed.tag}`;
    else if (parsed.digest) shortLabel = `${lastSeg}@${parsed.digest.slice(0, 12)}`;
  }

  return {
    image: effective,
    repository: parsed.repository,
    tag: parsed.tag,
    digest: parsed.digest,
    isOfficial,
    isRecommended,
    updateAvailable,
    shortLabel,
  };
}

/** Lists selectable official tags including the current official tag when outside the catalog. */
export function selectableOfficialTags(
  catalog: ResolvedVDesktopCatalog,
  currentImage?: string | null,
): string[] {
  const tags = [...catalog.availableTags];
  const parsed = inspectVDesktopImage(currentImage, catalog);
  if (parsed.isOfficial && parsed.tag && !tags.includes(parsed.tag)) {
    tags.push(parsed.tag);
  }
  return tags;
}

/**
 * Resolves user input in the custom image field: bare tags (e.g. "0.2.0") map onto the official
 * repository while strings containing "/", ":", or "@" are preserved as full custom image refs.
 */
export function resolveUserVDesktopImageInput(
  input: string,
  catalog: ResolvedVDesktopCatalog,
): string {
  const trimmed = input.trim();
  if (!trimmed) return "";
  if (trimmed.includes("/") || trimmed.includes(":") || trimmed.includes("@")) {
    return trimmed;
  }
  return `${catalog.repository}:${trimmed}`;
}

/** Validates basic OCI image syntax before sending it to the daemon or control plane. */
export function isValidVDesktopImageRef(raw: string): boolean {
  const trimmed = raw.trim();
  return trimmed.length > 0 && trimmed.length <= 256 && !/[\s]/.test(trimmed) && !trimmed.startsWith("-");
}
