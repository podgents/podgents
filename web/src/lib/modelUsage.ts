import type { ModelQuotaMode, ModelQuotaOverride } from "@/lib/catalog";

export const memberLimit = (mode: ModelQuotaMode, policyLimit: number, overrides: readonly ModelQuotaOverride[], userId: string): number =>
  mode === "shared" ? 0 : (overrides.find((o) => o.user_id === userId)?.token_limit ?? policyLimit);

export const limitReached = (used: number, limit: number): boolean => limit > 0 && used >= limit;
export const limitShare = (used: number, limit: number): number => (limit <= 0 ? 0 : Math.min(1, Math.max(0, used / limit)));
export const tokenDigits = (value: string): string => value.replace(/[^0-9]/g, "");
