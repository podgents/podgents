import { act, fireEvent, render, renderHook, screen, waitFor, within } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { App } from "@/App";
import { PermissionGrantPane } from "@/components/agents/PermissionGrantPane";
import { AvatarPicker } from "@/components/avatars/AvatarPicker";
import { EntityAvatar } from "@/components/avatars/EntityAvatar";
import { GroupMark, ProjectMark } from "@/components/avatars/EntityMarks";
import { UserAvatar } from "@/components/avatars/UserAvatar";
import { PageGuideOverlay } from "@/components/onboarding/PageGuideOverlay";
import { ConnectionsPane } from "@/components/settings/ConnectionsPane";
import { GuidesPane } from "@/components/settings/GuidesPane";
import { PreferencesPane } from "@/components/settings/PreferencesPane";
import { CommandPalette, filterCommands, groupCommands, mapSearchResultToCommand, type CommandItem } from "@/components/shell/CommandPalette";
import { ElevationCard } from "@/components/topics/ElevationCard";
import type { Plane } from "@/hooks/useControlPlane";
import { useConversation, useTopicList } from "@/hooks/useConversation";
import { usePagedList } from "@/hooks/usePagedList";
import { fetchMeta, request, type Meta, type SearchResultItem } from "@/lib/api";
import { isLoopbackRedirect, isPKCEChallenge, pairingCallbackUrl } from "@/lib/automation";
import { avatarPresets, emojiAvatar, iconAvatar, isValidEmoji, parseAvatar, presetAvatar } from "@/lib/avatar";
import { cliLoginRoute, clearCliPairingIntent, peekCliPairingIntent, saveCliPairingIntent, takeCliPairingIntent } from "@/lib/cliPairing";
import type { Operation } from "@/lib/conversation";
import { buildStages, effectiveDrift, logLevel, releasePhases, releaseTone, replicaPreview, sampleReport, scopeDelta, shortDigest, stableKey, type InstanceReport } from "@/lib/delivery";
import { ApiFailure } from "@/lib/errors";
import { translate } from "@/lib/i18n";
import { guideIdForRoute, loadOnboardingState, PAGE_GUIDES, saveOnboardingState, visiblePageGuides } from "@/lib/onboarding";
import { PERMISSION_ITEMS, presetPermissionPoints } from "@/lib/permissions";
import { resetSharedReads } from "@/lib/resourceCache";
import { navigate, parseRoute, replaceHash, sectionListPath, useRoute, useWorkspaceSwitchReset } from "@/lib/router";
import { useSession } from "@/lib/session";
import { HomePage } from "@/pages/HomePage";
import { OAuthCallbackPage } from "@/pages/OAuthCallbackPage";
import { WelcomePage } from "@/pages/WelcomePage";
import { OnboardingProvider } from "@/providers/onboarding";
import {
  makeAgent, makeAppEnvConfig, makeBuild, makeMessage, makeRelease, makeReleaseTarget, makeSession, makeTopic, makeUser, makeWorkspace, TEST_CONFIG,
} from "@/test/fixtures";
import { installFetchMock, jsonResponse, renderApp } from "@/test/harness";

const META = {
  version: "0.1.0", product: "podgents", api_version: "v1", schema_version: "v1", instance_mode: "self_hosted",
  locales: ["zh-CN", "en"], default_locale: "en",
  features: { password_login: true, github_login: false, forgot_password: true, official_runtime: true },
  support: { min_daemon_version: "1.0.0", min_web_version: "1.0.0", min_kubernetes_version: "1.27" },
  limits: { run_retry_max_attempts: 5, run_heartbeat_timeout_seconds: 45, event_stream_heartbeat_seconds: 15, run_context_budget_tokens: 200000, result_submit_window_hours: 24, log_retention_days: 14, metrics_sample_interval_seconds: 15, event_replay_max: 100, max_upload_bytes: 67108864 },
} as Meta;

const htmlFallback = (status = 200) => new Response("<!doctype html><html><body><div id='root'></div></body></html>", { status, headers: { "Content-Type": "text/html" } });

const authSession = (permissions: string[] = [...presetPermissionPoints("admin"), "workspace.settings.update"], extraWs = false) =>
  makeSession({
    user: makeUser({ id: "u1", email: "chen@example.dev", display_name: "陈鹏", locale: "zh-CN", timezone: "Asia/Shanghai", avatar: "" }),
    workspaces: [
      makeWorkspace({ id: "ws-1", name: "Main Workspace", role: "superadmin", permissions }),
      ...(extraWs ? [makeWorkspace({ id: "ws-2", name: "Lab Workspace", role: "member", permissions: [] })] : []),
    ],
  });

beforeEach(() => {
  resetSharedReads();
  window.localStorage.clear();
  window.localStorage.setItem("podgents.locale", "zh-CN");
  window.sessionStorage.clear();
  window.history.replaceState(null, "", "/");
  window.location.hash = "";
});

afterEach(() => {
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
  delete (window as Window & { podgentsDesktop?: unknown }).podgentsDesktop;
});

