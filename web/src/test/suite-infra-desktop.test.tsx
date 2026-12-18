import { useState } from "react";
import { act, cleanup, fireEvent, screen, waitFor } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { toast as sonnerToast } from "sonner";

import { AgentBasicFields } from "@/components/agents/AgentBasicFields";
import { applyDraftPatch, countChanges, createRuntimeSlotDraft, draftFrom, emptyDraft, toAgentWrite } from "@/components/agents/draft";
import { formatLaunchArgs, launchArgsIssue, parseLaunchArgs } from "@/components/agents/launchArgs";
import { activeMachines, agentRuntimeLabel, installedTools } from "@/components/agents/runtime";
import { RuntimePoolSection } from "@/components/agents/RuntimePoolEditor";
import { DestroyClusterDialog, RotateCredentialDialog } from "@/components/infra/ClusterActions";
import { AdoptClusterDialog } from "@/components/infra/ClusterDialogs";
import { ClusterList } from "@/components/infra/ClusterList";
import { ConnectMachineDialog } from "@/components/infra/ConnectMachineDialog";
import { isAtLeast, isBelow, machineVersionBadge, managesOwnDaemon } from "@/components/infra/DaemonUpdate";
import { IngressCard } from "@/components/infra/IngressCard";
import { decodeBase64Utf8, ResourceInspectorSheet } from "@/components/infra/kube/ResourceInspectorSheet";
import { MachineDetailPage, MachineRenameDialog } from "@/components/infra/MachineDetail";
import { MachineTable } from "@/components/infra/MachineTable";
import { formatBytes, formatCountdown, formatMillicores, InfraError, OperationProgress } from "@/components/infra/shared";
import { VirtualDesktopPoolCard } from "@/components/infra/VirtualDesktopPoolCard";
import { QuotaCompactStrip, QuotaWindowGrid } from "@/components/quota/QuotaSummary";
import { DesktopPane } from "@/components/settings/DesktopPane";
import { NotificationsPane } from "@/components/settings/NotificationsPane";
import { VirtualDesktopCard } from "@/components/settings/VirtualDesktopCard";
import { DesktopDownloadModal } from "@/components/shell/DesktopDownloadModal";
import { resolveLiveStageTarget } from "@/components/shell/DesktopLiveStageHost";
import { DesktopPermissionHost } from "@/components/shell/DesktopPermissionHost";
import { DesktopRuntimeSync } from "@/components/shell/DesktopRuntimeSync";
import { DesktopUpdateHost } from "@/components/shell/DesktopUpdateHost";
import { QuotaOverviewCard } from "@/components/stats/QuotaOverviewCard";
import { TerminalSheet } from "@/components/terminal/TerminalSheet";
import { TooltipProvider } from "@/components/ui/tooltip";
import type { MachineTool, ToolQuota } from "@/lib/catalog";
import type { AppUpdateState, DesktopPermissionsSnapshot, DesktopVirtualDesktopBridge, LocalRuntimeStatus, VirtualDesktopStatus } from "@/lib/desktop";
import { detectSystemSync, pickRecommendedPackage } from "@/lib/desktopPlatform";
import { clearDesktopReleaseCache } from "@/lib/desktopRelease";
import { ApiFailure } from "@/lib/errors";
import { isOperationTerminal, type Certificate, type Cluster, type Environment, type IngressRoute } from "@/lib/infra";
import { installFailureReasonKey, installPhase } from "@/lib/installSession";
import { parseRoute } from "@/lib/router";
import { useSession } from "@/lib/session";
import { isBotRemoteVirtualDesktopMode, type MachineVirtualDesktopPool } from "@/lib/vdesktop";
import { describeWork } from "@/lib/workQueue";
import { makeAgent, makeMachine, TEST_CONFIG, TEST_NOW } from "@/test/fixtures";
import { apiErrorResponse, installFetchMock, jsonResponse, mockClipboard, renderApp } from "@/test/harness";

vi.mock("@xterm/xterm", () => ({
  Terminal: class {
    cols = 100;
    rows = 30;
    loadAddon() {}
    open() {}
    write() {}
    focus() {}
    dispose() {}
    onData() { return { dispose() {} }; }
    onResize() { return { dispose() {} }; }
  },
}));
vi.mock("@xterm/addon-fit", () => ({ FitAddon: class { fit() {} } }));

const SESSION_DATA = {
  user: { id: "u1", email: "alice@example.com", display_name: "Alice", locale: "zh-CN", timezone: "UTC" },
  workspaces: [{
    id: "ws-1", name: "Main", role: "admin",
    permissions: ["*", "infra.read", "infra.cluster.create", "infra.cluster.adopt", "infra.cluster.destroy", "infra.node.manage", "infra.cluster.pod_exec", "infra.ingress.manage", "infra.cert.manage", "infra.runtime.local"],
  }],
};

