import { createContext, useCallback, useContext, useEffect, useMemo, useRef, useState, type ReactNode } from "react";
import { useToast } from "@/components/ui/toast";
import { toApiFailure } from "@/hooks/useAsyncResource";
import { useOnVisible } from "@/hooks/usePolling";
import type { ClientConfig } from "@/lib/api";
import type { ApiFailure } from "@/lib/errors";
import { listNotifications, markNotificationsForLink, markNotificationsRead, streamNotifications, type NotificationFrame, type NotificationItem } from "@/lib/notifications";
import { navigate } from "@/lib/router";
import { onSystemNotificationActivated, showSystemNotification } from "@/lib/systemNotifications";

export type NotificationFilter = "all" | "unread";
interface NotificationsValue {
  items: NotificationItem[]; unread: number; loading: boolean; failure: ApiFailure | null; hasMore: boolean; open: boolean; filter: NotificationFilter;
  setFilter: (f: NotificationFilter) => void; openCenter: () => void; closeCenter: () => void; refresh: () => Promise<void>; loadMore: () => Promise<void>;
  markRead: (id: string) => Promise<void>; markAllRead: () => Promise<void>; markLinkRead: (link: string, types?: readonly string[]) => Promise<void>;
}
const Ctx = createContext<NotificationsValue | null>(null);
const INIT = { items: [] as NotificationItem[], unread: 0, loading: false, failure: null as ApiFailure | null, hasMore: false, open: false, ready: false, loadingMore: false };
const waitAbort = (ms: number, s: AbortSignal) => new Promise<void>((r) => { if (s.aborted) { r(); return; } const t = window.setTimeout(r, ms); s.addEventListener("abort", () => { window.clearTimeout(t); r(); }, { once: true }); });