// App routing & delivery derivations
describe("app routing and delivery derivations", () => {
  it("parses app routes and falls back unknown tabs to deploy", () => {
    const cases: Array<[string, ReturnType<typeof parseRoute>]> = [
      ["#/apps", { name: "apps" }], ["#/apps/app-1", { name: "app", id: "app-1", tab: "deploy" }],
      ["#/apps/app-1/profile", { name: "app", id: "app-1", tab: "profile" }],
      ["#/apps/app-1/env-1/config", { name: "app", id: "app-1", environment: "env-1", tab: "config" }],
      ["#/apps/app-1/env-1/deploy/conflict/dep-1", { name: "app", id: "app-1", environment: "env-1", tab: "deploy", conflictDeployId: "dep-1" }],
      ["#/apps/app-1/deployment", { name: "app", id: "app-1", tab: "deployment" }],
      ["#/apps/app-1/env-1/deployment", { name: "app", id: "app-1", environment: "env-1", tab: "deployment" }],
      ["#/apps/app-1/config", { name: "app", id: "app-1", tab: "config" }],
      ["#/app/app-1/deploy", { name: "app", id: "app-1", tab: "deploy" }],
      ["#/apps/app-1/env-1/unknown", { name: "app", id: "app-1", environment: "env-1", tab: "deploy" }],
    ];
    for (const [hash, expected] of cases) expect(parseRoute(hash), hash).toEqual(expected);
  });

  it("updates useRoute on replaceHash/navigate and derives release phases, build stages, drift, metrics, and copy", async () => {
    window.history.replaceState(null, "", "#/topics");
    function Probe() {
      const r = useRoute();
      return <span data-testid="route">{r.name === "topics" ? `topics:${r.id ?? "none"}` : r.name}</span>;
    }
    render(<Probe />);
    expect(screen.getByTestId("route").textContent).toBe("topics:none");
    act(() => replaceHash("topics/t1"));
    expect(screen.getByTestId("route").textContent).toBe("topics:t1");
    act(() => navigate("topics/t2"));
    expect(await screen.findByText("topics:t2")).toBeTruthy();

    const partial = makeRelease({ state: "partial" }, [
      makeReleaseTarget({ target_id: "t1", cluster_id: "c1" }),
      makeReleaseTarget({ target_id: "t2", cluster_id: "c2", state: "failed", health: "not_ready", ingress: "not_ready" }),
    ]);
    expect(releaseTone(partial.state)).toBe("warn");
    expect([releasePhases(partial).find((p) => p.key === "deploy")?.state, releasePhases(partial).find((p) => p.key === "health")?.state]).toEqual(["partial", "partial"]);
    expect(releasePhases(makeRelease({}, [makeReleaseTarget({ health: "not_ready", evidence: { ready_replicas: 0, stopped: true } })])).find((p) => p.key === "health")).toMatchObject({ state: "done", detailKey: "apps.release.phase.healthStopped" });
    expect(releasePhases(makeRelease({}, [makeReleaseTarget({ ingress: "not_configured" })])).find((p) => p.key === "ingress")?.state).toBe("skipped");
    expect(releasePhases(makeRelease({ state: "failed", reasons: [{ code: "secret_ref_unavailable", target: "TOKEN" }] })).find((p) => p.key === "prepare")?.state).toBe("partial");
    const deploying = makeRelease({ state: "deploying", finished_at: undefined }, [makeReleaseTarget({ target_id: "t1", state: "succeeded" }), makeReleaseTarget({ target_id: "t2", state: "deploying", health: "unknown", ingress: "unknown" })]);
    expect([releasePhases(deploying).find((p) => p.key === "deploy")?.state, releasePhases(deploying).find((p) => p.key === "health")?.state]).toEqual(["active", "pending"]);

    expect(buildStages(makeBuild()).map((s) => s.state)).toEqual(["done", "done", "done", "active", "pending", "pending"]);
    expect(buildStages(makeBuild({ state: "failed", stage: "pushing" })).map((s) => s.state)).toEqual(["done", "done", "done", "done", "failed", "pending"]);
    expect(buildStages(makeBuild({ state: "failed", stage: "failed", error: { stage: "building", code: "build_failed" } })).map((s) => s.state)).toEqual(["done", "done", "done", "failed", "pending", "pending"]);
    expect(buildStages(makeBuild({ kind: "image", stage: "inspecting" })).map((s) => s.stage)).toEqual(["queued", "preparing", "inspecting", "succeeded"]);

    const drift = effectiveDrift(makeAppEnvConfig(), ["c1", "c2", "c3"]);
    expect(drift.map((d) => [d.inSync, d.configVersion])).toEqual([[false, 37], [false, 37], [false, 0]]);
    expect(scopeDelta({ app_id: "a", environment_id: "e", mode: "selected", cluster_ids: ["c1"], deltas: { add: ["c1"], exit: ["c2"] } } as never)).toEqual({ add: ["c1"], exit: ["c2"] });
    const preview = replicaPreview([{ id: "c1", name: "hz-c1", current: 3 }, { id: "c2", name: "sh-c2", current: 3 }], 0);
    expect(preview).toMatchObject({ currentTotal: 6, nextTotal: 0 });
    expect([shortDigest(`sha256:${"8f3a".repeat(16)}`), shortDigest(undefined)]).toEqual(["8f3a8f3a…8f3a", "—"]);

    const mkReport = (pods: InstanceReport["clusters"][number]["pods"], completeness: InstanceReport["completeness"]): InstanceReport => ({
      app_id: "app-1", environment_id: "env-1", observed_at: "2026-11-04T10:45:12Z", completeness, metrics_note: "", log_retention_note: "",
      clusters: [{ cluster_id: "c1", namespace: "ns", pods, observed_at: "2026-11-04T10:45:12Z" }],
    });
    const pod = (name: string, metrics: Record<string, unknown>) => ({ name, cluster_id: "c1", namespace: "ns", phase: "Running", ready: true, restarts: 0, containers: [], metrics } as never);
    expect(sampleReport(mkReport([pod("p1", { source: "m", stale: false, cpu_millicores: 300, memory_bytes: 512 }), pod("p2", { source: "m", stale: false, cpu_millicores: 200, memory_bytes: 512 })], "complete"))?.cpuMillicores).toBe(500);
    expect(sampleReport(mkReport([pod("p1", { source: "m", stale: false, cpu_millicores: 300, memory_bytes: 512 }), pod("p2", { source: "m", stale: true })], "partial"))).toMatchObject({ partial: true, cpuMissing: 1, memoryMissing: 1, cpuMillicores: 300 });
    expect(sampleReport(mkReport([], "missing"))).toMatchObject({ cpuMillicores: null, memoryBytes: null });
    expect(sampleReport(mkReport([pod("p1", { source: "m", stale: false, memory_bytes: 2048 }), pod("p2", { source: "m", stale: false, cpu_millicores: 0 })], "complete"))).toMatchObject({ memoryBytes: 2048, cpuMillicores: 0, cpuMissing: 1, memoryMissing: 1 });

    const k1 = stableKey(null, { release_id: "r1", acknowledge_scope_change: undefined });
    expect(stableKey(k1, { release_id: "r1", acknowledge_scope_change: undefined }).key).toBe(k1.key);
    expect(stableKey(k1, { release_id: "r1", acknowledge_scope_change: true }).key).not.toBe(k1.key);
    expect([logLevel("ERROR timeout"), logLevel("WARN busy"), logLevel("INFO ok")]).toEqual(["error", "warn", "info"]);
    for (const key of ["apps.title", "apps.deploy.title", "apps.release.state.partial", "apps.config.saveAndDeploy", "apps.ops.noSample", "apps.precheck.secret_ref_unavailable", "apps.rollback.riskTitle"]) {
      expect(translate("zh-CN", key)).not.toBe(key);
      expect(translate("en", key)).not.toBe("");
    }
    const fail = new ApiFailure({ code: "precheck_failed", message_key: "error.precheck_failed", retryable: false, schema_version: "v1", details: {} });
    expect([translate("zh-CN", fail.messageKey), translate("zh-CN", "apps.precheck.target_gone")]).toEqual(["发布预校验未通过", "历史目标已不存在"]);
  });
});

