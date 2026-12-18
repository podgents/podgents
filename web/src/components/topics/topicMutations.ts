import { ApiFailure } from "@/lib/errors";
import { errorReasonKey } from "@/lib/messages";

type TranslateFn = (key: string, params?: Record<string, string | number>) => string;

/** Resolves an ApiFailure into a localized message, falling back to the given i18n key. */
export function localizeTopicFailure(
  error: unknown,
  t: TranslateFn,
  fallbackKey: string,
): string {
  const failure = error instanceof ApiFailure ? error : null;
  if (!failure) return t(fallbackKey);
  const reason = errorReasonKey(failure.code, failure.details?.reason);
  return t(reason ?? failure.messageKey);
}

/** Generates a short client-side idempotency token for outgoing messages. */
export function createClientMessageId(): string {
  return `${Date.now().toString(36)}-${Math.random().toString(36).slice(2, 8)}`;
}
