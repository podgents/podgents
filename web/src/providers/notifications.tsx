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

import { useToast } from "@/components/ui/toast";
import type { ClientConfig } from "@/lib/api";
import { ApiFailure, isNetworkFailure } from "@/lib/errors";
import { navigate } from "@/lib/router";
import {
  onSystemNotificationActivated,
  showSystemNotification,
} from "@/lib/systemNotifications";
import {
  listNotifications,
  markNotificationsForLink,
  markNotificationsRead,
  streamNotifications,
  type NotificationFrame,
  type NotificationItem,
} from "@/lib/notifications";

export type NotificationFilter = "all" | "unread";

interface NotificationsValue {
  items: NotificationItem[];
  unread: number;
  loading: boolean;
  failure: ApiFailure | null;
  hasMore: boolean;
  open: boolean;
  filter: NotificationFilter;
  setFilter: (filter: NotificationFilter) => void;
  openCenter: () => void;
  closeCenter: () => void;
  refresh: () => Promise<void>;
  loadMore: () => Promise<void>;
  markRead: (id: string) => Promise<void>;
  markAllRead: () => Promise<void>;
  /** Marks notifications pointing at one page read, optionally limited to some types. */
  markLinkRead: (link: string, types?: readonly string[]) => Promise<void>;
}

const NotificationsContext = createContext<NotificationsValue | null>(null);
const PAGE_SIZE = 30;
const RECONNECT_MS = 2500;

function asFailure(error: unknown): ApiFailure {
  if (error instanceof ApiFailure) return error;
  if (isNetworkFailure(error)) {
    return new ApiFailure({
      code: "unavailable",
      message_key: "error.unavailable",
      retryable: true,
      schema_version: "v1",
      details: {},
    });
  }
  return new ApiFailure({
    code: "internal_error",
    message_key: "error.internal_error",
    retryable: true,
    schema_version: "v1",
    details: {},
  });
}

function wait(ms: number, signal: AbortSignal): Promise<void> {
  return new Promise((resolve) => {
    if (signal.aborted) {
      resolve();
      return;
    }
    const timer = window.setTimeout(resolve, ms);
    signal.addEventListener(
      "abort",
      () => {
        window.clearTimeout(timer);
        resolve();
      },
      { once: true },
    );
  });
}

/**
 * Owns the notification list, unread badge and live stream for the signed-in user.
 *
 * The list is fetched per workspace and read filter; the stream only carries new items and read
 * changes, so a reconnect can resume from the last sequence without replaying the whole page.
 */