// Session persistence, workspace switch routes & landing contact fallback
describe("session persistence, workspace switch routes, and landing contact fallback", () => {
  it("restores session from localStorage, persists token on login, and resets record routes on workspace switch", async () => {
    const net = installFetchMock([
      ["POST /api/v1/auth/login", { token: "fresh-token", expires_at: "2026-12-11T00:00:00Z" }],
      ["/api/v1/auth/session", authSession()],
    ]);
    function Probe() {
      const s = useSession();
      return (
        <div>
          <span>{s.status}</span><span>{s.user?.display_name ?? ""}</span>
          <button type="button" onClick={() => void s.login("password", { email: "chen@example.dev", password: "secret" })}>login</button>
        </div>
      );
    }

    window.localStorage.setItem("podgents.sessionToken", "saved-token");
    const restored = renderApp(<Probe />);
    await waitFor(() => expect(screen.getByText("authenticated")).toBeInTheDocument());
    expect(net.calls[0]!.headers.Authorization).toBe("Bearer saved-token");
    restored.unmount();

    window.localStorage.removeItem("podgents.sessionToken");
    const loggedIn = renderApp(<Probe />);
    await waitFor(() => expect(screen.getByText("anonymous")).toBeInTheDocument());
    fireEvent.click(screen.getByRole("button", { name: "login" }));
    await waitFor(() => expect(screen.getByText("authenticated")).toBeInTheDocument());
    expect(window.localStorage.getItem("podgents.sessionToken")).toBe("fresh-token");
    loggedIn.unmount();

    function SwitchHarness({ workspaceId, path }: { workspaceId: string; path: string }) {
      useWorkspaceSwitchReset(workspaceId, parseRoute(`#/${path}`));
      return null;
    }
    const cases: Array<[string, string]> = [
      ["topics/t1", "topics"], ["topics/t1/runs/r1", "topics"], ["agents/a1", "agents"], ["groups/g1", "groups"],
      ["projects/p1", "projects"], ["apps/a1/release", "apps"], ["automations/al1", "automations"],
      ["automations?group=g1", "automations"], ["infra/clusters/c1", "infra/clusters"],
      ["topics", "topics"], ["settings/members", "settings/members"],
    ];
    for (const [from, to] of cases) {
      window.location.hash = `#/${from}`;
      const v = render(<SwitchHarness workspaceId="w1" path={from} />);
      expect(window.location.hash, `reload ${from}`).toBe(`#/${from}`);
      v.rerender(<SwitchHarness workspaceId="w2" path={from} />);
      expect(window.location.hash, `switch ${from}`).toBe(`#/${to}`);
      v.unmount();
    }
    expect([sectionListPath(parseRoute("#/settings/members")), sectionListPath(parseRoute("#/infra/machines")), sectionListPath(parseRoute("#/app/a1/versions"))]).toEqual([null, null, "apps"]);
  });

  it("maps HTML/502 responses to unavailable, routes signed-in landing, and renders contact fallback with retry", async () => {
    installFetchMock([["/api/v1/meta", () => htmlFallback(200)], ["/api/v1/auth/session", () => htmlFallback(200)]]);
    await expect(fetchMeta({ baseUrl: "" })).rejects.toMatchObject({ name: "ApiFailure", code: "unavailable" });
    await expect(request({ baseUrl: "" }, "/api/v1/auth/session")).rejects.toBeInstanceOf(ApiFailure);
    installFetchMock([["/api/v1/meta", () => new Response("bad gw", { status: 502 })]]);
    await expect(fetchMeta({ baseUrl: "" })).rejects.toMatchObject({ code: "unavailable" });

    window.localStorage.setItem("podgents.sessionToken", "valid-token");
    installFetchMock([
      ["/api/v1/meta", META], ["/api/v1/auth/session", authSession(["collab.topic.message"])],
      ["/events/stream", () => new Response("", { status: 200, headers: { "Content-Type": "text/event-stream" } })],
      ["/topics", []],
    ]);
    const authed = render(<App />);
    await waitFor(() => expect(window.location.hash).toBe("#/topics"));
    expect(screen.queryByTestId("hero-showcase")).toBeNull();
    authed.unmount();

    resetSharedReads();
    window.location.hash = "";
    installFetchMock([["/api/v1/meta", META], ["/api/v1/auth/session", { ...authSession(), workspaces: [] }]]);
    const emptyWs = render(<App />);
    expect(await screen.findByLabelText("名称")).toBeInTheDocument();
    emptyWs.unmount();

    resetSharedReads();
    window.localStorage.removeItem("podgents.sessionToken");
    window.location.hash = "#/login";
    let ready = false;
    installFetchMock([
      ["/api/v1/meta", () => (ready ? jsonResponse(META) : new Response("starting", { status: 503 }))],
      ["/api/v1/auth/login/providers", { providers: ["password"], forgot_password: false, registration: false, oauth: [] }],
    ]);
    render(<App />);
    expect(await screen.findByTestId("server-contact-page")).toBeInTheDocument();
    expect(screen.getAllByText("info@podgents.com").length).toBeGreaterThanOrEqual(1);
    expect(screen.getByText("7 个工作日内响应")).toBeInTheDocument();
    ready = true;
    fireEvent.click(screen.getByRole("button", { name: "重试" }));
    expect(await screen.findByLabelText("邮箱")).toBeInTheDocument();
    expect(screen.queryByTestId("server-contact-page")).toBeNull();
  });
});

