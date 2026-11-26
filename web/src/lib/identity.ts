/**
 * Identity and workspace contract: `User`, `Session` and related schemas in `contracts/api/v1/openapi.yaml`.
 * `Workspace` / `Member` / `Invitation` / `Connection` / `FieldDefinition`）。
 *
 * Those schemas have no generated TypeScript yet, so fields are declared here and
 * `contract.test.ts` checks the required set against OpenAPI; once generated types exist,
 * import them directly so there are never two definitions.
 */

export type UserRole = "superadmin" | "admin" | "member";

export interface User {
  id: string;
  email: string;
  display_name: string;
  locale: "zh-CN" | "en";
  /** IANA time zone; storage and requests use UTC. */
  timezone: string;
  /** Account avatar value (`server/internal/avatar`); empty string means unset. */
  avatar?: string;
  avatar_color?: string;
}

export interface WorkspaceSummary {
  id: string;
  name: string;
  role: UserRole;
  role_id?: string;
  role_name?: string;
  /** Effective permission points of the assigned role. */
  permissions?: string[];
  member_count?: number;
}

export interface Workspace extends WorkspaceSummary {
  version: number;
  settings?: Record<string, unknown>;
  deletion_state?: "active" | "pending" | "deleting" | "deleted" | "failed";
  created_at?: string;
}

export interface Session {
  user: User;
  workspaces: WorkspaceSummary[];
}

export interface Member {
  user_id: string;
  role: UserRole;
  role_id?: string;
  role_name?: string;
  app_ids: string[];
  display_name?: string;
  email?: string;
  locale?: "zh-CN" | "en";
  avatar?: string;
  avatar_color?: string;
  version?: number;
  joined_at?: string;
}

export type InvitationState = "pending" | "accepted" | "expired" | "revoked";

export interface Invitation {
  id: string;
  /** Absent for a share link that any signed-in visitor can accept. */
  email?: string;
  role: UserRole;
  role_id?: string;
  role_name?: string;
  state: InvitationState;
  invited_by?: string;
  created_at?: string;
  expires_at: string;
}

export interface InvitationPreview {
  workspace_id: string;
  workspace_name: string;
  role: UserRole;
  role_id?: string;
  role_name?: string;
  invited_by_name?: string;
  kind: "email" | "link";
  expires_at: string;
}

/** The invitation token and accept path appear only in this one response. */
export interface InvitationCreated extends Invitation {
  token: string;
  accept_path?: string;
}

export interface DeletionBlocker {
  reason: "in_flight_operations" | "external_resources" | "module_unavailable";
  resource?: string;
  count: number;
  detail?: string;
}

export interface DeletionImpact {
  workspace_id: string;
  name: string;
  members: number;
  invitations?: number;
  files?: number;
  connections?: number;
  applications?: number;
  external_resources: { kind: "machine" | "cluster" | "connection"; id: string; name: string; action: "detach" | "retain" }[];
  blockers: DeletionBlocker[];
}

export type WorkspaceDeletionState = "pending" | "running" | "succeeded" | "blocked" | "failed";

export interface WorkspaceDeletion {
  id: string;
  workspace_id: string;
  state: WorkspaceDeletionState;
  requested_by?: string;
  requested_at?: string;
  finished_at?: string;
  impact?: DeletionImpact;
  blockers?: DeletionBlocker[];
  results?: { resource: string; state: "detached" | "retained" | "failed" | "skipped"; detail?: string; affected?: number }[];
}

export type ConnectionKind = "git" | "registry" | "mcp" | "smtp";
export type SecretOperation = "keep" | "set" | "clear";

export interface Connection {
  id: string;
  kind: ConnectionKind;
  name: string;
  endpoint?: string;
  config?: Record<string, unknown>;
  secret_configured: boolean;
  secret_version?: number;
  version: number;
  created_at?: string;
  updated_at?: string;
}

export type FieldResourceKind = "topic" | "subtopic" | "app" | "machine" | "project";
export type FieldType = "text" | "number" | "date" | "select";

export interface FieldDefinition {
  id: string;
  resource_kind: FieldResourceKind;
  key: string;
  label: string;
  field_type: FieldType;
  options?: string[];
  required?: boolean;
  version: number;
  created_at?: string;
  updated_at?: string;
}

export type LoginProvider = "password" | "email" | "github" | "gitlab" | "google";

/** Minimum public information for an OAuth start; the client secret is never sent. */
export interface OAuthProviderInfo {
  provider: Exclude<LoginProvider, "password" | "email">;
  authorize_url: string;
  client_id: string;
  scopes: string[];
  redirect_path: string;
}

export interface LoginProviders {
  providers: LoginProvider[];
  forgot_password?: boolean;
  registration?: boolean;
  invitation_acceptance?: boolean;
  oauth?: OAuthProviderInfo[];
}

export interface LoginRequest {
  provider: LoginProvider;
  email?: string;
  password?: string;
  /** One-time email code, or the OAuth authorization code. */
  code?: string;
  /** Used only when an email code creates a new account; existing accounts keep their name. */
  display_name?: string;
  locale?: "zh-CN" | "en";
  timezone?: string;
}

export interface LoginResult {
  token: string;
  expires_at: string;
  user: User;
}

export interface ProfilePatch {
  display_name?: string;
  locale?: "zh-CN" | "en";
  timezone?: string;
  /** Account avatar value; empty string clears it back to the initial-letter fallback. */
  avatar?: string;
}

/** Role capabilities matching the server permission contract; UI availability only, not a substitute for server checks. */
/** A built-in preset or a custom permission set. */
export interface WorkspaceRole {
  id: string;
  name: string;
  description: string;
  builtin: boolean;
  tier: UserRole;
  permission_points: string[];
  member_count: number;
  version: number;
  created_at?: string;
  updated_at?: string;
}
