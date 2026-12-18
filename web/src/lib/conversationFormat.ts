export function formatDuration(ms: number | undefined | null): string {
  if (ms === undefined || ms === null || !Number.isFinite(ms) || ms <= 0) return "—";
  if (ms < 1000) return `${Math.round(ms)}ms`;
  const s = ms / 1000;
  if (s < 60) return `${s >= 10 ? Math.round(s) : Math.round(s * 10) / 10}s`;
  const m = Math.floor(s / 60);
  return m < 60 ? `${m}m ${String(Math.round(s % 60)).padStart(2, "0")}s` : `${Math.floor(m / 60)}h ${String(m % 60).padStart(2, "0")}m`;
}
export const formatTokens = (v: number | undefined | null) =>
  v === undefined || v === null || !Number.isFinite(v) ? "—" : v < 1000 ? String(Math.round(v)) : v < 1_000_000 ? `${(v / 1000).toFixed(1)}k` : `${(v / 1_000_000).toFixed(2)}M`;
export const formatBytes = (v: number | undefined | null) =>
  v === undefined || v === null || !Number.isFinite(v) ? "—" : v < 1024 ? `${v} B` : v < 1_048_576 ? `${(v / 1024).toFixed(0)} KB` : `${(v / 1_048_576).toFixed(1)} MB`;
export const shortDigest = (d: string | undefined | null) => {
  if (!d) return "—";
  const raw = d.startsWith("sha256:") ? d.slice(7) : d;
  return raw.length <= 10 ? raw : raw.slice(0, 10);
};
export function usageTotal(u: { input_tokens?: number; output_tokens?: number; cache_read_tokens?: number; cache_creation_tokens?: number } | null | undefined) {
  const cacheRead = u?.cache_read_tokens ?? 0, cacheWrite = u?.cache_creation_tokens ?? 0, output = u?.output_tokens ?? 0;
  const input = Math.max(u?.input_tokens ?? 0, cacheRead + cacheWrite);
  return { input, cacheRead, cacheWrite, output, total: input + output };
}
export function usageShares(values: number[]): number[] {
  const total = values.reduce((s, v) => s + v, 0);
  return total <= 0 ? values.map(() => 0) : values.map((v) => (v / total) * 100);
}