// CLI pairing, pagination hooks, elevation cards & connections pane
describe("CLI pairing, pagination hooks, elevation cards, and connections pane", () => {
  const INTENT = { state: "cli-state-1", redirectUri: "http://127.0.0.1:51999/callback", challenge: "A".repeat(43) };

  it("validates CLI pairing intents, loopback/PKCE guards, OAuth redirects, elevation cards, and read-only connections", async () => {
    saveCliPairingIntent(INTENT);
    expect([peekCliPairingIntent(), takeCliPairingIntent(), peekCliPairingIntent()]).toEqual([INTENT, INTENT, null]);
    saveCliPairingIntent(INTENT, Date.now() - 11 * 60 * 1000);
    expect(peekCliPairingIntent()).toBeNull();
    clearCliPairingIntent();
    saveCliPairingIntent({ ...INTENT, redirectUri: "https://evil.example/callback" });
    expect(peekCliPairingIntent()).toBeNull();
    clearCliPairingIntent();
    saveCliPairingIntent({ ...INTENT, challenge: "short" });
    expect(peekCliPairingIntent()).toBeNull();

    expect([
      isLoopbackRedirect("http://127.0.0.1:41234/callback"), isLoopbackRedirect("http://[::1]:41234/callback"),
      isLoopbackRedirect("https://127.0.0.1:41234/callback"), isLoopbackRedirect("http://127.0.0.1:41234/steal"),
      isLoopbackRedirect("http://127.0.0.1:41234/callback?next=evil"), isLoopbackRedirect("http://evil.example.com:41234/callback"),
      isLoopbackRedirect("http://127.0.0.1/callback"),
    ]).toEqual([true, true, false, false, false, false, false]);
    expect([isPKCEChallenge("a".repeat(43)), isPKCEChallenge("a".repeat(42)), isPKCEChallenge("a".repeat(43) + "=")]).toEqual([true, false, false]);
    expect(new URL(pairingCallbackUrl("http://127.0.0.1:4321/callback", "s1", "c1")).search).toBe("?state=s1&code=c1");
    expect(cliLoginRoute(INTENT)).toContain("state=cli-state-1");

    installFetchMock([
      ["POST /api/v1/auth/login", { token: "session-token", expires_at: "2026-11-06T00:00:00Z" }],
      ["/api/v1/auth/session", authSession([])],
      ["/connections", [{ id: "c1", kind: "git", name: "主仓库", endpoint: "https://git.example.com", secret_configured: true, secret_version: 2, created_at: "2026-11-01T00:00:00Z", updated_at: "2026-11-01T00:00:00Z", version: 2 }]],
    ]);
    window.sessionStorage.setItem("podgents.oauthState", JSON.stringify({ provider: "github", state: "oauth-state" }));
    saveCliPairingIntent(INTENT);
    const cb1 = renderApp(<OAuthCallbackPage baseUrl="" provider="github" code="oauth-code" state="oauth-state" />, { locale: "zh-CN" });
    await waitFor(() => expect(window.location.hash).toContain("#/cli-login?"));
    expect(window.location.hash).not.toContain("oauth-code");
    expect(peekCliPairingIntent()).toBeNull();
    cb1.unmount();

    window.location.hash = "";
    window.sessionStorage.setItem("podgents.oauthState", JSON.stringify({ provider: "github", state: "oauth-state" }));
    const cb2 = renderApp(<OAuthCallbackPage baseUrl="" provider="github" code="oauth-code" state="oauth-state" />, { locale: "zh-CN" });
    await waitFor(() => expect(window.location.hash).toBe("#/topics"));
    cb2.unmount();

    const baseOp: Operation = { id: "op-1", run_id: "run-1", permission_point: "infra.cluster.create", state: "requested", expires_at: "2026-11-05T11:00:00Z" };
    const elevCases: Array<[Partial<Operation>, string, string?]> = [
      [{ can_decide: false, decision_blocked_reason: "role_insufficient" }, "需要更高角色才能批准", "同意本次"],
      [{ can_decide: false, decision_blocked_reason: "brand_new_reason" }, "此刻不能处理这次申请", "brand_new_reason"],
      [{}, "同意本次"],
    ];
    for (const [over, shown, hidden] of elevCases) {
      const v = renderApp(<ElevationCard operation={{ ...baseOp, ...over }} agentName="Bot" onDecide={vi.fn()} />, { locale: "zh-CN", withSession: false });
      expect(screen.getByText(shown)).toBeInTheDocument();
      if (hidden) expect(screen.queryByText(hidden)).toBeNull();
      v.unmount();
    }

    window.localStorage.setItem("podgents.sessionToken", "tok");
    renderApp(<ConnectionsPane />, { locale: "zh-CN" });
    expect(await screen.findByText("主仓库")).toBeInTheDocument();
    expect(screen.queryByText("新建连接")).toBeNull();
    expect(screen.getByText("已配置")).toBeInTheDocument();
  });

  it("keeps topic list cursor across reload, backfills message gaps, and falls back in usePagedList", async () => {
    const net = installFetchMock([[
      /\/topics(\?|$)/,
      (call) => {
        const q = new URL(call.url, "http://api.test").searchParams;
        if (q.get("running") === "true") return jsonResponse({ items: [makeTopic({ id: "running-1" })], has_more: false });
        const cur = q.get("cursor");
        if (!cur) return jsonResponse({ items: [makeTopic({ id: "t1" }), makeTopic({ id: "t2" })], has_more: true, next_cursor: "c1" });
        if (cur === "c1") return jsonResponse({ items: [makeTopic({ id: "t3" })], has_more: true, next_cursor: "c2" });
        return jsonResponse({ items: [makeTopic({ id: "t4" })], has_more: false, next_cursor: null });
      },
    ]]);
    const list = renderHook(({ running }) => useTopicList(TEST_CONFIG, [], 0, { running }), { initialProps: { running: false } });
    await waitFor(() => expect(list.result.current.topics).toHaveLength(2));
    await act(async () => { await list.result.current.loadMore(); });
    await waitFor(() => expect(list.result.current.topics).toHaveLength(3));
    await act(async () => { await list.result.current.reload(); });
    const mark = net.calls.length;
    await act(async () => { await list.result.current.loadMore(); });
    expect(net.calls.slice(mark).some((c) => c.url.includes("cursor=c2"))).toBe(true);
    list.rerender({ running: true });
    await waitFor(() => expect(list.result.current.topics.map((t) => t.id)).toEqual(["running-1"]));
    list.unmount();

    let watermark = 250;
    installFetchMock([
      [/\/topics\/t1\/messages/, (call) => {
        const q = new URL(call.url, "http://api.test").searchParams;
        const after = Number(q.get("after_sequence") ?? 0);
        const end = Math.min(after + Number(q.get("limit") ?? 100), watermark);
        return jsonResponse({ items: Array.from({ length: Math.max(0, end - after) }, (_, i) => makeMessage({ id: `m-${after + 1 + i}`, sequence: after + 1 + i })), has_more: end < watermark, after_sequence: after });
      }],
      [/\/topics\/t1\/(work-items|runs|operations)/, []],
      [/\/topics\/t1$/, () => jsonResponse(makeTopic({ id: "t1", watermark }))],
    ]);
    const conv = renderHook(() => useConversation(TEST_CONFIG, "t1", { events: [], cursor: 0, status: "open", attempts: 0, resetReason: null }));
    await waitFor(() => expect(conv.result.current.messages).toHaveLength(100));
    expect([conv.result.current.messages[0]?.sequence, conv.result.current.hasEarlier]).toEqual([151, true]);
    await act(async () => { await conv.result.current.actions.loadEarlier(); });
    expect(conv.result.current.messages).toHaveLength(200);
    watermark = 1350;
    await act(async () => { await conv.result.current.actions.sync("delta"); });
    await waitFor(() => expect(conv.result.current.messages.at(-1)?.sequence).toBe(1350));
    conv.unmount();

    const p1 = renderHook(() => usePagedList<number>("u", async (w) => ({ data: Array.from({ length: w.limit !== undefined ? 50 : 120 }, (_, i) => i), page: { hasMore: false, nextCursor: null, declared: false } })));
    await waitFor(() => expect(p1.result.current.loading).toBe(false));
    expect(p1.result.current.items).toHaveLength(120);
    p1.unmount();

    const p2 = renderHook(() => usePagedList<number>("d", async (w) => w.cursor ? { data: [3], page: { hasMore: false, nextCursor: null, declared: true, counts: { all: 7, mine: 3 } } } : { data: [1, 2], page: { hasMore: true, nextCursor: "c1", declared: true, counts: { all: 7, mine: 3 } } }));
    await waitFor(() => expect(p2.result.current.counts).toEqual({ all: 7, mine: 3 }));
    await act(async () => { p2.result.current.loadMore(); });
    await waitFor(() => expect(p2.result.current.items).toEqual([1, 2, 3]));
    expect(p2.result.current.hasMore).toBe(false);
  });
});

