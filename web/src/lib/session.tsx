import {
  createContext,
  useCallback,
  useContext,
  useEffect,
  useMemo,
  useRef,
  useState,
  type ReactNode,
} from "react";

import {
  createWorkspace as createWorkspaceRequest,
  getSession,
  login as loginRequest,
  logout as logoutRequest,
  updateMe as updateMeRequest,
  type ClientConfig,
  type LoginProvider,
} from "@/lib/api";
import { ApiFailure, parseApiFailure } from "@/lib/errors";
import { clearFileCache } from "@/lib/fileCache";
import { resetSharedReads } from "@/lib/resourceCache";
import {
  type ProfilePatch,
  type Session,
  type User,
  type UserRole,
  type WorkspaceSummary,
} from "@/lib/identity";

/**
 * Session and current workspace.
 *
 * - The token comes from `POST /auth/login` and lives in localStorage, so a reload, a reopened tab or an
 *   installed web app keeps the session until sign-out or server-side expiry; it never goes into logs or the URL.
 * - The current workspace lives in localStorage and survives a refresh; an expired token keeps the choice.
 * - Switching workspace immediately replaces `workspace_id` on every later request.
 * - The server stays the only authority: `can()` only decides whether to show an entry point.
 */

const TOKEN_KEY = "podgents.sessionToken";
const WORKSPACE_KEY = "podgents.workspaceId";

type SessionStatus = "booting" | "anonymous" | "authenticated" | "error";

interface SessionState {
  status: SessionStatus;
  user: User | null;
  workspaces: WorkspaceSummary[];
  workspace: WorkspaceSummary | null;
  token: string | null;
  /** Kept when session restore fails for reasons other than 401 so the UI can retry. */
  failure: ApiFailure | null;
}

interface SessionContextValue extends SessionState {
  config: ClientConfig;
  role: UserRole | null;
  roleName: string | null;
  permissions: string[];
  /** Checks a permission point; the server remains the only authority. */
  can: (point: string) => boolean;
  login: (
    provider: LoginProvider,
    input: { email?: string; password?: string; code?: string; display_name?: string; locale?: "zh-CN" | "en"; timezone?: string },
  ) => Promise<void>;
  adoptSession: (token: string) => Promise<void>;
  signOut: () => Promise<void>;
  selectWorkspace: (workspaceId: string) => void;
  createWorkspace: (name: string) => Promise<WorkspaceSummary>;
  updateProfile: (patch: ProfilePatch) => Promise<User>;
  forgetWorkspace: (workspaceId: string) => void;
  refresh: () => Promise<void>;
}

const SessionContext = createContext<SessionContextValue | null>(null);

function readToken(): string | null {
  try {
    return window.localStorage.getItem(TOKEN_KEY);
  } catch {
    return null;
  }
}

function writeToken(token: string | null) {
  try {
    if (token) window.localStorage.setItem(TOKEN_KEY, token);
    else window.localStorage.removeItem(TOKEN_KEY);
  } catch {
    /* Private mode: the token stays in memory */
  }
}

function readWorkspaceId(): string | null {
  try {
    return window.localStorage.getItem(WORKSPACE_KEY);
  } catch {
    return null;
  }
}

function writeWorkspaceId(id: string | null) {
  try {
    if (id) window.localStorage.setItem(WORKSPACE_KEY, id);
    else window.localStorage.removeItem(WORKSPACE_KEY);
  } catch {
    /* ignore */
  }
}

/** Switching control plane clears the session and workspace choice of the old instance. */
export function clearStoredSession() {
  writeToken(null);
  writeWorkspaceId(null);
}

function isUnauthorized(error: unknown): boolean {
  return error instanceof ApiFailure && (error.code === "unauthorized" || error.code === "session_expired");
}

/** Picks the current workspace: the last used one, else the first; none when the list is empty. */
export function pickWorkspace(
  workspaces: WorkspaceSummary[],
  preferredId: string | null,
): WorkspaceSummary | null {
  if (workspaces.length === 0) return null;
  const preferred = preferredId ? workspaces.find((item) => item.id === preferredId) : undefined;
  return preferred ?? workspaces[0] ?? null;
}

export interface SessionProviderProps {
  children: ReactNode;
  /** Control-plane base URL; empty means same origin. */
  baseUrl?: string;
}

