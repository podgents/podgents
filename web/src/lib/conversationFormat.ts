/** Numeric formatting reused across sessions and runs: durations, tokens, file sizes, short identifiers. */

export function formatDuration(ms: number | undefined | null): string {
  if (ms === undefined || ms === null || !Number.isFinite(ms) || ms <= 0) return "—";
  if (ms < 1000) return `${Math.round(ms)}ms`;
  const totalSeconds = ms / 1000;
  if (totalSeconds < 60) {
    const value = totalSeconds >= 10 ? Math.round(totalSeconds) : Math.round(totalSeconds * 10) / 10;
    return `${value}s`;
  }
  const minutes = Math.floor(totalSeconds / 60);
  const seconds = Math.round(totalSeconds % 60);
  if (minutes < 60) return `${minutes}m ${String(seconds).padStart(2, "0")}s`;
  const hours = Math.floor(minutes / 60);
  return `${hours}h ${String(minutes % 60).padStart(2, "0")}m`;
}

export function formatTokens(value: number | undefined | null): string {
  if (value === undefined || value === null || !Number.isFinite(value)) return "—";
  if (value < 1000) return String(Math.round(value));
  if (value < 1_000_000) return `${(value / 1000).toFixed(1)}k`;
  return `${(value / 1_000_000).toFixed(2)}M`;
}

export function formatBytes(value: number | undefined | null): string {
  if (value === undefined || value === null || !Number.isFinite(value)) return "—";
  if (value < 1024) return `${value} B`;
  if (value < 1024 * 1024) return `${(value / 1024).toFixed(0)} KB`;
  return `${(value / 1024 / 1024).toFixed(1)} MB`;
}

/** Digest: drop the algorithm prefix and keep the first 10 chars; callers show the full value in the title. */
export function shortDigest(digest: string | undefined | null): string {
  if (!digest) return "—";
  const raw = digest.startsWith("sha256:") ? digest.slice("sha256:".length) : digest;
  return raw.length <= 10 ? raw : raw.slice(0, 10);
}
/** Usage totals: cache reads are part of input and are not counted twice. */
export function usageTotal(usage: {
  input_tokens?: number;
  output_tokens?: number;
  cache_read_tokens?: number;
  cache_creation_tokens?: number;
} | null | undefined): { input: number; cacheRead: number; cacheWrite: number; output: number; total: number } {
  const inputRaw = usage?.input_tokens ?? 0;
  const cacheRead = usage?.cache_read_tokens ?? 0;
  const cacheWrite = usage?.cache_creation_tokens ?? 0;
  const output = usage?.output_tokens ?? 0;
  // Per the contract, `input_tokens` is the normalized input total (including cache reads), so they are not added again here.
  const input = Math.max(inputRaw, cacheRead + cacheWrite);
  return { input, cacheRead, cacheWrite, output, total: input + output };
}

/** Allocate widths proportionally for the token bar; returns all zeros when the total is 0. */
export function usageShares(values: number[]): number[] {
  const total = values.reduce((sum, value) => sum + value, 0);
  if (total <= 0) return values.map(() => 0);
  return values.map((value) => (value / total) * 100);
}
