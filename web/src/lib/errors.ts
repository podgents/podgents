import type { APIError } from "@contracts/api-error";

export class ApiFailure extends Error {
  readonly code: string;
  readonly messageKey: string;
  readonly retryable: boolean;
  readonly retryableDeclared: boolean;
  readonly details: Record<string, unknown>;
  readonly requestId?: string;
  readonly traceId?: string;
  constructor(e: APIError) {
    super(e.message_key);
    this.name = "ApiFailure";
    this.code = e.code; this.messageKey = e.message_key; this.retryable = e.retryable;
    this.retryableDeclared = typeof e.retryable === "boolean"; this.details = e.details ?? {};
    this.requestId = e.request_id; this.traceId = e.trace_id;
  }
  get phase(): string | undefined { return typeof this.details.phase === "string" ? this.details.phase : undefined; }
}

export const isAgentNameConflict = (f: ApiFailure | null | undefined) => Boolean(f && f.code === "conflict" && f.details.reason === "agent_name_exists");
export const isNetworkFailure = (e: unknown): e is TypeError => e instanceof TypeError;
const isRec = (v: unknown): v is Record<string, unknown> => typeof v === "object" && v !== null;

export function parseApiFailure(body: unknown): ApiFailure | null {
  if (!isRec(body) || !isRec(body.error)) return null;
  const e = body.error;
  if (typeof e.code !== "string" || typeof e.message_key !== "string") return null;
  return new ApiFailure({
    code: e.code, message_key: e.message_key, retryable: Boolean(e.retryable),
    schema_version: typeof e.schema_version === "string" ? e.schema_version : "v1",
    details: isRec(e.details) ? e.details : undefined, message: typeof e.message === "string" ? e.message : undefined,
    request_id: typeof e.request_id === "string" ? e.request_id : undefined, trace_id: typeof e.trace_id === "string" ? e.trace_id : undefined,
  });
}
