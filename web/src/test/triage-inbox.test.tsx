import { act, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { useEffect, type ReactNode } from "react";
import { afterEach, describe, expect, it, vi } from "vitest";

import { CommandRegistryProvider } from "@/components/shell/CommandPalette";
import { NotificationBell, NotificationDrawer } from "@/components/shell/NotificationCenter";
import { TriageFeed, TriageFilterBar } from "@/components/triage/TriageFeed";
import { ToastProvider } from "@/components/ui/toast";
import { I18nProvider } from "@/lib/i18n";
import { SessionProvider } from "@/lib/session";
import type { TriageItem, TriageResponse } from "@/lib/triage";
import { NotificationProvider } from "@/providers/notifications";
import { PreferencesProvider } from "@/providers/preferences";
import { TriageProvider, useTriage, type TriageValue } from "@/providers/triage";

function Wrapper({ children }: { children: ReactNode }) {
  return (
    <PreferencesProvider>
      <I18nProvider preferred="en">
        <SessionProvider>
          <ToastProvider>
            <CommandRegistryProvider>{children}</CommandRegistryProvider>
          </ToastProvider>
        </SessionProvider>
      </I18nProvider>
    </PreferencesProvider>
  );
}

function InboxHarness({
  workspaceId = "ws-1",
  scope = "ws-1|u-1",
  children,
}: {
  workspaceId?: string;
  scope?: string;
  children?: ReactNode;
}) {
  const config = { baseUrl: "http://localhost", token: "tok", workspaceId };
  return (
    <Wrapper>
      <NotificationProvider config={config} scope={scope}>
        <TriageProvider config={config} scope={scope}>
          <NotificationBell />
          <NotificationDrawer />
          {children}
        </TriageProvider>
      </NotificationProvider>
    </Wrapper>
  );
}

function sampleItems(): TriageItem[] {
  return [
    {
      id: "elevation:op-1",
      kind: "elevation",
      severity: "high",
      title: "infra.cluster.destroy",
      subtitle: "/clusters/prod",
      topic_id: "topic-1",
      topic_title: "Prod cleanup",
      agent_id: "agent-1",
      agent_name: "Ops Bot",
      link: "topics/topic-1/runs/run-1",
      can_act: true,
      created_at: "2026-12-14T08:00:00Z",
      expires_at: "2026-12-14T08:30:00Z",
      elevation: {
        id: "op-1",
        run_id: "run-1",
        topic_id: "topic-1",
        agent_id: "agent-1",
        permission_point: "infra.cluster.destroy",
        target_resource: "/clusters/prod",
        params_digest: "sha256:abcdef123456",
        summary_key: "agent.http.infra.cluster.destroy",
        state: "requested",
        requested_at: "2026-12-14T08:00:00Z",
        expires_at: "2026-12-14T08:30:00Z",
        can_decide: true,
        agent_name: "Ops Bot",
        topic_title: "Prod cleanup",
      },
    },
    {
      id: "takeover:tk-1",
      kind: "takeover",
      severity: "high",
      title: "Complete OAuth sign-in",
      subtitle: "https://example.dev/login",
      topic_id: "topic-2",
      topic_title: "Daily Digest",
      agent_id: "agent-2",
      agent_name: "Browser Bot",
      link: "topics/topic-2",
      can_act: true,
      created_at: "2026-12-14T08:01:00Z",
      expires_at: "2026-12-14T08:31:00Z",
      takeover: {
        id: "tk-1",
        workspace_id: "ws-1",
        agent_id: "agent-2",
        topic_id: "topic-2",
        reason: "Complete OAuth sign-in",
        target_url: "https://example.dev/login",
        session_name: "bot-agent-2",
        status: "pending",
        created_by_kind: "agent",
        version: 1,
        expires_at: "2026-12-14T08:31:00Z",
        created_at: "2026-12-14T08:01:00Z",
        updated_at: "2026-12-14T08:01:00Z",
        agent_name: "Browser Bot",
        topic_title: "Daily Digest",
        can_act: true,
        can_manage: true,
      },
    },
    {
      id: "interaction:msg-1:confirm_1",
      kind: "interaction",
      severity: "medium",
      title: "Deploy release v2.4",
      topic_id: "topic-3",
      topic_title: "Release Train",
      agent_id: "agent-1",
      agent_name: "Release Bot",
      link: "topics/topic-3",
      can_act: true,
      created_at: "2026-12-14T08:02:00Z",
      interaction: {
        topic_id: "topic-3",
        topic_title: "Release Train",
        message_id: "msg-1",
        block_id: "confirm_1",
        block_type: "confirm",
        block: {
          id: "confirm_1",
          type: "confirm",
          title: "Deploy release v2.4",
          severity: "warn",
        },
        author_kind: "agent",
        author_id: "agent-1",
        author_name: "Release Bot",
        can_respond: true,
        created_at: "2026-12-14T08:02:00Z",
      },
    },
    {
      id: "alert:al-1",
      kind: "alert",
      severity: "critical",
      title: "High Node CPU",
      subtitle: "prod-node-1",
      link: "monitoring/alerts?event=al-1",
      can_act: true,
      created_at: "2026-12-14T08:03:00Z",
      alert: {
        id: "al-1",
        workspace_id: "ws-1",
        fingerprint: "fp-1",
        rule_name: "High Node CPU",
        scope_kind: "machine",
        target_name: "prod-node-1",
        severity: "critical",
        state: "firing",
        metric_name: "cpu_usage",
        trigger_expr: "cpu_usage > 90",
        trigger_value: 96.4,
        threshold: 90,
        operator: ">",
        labels: {},
        annotations: {},
        started_at: "2026-12-14T08:03:00Z",
        last_eval_at: "2026-12-14T08:03:00Z",
        notify_count: 1,
        silenced: false,
        created_at: "2026-12-14T08:03:00Z",
        updated_at: "2026-12-14T08:03:00Z",
      },
    },
    {
      id: "failure:run:run-9",
      kind: "failure",
      severity: "medium",
      title: "QA Runner",
      subtitle: "exit code 1",
      topic_id: "topic-4",
      topic_title: "Nightly QA",
      agent_id: "agent-3",
      agent_name: "QA Runner",
      link: "topics/topic-4/runs/run-9",
      can_act: true,
      created_at: "2026-12-14T08:04:00Z",
      failure: {
        source: "run",
        run_id: "run-9",
        state: "failed",
        failure_reason: "executor_error",
        failure_detail: "exit code 1",
        failure_version: "1:1765699440000000",
        retryable: true,
        attempt_count: 1,
      },
    },
  ];
}

function emptyNotificationsResponse() {
  return new Response(JSON.stringify({ items: [], unread: 0, cursor: 0, has_more: false }), {
    status: 200,
    headers: { "Content-Type": "application/json" },
  });
}

afterEach(() => {
  vi.restoreAllMocks();
});

describe("Unified inbox triage integration", () => {
  it("renders all five categories and filters cleanly by category", () => {
    const items = sampleItems();
    const counts = { elevation: 1, takeover: 1, interaction: 1, alert: 1, failure: 1 };
    const onChange = vi.fn();

    render(
      <Wrapper>
        <TriageFilterBar value="all" total={5} counts={counts} onChange={onChange} />
        <TriageFeed
          items={items}
          filter="all"
          loading={false}
          failure={null}
          onResolved={vi.fn()}
          onRefresh={vi.fn().mockResolvedValue(undefined)}
        />
      </Wrapper>,
    );

    expect(screen.getByText("/clusters/prod")).toBeInTheDocument();
    expect(screen.getByText("Complete OAuth sign-in")).toBeInTheDocument();
    expect(screen.getByText("Deploy release v2.4")).toBeInTheDocument();
    expect(screen.getByText("High Node CPU")).toBeInTheDocument();
    expect(screen.getByText("exit code 1")).toBeInTheDocument();

    fireEvent.click(screen.getByRole("tab", { name: /Alerts/i }));
    expect(onChange).toHaveBeenCalledWith("alert");
  });

  it("surfaces pending count on NotificationBell and opens Needs You inside the unified inbox drawer", async () => {
    const payload: TriageResponse = {
      total: 5,
      counts: { elevation: 1, takeover: 1, interaction: 1, alert: 1, failure: 1 },
      items: sampleItems(),
      has_more: false,
    };
    vi.spyOn(globalThis, "fetch").mockImplementation(async (input) => {
      const url = typeof input === "string" ? input : input instanceof URL ? input.toString() : input.url;
      if (url.includes("/events/stream") || url.includes("/notifications/stream")) {
        return new Response(null, { status: 204 });
      }
      if (url.includes("/notifications")) {
        return new Response(
          JSON.stringify({
            items: [
              {
                sequence: 1,
                id: "n-1",
                category: "run",
                type: "agent.run_succeeded",
                severity: "success",
                title: "Build finished",
                body: "Release pipeline",
                link: "topics/topic-1",
                created_at: "2026-12-14T08:05:00Z",
              },
            ],
            unread: 1,
            cursor: 1,
            has_more: false,
          }),
          { status: 200, headers: { "Content-Type": "application/json" } },
        );
      }
      if (url.includes("/triage")) {
        return new Response(JSON.stringify(payload), { status: 200, headers: { "Content-Type": "application/json" } });
      }
      return new Response(JSON.stringify({}), { status: 200, headers: { "Content-Type": "application/json" } });
    });

    render(<InboxHarness />);

    const bell = await screen.findByRole("button", { name: /5 needing you/i });
    fireEvent.click(bell);

    // Defaults to Needs You tab when blockers exist.
    await waitFor(() => {
      expect(screen.getByText("High Node CPU")).toBeInTheDocument();
      expect(screen.getByText("Complete OAuth sign-in")).toBeInTheDocument();
    });

    // Switching to All tab shows notifications inside the same drawer.
    fireEvent.click(screen.getByRole("radio", { name: /^All$/i }));
    expect(await screen.findByText("Build finished")).toBeInTheDocument();
  });

  it("fetches selected category from server on overflow and supports load-more pagination", async () => {
    const [elev1, , , , failItem] = sampleItems();
    const elev2: TriageItem = {
      ...elev1!,
      id: "elevation:op-2",
      subtitle: "/clusters/staging",
      elevation: { ...elev1!.elevation!, id: "op-2", target_resource: "/clusters/staging" },
    };
    const counts = { elevation: 100, takeover: 0, interaction: 0, alert: 0, failure: 1 };
    const seenUrls: string[] = [];

    vi.spyOn(globalThis, "fetch").mockImplementation(async (input) => {
      const url = typeof input === "string" ? input : input instanceof URL ? input.toString() : input.url;
      if (url.includes("/events/stream") || url.includes("/notifications/stream")) {
        return new Response(null, { status: 204 });
      }
      if (url.includes("/notifications")) {
        return emptyNotificationsResponse();
      }
      if (url.includes("/triage")) {
        seenUrls.push(url);
        const parsed = new URL(url);
        const kind = parsed.searchParams.get("kind");
        const offset = Number(parsed.searchParams.get("offset") || "0");
        if (kind === "failure") {
          const res: TriageResponse = { total: 101, counts, items: [failItem!], has_more: false };
          return new Response(JSON.stringify(res), { status: 200, headers: { "Content-Type": "application/json" } });
        }
        if (offset > 0) {
          const res: TriageResponse = { total: 101, counts, items: [elev2], has_more: false };
          return new Response(JSON.stringify(res), { status: 200, headers: { "Content-Type": "application/json" } });
        }
        const res: TriageResponse = { total: 101, counts, items: [elev1!], has_more: true };
        return new Response(JSON.stringify(res), { status: 200, headers: { "Content-Type": "application/json" } });
      }
      return new Response(JSON.stringify({}), { status: 200, headers: { "Content-Type": "application/json" } });
    });

    render(<InboxHarness />);
    fireEvent.click(await screen.findByRole("button", { name: /101 needing you/i }));

    expect(await screen.findByText("/clusters/prod")).toBeInTheDocument();
    expect(screen.queryByText("exit code 1")).not.toBeInTheDocument();

    fireEvent.click(screen.getByRole("button", { name: /Load more/i }));
    expect(await screen.findByText("/clusters/staging")).toBeInTheDocument();
    expect(seenUrls.some((u) => u.includes("offset=1"))).toBe(true);

    fireEvent.click(screen.getByRole("tab", { name: /Failures/i }));
    expect(await screen.findByText("exit code 1")).toBeInTheDocument();
    expect(seenUrls.some((u) => u.includes("kind=failure"))).toBe(true);
  });

  it("ignores stale refresh and dismiss callbacks after switching workspaces mid-action", async () => {
    const [itemA, , , itemB] = sampleItems();
    let resolveWsB!: (res: Response) => void;
    let wsBSignal: AbortSignal | undefined;
    let wsACalls = 0;

    vi.spyOn(globalThis, "fetch").mockImplementation((input, init) => {
      const url = typeof input === "string" ? input : input instanceof URL ? input.toString() : input.url;
      if (url.includes("/events/stream")) {
        return Promise.resolve(new Response(null, { status: 204 }));
      }
      if (url.includes("/workspaces/ws-a/triage")) {
        wsACalls += 1;
        const res: TriageResponse = {
          total: 1,
          counts: { elevation: 1, takeover: 0, interaction: 0, alert: 0, failure: 0 },
          items: [itemA!],
          has_more: false,
        };
        return Promise.resolve(new Response(JSON.stringify(res), { status: 200, headers: { "Content-Type": "application/json" } }));
      }
      if (url.includes("/workspaces/ws-b/triage")) {
        wsBSignal = init?.signal ?? undefined;
        return new Promise<Response>((resolve) => {
          resolveWsB = resolve;
        });
      }
      return Promise.resolve(new Response(JSON.stringify({}), { status: 200 }));
    });

    let latestCtx: TriageValue | null = null;
    function Probe() {
      const ctx = useTriage();
      useEffect(() => {
        latestCtx = ctx;
      });
      return <div data-testid="probe">{ctx.items.map((i) => i.id).join(",")}</div>;
    }

    const { rerender } = render(
      <Wrapper>
        <TriageProvider config={{ baseUrl: "http://localhost", token: "tok", workspaceId: "ws-a" }} scope="ws-a|u-1">
          <Probe />
        </TriageProvider>
      </Wrapper>,
    );

    await waitFor(() => {
      expect(screen.getByTestId("probe")).toHaveTextContent("elevation:op-1");
    });

    const staleRefresh = latestCtx!.refresh;
    const staleDismiss = latestCtx!.dismissLocal;
    const wsACallsBeforeSwitch = wsACalls;

    rerender(
      <Wrapper>
        <TriageProvider config={{ baseUrl: "http://localhost", token: "tok", workspaceId: "ws-b" }} scope="ws-b|u-1">
          <Probe />
        </TriageProvider>
      </Wrapper>,
    );

    await waitFor(() => {
      expect(wsBSignal).toBeDefined();
    });

    await act(async () => {
      staleDismiss("alert:al-1");
      await staleRefresh();
    });

    expect(wsBSignal?.aborted).toBe(false);
    expect(wsACalls).toBe(wsACallsBeforeSwitch);

    const wsBPayload: TriageResponse = {
      total: 1,
      counts: { elevation: 0, takeover: 0, interaction: 0, alert: 1, failure: 0 },
      items: [itemB!],
      has_more: false,
    };
    await act(async () => {
      resolveWsB(new Response(JSON.stringify(wsBPayload), { status: 200, headers: { "Content-Type": "application/json" } }));
    });

    await waitFor(() => {
      expect(screen.getByTestId("probe")).toHaveTextContent("alert:al-1");
    });
    expect(latestCtx!.total).toBe(1);
    expect(latestCtx!.counts.alert).toBe(1);
  });

  it("shows partial failure warning with retry instead of falsely displaying All clear", () => {
    const onRefresh = vi.fn().mockResolvedValue(undefined);
    render(
      <Wrapper>
        <TriageFeed
          items={[]}
          filter="alert"
          loading={false}
          failure={null}
          unavailableKinds={["alert"]}
          onResolved={vi.fn()}
          onRefresh={onRefresh}
        />
      </Wrapper>,
    );

    expect(screen.getByRole("alert")).toHaveTextContent(/Could not load: Alerts/i);
    expect(screen.queryByText(/All clear/i)).not.toBeInTheDocument();
    expect(screen.queryByText(/Nothing here/i)).not.toBeInTheDocument();

    fireEvent.click(screen.getByRole("button", { name: /Retry/i }));
    expect(onRefresh).toHaveBeenCalledTimes(1);
  });

  it("refreshes from workspace SSE without Bots across multi-event batches and stream resets", async () => {
    let triageFetches = 0;
    let streamController: ReadableStreamDefaultController<Uint8Array> | null = null;
    const encoder = new TextEncoder();

    const emptyRes: TriageResponse = {
      total: 0,
      counts: { elevation: 0, takeover: 0, interaction: 0, alert: 0, failure: 0 },
      items: [],
      has_more: false,
    };

    vi.spyOn(globalThis, "fetch").mockImplementation(async (input) => {
      const url = typeof input === "string" ? input : input instanceof URL ? input.toString() : input.url;
      if (url.includes("/events/stream")) {
        const body = new ReadableStream<Uint8Array>({
          start(controller) {
            streamController = controller;
          },
        });
        return new Response(body, { status: 200, headers: { "Content-Type": "text/event-stream" } });
      }
      if (url.includes("/notifications/stream")) {
        return new Response(null, { status: 204 });
      }
      if (url.includes("/notifications")) {
        return emptyNotificationsResponse();
      }
      if (url.includes("/triage")) {
        triageFetches += 1;
        return new Response(JSON.stringify(emptyRes), { status: 200, headers: { "Content-Type": "application/json" } });
      }
      return new Response(JSON.stringify({}), { status: 200 });
    });

    render(<InboxHarness />);

    await waitFor(() => {
      expect(triageFetches).toBe(1);
      expect(streamController).not.toBeNull();
    });

    act(() => {
      streamController!.enqueue(
        encoder.encode(
          'id: 1\nevent: event\ndata: {"schema_version":"v1","event_id":"ev-1","sequence":1,"type":"operation.requested","workspace_id":"ws-1","occurred_at":"2026-12-14T09:00:00Z","payload":{}}\n\n' +
            'id: 2\nevent: event\ndata: {"schema_version":"v1","event_id":"ev-2","sequence":2,"type":"topic.updated","workspace_id":"ws-1","occurred_at":"2026-12-14T09:00:01Z","payload":{}}\n\n',
        ),
      );
    });

    await waitFor(
      () => {
        expect(triageFetches).toBe(2);
      },
      { timeout: 2000 },
    );

    act(() => {
      streamController!.enqueue(
        encoder.encode('event: stream.reset\ndata: {"reason":"cursor_expired","latest_sequence":10}\n\n'),
      );
    });

    await waitFor(
      () => {
        expect(triageFetches).toBe(3);
      },
      { timeout: 2000 },
    );

    streamController!.close();
  });

  it("resets loadingMore when a refresh preempts an in-flight loadMore in global and category views", async () => {
    const [elev1] = sampleItems();
    const counts = { elevation: 80, takeover: 0, interaction: 0, alert: 0, failure: 0 };
    const loadMoreSignals: AbortSignal[] = [];

    vi.spyOn(globalThis, "fetch").mockImplementation((input, init) => {
      const url = typeof input === "string" ? input : input instanceof URL ? input.toString() : input.url;
      if (url.includes("/events/stream") || url.includes("/notifications/stream")) {
        return Promise.resolve(new Response(null, { status: 204 }));
      }
      if (url.includes("/notifications")) {
        return Promise.resolve(emptyNotificationsResponse());
      }
      if (url.includes("/triage")) {
        const parsed = new URL(url);
        const offset = Number(parsed.searchParams.get("offset") || "0");
        if (offset > 0) {
          if (init?.signal) loadMoreSignals.push(init.signal);
          return new Promise<Response>((_, reject) => {
            init?.signal?.addEventListener("abort", () => reject(new DOMException("Aborted", "AbortError")));
          });
        }
        const res: TriageResponse = { total: 80, counts, items: [elev1!], has_more: true };
        return Promise.resolve(new Response(JSON.stringify(res), { status: 200, headers: { "Content-Type": "application/json" } }));
      }
      return Promise.resolve(new Response(JSON.stringify({}), { status: 200 }));
    });

    render(<InboxHarness />);
    fireEvent.click(await screen.findByRole("button", { name: /80 needing you/i }));

    // Global ("all") view: start loadMore, then preempt with refresh.
    const loadMoreBtn = await screen.findByRole("button", { name: /Load more/i });
    fireEvent.click(loadMoreBtn);
    expect(loadMoreBtn).toBeDisabled();

    fireEvent.click(screen.getByRole("button", { name: /Refresh/i }));
    await waitFor(() => {
      expect(loadMoreSignals[0]?.aborted).toBe(true);
      expect(screen.getByRole("button", { name: /Load more/i })).not.toBeDisabled();
    });

    // Category ("elevation") view: start loadMore, then preempt with refresh.
    fireEvent.click(screen.getByRole("tab", { name: /Approvals/i }));
    const catLoadMoreBtn = await screen.findByRole("button", { name: /Load more/i });
    fireEvent.click(catLoadMoreBtn);
    expect(catLoadMoreBtn).toBeDisabled();

    fireEvent.click(screen.getByRole("button", { name: /Refresh/i }));
    await waitFor(() => {
      expect(loadMoreSignals[1]?.aborted).toBe(true);
      expect(screen.getByRole("button", { name: /Load more/i })).not.toBeDisabled();
    });
  });

  it("preserves later-page items and in-progress drafts across background refreshes beyond 100 items", async () => {
    const [, baseTakeover] = sampleItems();
    let refreshed = false;
    const buildTakeovers = (suffix: string): TriageItem[] =>
      Array.from({ length: 110 }, (_, idx) => ({
        ...baseTakeover!,
        id: `takeover:tk-${idx + 1}`,
        title: `Takeover task #${idx + 1}${suffix}`,
        takeover: { ...baseTakeover!.takeover!, id: `tk-${idx + 1}`, reason: `Takeover task #${idx + 1}${suffix}` },
      }));
    const counts = { elevation: 0, takeover: 110, interaction: 0, alert: 0, failure: 0 };

    vi.spyOn(globalThis, "fetch").mockImplementation(async (input) => {
      const url = typeof input === "string" ? input : input instanceof URL ? input.toString() : input.url;
      if (url.includes("/events/stream") || url.includes("/notifications/stream")) {
        return new Response(null, { status: 204 });
      }
      if (url.includes("/notifications")) {
        return emptyNotificationsResponse();
      }
      if (url.includes("/triage")) {
        const parsed = new URL(url);
        const limit = Number(parsed.searchParams.get("limit") || "50");
        const offset = Number(parsed.searchParams.get("offset") || "0");
        const list = buildTakeovers(refreshed ? " (updated)" : "");
        const slice = list.slice(offset, offset + limit);
        const res: TriageResponse = {
          total: list.length,
          counts,
          items: slice,
          has_more: offset + slice.length < list.length,
        };
        return new Response(JSON.stringify(res), { status: 200, headers: { "Content-Type": "application/json" } });
      }
      return new Response(JSON.stringify({}), { status: 200 });
    });

    render(<InboxHarness />);
    fireEvent.click(await screen.findByRole("button", { name: /110 needing you/i }));

    fireEvent.click(await screen.findByRole("tab", { name: /Takeovers/i }));
    expect(await screen.findByText("Takeover task #1")).toBeInTheDocument();

    fireEvent.click(screen.getByRole("button", { name: /Load more/i }));
    expect(await screen.findByText("Takeover task #51")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: /Load more/i }));
    expect(await screen.findByText("Takeover task #105")).toBeInTheDocument();

    const card105 = document.querySelector('[data-triage-item="takeover:tk-105"]') as HTMLElement;
    expect(card105).toBeTruthy();
    const noteToggle = card105.querySelector("button[aria-pressed]") as HTMLButtonElement;
    fireEvent.click(noteToggle);
    const noteInput = card105.querySelector("input") as HTMLInputElement;
    fireEvent.change(noteInput, { target: { value: "entering MFA code" } });
    expect(noteInput.value).toBe("entering MFA code");

    refreshed = true;
    fireEvent.click(screen.getByRole("button", { name: /Refresh/i }));
    expect(await screen.findByText("Takeover task #105 (updated)")).toBeInTheDocument();
    const stillThere = document.querySelector('[data-triage-item="takeover:tk-105"] input') as HTMLInputElement | null;
    expect(stillThere).not.toBeNull();
    expect(stillThere?.value).toBe("entering MFA code");
  });

  it("dismisses automation and agent run failures in place from the triage inbox", async () => {
    const [, , , , runFail] = sampleItems();
    const autoFail: TriageItem = {
      id: "failure:automation:wf-run-1",
      kind: "failure",
      severity: "medium",
      title: "Daily Product Sync",
      subtitle: "control_plane_restarted",
      link: "automations/wf-1",
      can_act: true,
      created_at: "2026-12-14T08:05:00Z",
      failure: {
        source: "automation",
        run_id: "wf-run-1",
        workflow_id: "wf-1",
        workflow_name: "Daily Product Sync",
        state: "failed",
        failure_detail: "control_plane_restarted",
        trigger: "schedule",
      },
    };

    let activeItems: TriageItem[] = [autoFail, runFail!];
    const dismissRequests: Array<Record<string, unknown>> = [];

    vi.spyOn(globalThis, "fetch").mockImplementation(async (input, init) => {
      const url = typeof input === "string" ? input : input instanceof URL ? input.toString() : input.url;
      if (url.includes("/events/stream") || url.includes("/notifications/stream")) {
        return new Response(null, { status: 204 });
      }
      if (url.includes("/notifications")) {
        return emptyNotificationsResponse();
      }
      if (url.includes("/triage/failures/dismiss")) {
        const body = JSON.parse(String(init?.body ?? "{}")) as Record<string, unknown>;
        dismissRequests.push(body);
        activeItems = activeItems.filter((item) => item.failure?.run_id !== body.run_id);
        return new Response(JSON.stringify({ dismissed: true }), {
          status: 200,
          headers: { "Content-Type": "application/json" },
        });
      }
      if (url.includes("/triage")) {
        const res: TriageResponse = {
          total: activeItems.length,
          counts: { elevation: 0, takeover: 0, interaction: 0, alert: 0, failure: activeItems.length },
          items: activeItems,
          has_more: false,
        };
        return new Response(JSON.stringify(res), { status: 200, headers: { "Content-Type": "application/json" } });
      }
      return new Response(JSON.stringify({}), { status: 200, headers: { "Content-Type": "application/json" } });
    });

    render(<InboxHarness />);
    fireEvent.click(await screen.findByRole("button", { name: /2 needing you/i }));

    const autoCard = (await screen.findByText("Daily Product Sync")).closest("article") as HTMLElement;
    expect(autoCard).toBeTruthy();
    expect(autoCard.textContent).toContain("Re-run");
    expect(autoCard.textContent).toContain("Dismiss");

    const autoDismissBtn = Array.from(autoCard.querySelectorAll("button")).find((btn) =>
      /Dismiss/i.test(btn.textContent ?? ""),
    );
    expect(autoDismissBtn).toBeTruthy();
    fireEvent.click(autoDismissBtn!);

    await waitFor(() => {
      expect(screen.queryByText("Daily Product Sync")).not.toBeInTheDocument();
    });
    expect(dismissRequests[0]).toEqual({
      source: "automation",
      run_id: "wf-run-1",
      workflow_id: "wf-1",
    });

    const runCard = (await screen.findByText("QA Runner")).closest("article") as HTMLElement;
    expect(runCard).toBeTruthy();
    expect(runCard.textContent).toContain("Retry");
    expect(runCard.textContent).toContain("Dismiss");

    const runDismissBtn = Array.from(runCard.querySelectorAll("button")).find((btn) =>
      /Dismiss/i.test(btn.textContent ?? ""),
    );
    expect(runDismissBtn).toBeTruthy();
    fireEvent.click(runDismissBtn!);

    await waitFor(() => {
      expect(screen.queryByText("QA Runner")).not.toBeInTheDocument();
    });
    expect(dismissRequests[1]).toEqual({
      source: "run",
      run_id: "run-9",
      failure_version: "1:1765699440000000",
    });
  });

  it("refreshes the card instead of clearing it when dismissing a stale run failure returns 409", async () => {
    const [, , , , baseRunFail] = sampleItems();
    const newerRunFail: TriageItem = {
      ...baseRunFail!,
      subtitle: "exit code 2 (retry failed)",
      failure: {
        ...baseRunFail!.failure!,
        failure_detail: "exit code 2 (retry failed)",
        failure_version: "2:1765699500000000",
        attempt_count: 2,
      },
    };

    let currentItem = baseRunFail!;
    vi.spyOn(globalThis, "fetch").mockImplementation(async (input) => {
      const url = typeof input === "string" ? input : input instanceof URL ? input.toString() : input.url;
      if (url.includes("/events/stream") || url.includes("/notifications/stream")) {
        return new Response(null, { status: 204 });
      }
      if (url.includes("/notifications")) {
        return emptyNotificationsResponse();
      }
      if (url.includes("/triage/failures/dismiss")) {
        currentItem = newerRunFail;
        return new Response(
          JSON.stringify({
            error: {
              code: "conflict",
              message_key: "error.conflict",
              retryable: false,
              schema_version: "v1",
              details: { reason: "stale_failure_version", run_id: "run-9" },
            },
          }),
          { status: 409, headers: { "Content-Type": "application/json" } },
        );
      }
      if (url.includes("/triage")) {
        const res: TriageResponse = {
          total: 1,
          counts: { elevation: 0, takeover: 0, interaction: 0, alert: 0, failure: 1 },
          items: [currentItem],
          has_more: false,
        };
        return new Response(JSON.stringify(res), { status: 200, headers: { "Content-Type": "application/json" } });
      }
      return new Response(JSON.stringify({}), { status: 200, headers: { "Content-Type": "application/json" } });
    });

    render(<InboxHarness />);
    fireEvent.click(await screen.findByRole("button", { name: /1 needing you/i }));

    const card = (await screen.findByText("exit code 1")).closest("article") as HTMLElement;
    const dismissBtn = Array.from(card.querySelectorAll("button")).find((btn) =>
      /Dismiss/i.test(btn.textContent ?? ""),
    );
    expect(dismissBtn).toBeTruthy();
    fireEvent.click(dismissBtn!);

    expect(await screen.findByText("exit code 2 (retry failed)")).toBeInTheDocument();
  });
});
