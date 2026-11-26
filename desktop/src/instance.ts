import { net } from "electron";

import { isPodGentsMeta, serverMetaUrl } from "./lib/url";

export type ProbeResult = "ok" | "not_podgents" | "unreachable";

/**
 * Confirms an address serves a PodGents instance before the shell stores it.
 * Uses the instance's public meta endpoint; a login page alone cannot prove the product.
 */
export async function probeInstance(base: string): Promise<ProbeResult> {
  const controller = new AbortController();
  const timer = setTimeout(() => controller.abort(), 8000);
  try {
    const response = await net.fetch(serverMetaUrl(base), {
      headers: { Accept: "application/json" },
      signal: controller.signal,
    });
    if (!response.ok) return "unreachable";
    return isPodGentsMeta(await response.json()) ? "ok" : "not_podgents";
  } catch {
    return "unreachable";
  } finally {
    clearTimeout(timer);
  }
}
