import type { APIError } from "@contracts/api-error";

/**
 * Browser-side representation of a contract error (`contracts/schema/v1/api-error.schema.json`).
 *
 * The UI uses only three things: the stable error code (not translated), `message_key`
 * (for localized copy), and `retryable` (whether to offer a retry action). Third-party raw
 * diagnostics are shown verbatim without re-translation.
 */
export class ApiFailure extends Error {
  readonly code: string;
  readonly messageKey: string;
  readonly retryable: boolean;
  /** Whether `retryable` was explicitly provided by the server; an absent value must not be treated as "not retryable". */
  readonly retryableDeclared: boolean;
  readonly details: Record<string, unknown>;
  readonly requestId?: string;
  readonly traceId?: string;

  constructor(error: APIError) {
    super(error.message_key);
    this.name = "ApiFailure";
    this.code = error.code;
    this.messageKey = error.message_key;
    this.retryable = error.retryable;
    this.retryableDeclared = typeof error.retryable === "boolean";
    this.details = error.details ?? {};
    this.requestId = error.request_id;
    this.traceId = error.trace_id;
  }

  /** Unimplemented endpoints carry `details.phase` to distinguish "not built yet" from "unsupported environment". */
  get phase(): string | undefined {
    const phase = this.details.phase;
    return typeof phase === "string" ? phase : undefined;
  }
}

/**
 * Agent names are unique among the agents in the live list, so a save can fail on the name alone.
 * The reason lets the form point at the name field instead of showing a bare conflict.
 */
export function isAgentNameConflict(failure: ApiFailure | null | undefined): boolean {
  return Boolean(failure && failure.code === "conflict" && failure.details.reason === "agent_name_exists");
}

function isRecord(value: unknown): value is Record<string, unknown> {
  return typeof value === "object" && value !== null;
}

/** Extracts the contract error from a `{ "error": { ... } }` envelope; returns null if the shape doesn't match. */
export function parseApiFailure(body: unknown): ApiFailure | null {
  if (!isRecord(body) || !isRecord(body.error)) return null;
  const error = body.error;
  if (typeof error.code !== "string" || typeof error.message_key !== "string") return null;
  return new ApiFailure({
    code: error.code,
    message_key: error.message_key,
    retryable: Boolean(error.retryable),
    schema_version: typeof error.schema_version === "string" ? error.schema_version : "v1",
    details: isRecord(error.details) ? (error.details as Record<string, unknown>) : undefined,
    message: typeof error.message === "string" ? error.message : undefined,
    request_id: typeof error.request_id === "string" ? error.request_id : undefined,
    trace_id: typeof error.trace_id === "string" ? error.trace_id : undefined,
  });
}

/** Network failures (connection refused, aborted) are not contract errors but need the same UI presentation. */
export function isNetworkFailure(error: unknown): error is TypeError {
  return error instanceof TypeError;
}