export function NotificationProvider({ config, scope, enabled = true, children }: { config: ClientConfig; scope: string; enabled?: boolean; children: ReactNode }) {
  const { toast } = useToast();
  const [st, setSt] = useState(INIT);
  const [filter, setFilter] = useState<NotificationFilter>("all");
  const rt = useRef({ filter, items: st.items, cursor: 0, after: 0, seen: new Set<string>(), refresh: async () => undefined as void });
  rt.current.filter = filter; rt.current.items = st.items;

  const loadPage = useCallback(async (f: NotificationFilter, o?: { silent?: boolean; signal?: AbortSignal }) => {
    if (!config.workspaceId || !config.token) return;
    if (!o?.silent) setSt((p) => ({ ...p, loading: true, failure: null }));
    try {
      const page = await listNotifications(config, { unread: f === "unread", limit: 30 }, o?.signal);
      rt.current.cursor = page.cursor; rt.current.seen = new Set(page.items.map((x) => x.id));
      rt.current.after = Math.max(rt.current.after, page.items.reduce((m, x) => Math.max(m, x.sequence), 0));
      setSt((p) => ({ ...p, items: page.items, unread: page.unread, hasMore: page.has_more, failure: null, ready: true, loading: false }));
    } catch (err) { if (!o?.signal?.aborted) setSt((p) => ({ ...p, failure: toApiFailure(err, true), loading: false })); }
  }, [config.baseUrl, config.workspaceId, config.token]);

  const refresh = useCallback(() => loadPage(rt.current.filter, { silent: true }), [loadPage]);
  rt.current.refresh = refresh;

  const markLocal = useCallback((match: (x: NotificationItem) => boolean, delta: number | null, keepInUnread = false) => {
    const now = new Date().toISOString();
    setSt((p) => ({ ...p, items: rt.current.filter === "unread" && !keepInUnread ? p.items.filter((x) => !match(x)) : p.items.map((x) => (match(x) ? { ...x, read_at: x.read_at ?? now } : x)), unread: delta === null ? p.unread : Math.max(0, p.unread - delta) }));
  }, []);

  const openSystem = useCallback((p: { id: string; link: string; workspaceId: string }) => {
    if (p.workspaceId && p.workspaceId !== config.workspaceId) return;
    if (p.link) navigate(p.link);
    const target = rt.current.items.find((x) => x.id === p.id);
    if (target?.read_at) return;
    if (target) markLocal((x) => x.id === p.id, 1, true);
    void markNotificationsRead(config, [p.id]).then((r) => setSt((c) => ({ ...c, unread: r.unread }))).catch(() => undefined);
  }, [config.baseUrl, config.workspaceId, config.token, markLocal]);

  useEffect(() => (enabled ? onSystemNotificationActivated(openSystem) : undefined), [enabled, openSystem]);
  useEffect(() => { setSt(INIT); rt.current.after = 0; rt.current.cursor = 0; rt.current.seen = new Set(); }, [scope]);
  useEffect(() => { const ctrl = new AbortController(); void loadPage(filter, { signal: ctrl.signal }); return () => ctrl.abort(); }, [filter, loadPage, scope]);
  useOnVisible(() => void rt.current.refresh(), enabled);

  useEffect(() => {
    if (!enabled || !st.ready || !config.workspaceId || !config.token) return;
    const ctrl = new AbortController(); let stopped = false;
    const onFrame = (frame: NotificationFrame) => {
      if (frame.kind === "notification") {
        const it = frame.item; rt.current.after = Math.max(rt.current.after, it.sequence);
        if (rt.current.seen.has(it.id) || (rt.current.filter === "unread" && it.read_at)) return;
        rt.current.seen.add(it.id); setSt((p) => ({ ...p, items: [it, ...p.items], unread: it.read_at ? p.unread : p.unread + 1 }));
        if (!it.read_at) { const pl = { id: it.id, title: it.title, body: it.body, link: it.link, workspaceId: config.workspaceId ?? "" }; showSystemNotification(scope, pl, () => openSystem(pl)); }
      } else if (frame.kind === "read") { const ids = new Set(frame.read.ids ?? []); markLocal((x) => Boolean(frame.read.all || ids.has(x.id)), null); setSt((p) => ({ ...p, unread: frame.read.unread })); }
      else if (frame.kind === "reset") void rt.current.refresh();
    };
    void (async () => { while (!stopped) { try { await streamNotifications(config, { after: rt.current.after, signal: ctrl.signal, onFrame }); } catch { /* Retry */ } if (!stopped) await waitAbort(2500, ctrl.signal); } })();
    return () => { stopped = true; ctrl.abort(); };
  }, [enabled, st.ready, config.baseUrl, config.workspaceId, config.token, scope, openSystem, markLocal]);

  const loadMore = useCallback(async () => {
    if (st.loadingMore || !st.hasMore || rt.current.cursor <= 0 || !config.workspaceId || !config.token) return;
    setSt((p) => ({ ...p, loadingMore: true }));
    try {
      const page = await listNotifications(config, { unread: rt.current.filter === "unread", before: rt.current.cursor, limit: 30 });
      rt.current.cursor = page.cursor;
      setSt((p) => { const known = new Set(p.items.map((x) => x.id)); return { ...p, items: [...p.items, ...page.items.filter((x) => !known.has(x.id))], hasMore: page.has_more, unread: page.unread, loadingMore: false }; });
    } catch (err) { toast({ message: toApiFailure(err, true).messageKey, tone: "error" }); setSt((p) => ({ ...p, loadingMore: false })); }
  }, [config.baseUrl, config.workspaceId, config.token, st.hasMore, st.loadingMore, toast]);

  const markRead = useCallback(async (id: string) => {
    const t = rt.current.items.find((x) => x.id === id); if (!t || t.read_at) return;
    markLocal((x) => x.id === id, 1);
    try { const r = await markNotificationsRead(config, [id]); setSt((p) => ({ ...p, unread: r.unread })); }
    catch (err) { toast({ message: toApiFailure(err, true).messageKey, tone: "error" }); void refresh(); }
  }, [config.baseUrl, config.workspaceId, config.token, markLocal, refresh, toast]);

  const markLinkRead = useCallback(async (link: string, types: readonly string[] = []) => {
    const set = types.length ? new Set(types) : null, hit = rt.current.items.filter((x) => x.link === link && (!set || set.has(x.type)) && !x.read_at);
    if (hit.length) { const ids = new Set(hit.map((x) => x.id)); markLocal((x) => ids.has(x.id), hit.length); }
    try { const r = await markNotificationsForLink(config, link, types); setSt((p) => ({ ...p, unread: r.unread })); } catch { /* Non-blocking */ }
  }, [config.baseUrl, config.workspaceId, config.token, markLocal]);

  const markAllRead = useCallback(async () => {
    if (!st.unread) return;
    markLocal(() => true, st.unread);
    try { const r = await markNotificationsRead(config, []); setSt((p) => ({ ...p, unread: r.unread })); }
    catch (err) { toast({ message: toApiFailure(err, true).messageKey, tone: "error" }); void refresh(); }
  }, [config.baseUrl, config.workspaceId, config.token, markLocal, refresh, toast, st.unread]);

  const openCenter = useCallback(() => { setSt((p) => ({ ...p, open: true })); void refresh(); }, [refresh]);
  const closeCenter = useCallback(() => setSt((p) => ({ ...p, open: false })), []);
  const value = useMemo<NotificationsValue>(() => ({ items: st.items, unread: st.unread, loading: st.loading, failure: st.failure, hasMore: st.hasMore, open: st.open, filter, setFilter, openCenter, closeCenter, refresh, loadMore, markRead, markAllRead, markLinkRead }), [st, filter, openCenter, closeCenter, refresh, loadMore, markRead, markAllRead, markLinkRead]);
  return <Ctx.Provider value={value}>{children}</Ctx.Provider>;
}

export function useNotifications(): NotificationsValue { const v = useContext(Ctx); if (!v) throw new Error("useNotifications must be used inside NotificationProvider"); return v; }
export const useOptionalNotifications = (): NotificationsValue | null => useContext(Ctx);
