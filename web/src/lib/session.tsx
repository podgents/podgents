import { createContext, useCallback, useContext, useEffect, useMemo, useRef, useState, type ReactNode } from "react";
import { createWorkspace as createWsReq, getSession, login as loginReq, logout as logoutReq, updateMe as updateMeReq, type ClientConfig, type LoginProvider } from "@/lib/api";
import { ApiFailure, parseApiFailure } from "@/lib/errors";
import { clearAllDrafts } from "@/lib/composerDraft";
import { clearFileCache } from "@/lib/fileCache";
import { resetSharedReads } from "@/lib/resourceCache";
import type { ProfilePatch, Session, User, UserRole, WorkspaceSummary } from "@/lib/identity";
import { readStorage, writeStorage } from "./storage";

const TOKEN_KEY = "podgents.sessionToken", WORKSPACE_KEY = "podgents.workspaceId";
type LoginInput = { email?: string; password?: string; code?: string; display_name?: string; locale?: "zh-CN" | "en"; timezone?: string };
interface SessionState { status: "booting" | "anonymous" | "authenticated" | "error"; user: User | null; workspaces: WorkspaceSummary[]; workspace: WorkspaceSummary | null; token: string | null; failure: ApiFailure | null }
interface SessionContextValue extends SessionState {
  config: ClientConfig; role: UserRole | null; roleName: string | null; permissions: string[]; can: (point: string) => boolean;
  login: (provider: LoginProvider, input: LoginInput) => Promise<void>; adoptSession: (token: string) => Promise<void>;
  signOut: () => Promise<void>; selectWorkspace: (workspaceId: string) => void; createWorkspace: (name: string) => Promise<WorkspaceSummary>;
  updateProfile: (patch: ProfilePatch) => Promise<User>; forgetWorkspace: (workspaceId: string) => void; refresh: () => Promise<void>;
}

const ANON: SessionState = { status: "anonymous", user: null, workspaces: [], workspace: null, token: null, failure: null };
const SessionContext = createContext<SessionContextValue | null>(null);
const isUnauth = (e: unknown) => e instanceof ApiFailure && (e.code === "unauthorized" || e.code === "session_expired");
export function clearStoredSession() { writeStorage(TOKEN_KEY, null); writeStorage(WORKSPACE_KEY, null); }
export const pickWorkspace = (workspaces: WorkspaceSummary[], preferredId: string | null): WorkspaceSummary | null =>
  (preferredId ? workspaces.find((w) => w.id === preferredId) : undefined) ?? workspaces[0] ?? null;

export interface SessionProviderProps { children: ReactNode; baseUrl?: string }
export function SessionProvider({ children, baseUrl = "" }: SessionProviderProps) {
  const [state, setState] = useState<SessionState>(() => ({ ...ANON, status: "booting", token: readStorage(TOKEN_KEY) }));
  const mounted = useRef(true);
  useEffect(() => { mounted.current = true; return () => { mounted.current = false; }; }, []);

  const load = useCallback(async (token: string | null) => {
    if (!token) { setState(ANON); return; }
    try {
      const session: Session = await getSession({ baseUrl, token });
      if (!mounted.current) return;
      const workspace = pickWorkspace(session.workspaces, readStorage(WORKSPACE_KEY));
      if (workspace) writeStorage(WORKSPACE_KEY, workspace.id);
      setState({ status: "authenticated", user: session.user, workspaces: session.workspaces, workspace, token, failure: null });
    } catch (error) {
      if (!mounted.current) return;
      if (isUnauth(error)) { writeStorage(TOKEN_KEY, null); setState(ANON); return; }
      const failure = error instanceof ApiFailure ? error : parseApiFailure(error) ?? new ApiFailure({ code: "unavailable", message_key: "error.unavailable", retryable: true, schema_version: "v1", details: {} });
      setState((cur) => ({ ...cur, status: "error", failure }));
    }
  }, [baseUrl]);
  useEffect(() => { void load(readStorage(TOKEN_KEY)); }, [load]);

  const adoptSession = useCallback(async (token: string) => { writeStorage(TOKEN_KEY, token); await clearFileCache(); await load(token); }, [load]);
  const login = useCallback(async (provider: LoginProvider, input: LoginInput) => { const { token } = await loginReq({ baseUrl }, { provider, ...input }); await adoptSession(token); }, [baseUrl, adoptSession]);
  const signOut = useCallback(async () => {
    const token = state.token;
    writeStorage(TOKEN_KEY, null);
    clearAllDrafts();
    setState((cur) => ({ ...cur, status: "anonymous", user: null, workspaces: [], workspace: null, token: null }));
    await clearFileCache(); resetSharedReads();
    if (token) await logoutReq({ baseUrl, token }).catch(() => undefined);
  }, [baseUrl, state.token]);
  const selectWorkspace = useCallback((id: string) => setState((cur) => {
    const ws = cur.workspaces.find((w) => w.id === id) ?? null;
    if (!ws || ws.id === cur.workspace?.id) return cur;
    writeStorage(WORKSPACE_KEY, ws.id); resetSharedReads();
    return { ...cur, workspace: ws };
  }), []);
  const createWorkspace = useCallback(async (name: string) => {
    const ws = await createWsReq({ baseUrl, token: state.token ?? undefined }, name);
    writeStorage(WORKSPACE_KEY, ws.id);
    setState((cur) => ({ ...cur, workspaces: [...cur.workspaces, ws], workspace: ws }));
    return ws;
  }, [baseUrl, state.token]);
  const updateProfile = useCallback(async (patch: ProfilePatch) => {
    const user = await updateMeReq({ baseUrl, token: state.token ?? undefined }, patch);
    setState((cur) => ({ ...cur, user }));
    return user;
  }, [baseUrl, state.token]);
  const forgetWorkspace = useCallback((id: string) => setState((cur) => {
    const workspaces = cur.workspaces.filter((w) => w.id !== id);
    const workspace = cur.workspace?.id === id ? pickWorkspace(workspaces, null) : cur.workspace;
    writeStorage(WORKSPACE_KEY, workspace?.id ?? null);
    return { ...cur, workspaces, workspace };
  }), []);
  const refresh = useCallback(async () => { await load(readStorage(TOKEN_KEY)); }, [load]);

  const value = useMemo<SessionContextValue>(() => {
    const permissions = state.workspace?.permissions ?? [];
    return {
      ...state, config: { baseUrl, token: state.token ?? undefined, workspaceId: state.workspace?.id },
      role: state.workspace?.role ?? null, roleName: state.workspace?.role_name || null, permissions, can: (p) => permissions.includes(p),
      login, adoptSession, signOut, selectWorkspace, createWorkspace, updateProfile, forgetWorkspace, refresh,
    };
  }, [state, baseUrl, login, adoptSession, signOut, selectWorkspace, createWorkspace, updateProfile, forgetWorkspace, refresh]);
  return <SessionContext.Provider value={value}>{children}</SessionContext.Provider>;
}

export const useOptionalSession = () => useContext(SessionContext);
export function useSession(): SessionContextValue {
  const value = useContext(SessionContext);
  if (!value) throw new Error("useSession must be used inside <SessionProvider>");
  return value;
}
