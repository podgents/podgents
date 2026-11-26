import type { ModelQuotaMode, ModelQuotaOverride } from "@/lib/catalog";

/**
 * Pure limit rules shared by the usage pane and its tests.
 *
 * A limit of 0 means unlimited. In shared mode there is no per-member cap: the workspace pool is
 * the only limit, so member rows show their share instead.
 */

/** Effective per-member cap: an override replaces the policy limit, it is never added to it. */
export function memberLimit(
  mode: ModelQuotaMode,
  policyLimit: number,
  overrides: readonly ModelQuotaOverride[],
  userId: string,
): number {
  if (mode === "shared") return 0;
  return overrides.find((item) => item.user_id === userId)?.token_limit ?? policyLimit;
}

/** Whether a cap is reached; an unlimited cap (0) is never reached. */
export function limitReached(used: number, limit: number): boolean {
  return limit > 0 && used >= limit;
}

/** Share of the cap already used, capped at 1; 0 when there is no cap. */
export function limitShare(used: number, limit: number): number {
  if (limit <= 0) return 0;
  return Math.min(1, Math.max(0, used / limit));
}

/** Token inputs are counts: keep digits only so a pasted value stays valid. */
export function tokenDigits(value: string): string {
  return value.replace(/[^0-9]/g, "");
}