function seedAuth() {
  localStorage.setItem("podgents.sessionToken", "tok-1");
  localStorage.setItem("podgents.workspaceId", "ws-1");
}

function renderWithTooltips(ui: React.ReactElement, locale: "zh-CN" | "en" = "zh-CN", withSession = true) {
  return renderApp(<TooltipProvider delayDuration={0}>{ui}</TooltipProvider>, { locale, withSession });
}

beforeEach(() => {
  clearDesktopReleaseCache();
  window.location.hash = "";
  localStorage.clear();
});

afterEach(() => {
  sonnerToast.dismiss();
  cleanup();
  clearDesktopReleaseCache();
  delete (window as unknown as Record<string, unknown>).podgentsDesktop;
  vi.useRealTimers();
  vi.unstubAllGlobals();
  vi.restoreAllMocks();
  localStorage.clear();
});

describe("Cluster 1: Infra routing, clusters, ingress, and Kubernetes inspector", () => {
  it("parses infra routes, formats shared metrics/countdowns, and renders OperationProgress & InfraError", () => {
    expect(parseRoute("#/infra")).toEqual({ name: "infra", tab: "machines" });
    expect(parseRoute("#/infra/clusters")).toEqual({ name: "infra", tab: "clusters" });
    expect(parseRoute("#/infra/nodes")).toEqual({ name: "infra", tab: "machines" });
    expect(parseRoute("#/infra/clusters/c-1")).toEqual({ name: "infra", tab: "clusters", id: "c-1" });
    expect([isOperationTerminal("queued"), isOperationTerminal("running"), isOperationTerminal("succeeded"), isOperationTerminal("failed")]).toEqual([false, false, true, true]);
    expect([formatCountdown("2026-11-04T09:59:00Z", new Date("2026-11-04T10:00:00Z").getTime()), formatBytes(null), formatBytes(1024 * 1024), formatMillicores(1500)]).toEqual(["00:00", "—", "1.0 MiB", "1.50"]);
    expect(decodeBase64Utf8(btoa(unescape(encodeURIComponent("配置密钥-🚀"))))).toBe("配置密钥-🚀");

    const onRetry = vi.fn();
    renderWithTooltips(
      <>
        <OperationProgress operation={{ id: "op-1", kind: "cluster.create", state: "failed", progress: 40, attempt: 1, error_message: "ssh timeout", steps: [] } as never} onRetry={onRetry} />
        <InfraError failure={new ApiFailure({ code: "conflict", message_key: "error.conflict", retryable: false, schema_version: "v1", details: { reason: "dependencies_present", detail: "cluster has bound envs", checks: [{ name: "environments", state: "blocked", detail: "remove mappings", items: [{ kind: "environment", id: "e1", name: "staging", state: "active" }] }] } })} />
      </>,
      "en",
      false,
    );
    expect(screen.getByText(/cluster has bound envs/)).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: /Retry/i }));
    expect(onRetry).toHaveBeenCalledTimes(1);
  });

  it("handles ClusterList, Adopt/Rotate/Destroy dialogs, IngressCard retry, and ResourceInspectorSheet", async () => {
    seedAuth();
    let rotatedBody: unknown = null;
    let verifyCount = 0;
    let logsUrl = "";
    installFetchMock([
      [/\/auth\/session/, () => jsonResponse(SESSION_DATA)],
      [/^PUT .*\/clusters\/c-1\/credential/, (call) => { rotatedBody = call.body; return jsonResponse({ id: "c-1", name: "eks-prod", origin: "adopted", state: "ready", version: 2, created_at: TEST_NOW, updated_at: TEST_NOW }); }],
      [/^POST .*\/ing-1\/apply/, () => jsonResponse({ ingress: { id: "ing-1" }, operation: { id: "op-a", kind: "ingress.apply", state: "succeeded", progress: 100, attempt: 1 } })],
      [/^POST .*\/ing-1\/verify/, () => { verifyCount += 1; return apiErrorResponse("unavailable", "error.unavailable", 503, { detail: "probe timed out" }, true); }],
      [/\/k8s\/resource\?kind=namespaces/, () => jsonResponse({ kind: "namespaces", name: "kube-system", yaml: "kind: Namespace", object: { metadata: { name: "kube-system" } }, events: [] })],
      [/\/k8s\/resource\?kind=pods/, () => jsonResponse({ kind: "pods", namespace: "prod", name: "multi-pod", yaml: "kind: Pod", object: { metadata: { name: "multi-pod", namespace: "prod" }, spec: { containers: [{ name: "app" }, { name: "sidecar" }] }, status: { phase: "Running", containerStatuses: [{ name: "app", ready: true }, { name: "sidecar", ready: true }] } }, events: [] })],
      [/\/k8s\/pods\/prod\/multi-pod\/logs/, (call) => { logsUrl = call.url; return jsonResponse({ lines: ["sidecar ok"], truncated: false }); }],
    ]);

    const cluster: Cluster = { id: "c-1", name: "eks-prod", origin: "adopted", distribution: "eks", api_server: "https://eks.example:6443", state: "ready", version: 1, created_at: TEST_NOW, updated_at: TEST_NOW };
    const { unmount: uList } = renderWithTooltips(<ClusterList clusters={[cluster]} environmentNames={new Map()} onChanged={vi.fn()} />, "en", true);
    expect(screen.getByText("eks")).toBeInTheDocument();
    uList();

    const { unmount: uAdopt } = renderWithTooltips(<AdoptClusterDialog open onClose={vi.fn()} onDone={vi.fn()} />, "en", true);
    expect(await screen.findByRole("button", { name: "Adopt and verify" })).toBeDisabled();
    uAdopt();

    const { unmount: uRot } = renderWithTooltips(<RotateCredentialDialog open cluster={cluster} onClose={vi.fn()} onDone={vi.fn()} />, "en", true);
    fireEvent.change(await screen.findByLabelText("Access token"), { target: { value: "new-tok" } });
    fireEvent.change(screen.getByLabelText("CA certificate"), { target: { value: "-----BEGIN CERTIFICATE-----" } });
    fireEvent.click(screen.getByRole("button", { name: "Rotate credential" }));
    await waitFor(() => expect(rotatedBody).toMatchObject({ credential: "new-tok", ca_cert_pem: "-----BEGIN CERTIFICATE-----" }));
    uRot();

    const { rerender: rrDestroy, unmount: uDes } = renderWithTooltips(<DestroyClusterDialog open cluster={cluster} nodes={[]} onClose={vi.fn()} onDone={vi.fn()} />, "en", true);
    const confirmInput = await screen.findByLabelText(/Type the cluster name/);
    fireEvent.change(confirmInput, { target: { value: "eks-prod" } });
    rrDestroy(<TooltipProvider delayDuration={0}><DestroyClusterDialog open cluster={cluster} nodes={[]} onClose={vi.fn()} onDone={vi.fn()} /></TooltipProvider>);
    expect((screen.getByLabelText(/Type the cluster name/) as HTMLInputElement).value).toBe("eks-prod");
    uDes();

    const env: Environment = { id: "e-1", name: "prod", namespace: "ns-prod", clusters: [{ cluster_id: "c-1", cluster_name: "prod-c1", cluster_state: "ready", namespace: "ns-prod", state: "active", created_at: TEST_NOW }], cluster_ids: ["c-1"], version: 1, created_at: TEST_NOW, updated_at: TEST_NOW };
    const cert: Certificate = { id: "cert-1", name: "old-cert", domains: ["app.example.com"], not_after: "2020-01-01T00:00:00Z", state: "expired", private_key_configured: true };
    const route: IngressRoute = {
      id: "ing-1", environment_id: "e-1", host: "app.example.com", path: "/", path_type: "prefix", app_id: "app-1", service_port: 8080, priority: 100, tls: true, certificate_id: "cert-1", certificate: cert, version: 1,
      status: { state: "not_ready", dns: { state: "resolved" }, certificate: { state: "expired" }, gateway: { state: "synced" }, gateway_targets: [{ cluster_id: "c-1", cluster: "prod-c1", namespace: "ns-prod", state: "synced" }], connectivity: { state: "reachable" } },
    } as IngressRoute;
    const onChanged = vi.fn();
    const { unmount: uIng } = renderWithTooltips(<IngressCard route={route} environment={env} certificates={[cert]} onChanged={onChanged} onEdit={vi.fn()} />, "en", true);
    expect(screen.getAllByText("Expired").length).toBeGreaterThan(0);
    fireEvent.click(await screen.findByRole("button", { name: "Apply to clusters" }));
    await waitFor(() => expect(onChanged).toHaveBeenCalled());
    const verifyBtn = screen.getByRole("button", { name: "Verify status" });
    await waitFor(() => expect(verifyBtn).toBeEnabled());
    fireEvent.click(verifyBtn);
    expect(await screen.findByText(/probe timed out/)).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Retry" }));
    await waitFor(() => expect(verifyCount).toBe(2));
    uIng();

    const { unmount: uNs } = renderWithTooltips(<ResourceInspectorSheet clusterId="c-1" target={{ kind: "namespaces", name: "kube-system" }} canManage canReadLogs canPodExec onClose={vi.fn()} onChanged={vi.fn()} onOpenTerminal={vi.fn()} onOpenScale={vi.fn()} onRequestDelete={vi.fn()} onToggleCordon={vi.fn()} />, "en", true);
    await waitFor(() => expect(screen.getAllByText("kube-system").length).toBeGreaterThan(0));
    expect(screen.queryByRole("button", { name: "Delete" })).toBeNull();
    uNs();

    renderWithTooltips(<ResourceInspectorSheet clusterId="c-1" target={{ kind: "pods", namespace: "prod", name: "multi-pod" }} canManage canReadLogs canPodExec onClose={vi.fn()} onChanged={vi.fn()} onOpenTerminal={vi.fn()} onOpenScale={vi.fn()} onRequestDelete={vi.fn()} onToggleCordon={vi.fn()} />, "en", true);
    const logBtns = await screen.findAllByRole("button", { name: "Logs" });
    fireEvent.click(logBtns.at(-1)!);
    await waitFor(() => expect(logsUrl).toContain("container=sidecar"));
  });
});

