import type {
  InvitationPreview,
  LoginProviders,
  LoginRequest,
  LoginResult,
  Member,
  ProfilePatch,
  Session,
  User,
} from "../identity";
import { deleteJson, getJson, patchJson, postJson, request, withQuery, type ClientConfig } from "./client";

/** Authentication, invitation acceptance, session lifecycle, and user profile endpoints. */

export function listLoginProviders(config: ClientConfig, signal?: AbortSignal) {
  return request<LoginProviders>(config, "/api/v1/auth/login/providers", { anonymous: true, signal });
}

export function login(config: ClientConfig, body: LoginRequest, signal?: AbortSignal) {
  return postJson<LoginResult>(config, "/api/v1/auth/login", body, { anonymous: true, signal });
}

export function requestEmailCode(config: ClientConfig, email: string, signal?: AbortSignal) {
  return postJson<{ accepted: boolean; expires_in_seconds?: number; resend_after_seconds?: number }>(
    config,
    "/api/v1/auth/email/code",
    { email },
    { anonymous: true, signal },
  );
}

export function register(
  config: ClientConfig,
  body: { email: string; password: string; display_name: string; locale?: string; timezone?: string },
  signal?: AbortSignal,
) {
  return postJson<LoginResult>(config, "/api/v1/auth/register", body, { anonymous: true, signal });
}

export function requestPasswordReset(config: ClientConfig, email: string, signal?: AbortSignal) {
  return postJson<{ accepted: boolean }>(config, "/api/v1/auth/password/forgot", { email }, { anonymous: true, signal });
}

export function resetPassword(config: ClientConfig, token: string, password: string) {
  return postJson<void>(config, "/api/v1/auth/password/reset", { token, password }, { anonymous: true });
}

export function previewInvitation(config: ClientConfig, token: string, signal?: AbortSignal) {
  return request<InvitationPreview>(config, withQuery("/api/v1/auth/invitations/preview", { token }), {
    anonymous: true,
    signal,
  });
}

export function acceptInvitation(config: ClientConfig, token: string, signal?: AbortSignal) {
  return postJson<Member>(config, "/api/v1/auth/invitations/accept", { token }, { signal });
}

export function getSession(config: ClientConfig, signal?: AbortSignal) {
  return getJson<Session>(config, "/api/v1/auth/session", signal);
}

export function logout(config: ClientConfig) {
  return deleteJson<void>(config, "/api/v1/auth/session");
}

/** Updates current user preferences (language and timezone persist across workspace switches). */
export function updateMe(config: ClientConfig, patch: ProfilePatch, signal?: AbortSignal) {
  return patchJson<User>(config, "/api/v1/me", patch, { signal });
}