export function SessionProvider({ children, baseUrl = "" }: SessionProviderProps) {
  const [state, setState] = useState<SessionState>({
    status: "booting",
    user: null,
    workspaces: [],
    workspace: null,
    token: readToken(),
    failure: null,
  });
  const mounted = useRef(true);

  useEffect(() => {
    mounted.current = true;
    return () => {
      mounted.current = false;
    };
  }, []);

  const load = useCallback(
    async (token: string | null) => {
      if (!token) {
        setState((current) => ({
          ...current,
          status: "anonymous",
          user: null,
          workspaces: [],
          workspace: null,
          token: null,
          failure: null,
        }));
        return;
      }

      const config: ClientConfig = { baseUrl, token };
      try {
        const session: Session = await getSession(config);
        if (!mounted.current) return;
        const workspace = pickWorkspace(session.workspaces, readWorkspaceId());
        if (workspace) writeWorkspaceId(workspace.id);
        setState({
          status: "authenticated",
          user: session.user,
          workspaces: session.workspaces,
          workspace,
          token,
          failure: null,
        });
      } catch (error) {
        if (!mounted.current) return;
        if (isUnauthorized(error)) {
          writeToken(null);
          setState({
            status: "anonymous",
            user: null,
            workspaces: [],
            workspace: null,
            token: null,
            failure: null,
          });
          return;
        }
        setState((current) => ({
          ...current,
          status: "error",
          failure: error instanceof ApiFailure ? error : toSessionFailure(error),
        }));
      }
    },
    [baseUrl],
  );

  useEffect(() => {
    void load(readToken());
  }, [load]);

  const login = useCallback(
    async (
      provider: LoginProvider,
      input: { email?: string; password?: string; code?: string; display_name?: string; locale?: "zh-CN" | "en"; timezone?: string },
    ) => {
      const result = await loginRequest({ baseUrl }, { provider, ...input });
      writeToken(result.token);
      // A different account must not see files cached by the previous one.
      await clearFileCache();
      await load(result.token);
    },
    [baseUrl, load],
  );

  /** Sign-up and OAuth callbacks already hold a token: store it, then restore through the same path. */
  const adoptSession = useCallback(
    async (token: string) => {
      writeToken(token);
      await clearFileCache();
      await load(token);
    },
    [load],
  );

  const signOut = useCallback(async () => {
    const token = state.token;
    writeToken(null);
    setState((current) => ({ ...current, status: "anonymous", user: null, workspaces: [], workspace: null, token: null }));
    await clearFileCache();
    resetSharedReads();
    if (token) {
      try {
        await logoutRequest({ baseUrl, token });
      } catch {
        /* Locally signed out; a failed server revocation does not affect local cleanup */
      }
    }
  }, [baseUrl, state.token]);

  const selectWorkspace = useCallback((workspaceId: string) => {
    setState((current) => {
      const workspace = current.workspaces.find((item) => item.id === workspaceId) ?? null;
      if (!workspace || workspace.id === current.workspace?.id) return current;
      writeWorkspaceId(workspace.id);
      // Reads scoped to the previous workspace must not survive the switch.
      resetSharedReads();
      return { ...current, workspace };
    });
  }, []);

  const createWorkspace = useCallback(
    async (name: string) => {
      const workspace = await createWorkspaceRequest({ baseUrl, token: state.token ?? undefined }, name);
      writeWorkspaceId(workspace.id);
      setState((current) => ({
        ...current,
        workspaces: [...current.workspaces, workspace],
        workspace,
      }));
      return workspace;
    },
    [baseUrl, state.token],
  );

  /** Updates only your own preferences; the local session follows once the server saves. */
  const updateProfile = useCallback(
    async (patch: ProfilePatch) => {
      const user = await updateMeRequest({ baseUrl, token: state.token ?? undefined }, patch);
      setState((current) => ({ ...current, user }));
      return user;
    },
    [baseUrl, state.token],
  );

  /** A deleted workspace or removed member leaves the list immediately. */
  const forgetWorkspace = useCallback((workspaceId: string) => {
    setState((current) => {
      const workspaces = current.workspaces.filter((item) => item.id !== workspaceId);
      const workspace = current.workspace?.id === workspaceId ? pickWorkspace(workspaces, null) : current.workspace;
      if (workspace) writeWorkspaceId(workspace.id);
      else writeWorkspaceId(null);
      return { ...current, workspaces, workspace };
    });
  }, []);

  const refresh = useCallback(async () => {
    await load(readToken());
  }, [load]);

  const value = useMemo<SessionContextValue>(() => {
    const role = state.workspace?.role ?? null;
    const roleName = state.workspace?.role_name || null;
    const permissions = state.workspace?.permissions ?? [];
    return {
      ...state,
      config: {
        baseUrl,
        token: state.token ?? undefined,
        workspaceId: state.workspace?.id,
      },
      role,
      roleName,
      permissions,
      can: (point: string) => permissions.includes(point),
      login,
      adoptSession,
      signOut,
      selectWorkspace,
      createWorkspace,
      updateProfile,
      forgetWorkspace,
      refresh,
    };
  }, [state, baseUrl, login, adoptSession, signOut, selectWorkspace, createWorkspace, updateProfile, forgetWorkspace, refresh]);

  return <SessionContext.Provider value={value}>{children}</SessionContext.Provider>;
}

function toSessionFailure(error: unknown): ApiFailure {
  const parsed = parseApiFailure(error);
  if (parsed) return parsed;
  return new ApiFailure({
    code: "unavailable",
    message_key: "error.unavailable",
    retryable: true,
    schema_version: "v1",
    details: {},
  });
}

/** Allows optional reads on pages without a session (dev baseline page). */
export function useOptionalSession(): SessionContextValue | null {
  return useContext(SessionContext);
}

export function useSession(): SessionContextValue {
  const value = useContext(SessionContext);
  if (!value) throw new Error("useSession must be used inside <SessionProvider>");
  return value;
}