export function NotificationProvider({
  config,
  scope,
  enabled = true,
  children,
}: {
  config: ClientConfig;
  /** Reset boundary (workspace + user); changing it clears the drawer and read state. */
  scope: string;
  enabled?: boolean;
  children: ReactNode;
}) {
  const { toast } = useToast();
  const [items, setItems] = useState<NotificationItem[]>([]);
  const [unread, setUnread] = useState(0);
  const [loading, setLoading] = useState(false);
  const [failure, setFailure] = useState<ApiFailure | null>(null);
  const [hasMore, setHasMore] = useState(false);
  const [open, setOpen] = useState(false);
  const [filter, setFilter] = useState<NotificationFilter>("all");
  const [ready, setReady] = useState(false);
  const [loadingMore, setLoadingMore] = useState(false);

  const filterRef = useRef(filter);
  filterRef.current = filter;
  const itemsRef = useRef<NotificationItem[]>([]);
  itemsRef.current = items;
  const cursorRef = useRef(0);
  const afterRef = useRef(0);
  const seenRef = useRef<Set<string>>(new Set());
  const refreshRef = useRef<() => Promise<void>>(async () => undefined);

  const fetchPage = useCallback(
    async (nextFilter: NotificationFilter, signal?: AbortSignal) => {
      if (!config.workspaceId || !config.token) return;
      setLoading(true);
      setFailure(null);
      try {
        const page = await listNotifications(config, {
          unread: nextFilter === "unread",
          limit: PAGE_SIZE,
        }, signal);
        setItems(page.items);
        setUnread(page.unread);
        setHasMore(page.has_more);
        cursorRef.current = page.cursor;
        seenRef.current = new Set(page.items.map((item) => item.id));
        afterRef.current = Math.max(
          afterRef.current,
          page.items.reduce((max, item) => Math.max(max, item.sequence), 0),
        );
        setReady(true);
      } catch (error) {
        if (!signal?.aborted) setFailure(asFailure(error));
      } finally {
        if (!signal?.aborted) setLoading(false);
      }
    },
    [config.baseUrl, config.workspaceId, config.token],
  );

  const refresh = useCallback(async () => {
    if (!config.workspaceId || !config.token) return;
    try {
      const page = await listNotifications(config, {
        unread: filterRef.current === "unread",
        limit: PAGE_SIZE,
      });
      setItems(page.items);
      setUnread(page.unread);
      setHasMore(page.has_more);
      cursorRef.current = page.cursor;
      seenRef.current = new Set(page.items.map((item) => item.id));
      afterRef.current = Math.max(
        afterRef.current,
        page.items.reduce((max, item) => Math.max(max, item.sequence), 0),
      );
      setFailure(null);
      setReady(true);
    } catch (error) {
      setFailure(asFailure(error));
    }
  }, [config.baseUrl, config.workspaceId, config.token]);
  refreshRef.current = refresh;

  // A system banner click focuses the window and opens the same target as the drawer row; the item
  // is marked read here because the drawer never mounted for this path.
  const openSystemNotification = useCallback(
    (payload: { id: string; link: string; workspaceId: string }) => {
      if (payload.workspaceId && payload.workspaceId !== config.workspaceId) return;
      if (payload.link) navigate(payload.link);
      const target = itemsRef.current.find((item) => item.id === payload.id);
      if (target?.read_at) return;
      if (target) {
        setItems((current) =>
          current.map((item) =>
            item.id === payload.id ? { ...item, read_at: item.read_at ?? new Date().toISOString() } : item,
          ),
        );
        setUnread((current) => Math.max(0, current - 1));
      }
      void markNotificationsRead(config, [payload.id])
        .then((result) => setUnread(result.unread))
        .catch(() => undefined);
    },
    [config.baseUrl, config.workspaceId, config.token],
  );

  // The desktop main process owns the banner click; the browser handles it on the Notification object.
  useEffect(() => {
    if (!enabled) return;
    return onSystemNotificationActivated(openSystemNotification);
  }, [enabled, openSystemNotification]);

  // A new workspace or account starts from a clean slate; the filter belongs to that workspace.
  useEffect(() => {
    setItems([]);
    setUnread(0);
    setHasMore(false);
    setFailure(null);
    setOpen(false);
    setReady(false);
    afterRef.current = 0;
    cursorRef.current = 0;
    seenRef.current = new Set();
  }, [scope]);

  // The current filter decides which page is loaded; a filter change is a new page, not an append.
  // Aborting the previous request prevents a slow old page from overwriting a newer filter.
  useEffect(() => {
    const controller = new AbortController();
    void fetchPage(filter, controller.signal);
    return () => controller.abort();
  }, [filter, fetchPage, scope]);

  // Live stream: subscribe after the first page so the cursor starts at the page's newest item.
  useEffect(() => {
    if (!enabled || !ready || !config.workspaceId || !config.token) return;
    const controller = new AbortController();
    let stopped = false;

    const handleFrame = (frame: NotificationFrame) => {
      switch (frame.kind) {
        case "notification": {
          const item = frame.item;
          afterRef.current = Math.max(afterRef.current, item.sequence);
          if (seenRef.current.has(item.id)) return;
          if (filterRef.current === "unread" && item.read_at) return;
          seenRef.current.add(item.id);
          setItems((current) => [item, ...current]);
          if (!item.read_at) {
            setUnread((current) => current + 1);
            const payload = {
              id: item.id,
              title: item.title,
              body: item.body,
              link: item.link,
              workspaceId: config.workspaceId ?? "",
            };
            showSystemNotification(scope, payload, () => openSystemNotification(payload));
          }
          return;
        }
        case "read": {
          setUnread(frame.read.unread);
          const ids = new Set(frame.read.ids ?? []);
          setItems((current) => {
            if (frame.read.all && filterRef.current === "unread") return [];
            const next = current
              .map((item) =>
                frame.read.all || ids.has(item.id) ? { ...item, read_at: item.read_at ?? new Date().toISOString() } : item,
              )
              .filter((item) => filterRef.current !== "unread" || !item.read_at);
            return next;
          });
          return;
        }
        case "reset":
          void refreshRef.current();
          return;
        case "heartbeat":
          return;
      }
    };

    const connect = async () => {
      while (!stopped) {
        try {
          await streamNotifications(config, {
            after: afterRef.current,
            signal: controller.signal,
            onFrame: handleFrame,
          });
        } catch {
          // The next loop reconnects; a transient network failure must not clear the badge.
        }
        if (stopped) return;
        await wait(RECONNECT_MS, controller.signal);
      }
    };
    void connect();

    return () => {
      stopped = true;
      controller.abort();
    };
  }, [enabled, ready, config.baseUrl, config.workspaceId, config.token, scope, openSystemNotification]);

  // Coming back to the tab catches up anything missed while the connection was asleep.
  useEffect(() => {
    if (!enabled) return;
    const onVisible = () => {
      if (document.visibilityState === "visible") void refreshRef.current();
    };
    document.addEventListener("visibilitychange", onVisible);
    return () => document.removeEventListener("visibilitychange", onVisible);
  }, [enabled]);

  const loadMore = useCallback(async () => {
    if (loadingMore || !hasMore || cursorRef.current <= 0 || !config.workspaceId || !config.token) return;
    setLoadingMore(true);
    try {
      const page = await listNotifications(config, {
        unread: filterRef.current === "unread",
        before: cursorRef.current,
        limit: PAGE_SIZE,
      });
      setItems((current) => {
        const known = new Set(current.map((item) => item.id));
        return [...current, ...page.items.filter((item) => !known.has(item.id))];
      });
      setHasMore(page.has_more);
      cursorRef.current = page.cursor;
      setUnread(page.unread);
    } catch (error) {
      toast({ message: asFailure(error).messageKey, tone: "error" });
    } finally {
      setLoadingMore(false);
    }
  }, [config.baseUrl, config.workspaceId, config.token, hasMore, loadingMore, toast]);

  const markRead = useCallback(
    async (id: string) => {
      const target = items.find((item) => item.id === id);
      if (!target || target.read_at) return;
      setItems((current) =>
        filterRef.current === "unread"
          ? current.filter((item) => item.id !== id)
          : current.map((item) => (item.id === id ? { ...item, read_at: new Date().toISOString() } : item)),
      );
      setUnread((current) => Math.max(0, current - 1));
      try {
        const result = await markNotificationsRead(config, [id]);
        setUnread(result.unread);
      } catch (error) {
        toast({ message: asFailure(error).messageKey, tone: "error" });
        void refresh();
      }
    },
    [config.baseUrl, config.workspaceId, config.token, items, refresh, toast],
  );

  const markLinkRead = useCallback(
    async (link: string, types: readonly string[] = []) => {
      const typeSet = types.length > 0 ? new Set(types) : null;
      const affected = itemsRef.current.filter(
        (item) => item.link === link && (!typeSet || typeSet.has(item.type)) && !item.read_at,
      );
      if (affected.length > 0) {
        const ids = new Set(affected.map((item) => item.id));
        setItems((current) =>
          filterRef.current === "unread"
            ? current.filter((item) => !ids.has(item.id))
            : current.map((item) =>
                ids.has(item.id) ? { ...item, read_at: item.read_at ?? new Date().toISOString() } : item,
              ),
        );
        setUnread((current) => Math.max(0, current - affected.length));
      }
      try {
        const result = await markNotificationsForLink(config, link, types);
        setUnread(result.unread);
      } catch {
        // Reading the page must not surface a background failure; the next refresh restores the badge.
      }
    },
    [config.baseUrl, config.workspaceId, config.token],
  );

  const markAllRead = useCallback(async () => {
    if (unread === 0) return;
    setItems((current) =>
      filterRef.current === "unread"
        ? []
        : current.map((item) => ({ ...item, read_at: item.read_at ?? new Date().toISOString() })),
    );
    setUnread(0);
    try {
      const result = await markNotificationsRead(config, []);
      setUnread(result.unread);
    } catch (error) {
      toast({ message: asFailure(error).messageKey, tone: "error" });
      void refresh();
    }
  }, [config.baseUrl, config.workspaceId, config.token, refresh, toast, unread]);

  const openCenter = useCallback(() => {
    setOpen(true);
    void refresh();
  }, [refresh]);

  const value = useMemo<NotificationsValue>(
    () => ({
      items,
      unread,
      loading,
      failure,
      hasMore,
      open,
      filter,
      setFilter,
      openCenter,
      closeCenter: () => setOpen(false),
      refresh,
      loadMore,
      markRead,
      markAllRead,
      markLinkRead,
    }),
    [
      items,
      unread,
      loading,
      failure,
      hasMore,
      open,
      filter,
      refresh,
      loadMore,
      markRead,
      markAllRead,
      markLinkRead,
      openCenter,
    ],
  );

  return <NotificationsContext.Provider value={value}>{children}</NotificationsContext.Provider>;
}

export function useNotifications(): NotificationsValue {
  const value = useContext(NotificationsContext);
  if (!value) throw new Error("useNotifications must be used inside NotificationProvider");
  return value;
}

/** Shell and tests may render without a provider; the bell simply does not appear. */
export function useOptionalNotifications(): NotificationsValue | null {
  return useContext(NotificationsContext);
}