// Personal permission grants & onboarding
describe("personal permission grants and onboarding", () => {
  const GRANTABLE = PERMISSION_ITEMS.filter((i) => !i.point.startsWith("workspace.")).map((i) => i.point);

  it("edits, discards, clears, saves personal grants, and locks unusable agents", async () => {
    window.localStorage.setItem("podgents.sessionToken", "tok");
    const net = installFetchMock([
      ["/api/v1/auth/session", authSession()],
      ["PUT /api/v1/workspaces/ws-1/agents/agent-1/permissions", (call) => jsonResponse(call.body)],
    ]);
    const agent = makeAgent({ id: "agent-1", my_permission_points: ["app.release.deploy"], grantable_permission_points: GRANTABLE });
    const onSaved = vi.fn();
    const box = (text: string) => screen.getAllByRole("checkbox").find((el) => el.closest("label")?.textContent?.includes(text))!;

    const view = renderApp(<PermissionGrantPane agent={agent} onSaved={onSaved} />, { locale: "zh-CN" });
    await waitFor(() => expect(screen.getByText("已授权 1 项")).toBeInTheDocument());
    expect(screen.queryByRole("button", { name: "保存" })).toBeNull();
    fireEvent.click(screen.getByRole("button", { name: "全部展开" }));
    expect(box("修改空间设置")).toBeDisabled();
    fireEvent.click(box("重启实例"));
    expect(await screen.findByText("1 项修改未保存")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "放弃" }));
    await waitFor(() => expect(screen.queryByText(/项修改未保存/)).toBeNull());

    fireEvent.click(box("重启实例"));
    fireEvent.click(await screen.findByRole("button", { name: "保存" }));
    await waitFor(() => expect(onSaved).toHaveBeenCalledTimes(1));
    expect(net.calls.find((c) => c.method === "PUT")?.body).toEqual({ permission_points: ["app.release.deploy", "app.instance.restart"] });
    view.unmount();

    const clearView = renderApp(<PermissionGrantPane agent={agent} onSaved={vi.fn()} />, { locale: "zh-CN" });
    await waitFor(() => expect(screen.getByText("已授权 1 项")).toBeInTheDocument());
    fireEvent.click(screen.getByRole("button", { name: "批量清除" }));
    fireEvent.click(await screen.findByRole("button", { name: "保存" }));
    await waitFor(() => expect(net.calls.filter((c) => c.method === "PUT")).toHaveLength(2));
    expect(net.calls.filter((c) => c.method === "PUT").at(-1)?.body).toEqual({ permission_points: [] });
    clearView.unmount();

    renderApp(<PermissionGrantPane agent={{ ...agent, can_use: false, visibility: "private", public: false }} onSaved={vi.fn()} />, { locale: "zh-CN" });
    expect(screen.getByText("你目前不能使用这个智能体，因此没有可设置的个人授权。")).toBeInTheDocument();
    expect(screen.getAllByRole("checkbox").every((el) => (el as HTMLInputElement).disabled)).toBe(true);
  });

  it("maps onboarding routes, enforces overlay Escape guard, manages GuidesPane, and renders WelcomePage progress", async () => {
    expect([
      guideIdForRoute(parseRoute("#/console")), guideIdForRoute(parseRoute("#/topics/plaza")),
      guideIdForRoute(parseRoute("#/topics/new")), guideIdForRoute(parseRoute("#/agents/a1")),
      guideIdForRoute(parseRoute("#/settings/guides")),
    ]).toEqual(["console", "topic-plaza", null, null, null]);
    expect(visiblePageGuides((p) => p === "collab.topic.message").map((g) => g.id)).toEqual(["console", "topics", "topic-plaza", "agents", "settings"]);
    expect(visiblePageGuides(() => true)).toHaveLength(PAGE_GUIDES.length);
    saveOnboardingState("u-a", { enabled: false, seenPages: ["topics"] });
    expect([loadOnboardingState("u-a"), loadOnboardingState("u-b")]).toEqual([{ enabled: false, seenPages: ["topics"] }, { enabled: true, seenPages: [] }]);

    window.localStorage.setItem("podgents.sessionToken", "tok");
    let populated = false;
    installFetchMock([
      ["/api/v1/meta", META], ["/api/v1/auth/session", authSession()],
      ["/model-service", () => jsonResponse(populated ? { api_key_configured: true, models: ["gpt-5"] } : { api_key_configured: false, models: [] })],
      ["/agents", () => jsonResponse(populated ? [makeAgent()] : [])],
      ["/topics", () => jsonResponse({ items: populated ? [makeTopic()] : [], has_more: false })],
      [/\/(machines|skills|work-groups|projects|members|roles)/, []],
    ]);

    const gView = renderApp(<OnboardingProvider userId="u1" route={parseRoute("#/agents")} settleMs={0}><input aria-label="search-box" /><div data-page-scroll="">Agents</div><PageGuideOverlay /></OnboardingProvider>, { locale: "zh-CN" });
    expect(await screen.findByText("管理你的智能体团队")).toBeInTheDocument();
    const box = screen.getByLabelText("search-box");
    box.focus(); fireEvent.keyDown(box, { key: "Escape" });
    expect(screen.getByText("管理你的智能体团队")).toBeInTheDocument();
    box.blur(); fireEvent.keyDown(window, { key: "Escape" });
    await waitFor(() => expect(screen.queryByText("管理你的智能体团队")).toBeNull());
    expect(loadOnboardingState("u1").seenPages).toContain("agents");
    gView.unmount();

    saveOnboardingState("u1", { enabled: true, seenPages: ["agents", "topics"] });
    const gp = renderApp(<OnboardingProvider userId="u1" route={parseRoute("#/settings/guides")} settleMs={0}><GuidesPane /></OnboardingProvider>, { locale: "zh-CN" });
    await waitFor(() => expect(screen.getByText("已完成 2 / 12")).toBeInTheDocument());
    fireEvent.click(screen.getByRole("switch", { name: "首次访问页面时自动引导" }));
    expect(loadOnboardingState("u1").enabled).toBe(false);
    fireEvent.click(screen.getByRole("button", { name: /全部重置/ }));
    expect(loadOnboardingState("u1")).toMatchObject({ enabled: true, seenPages: [] });
    fireEvent.click(screen.getByRole("button", { name: /打开空间引导/ }));
    expect(window.location.hash).toBe("#/welcome");
    gp.unmount();

    for (const [isPop, heading, badge] of [[false, "你好，陈鹏", "0 / 3 已完成"], [true, "空间已就绪", "3 / 3 已完成"]] as const) {
      resetSharedReads();
      populated = isPop;
      const w = renderApp(<WelcomePage />, { locale: "zh-CN" });
      expect(await screen.findByText(heading)).toBeInTheDocument();
      expect(screen.getByText(badge)).toBeInTheDocument();
      w.unmount();
    }
  });
});