describe("Cluster 2 & 3: Machines, daemon badges, install session, runtime pool, quota, and terminal", () => {
  it("scopes MachineDetailPage, collapses MachineTable tools, renames machine, and checks daemon/launch helpers", async () => {
    seedAuth();
    let renameBody: unknown = null;
    installFetchMock([
      [/\/auth\/session/, () => jsonResponse(SESSION_DATA)],
      [/^PATCH .*\/machines\/m1/, (call) => { renameBody = call.body; return jsonResponse({ machine_id: "m1", name: "打包机", version: 2 }); }],
    ]);

    expect([isBelow("0.1.2.5", "0.1.2.6"), isAtLeast("0.2.0", "0.1.9"), isBelow("dev", "0.2.0")]).toEqual([true, true, false]);
    expect(machineVersionBadge({ kind: "user", daemon_version: "0.2.0", update_state: "failed", update_error_code: "update_checksum_mismatch", update_capabilities: ["self_update"] } as never, "0.2.0", (k) => k).tone).toBe("err");
    expect([managesOwnDaemon(makeMachine({ kind: "desktop", update_capabilities: ["update-v1"] })), managesOwnDaemon(makeMachine({ kind: "user", update_capabilities: ["update-v1"] }))]).toEqual([false, true]);
    expect(installFailureReasonKey("download_failed")).not.toBe(installFailureReasonKey("unknown_code_xyz"));
    expect([installPhase({ state: "enrolled", machine_id: "m1", machine_state: "online" } as never, true), installPhase({ state: "enrolled", machine_id: "m1", machine_state: "offline" } as never, true)]).toEqual(["connected", "registered"]);
    expect(parseLaunchArgs('--flag "hello world" $HOME/bin').args).toEqual(["--flag", "hello world", "$HOME/bin"]);
    expect(formatLaunchArgs(["--flag", "hello world"])).toBe('--flag "hello world"');
    expect(launchArgsIssue('--unclosed "quote')).toBeTruthy();
    expect(
      describeWork(
        { id: "wi-1", topic_id: "t1", agent_id: "a1", state: "pending", created_at: TEST_NOW, updated_at: TEST_NOW } as never,
        undefined,
        makeAgent({ runtime_kind: "local", runtime: { machine_state: "offline", capabilities: [], blockers: [{ field: "runtime_kind", reason: "local_runtime_offline", detail: "" }] } }),
        undefined,
      ).reasonKey,
    ).toBe("chat.wait.local_offline");

    const tools: MachineTool[] = ["claude-code", "codex", "pi", "gemini", "opencode", "cursor", "aider"].map((t) => ({
      tool: t as MachineTool["tool"], installed: true, version: "1.0.0", version_supported: true, capabilities: [],
    }));
    const m1 = makeMachine({ id: "m1", kind: "user", name: "构建机", daemon_version: "0.1.0", update_capabilities: ["update-v1"], tools, registrations: [{ workspace_id: "ws-1", state: "active" }] });
    const m2 = makeMachine({ id: "m2", name: "备用机", daemon_state: "offline", registrations: [{ workspace_id: "ws-1", state: "revoked" }] });
    expect(installedTools(m1)).toHaveLength(7);
    expect(activeMachines([m1, m2]).map((m) => m.id)).toEqual(["m1"]);
    expect(agentRuntimeLabel(makeAgent({ machine_id: "m1", tool: "pi" }), "构建机", (k) => k)).toContain("构建机");

    const a1 = makeAgent({ id: "agent-1", name: "pi", machine_id: "m1", tool: "pi" });
    const a2 = makeAgent({ id: "agent-2", name: "other-bot", machine_id: "m2", tool: "pi" });
    const { unmount: uTable } = renderWithTooltips(<MachineTable machines={[m1]} agents={[a1]} nodes={[]} updateTarget={{ target_version: "0.2.0", artifact_available: true }} onChanged={vi.fn()} />);
    expect(screen.queryByText("pi")).toBeNull();
    expect(screen.getByRole("link", { name: "查看 pi 详情" })).toHaveAttribute("href", "#/agents/agent-1");
    expect(screen.getByRole("button", { name: "另外 2 个执行工具" })).toBeInTheDocument();
    expect(screen.getByText("可更新到 0.2.0")).toBeInTheDocument();
    uTable();

    const { unmount: uDetail } = renderWithTooltips(<MachineDetailPage machine={{ ...m1, tools: m1.tools.slice(0, 3) }} agents={[a1, a2]} nodes={[]} clusters={[]} onBack={vi.fn()} onChanged={vi.fn()} />);
    expect(screen.getByText("pi")).toBeInTheDocument();
    expect(screen.queryByText("other-bot")).toBeNull();
    uDetail();

    const { unmount: uRen } = renderWithTooltips(<MachineRenameDialog machine={m1} onClose={vi.fn()} onRenamed={vi.fn()} />);
    const input = await screen.findByLabelText("机器名称");
    expect(screen.getByRole("button", { name: "保存" })).toBeDisabled();
    fireEvent.change(input, { target: { value: "  打包机  " } });
    fireEvent.click(screen.getByRole("button", { name: "保存" }));
    await waitFor(() => expect(renameBody).toEqual({ name: "打包机" }));
    uRen();
  });

  it("covers ConnectMachineDialog, AgentBasicFields, RuntimePoolSection, Quota cards, and TerminalSheet", async () => {
    seedAuth();
    const copySpy = mockClipboard();
    const openedUrls: string[] = [];
    vi.stubGlobal("WebSocket", class { static OPEN = 1; readyState = 0; constructor(url: string) { openedUrls.push(url); } send() {} close() {} addEventListener() {} removeEventListener() {} });

    installFetchMock([
      [/\/auth\/session/, () => jsonResponse(SESSION_DATA)],
      [/^POST .*\/machines\/connect-tokens/, () => jsonResponse({ token: "ct-1", expires_at: "2026-12-12T00:00:00Z", session_id: "sess-1", install_command: "curl -fsSL https://podgents.test/install.sh | sh -s -- --token ct-1", installer_url: "https://podgents.test/install.sh", platforms: ["darwin/arm64", "linux/amd64"] })],
      [/^GET .*\/install\/sessions\/sess-1/, () => jsonResponse({ session_id: "sess-1", expires_at: "2026-12-12T00:00:00Z", state: "enrolled", machine_id: "m-new", machine_state: "online", last_seen_at: TEST_NOW, stage: "connected", failure: null })],
      [/^POST .*\/shell\/tickets/, () => jsonResponse({ ticket: "ticket-1", websocket_path: "/api/v1/shell/web" })],
    ]);

    const onConnected = vi.fn();
    const { unmount: uConn } = renderWithTooltips(<ConnectMachineDialog open onClose={vi.fn()} onConnected={onConnected} />);
    const copyBtn = await screen.findByRole("button", { name: "复制指令" }, { timeout: 3000 });
    fireEvent.click(copyBtn);
    await waitFor(() => expect(copySpy).toHaveBeenCalledWith(expect.stringContaining("--token ct-1")));
    await waitFor(() => expect(onConnected).toHaveBeenCalledTimes(1), { timeout: 3000 });
    uConn();

    // Launch args warning, runtime pool backup slot, and quota overview cards.
    const quota: ToolQuota = {
      status: "warning", plan: "max", updated_at: TEST_NOW,
      windows: [{ key: "5h", label: "5h", used_percent: 82, resets_at: TEST_NOW }, { key: "7d", label: "7d", used_percent: 45, resets_at: TEST_NOW }],
      credits: { used_usd: 24.5, limit_usd: 100 },
    } as unknown as ToolQuota;
    const draft = applyDraftPatch(draftFrom(makeAgent()), { launchArgs: '--bad "quote' });
    expect(countChanges(emptyDraft(), draft)).toBeGreaterThan(0);
    expect(toAgentWrite(draft).runtime_kind).toBe("machine");
    const slot = createRuntimeSlotDraft({ machine_id: "m1" });
    expect(slot.machine_id).toBe("m1");

    const { unmount: uPool } = renderWithTooltips(
      <>
        <AgentBasicFields draft={draft} machines={[makeMachine({ id: "m1" })]} errors={{}} onChange={vi.fn()} />
        <RuntimePoolSection pool={draft.runtime_pool} machines={[makeMachine({ id: "m1" })]} onChange={vi.fn()} />
        <QuotaCompactStrip quota={quota} />
        <QuotaWindowGrid quota={quota} />
        <QuotaOverviewCard quotas={{ summary: { total: 2, healthy: 1, warning: 1, exhausted: 0, unavailable: 0, unconfigured: 0 }, machine_quotas: [{ machine_id: "m-1", machine_name: "mac-studio", daemon_state: "online", tool: "claude-code", quota }] } as never} />
      </>,
      "zh-CN",
      true,
    );
    expect(screen.getByText("引号需要成对")).toBeInTheDocument();
    expect(screen.getAllByText("82%").length).toBeGreaterThan(0);
    expect(screen.getByText("运行时与额度概览")).toBeInTheDocument();
    uPool();

    function TermHarness() {
      const [open, setOpen] = useState(false);
      const session = useSession();
      return (
        <>
          <button type="button" onClick={() => setOpen(true)}>open</button>
          <span data-testid="session">{session.config.token ?? "anonymous"}</span>
          <TerminalSheet open={open} onOpenChange={setOpen} target="machine/m1" label="node-1" />
        </>
      );
    }
    renderWithTooltips(<TermHarness />);
    await waitFor(() => expect(screen.getByTestId("session").textContent).toBe("tok-1"));
    fireEvent.click(screen.getByRole("button", { name: "open" }));
    await waitFor(() => expect(openedUrls[0]).toContain("/api/v1/shell/web?ticket=ticket-1"));
  });
});

describe("Cluster 4: Desktop app, permissions, updates, runtime sync, live stage, and virtual desktop", () => {
  it("handles DesktopDownloadModal, DesktopPermissionHost, NotificationsPane, DesktopRuntimeSync, and DesktopUpdateHost", async () => {
    seedAuth();
    expect(detectSystemSync({ userAgent: "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7)", platform: "MacIntel", maxTouchPoints: 0 }).os).toBe("macos");
    expect((pickRecommendedPackage([{ platform: "macos", arch: "arm64", format: "dmg", filename: "PodGents.dmg", size: 1024, download_url: "https://dl/mac.dmg" }] as never, { os: "macos", arch: "arm64" }) as { download_url?: string } | null)?.download_url).toBe("https://dl/mac.dmg");
    expect(resolveLiveStageTarget({ sessionKind: "bot", agentId: "bot-1", topicId: "t-home" } as never, [{ id: "bot-1", bot: { enabled: true, home_topic_id: "t-home" } } as never])).toEqual({ kind: "bot", agentId: "bot-1" });
    expect(isBotRemoteVirtualDesktopMode(false, { available: false, mode: "none", source: "auto", pinned_machine_id: "m-pool-2" } as never)).toBe(true);
    expect(isBotRemoteVirtualDesktopMode(false, { available: true, mode: "local", source: "local", pool_ready: true } as never)).toBe(false);

    installFetchMock([
      [/\/auth\/session/, () => jsonResponse(SESSION_DATA)],
      [/\/api\/v1\/desktop\/release/, () => jsonResponse({ version: "0.4.0", tag: "v0.4.0", source: "github", repo: "podgents/podgents", packages: [{ platform: "macos", arch: "arm64", format: "dmg", filename: "PodGents.dmg", download_url: "https://dl/podgents.dmg", size: 1024 }] })],
      [/\/machines\/local-runtime$/, () => jsonResponse({ state: "active", standalone_machine: { id: "m-sa", name: "mac-cli", daemon_version: "0.2.0", daemon_state: "online" } })],
    ]);

    const { unmount: uDl } = renderWithTooltips(<DesktopDownloadModal open onClose={vi.fn()} />, "zh-CN", false);
    expect(await screen.findByText(/0\.4\.0/)).toBeInTheDocument();
    uDl();

    vi.stubGlobal("isSecureContext", false);
    const { unmount: uNotif } = renderWithTooltips(<NotificationsPane />, "zh-CN", true);
    expect(screen.getByText("需 HTTPS")).toBeInTheDocument();
    uNotif();
    vi.stubGlobal("isSecureContext", true);

    let updateListener: ((s: AppUpdateState) => void) | null = null;
    const keepStandalone = vi.fn(async () => ({ ok: true }));
    const reqPerm = vi.fn(async () => ({ snapshot: permsSnap, needsSettings: false }));
    const completeOnboard = vi.fn(async () => ({ ...permsSnap, onboardingCompleted: true }));
    const permsSnap: DesktopPermissionsSnapshot = {
      platform: "darwin", onboardingCompleted: false,
      items: [
        { id: "notifications", state: "unknown", canRequest: false, canOpenSettings: true, required: false },
        { id: "accessibility", state: "denied", canRequest: true, canOpenSettings: true, required: true },
        { id: "screen_recording", state: "denied", canRequest: true, canOpenSettings: true, required: true },
      ],
    } as unknown as DesktopPermissionsSnapshot;

    (window as unknown as Record<string, unknown>).podgentsDesktop = {
      version: "0.4.0", platform: "darwin", builtinPiVersion: "1.5.0", checkForUpdates: vi.fn(async () => undefined),
      permissions: { status: vi.fn(async () => permsSnap), request: reqPerm, openSettings: vi.fn(), completeOnboarding: completeOnboard, onStatus: vi.fn(() => () => {}) },
      localRuntime: {
        status: vi.fn(async (): Promise<LocalRuntimeStatus> => ({ state: "idle", standaloneWorkspaces: [], machineIds: {} } as unknown as LocalRuntimeStatus)),
        enable: vi.fn(async () => ({})), disable: vi.fn(async () => ({})), keepStandalone, stopStandalone: vi.fn(async () => ({ result: "stopped" })),
        onStatus: vi.fn(() => () => {}), settings: vi.fn(async () => ({ capacity: 2, idleTimeoutMinutes: 15, maxRunMinutes: 60 })), saveSettings: vi.fn(async (s) => s),
      },
      updates: {
        state: vi.fn(async (): Promise<AppUpdateState> => ({ phase: "idle", currentVersion: "0.4.0", requestId: 0, manual: false } as AppUpdateState)),
        check: vi.fn(async () => ({})), download: vi.fn(async () => ({})), install: vi.fn(async () => ({})), apply: vi.fn(async () => ({})), cancel: vi.fn(async () => ({})),
        getAutoUpdate: vi.fn(async () => true), setAutoUpdate: vi.fn(async () => true),
        onState: vi.fn((cb: (s: AppUpdateState) => void) => { updateListener = cb; return () => {}; }),
      },
      liveStage: {
        status: vi.fn(async () => ({ enabled: true, visible: false, presentation: "embedded", desktopCursorOverlay: false, supportsDesktopCursorOverlay: false, foregroundApprovalRequired: true, sessions: [] })),
        setEnabled: vi.fn(async () => ({})), setPresentation: vi.fn(async () => ({})), setDesktopCursorOverlay: vi.fn(async () => ({})),
        setForegroundApprovalRequired: vi.fn(async () => ({})), open: vi.fn(async () => ({})), hide: vi.fn(async () => ({})), onStatus: vi.fn(() => () => {}),
      },
      window: { getCloseToBackground: vi.fn(async () => false), setCloseToBackground: vi.fn(async () => true) },
      notifications: { test: vi.fn(async () => ({ ok: true })) },
      onOpenSettings: vi.fn(() => () => {}),
    };

    const { unmount: uPerm } = renderWithTooltips(<DesktopPermissionHost enabled />);
    expect(await screen.findByText("授权本机权限")).toBeInTheDocument();
    expect(screen.getByText("0 / 3 已就绪")).toBeInTheDocument();
    fireEvent.click(screen.getAllByRole("button", { name: "去授权" })[0]!);
    await waitFor(() => expect(reqPerm).toHaveBeenCalled());
    fireEvent.click(screen.getByRole("button", { name: "稍后设置" }));
    await waitFor(() => expect(completeOnboard).toHaveBeenCalled());
    uPerm();

    // Runtime sync conflict dialog when onboarding is done.
    permsSnap.onboardingCompleted = true;
    const { unmount: uSync } = renderWithTooltips(<DesktopRuntimeSync />);
    expect(await screen.findByText("本机已接入独立 Daemon")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "保留独立 Daemon" }));
    await waitFor(() => expect(keepStandalone).toHaveBeenCalledWith("ws-1"));
    uSync();

    // Update host state transitions & DesktopPane settings.
    const { unmount: uUpd } = renderWithTooltips(<DesktopUpdateHost />);
    await waitFor(() => expect(updateListener).not.toBeNull());
    act(() => updateListener?.({ phase: "available", currentVersion: "0.4.0", version: "0.5.0", requestId: 1, manual: true } as AppUpdateState));
    expect(await screen.findByText("发现新版本")).toBeInTheDocument();
    act(() => updateListener?.({ phase: "downloading", currentVersion: "0.4.0", version: "0.5.0", percent: 55, requestId: 1, manual: true } as AppUpdateState));
    expect(screen.getByRole("progressbar")).toHaveAttribute("aria-valuenow", "55");
    act(() => updateListener?.({ phase: "downloaded", currentVersion: "0.4.0", version: "0.5.0", requestId: 1, manual: true } as AppUpdateState));
    expect(screen.getByRole("button", { name: "重启并安装" })).toBeInTheDocument();
    uUpd();

    renderWithTooltips(<DesktopPane />);
    expect(await screen.findByText("内置 Pi")).toBeInTheDocument();
    expect(screen.queryByRole("switch", { name: "主桌面光标" })).toBeNull();
  });

  it("toggles VirtualDesktopCard and updates/upgrades VirtualDesktopPoolCard", async () => {
    let vdStatus: VirtualDesktopStatus = {
      enabled: false, state: "off", backend: "boxlite", preferred_backend: "auto", supported_backends: ["boxlite", "docker"],
      resolution: "1280x800", profile: "standard", idle_sleep_minutes: 30, mount_workspace: true,
    } as unknown as VirtualDesktopStatus;
    const start = vi.fn(async () => { vdStatus = { ...vdStatus, state: "running" }; return vdStatus; });
    const updateConfig = vi.fn(async (patch: Partial<VirtualDesktopStatus>) => { vdStatus = { ...vdStatus, ...patch }; return vdStatus; });
    const bridge = {
      status: vi.fn(async () => vdStatus), updateConfig, start, stop: vi.fn(async () => vdStatus), restart: vi.fn(async () => vdStatus),
      onStatus: vi.fn(() => () => {}),
    } as unknown as DesktopVirtualDesktopBridge;

    const { unmount: uVd } = renderWithTooltips(<VirtualDesktopCard bridge={bridge} />, "zh-CN", false);
    const toggle = await screen.findByRole("switch", { name: "虚拟桌面" });
    fireEvent.click(toggle);
    await waitFor(() => expect(updateConfig).toHaveBeenCalledWith(expect.objectContaining({ enabled: true })));
    await waitFor(() => expect(start).toHaveBeenCalledTimes(1));
    uVd();

    const pool: MachineVirtualDesktopPool = {
      machine_id: "m-pool-1", supported: true, connected: true, latest_image: "ghcr.io/podgents/vdesktop:0.2.0", latest_version: "0.2.0",
      config: { enabled: true, max_instances: 3, revision: 1, image: "ghcr.io/podgents/vdesktop:0.2.0", idle_timeout_seconds: 1800, cpus_per_desktop: 2, memory_mib_per_desktop: 2048, shm_size_mib: 512, pids_limit: 512, resolution: "1280x800" },
      instances: [{ id: "vd-1", machine_id: "m-pool-1", agent_id: "bot-1", agent_name: "OpsBot", state: "running", image: "ghcr.io/podgents/vdesktop:0.1.0", outdated: true, created_at: TEST_NOW }],
    } as unknown as MachineVirtualDesktopPool;

    let putBody: unknown = null;
    let upgradeBody: unknown = null;
    installFetchMock([
      [/^GET .*\/machines\/m-pool-1\/virtual-desktop-pool/, () => jsonResponse(pool)],
      [/^PUT .*\/machines\/m-pool-1\/virtual-desktop-pool/, (call) => { putBody = call.body; return jsonResponse({ ...pool, config: { ...pool.config, max_instances: 5, revision: 2 } }); }],
      [/^POST .*\/virtual-desktops\/vd-1\/upgrade/, (call) => { upgradeBody = call.body; return jsonResponse({ id: "vd-1", state: "running", image: "ghcr.io/podgents/vdesktop:0.2.0" }); }],
    ]);

    renderWithTooltips(
      <VirtualDesktopPoolCard config={TEST_CONFIG} machine={makeMachine({ id: "m-pool-1", os: "linux" })} canEdit initialData={pool} />,
      "zh-CN",
      false,
    );
    fireEvent.change(screen.getByLabelText("最大实例数"), { target: { value: "5" } });
    fireEvent.click(screen.getByRole("button", { name: "保存" }));
    await waitFor(() => expect(putBody).toMatchObject({ max_instances: 5 }));
    fireEvent.click(screen.getByRole("button", { name: "更新全部实例" }));
    await waitFor(() => expect(upgradeBody).toMatchObject({ image: "ghcr.io/podgents/vdesktop:0.2.0" }));
  });
});