// HomePage, CommandPalette & avatars
describe("HomePage, CommandPalette, and avatar workflows", () => {
  it("renders interactive HomePage hero, feature bands, cooperation validation, desktop & social links", () => {
    const plane: Plane = {
      config: { baseUrl: "" }, meta: { meta: null, loading: false, failure: null, reload: vi.fn() },
      stream: { status: "idle", events: [], cursor: 0, heartbeatAt: null, resetReason: null, resetCount: 0, failure: null, attempts: 0, retry: vi.fn() },
      baseUrl: "", connect: vi.fn(), reset: vi.fn(),
    };
    const zh = renderApp(<HomePage plane={plane} />, { locale: "zh-CN" });
    expect(screen.getByRole("heading", { level: 1 })).toHaveTextContent("把 AI 助手，变成并肩交付的团队。");
    const hero = screen.getByTestId("hero-showcase");
    const reply = within(hero).getByPlaceholderText("回复或输入 @ 提及...");
    fireEvent.change(reply, { target: { value: "确认华东节点状态" } });
    fireEvent.submit(reply.closest("form")!);
    expect(within(hero).getByText("确认华东节点状态")).toBeTruthy();
    fireEvent.click(within(hero).getByRole("tab", { name: /话题卡片墙/ }));
    expect(within(hero).getByText("2 运行中")).toBeTruthy();
    fireEvent.click(within(hero).getByRole("tab", { name: /多集群发布/ }));
    expect(within(hero).getByText("cn-hangzhou")).toBeTruthy();

    const features = document.getElementById("features")!;
    fireEvent.click(within(features).getByRole("tab", { name: "智能体与运行时池" }));
    fireEvent.click(within(features).getByRole("button", { name: /\+2 备选/ }));
    expect(within(features).getAllByText("gpt-5.3-codex")).toHaveLength(2);
    expect(screen.getAllByTestId("copy-email-button").length).toBeGreaterThanOrEqual(3);
    fireEvent.click(screen.getByRole("button", { name: /发送合作意向/ }));
    expect(screen.getByRole("alert")).toHaveTextContent("请填写称呼、联系方式与合作需求说明");
    fireEvent.click(within(document.getElementById("self-host")!).getByRole("button", { name: "桌面端" }));
    expect(within(document.getElementById("self-host")!).getByText(/https:\/\/dl\.podgents\.com\/desktop/)).toBeTruthy();
    zh.unmount();

    renderApp(<HomePage plane={plane} />, { locale: "en" });
    const header = document.querySelector("header")!;
    expect(within(header).getByRole("link", { name: "Discord" })).toHaveAttribute("href", "https://discord.gg/pbvfu7vTm");
    expect(within(header).getByRole("link", { name: "X (@usepodgents)" })).toHaveAttribute("href", "https://x.com/usepodgents");
  });

  it("maps CommandPalette objects, searches live workspace with retry, and manages entity & profile avatars", async () => {
    const cmdItems: CommandItem[] = [
      { id: "primary", group: "pages", label: "应用", keywords: ["apps"], run: () => {} },
      { id: "sub", group: "pages", label: "设置 · 技能", keywords: ["skills"], searchOnly: true, run: () => {} },
    ];
    expect(filterCommands(cmdItems, "", (g) => g).map((i) => i.id)).toEqual(["primary"]);
    expect(filterCommands(cmdItems, "设置 skills", (g) => g).map((i) => i.id)).toEqual(["sub"]);
    const kinds: SearchResultItem[] = [
      { id: "t1", kind: "topic", title: "T", path: "topics/t1" }, { id: "a1", kind: "agent", title: "A", path: "agents/a1" },
      { id: "p1", kind: "project", title: "P", path: "projects/p1" }, { id: "app1", kind: "app", title: "App", path: "apps/app1" },
      { id: "g1", kind: "work_group", title: "G", path: "groups/g1" }, { id: "w1", kind: "automation", title: "W", path: "automations/w1" },
      { id: "m1", kind: "machine", title: "M", path: "infra/machines/m1" }, { id: "d1", kind: "dashboard", title: "D", path: "monitoring/dashboards" },
      { id: "sk1", kind: "skill", title: "S", path: "settings/skills" },
    ];
    expect(groupCommands(kinds.map((k) => mapSearchResultToCommand(k, (s) => s))).map((g) => g.group)).toEqual([
      "topics", "agents", "projects", "apps", "groups", "automations", "infra", "monitoring", "resources",
    ]);

    window.localStorage.setItem("podgents.sessionToken", "tok");
    let failSearch = false;
    const sess = authSession(presetPermissionPoints("admin"), true);
    const net = installFetchMock([
      ["/api/v1/auth/session", sess],
      ["PATCH /api/v1/me", (call) => jsonResponse({ ...sess.user, ...(call.body as Record<string, unknown>) })],
      [/\/search/, (call) => {
        if (failSearch) return new Response("err", { status: 500 });
        const q = new URL(call.url, "http://api.test").searchParams.get("q") ?? "";
        return jsonResponse({ query: q, items: q ? [{ id: "app-9", kind: "app", title: "billing-service", path: "apps/app-9" }] : [{ id: "t-1", kind: "topic", title: "Global Search Plan", path: "topics/t-1" }] });
      }],
    ]);
    const onClose = vi.fn();
    const pal = renderApp(<CommandPalette open={true} onClose={onClose} />, { locale: "zh-CN", withCommands: true });
    expect(await screen.findByText("Global Search Plan")).toBeInTheDocument();
    failSearch = true;
    fireEvent.change(screen.getByRole("combobox"), { target: { value: "billing" } });
    expect(await screen.findByText("加载失败")).toBeInTheDocument();
    failSearch = false;
    fireEvent.click(screen.getByText("重试"));
    expect(await screen.findByText("billing-service")).toBeInTheDocument();
    fireEvent.click(screen.getByText("billing-service"));
    expect(onClose).toHaveBeenCalled();
    expect(window.location.hash).toBe("#/apps/app-9");
    pal.unmount();

    expect([
      parseAvatar("").source, parseAvatar("set:app:app-09-auth").source, parseAvatar(iconAvatar("not-an-icon")).source,
      avatarPresets().length, isValidEmoji("🌱"), isValidEmoji("👨‍👩‍👧‍👦"), isValidEmoji("hello"),
    ]).toEqual(["none", "none", "none", 96, true, true, false]);
    expect(parseAvatar(presetAvatar("agent-03-glasses-sky"))).toEqual({ source: "set", preset: "agent-03-glasses-sky" });
    expect(parseAvatar("upload:2F1D7C4E-1111-2222-3333-444455556666")).toEqual({ source: "upload", fileId: "2f1d7c4e-1111-2222-3333-444455556666" });

    const ent = renderApp(<><EntityAvatar value={presetAvatar("group-02-trio-terra")} name="群" fallback={<GroupMark />} /><UserAvatar name="陈鹏" avatar="upload:2f1d7c4e-1111-2222-3333-444455556666" /></>, { locale: "zh-CN" });
    expect(ent.container.querySelector("img")?.getAttribute("src")).toBe("/avatars/group/group-02-trio-terra.svg");
    expect(ent.container.textContent).toContain("陈");
    ent.unmount();

    const onChange = vi.fn();
    const picker = renderApp(<AvatarPicker value={iconAvatar("crown")} name="应用" fallback={<ProjectMark id="a1" />} onChange={onChange} />, { locale: "zh-CN" });
    fireEvent.click(screen.getByRole("button", { name: "更换头像" }));
    fireEvent.click(screen.getByRole("button", { name: "恢复默认" }));
    expect(onChange).toHaveBeenCalledWith("");
    fireEvent.click(screen.getByRole("radio", { name: "Emoji" }));
    fireEvent.change(screen.getByPlaceholderText("搜索 emoji"), { target: { value: "猫" } });
    fireEvent.click(screen.getByRole("button", { name: "猫脸" }));
    expect(onChange).toHaveBeenCalledWith(emojiAvatar("🐱"));
    fireEvent.click(screen.getByRole("radio", { name: "上传" }));
    fireEvent.change(document.querySelector("input[type='file']")!, { target: { files: [new File(["txt"], "a.txt", { type: "text/plain" })] } });
    expect(screen.getByText("请选择图片文件")).toBeInTheDocument();
    picker.unmount();

    renderApp(<PreferencesPane />, { locale: "zh-CN" });
    await waitFor(() => expect(screen.getByDisplayValue("陈鹏")).toBeInTheDocument());
    expect(screen.getByRole("button", { name: "保存" })).toBeDisabled();
    fireEvent.click(screen.getByRole("button", { name: "添加头像" }));
    fireEvent.click(screen.getByRole("button", { name: "圆球天线 · 陶土橙" }));
    fireEvent.click(screen.getByRole("button", { name: "保存" }));
    await waitFor(() => expect(net.calls.some((c) => c.method === "PATCH")).toBe(true));
    expect(net.calls.find((c) => c.method === "PATCH")?.body).toEqual({ display_name: "陈鹏", avatar: "set:agent:agent-01-ball-terra" });
  });
});
