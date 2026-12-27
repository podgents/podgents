import { readFileSync } from "node:fs";
import { resolve } from "node:path";
import { useState } from "react";
import { act, fireEvent, render, renderHook, screen, waitFor, within } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { AgentBasicFields } from "@/components/agents/AgentBasicFields";
import { AgentAvatarStack } from "@/components/agents/AgentMark";
import { emptyDraft } from "@/components/agents/draft";
import { Reasoning, ReasoningTrigger } from "@/components/ai-elements/reasoning";
import { Shimmer } from "@/components/ai-elements/shimmer";
import { AppCreateSheet } from "@/components/apps/AppCreateSheet";
import { BotFloatingStageWindow } from "@/components/bot/BotFloatingStageWindow";
import { AgentCard } from "@/components/console/widgets/AgentWidget";
import { ClusterCard, EnvironmentCard, MachineCard } from "@/components/console/widgets/InfraWidgets";
import { ProjectWidget, WorkGroupWidget } from "@/components/console/widgets/OrgWidgets";
import { TopicWidget } from "@/components/console/widgets/TopicWidget";
import { useAgentDelegation } from "@/components/create/delegation";
import { NodeTable } from "@/components/infra/NodeTable";
import { AuditLogsPane } from "@/components/settings/AuditLogsPane";
import { FieldsPane } from "@/components/settings/FieldsPane";
import { PageScaffold } from "@/components/shell/AppShell";
import { DetailHeader, ModuleCard, ModuleCreateCard, ModulePage, SectionCard } from "@/components/shell/ModulePage";
import { QuotaOverviewCard } from "@/components/stats/QuotaOverviewCard";
import { Composer } from "@/components/topics/Composer";
import { MessageBody } from "@/components/topics/MessageBody";
import { MessageItem } from "@/components/topics/MessageItem";
import { NewTopicDialog } from "@/components/topics/NewTopicDialog";
import { PreviewModal } from "@/components/topics/PreviewModal";
import { TopicConversationPane } from "@/components/topics/TopicConversationPane";
import { TopicStageWindow } from "@/components/topics/TopicStageWindow";
import { ConfirmBlockCard } from "@/components/topics/blocks/ConfirmAndActionsBlocks";
import { useCardGridCanvasEffects } from "@/components/topics/cards/useCardGridCanvasEffects";
import { usePendingCardUpdates } from "@/components/topics/cards/usePendingCardUpdates";
import { useFloatingComposerHeight } from "@/components/topics/conversation/useTopicPaneLayoutEffects";
import { buildDirectory } from "@/components/topics/directory";
import { AutoLoadMore } from "@/components/ui/auto-load-more";
import { Button } from "@/components/ui/button";
import { Checkbox } from "@/components/ui/checkbox";
import { Command, CommandDialog, CommandInput, CommandList } from "@/components/ui/command";
import { Dialog, DialogContent, DialogTitle } from "@/components/ui/dialog";
import { EntityLink } from "@/components/ui/entity-link";
import { FormDisclosure } from "@/components/ui/form-disclosure";
import { FormField } from "@/components/ui/form-field";
import { Menu, MenuItem, MenuLabel } from "@/components/ui/menu";
import { Modal } from "@/components/ui/modal";
import { RichTextInput } from "@/components/ui/rich-text-input";
import { Segmented } from "@/components/ui/segmented";
import { Sheet, SheetContent, SheetTitle } from "@/components/ui/sheet";
import { Sidebar, SidebarMenu, SidebarMenuButton, SidebarMenuItem, SidebarMenuLabel, SidebarProvider, SidebarTrigger, useSidebar } from "@/components/ui/sidebar";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { Tabs, TabsList, TabsTrigger } from "@/components/ui/tabs";
import { useToast } from "@/components/ui/toast";
import type { RemoteStageController } from "@/hooks/useBot";
import { useResource } from "@/hooks/useCatalog";
import type { Plane } from "@/hooks/useControlPlane";
import { MIN_ACTION_MS, MIN_LOADING_MS, useMinimumHeld, useMinimumVisible } from "@/hooks/useMinimumVisible";
import type { Meta } from "@/lib/api";
import type { Project, WorkGroup } from "@/lib/catalog";
import type { TopicResource } from "@/lib/conversation";
import { entityHref, entityPath, runHref } from "@/lib/entityRoutes";
import { I18nProvider } from "@/lib/i18n";
import type { Cluster, ClusterNode, Environment } from "@/lib/infra";
import { objectDetailRoute } from "@/lib/ops";
import { presetPermissionPoints } from "@/lib/permissions";
import { resetSharedReads } from "@/lib/resourceCache";
import { applyRichTextAction } from "@/lib/richText";
import { LoginPage } from "@/pages/LoginPage";
import { RegisterPage } from "@/pages/RegisterPage";
import { ResetPasswordPage } from "@/pages/ResetPasswordPage";
import { makeAgent, makeAttachment, makeMachine, makeMessage, makeSession, makeTopic, makeUser, makeWorkspace } from "@/test/fixtures";
import { apiErrorResponse, installFetchMock, jsonResponse, renderApp } from "@/test/harness";
import { TopicRailHarness } from "@/test/support/TopicRailHarness";
import { editorOf, editorText, setEditorText, typeInto } from "./editor";

vi.mock("@/components/console/ConsoleDataContext", () => ({
  useConsoleData: () => ({
    topics: [], appsById: new Map(), runningTopicsByAgentId: new Map(), threads: {},
    topicsState: { reload: vi.fn() }, refreshThreads: vi.fn(), openNewTopic: vi.fn(),
  }),
}));

const META = {
  version: "0.1.0", product: "podgents", api_version: "v1", schema_version: "v1", instance_mode: "self_hosted",
  locales: ["zh-CN", "en"], default_locale: "en", features: { password_login: true, github_login: false, forgot_password: true },
  support: { min_daemon_version: "1.0.0", min_web_version: "1.0.0", min_kubernetes_version: "1.27" },
  limits: { run_retry_max_attempts: 5, run_heartbeat_timeout_seconds: 45, event_stream_heartbeat_seconds: 15, run_context_budget_tokens: 200000, result_submit_window_hours: 24, log_retention_days: 14, metrics_sample_interval_seconds: 15, event_replay_max: 100, max_upload_bytes: 67108864 },
} as Meta;

const fakePlane = (meta: Meta = META) => ({
  config: { baseUrl: "" }, meta: { meta, loading: false, failure: null, reload: () => {} },
  stream: { status: "idle", events: [], cursor: 0, heartbeatAt: null, resetReason: null, resetCount: 0, failure: null, attempts: 0, retry: () => {} },
  baseUrl: "", connect: async () => meta, reset: () => {},
} as unknown as Plane);

const makeStage = (): RemoteStageController => ({
  supported: true, unsupportedReason: null, active: true, connectionState: "open", streamState: "live",
  sessionName: "bot-a1", machineName: "mac-studio", viewerCount: 1, controller: null, youAreController: false,
  frame: null, frameUrl: "https://example.com", frameTitle: "Example", frameWidth: 1280, frameHeight: 720,
  errorReason: null, controlBusy: false, screenshotBusy: false, acquireControl: vi.fn(), releaseControl: vi.fn(),
  sendInput: vi.fn(), requestScreenshot: vi.fn(), saveScreenshot: vi.fn(async () => "shot.jpg"), reconnect: vi.fn(),
});

const dispatchPointer = (target: EventTarget, type: string, init: { pointerType: string; pointerId: number; clientX: number; clientY: number }) => {
  const evt = new Event(type, { bubbles: true, cancelable: true });
  Object.assign(evt, init);
  fireEvent(target as Element, evt);
};

const touchGesture = (el: Element, id: number, x0: number, y0: number, x1 = x0, y1 = y0) => {
  dispatchPointer(el, "pointerdown", { pointerType: "touch", pointerId: id, clientX: x0, clientY: y0 });
  if (x1 !== x0 || y1 !== y0) dispatchPointer(el, "pointermove", { pointerType: "touch", pointerId: id, clientX: x1, clientY: y1 });
  dispatchPointer(el, "pointerup", { pointerType: "touch", pointerId: id, clientX: x1, clientY: y1 });
  fireEvent.click(el);
};

const withViewport = (width: number, height: number, matchFn: (q: string) => boolean, run: () => void) => {
  const [origW, origH, origMM] = [window.innerWidth, window.innerHeight, window.matchMedia];
  Object.defineProperty(window, "innerWidth", { configurable: true, writable: true, value: width });
  Object.defineProperty(window, "innerHeight", { configurable: true, writable: true, value: height });
  window.matchMedia = ((q: string) => ({
    matches: matchFn(q), media: q, onchange: null,
    addEventListener: () => {}, removeEventListener: () => {}, addListener: () => {}, removeListener: () => {}, dispatchEvent: () => false,
  })) as typeof window.matchMedia;
  try { run(); } finally {
    Object.defineProperty(window, "innerWidth", { configurable: true, writable: true, value: origW });
    Object.defineProperty(window, "innerHeight", { configurable: true, writable: true, value: origH });
    window.matchMedia = origMM;
  }
};

beforeEach(() => {
  resetSharedReads();
  window.localStorage.setItem("podgents.locale", "zh-CN");
});

afterEach(() => {
  vi.useRealTimers();
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
  delete (window as Window & { podgentsDesktop?: unknown }).podgentsDesktop;
});

// Auth pages, modal focus trap & UI primitives
describe("auth forms, modal accessibility, and UI primitives", () => {
  it("traps focus in Modal, returns focus on Escape, and verifies Segmented, Checkbox, Menu, and Toast", async () => {
    function Harness() {
      const [open, setOpen] = useState(false);
      const [seg, setSeg] = useState<"a" | "b">("a");
      const [chk, setChk] = useState<boolean | "indeterminate">("indeterminate");
      const { toast } = useToast();
      return (
        <div>
          <Button onClick={() => setOpen(true)}>打开</Button>
          <Modal open={open} onClose={() => setOpen(false)} title="邀请成员" footer={<button type="button">提交</button>}><input aria-label="邮箱" /></Modal>
          <Segmented value={seg} label="模式" options={[{ value: "a", label: "指定发言" }, { value: "b", label: "自由发言" }]} onValueChange={setSeg} />
          <Checkbox aria-label="全选" checked={chk} onCheckedChange={setChk} />
          <Menu trigger={({ open: o }) => <button type="button" aria-expanded={o}>更多</button>}>
            {({ close }) => (<><MenuLabel>操作</MenuLabel><MenuItem onSelect={close}>编辑</MenuItem></>)}
          </Menu>
          <button type="button" onClick={() => toast("已保存")}>提示</button>
        </div>
      );
    }

    renderApp(<Harness />, { locale: "zh-CN", withSession: false, withSidebar: true });
    expect(document.querySelector(".group\\/sidebar-wrapper")).toBeTruthy();

    const trigger = screen.getByRole("button", { name: "打开" });
    trigger.focus();
    fireEvent.click(trigger);
    const dialog = await screen.findByRole("dialog");
    await waitFor(() => expect(dialog.contains(document.activeElement)).toBe(true));
    const focusables = [...dialog.querySelectorAll<HTMLElement>("input, button")];
    focusables.at(-1)!.focus();
    fireEvent.keyDown(document, { key: "Tab" });
    expect(dialog.contains(document.activeElement)).toBe(true);
    fireEvent.keyDown(document, { key: "Escape" });
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    expect(document.activeElement).toBe(trigger);

    const box = screen.getByRole("checkbox", { name: "全选" });
    expect(box).toHaveAttribute("data-state", "indeterminate");
    fireEvent.click(box);
    await waitFor(() => expect(box).toHaveAttribute("data-state", "checked"));
    fireEvent.click(screen.getByRole("radio", { name: "自由发言" }));
    await waitFor(() => expect(screen.getByRole("radio", { name: "自由发言" })).toBeChecked());
    const more = screen.getByRole("button", { name: "更多" });
    more.focus();
    fireEvent.keyDown(more, { key: "Enter" });
    fireEvent.keyDown(await screen.findByRole("menuitem", { name: "编辑" }), { key: "Escape" });
    await waitFor(() => expect(screen.queryByRole("menuitem", { name: "编辑" })).toBeNull());
    expect(() => fireEvent.click(screen.getByRole("button", { name: "提示" }))).not.toThrow();
  });

  it("handles LoginPage errors, password toggle, email code, Google OAuth, forgot password, desktop release, Register & ResetPassword", async () => {
    let forgotUnsupported = false;
    const net = installFetchMock([
      ["/auth/login/providers", {
        providers: ["password", "email", "google"], forgot_password: true, registration: true,
        oauth: [{ provider: "google", authorize_url: "https://accounts.google.com/o/oauth2/v2/auth", client_id: "cid", scopes: ["openid"], redirect_path: "/login/oauth/google" }],
      }],
      ["/auth/email/code", jsonResponse({ accepted: true, expires_in_seconds: 600, resend_after_seconds: 60 }, 202)],
      ["/auth/password/forgot", () => forgotUnsupported ? apiErrorResponse("unsupported", "error.unsupported", 422, { reason: "email_not_configured" }) : jsonResponse({ accepted: true }, 202)],
      ["/auth/login", (c) => (c.body as Record<string, string>).provider === "email"
        ? jsonResponse({ token: "ts_code", expires_at: "2099-01-01T00:00:00Z", user: makeUser({ locale: "zh-CN" }) })
        : apiErrorResponse("invalid_credentials", "error.invalid_credentials", 401, { reason: "password_mismatch" })],
      ["/auth/session", apiErrorResponse("unauthorized", "error.unauthorized", 401)],
      ["/api/v1/desktop/release", { version: "0.1.0-6", source: "github", repo: "podgents/podgents", packages: [{ platform: "windows", arch: "x64", format: "exe", filename: "PodGents.exe", size: 100, download_url: "https://example.com/a.exe" }] }],
    ]);

    const loginView = renderApp(<LoginPage plane={fakePlane({ ...META, desktop_download_url: "https://example.com/releases" })} />, { locale: "zh-CN" });
    expect(await screen.findByRole("button", { name: "Google" })).toBeTruthy();

    const pwd = screen.getByLabelText("密码") as HTMLInputElement;
    fireEvent.click(screen.getByRole("button", { name: "显示密码" }));
    expect(pwd.type).toBe("text");
    expect(screen.getByRole("button", { name: "隐藏密码" })).toHaveAttribute("aria-pressed", "true");
    fireEvent.change(screen.getByLabelText("邮箱"), { target: { value: "lin@example.com" } });
    fireEvent.change(pwd, { target: { value: "secret" } });
    fireEvent.click(screen.getAllByRole("button", { name: "登录" })[0]!);
    expect((await screen.findByRole("alert")).textContent).toContain("invalid_credentials");
    expect((screen.getByLabelText("邮箱") as HTMLInputElement).value).toBe("lin@example.com");

    const checkForgot = async (expected: RegExp) => {
      const v = renderApp(<LoginPage plane={fakePlane({ ...META, desktop_download_url: "https://example.com/releases" })} />, { locale: "zh-CN" });
      fireEvent.click(await screen.findByRole("button", { name: "忘记密码？" }));
      const dlg = await screen.findByRole("dialog");
      fireEvent.change(within(dlg).getByLabelText("邮箱"), { target: { value: "lin@example.com" } });
      fireEvent.click(within(dlg).getByRole("button", { name: "发送链接" }));
      expect(await within(dlg).findByText(expected)).toBeTruthy();
      v.unmount();
    };
    loginView.unmount();
    await checkForgot(/重置链接已发送/);
    forgotUnsupported = true;
    await checkForgot(/未配置邮件通道/);

    const login2 = renderApp(<LoginPage plane={fakePlane({ ...META, desktop_download_url: "https://example.com/releases" })} />, { locale: "zh-CN" });
    fireEvent.click(await screen.findByRole("button", { name: "下载桌面端" }));
    const dlDlg = await screen.findByRole("dialog");
    expect(await within(dlDlg).findByText("Windows")).toBeTruthy();
    fireEvent.click(within(dlDlg).getAllByRole("button", { name: "关闭" })[0]!);
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    fireEvent.click(screen.getByRole("radio", { name: "验证码" }));
    fireEvent.change(screen.getByLabelText("邮箱"), { target: { value: "lin@example.com" } });
    fireEvent.click(screen.getByRole("button", { name: "发送验证码" }));
    expect(await screen.findByText(/验证码已发送/)).toBeTruthy();
    fireEvent.change(screen.getByLabelText("验证码"), { target: { value: "123456" } });
    fireEvent.click(screen.getByRole("button", { name: "登录 / 注册" }));
    await waitFor(() => expect(net.calls.some((c) => c.url.endsWith("/auth/login") && (c.body as Record<string, string>)?.code === "123456")).toBe(true));
    login2.unmount();

    (window as Window & { podgentsDesktop?: unknown }).podgentsDesktop = { version: "0.1.0", platform: "darwin", checkForUpdates: async () => {} };
    const desk = renderApp(<LoginPage plane={fakePlane()} />, { locale: "zh-CN" });
    expect([Boolean(screen.getByText("桌面端 v0.1.0")), screen.queryByRole("button", { name: "下载桌面端" })]).toEqual([true, null]);
    desk.unmount();

    const reg = renderApp(<RegisterPage plane={fakePlane()} />, { locale: "zh-CN" });
    fireEvent.click(await screen.findByRole("radio", { name: "验证码" }));
    expect(screen.getByRole("button", { name: "发送验证码" })).toBeInTheDocument();
    fireEvent.click(screen.getByRole("radio", { name: "密码" }));
    fireEvent.click(screen.getByRole("button", { name: "创建账号" }));
    expect(await screen.findByText("请填写工作空间名称。")).toBeInTheDocument();
    reg.unmount();

    renderApp(<ResetPasswordPage baseUrl="" token="tok-1" />, { locale: "zh-CN" });
    fireEvent.change(screen.getByLabelText("新密码"), { target: { value: "password-123" } });
    fireEvent.change(screen.getByLabelText("确认新密码"), { target: { value: "password-456" } });
    fireEvent.click(screen.getByRole("button", { name: "保存新密码" }));
    expect(await screen.findByText("两次输入的密码不一致。")).toBeInTheDocument();
  });
});

// FormDisclosure, AutoLoadMore, useMinimumVisible & Shimmer
describe("form disclosure, auto-load-more, minimum visibility, and shimmer", () => {
  it("collapses secondary fields in forms and delegates creation to an agent", async () => {
    const disc = renderApp(<FormDisclosure label="更多设置" summary="公开 · 定向"><button type="button">内部动作</button></FormDisclosure>, { locale: "zh-CN", withSession: false });
    const trig = screen.getByRole("button", { name: /更多设置/ });
    expect([trig.getAttribute("aria-expanded"), document.getElementById(trig.getAttribute("aria-controls") ?? "")?.hasAttribute("inert")]).toEqual(["false", true]);
    fireEvent.click(trig);
    await waitFor(() => expect(trig).toHaveAttribute("aria-expanded", "true"));
    disc.unmount();

    window.localStorage.setItem("podgents.sessionToken", "tok");
    const net = installFetchMock([
      ["/api/v1/auth/session", makeSession({ user: makeUser({ locale: "zh-CN" }), workspaces: [makeWorkspace({ id: "ws-1" })] })],
      ["POST /api/v1/workspaces/ws-1/topics", { id: "topic-9" }],
      ["/agents", [makeAgent({ id: "agent-9", name: "开发助手" })]],
      [/\/(members|connections|projects)/, []],
    ]);

    const topicDlg = renderApp(<NewTopicDialog open config={{ baseUrl: "", token: "t", workspaceId: "ws-1" }} currentUserId="u1" agents={[]} members={[]} groups={[]} projects={[]} onClose={() => {}} onCreated={() => {}} />, { locale: "zh-CN" });
    const labels = [...document.querySelectorAll("label")].map((n) => n.textContent?.trim() ?? "");
    expect(labels.filter((l) => l.includes("必填"))).toHaveLength(1);
    expect(labels.some((l) => l.startsWith("标题"))).toBe(false);
    topicDlg.unmount();

    const onChange = vi.fn();
    const machine = makeMachine({ id: "m1", tools: [{ tool: "claude-code", installed: true, version: "2.1", authenticated: true, capabilities: [], models: [] }] });
    const basic = renderApp(<AgentBasicFields layout="create" draft={{ ...emptyDraft(), machine_id: "m1", name: "" }} machines={[machine]} errors={{}} onChange={onChange} />, { locale: "zh-CN" });
    fireEvent.change(screen.getByLabelText("职责"), { target: { value: "负责结算链路" } });
    fireEvent.click(screen.getByRole("button", { name: /更多设置/ }));
    fireEvent.change(await screen.findByLabelText("工作目录"), { target: { value: "workspaces/pay" } });
    expect(onChange).toHaveBeenCalledWith({ description: "负责结算链路" });
    expect(onChange).toHaveBeenCalledWith({ work_dir: "workspaces/pay" });
    basic.unmount();

    const sheet = renderApp(<AppCreateSheet open onClose={() => {}} onSaved={() => {}} />, { locale: "zh-CN" });
    expect(screen.getByLabelText("仓库地址")).toBeTruthy();
    fireEvent.click(screen.getByRole("radio", { name: /镜像/ }));
    expect(screen.getByLabelText("镜像引用")).toBeTruthy();
    expect(screen.queryByLabelText("仓库地址")).toBeNull();
    sheet.unmount();

    const agent9 = makeAgent({ id: "agent-9", name: "开发助手" });
    function DelegateHarness() {
      const s = useAgentDelegation();
      return (
        <div>
          <button type="button" onClick={() => { s.choose(agent9); s.setBrief("要一个结算 API"); }}>prep</button>
          <button type="button" onClick={() => void s.submit({ kind: "app", title: "新建应用：checkout", fields: [{ label: "名称", value: "checkout" }, { label: "说明", value: "" }] })}>go</button>
        </div>
      );
    }
    renderApp(<DelegateHarness />, { locale: "zh-CN" });
    await waitFor(() => expect(net.calls.some((c) => c.url.includes("/auth/session"))).toBe(true));
    fireEvent.click(screen.getByRole("button", { name: "prep" }));
    fireEvent.click(screen.getByRole("button", { name: "go" }));
    await waitFor(() => expect(net.calls.some((c) => c.method === "POST" && c.url.includes("/topics"))).toBe(true));
    const body = net.calls.find((c) => c.method === "POST" && c.url.includes("/topics"))!.body as Record<string, unknown>;
    expect(body).toMatchObject({ title: "新建应用：checkout", mode: "directed", participants: [{ kind: "agent", id: "agent-9" }] });
    expect((body.first_message as { body: string }).body).not.toContain("说明：");
    await waitFor(() => expect(window.location.hash).toBe("#/topics/topic-9"));
  });

  it("handles AutoLoadMore bursts, useMinimumVisible/useMinimumHeld/useResource timers, and Shimmer keyframes", async () => {
    const loadMore = vi.fn();
    class ObsStub {
      static inst: ObsStub;
      targets = new Set<Element>();
      constructor(readonly cb: IntersectionObserverCallback) { ObsStub.inst = this; }
      observe(el: Element) { this.targets.add(el); }
      unobserve(el: Element) { this.targets.delete(el); }
      disconnect() { this.targets.clear(); }
      takeRecords() { return []; }
      enter() { this.cb([...this.targets].map((target) => ({ target, isIntersecting: true }) as IntersectionObserverEntry), this as unknown as IntersectionObserver); }
    }
    vi.stubGlobal("IntersectionObserver", ObsStub);
    const { container, rerender } = renderApp(<AutoLoadMore hasMore loading={false} onLoadMore={loadMore} />, { locale: "zh-CN", withSession: false });
    act(() => { ObsStub.inst.enter(); ObsStub.inst.enter(); });
    rerender(<AutoLoadMore hasMore loading onLoadMore={loadMore} />);
    rerender(<AutoLoadMore hasMore loading={false} onLoadMore={loadMore} />);
    act(() => ObsStub.inst.enter());
    rerender(<AutoLoadMore hasMore={false} loading={false} onLoadMore={loadMore} />);
    expect([loadMore.mock.calls.length, container.querySelector('[data-slot="auto-load-more"]'), ObsStub.inst.targets.size]).toEqual([2, null, 0]);

    vi.useFakeTimers();
    const vis = renderHook(({ active }) => useMinimumVisible(active), { initialProps: { active: true } });
    act(() => { vi.advanceTimersByTime(80); }); vis.rerender({ active: false });
    expect(vis.result.current).toBe(true);
    act(() => { vi.advanceTimersByTime(MIN_LOADING_MS - 80); }); expect(vis.result.current).toBe(false);
    vis.unmount();
    const held = renderHook(({ v }: { v: "test" | null }) => useMinimumHeld(v, null), { initialProps: { v: "test" as "test" | null } });
    act(() => { vi.advanceTimersByTime(60); }); held.rerender({ v: null });
    expect(held.result.current).toBe("test");
    act(() => { vi.advanceTimersByTime(MIN_ACTION_MS - 60); }); expect(held.result.current).toBeNull();
    held.unmount();
    const res = renderHook(() => useResource<string[]>("min-k", async () => ["a"], true));
    await act(async () => { await Promise.resolve(); });
    expect(res.result.current).toMatchObject({ data: ["a"], loading: true });
    act(() => { vi.advanceTimersByTime(MIN_LOADING_MS); }); expect(res.result.current.loading).toBe(false);
    res.unmount(); vi.useRealTimers();

    const sh = renderApp(<><Shimmer>思考中</Shimmer><Reasoning isStreaming><ReasoningTrigger preview="检查" /></Reasoning></>, { locale: "zh-CN", withSession: false });
    expect((sh.container.querySelector('[data-slot="ai-shimmer"]') as HTMLElement).style.backgroundSize).toBe("200% 100%");
    expect(readFileSync(resolve(process.cwd(), "src/styles/gent.css"), "utf8").match(/@keyframes\s+shimmer\s*\{[\s\S]*?\n\}/)?.[0]).toContain("background-position: 200% 0");
  });
});

// Sidebar, tab focus ring, entity links, PageScaffold & ModulePage
describe("sidebar, tab focus ring, entity links, scaffold, and module page", () => {
  it("guards sidebar tooltips & menu close, tracks Tabs focus origin, and verifies EntityLink/PageScaffold/ModulePage", async () => {
    vi.useFakeTimers();
    const tipView = renderApp(
      <SidebarProvider hoverExpand>
        <Sidebar collapsible="icon"><SidebarMenu>{["话题", "Agent"].map((l) => <SidebarMenuItem key={l}><SidebarMenuButton tooltip={l}>{l}</SidebarMenuButton></SidebarMenuItem>)}</SidebarMenu></Sidebar>
      </SidebarProvider>,
      { locale: "zh-CN", withSession: false },
    );
    const shell = tipView.container.querySelector<HTMLElement>('[data-slot="sidebar"]')!;
    const btn = screen.getByText("话题").closest<HTMLElement>('[data-sidebar="menu-button"]')!;
    act(() => { fireEvent.pointerMove(btn); vi.advanceTimersByTime(400); });
    expect(document.querySelectorAll('[data-slot="tooltip-content"]')).toHaveLength(0);
    act(() => { fireEvent.mouseEnter(shell); fireEvent.pointerMove(btn); vi.advanceTimersByTime(320); fireEvent.mouseLeave(shell); vi.advanceTimersByTime(400); });
    expect([shell.getAttribute("data-state"), document.querySelectorAll('[data-slot="tooltip-content"]').length]).toEqual(["collapsed", 0]);
    tipView.unmount();

    const narrowTip = renderApp(<SidebarProvider><Sidebar collapsible="icon"><SidebarMenu><SidebarMenuItem><SidebarMenuButton tooltip="话题">话题</SidebarMenuButton></SidebarMenuItem></SidebarMenu></Sidebar></SidebarProvider>, { locale: "zh-CN", withSession: false });
    act(() => { fireEvent.pointerMove(screen.getByText("话题").closest('[data-sidebar="menu-button"]')!); vi.advanceTimersByTime(250); });
    expect(document.querySelectorAll('[data-slot="tooltip-content"]')).toHaveLength(1);
    narrowTip.unmount();
    vi.useRealTimers();

    function SidebarMenuHarness() {
      const { pinSidebar } = useSidebar();
      return <Menu onOpenChange={pinSidebar} trigger={({ open }) => <button type="button" aria-expanded={open}>账号</button>}>{({ close }) => <MenuItem onSelect={close}>个人偏好</MenuItem>}</Menu>;
    }
    const menuView = renderApp(<SidebarProvider hoverExpand><Sidebar collapsible="icon"><SidebarMenuHarness /></Sidebar></SidebarProvider>, { locale: "zh-CN", withSession: false });
    const sh2 = menuView.container.querySelector<HTMLElement>('[data-slot="sidebar"]')!;
    fireEvent.mouseEnter(sh2);
    await waitFor(() => expect(sh2).toHaveAttribute("data-state", "expanded"));
    const trig = screen.getByRole("button", { name: "账号" });
    await act(async () => { trig.focus(); });
    fireEvent.keyDown(trig, { key: "Enter" });
    const menuItem = await screen.findByRole("menuitem", { name: "个人偏好" });
    await act(async () => {
      fireEvent.click(menuItem);
      await new Promise((r) => setTimeout(r, 50));
      (document.activeElement as HTMLElement | null)?.blur();
      fireEvent.mouseLeave(sh2);
      await new Promise((r) => setTimeout(r, 250));
    });
    expect(sh2).toHaveAttribute("data-state", "collapsed");
    menuView.unmount();

    const tabs = render(<Tabs defaultValue="m"><TabsList aria-label="infra"><TabsTrigger value="m">机器</TabsTrigger><TabsTrigger value="n">节点</TabsTrigger></TabsList></Tabs>);
    const nodes = screen.getByRole("tab", { name: "节点" });
    fireEvent.pointerDown(document.body);
    fireEvent.mouseDown(nodes, { button: 0 });
    expect(nodes.dataset.focusOrigin).toBe("pointer");
    fireEvent.blur(nodes);
    fireEvent.keyDown(document.body, { key: "Tab" });
    fireEvent.focus(nodes);
    expect([nodes.dataset.focusOrigin, nodes.className.includes("data-[focus-origin=keyboard]:shadow-ring-inset")]).toEqual(["keyboard", true]);
    expect(readFileSync(resolve(process.cwd(), "src/styles/tokens.css"), "utf8").match(/--ring-inset: inset 0 0 0 2px/g)?.length).toBe(2);
    tabs.unmount();

    expect([entityPath("topic", "t1"), entityPath("machine", "m1"), entityPath("agent", "unassigned"), entityHref("agent", "a1"), runHref("t1", "r1"), objectDetailRoute("cluster", "c1"), objectDetailRoute("unknown", "x")]).toEqual([
      "topics/t1", "infra/machines/m1", null, "#/agents/a1", "#/topics/t1/runs/r1", "infra/clusters/c1", null,
    ]);
    const onParent = vi.fn();
    const links = render(<div onClick={onParent}><EntityLink kind="agent" id="a1" name="Pi" variant="chip" /><EntityLink kind="agent" id="unassigned" name="Unassigned" /><AgentAvatarStack interactive agents={[{ id: "a2", name: "Static" }]} /></div>);
    fireEvent.click(screen.getByRole("link", { name: "Pi" }));
    expect(onParent).not.toHaveBeenCalled();
    expect(screen.getByText("Unassigned").tagName).toBe("SPAN");
    expect(screen.getByRole("link", { name: "Static" })).toHaveAttribute("href", "#/agents/a2");
    links.unmount();

    const scaf = render(<PageScaffold wide resetKey="a" header={<h1>checkout-api</h1>} tabs={<div role="tablist" />}><p>body</p></PageScaffold>);
    const scroll = scaf.container.querySelector("[data-page-scroll]") as HTMLDivElement;
    const h1 = screen.getByRole("heading", { name: "checkout-api" });
    expect(scroll.contains(h1)).toBe(false);
    scroll.scrollTop = 120;
    scaf.rerender(<PageScaffold wide resetKey="b" header={<h1>checkout-api</h1>} tabs={<div role="tablist" />}><p>body</p></PageScaffold>);
    expect(scroll.scrollTop).toBe(0);
    expect(screen.getByRole("heading", { name: "checkout-api" })).toBe(h1);
    scaf.unmount();

    const mod = renderApp(
      <ModulePage loading={false} total={1} visible={1} moduleKey="test-mod" empty={{ title: "空" }} create={<ModuleCreateCard title="新建" action="新建 Agent" onClick={vi.fn()} />}>
        <ModuleCard href="#/agents/a1" label="打开阿岩" title="阿岩" subtitle="服务端" media={<span>m</span>} footerActions={<button type="button" onClick={vi.fn()}>立即对话</button>} />
      </ModulePage>,
      { locale: "en", withSession: false },
    );
    fireEvent.click(screen.getByText(/列表|List/).closest("button")!);
    expect([Boolean(document.querySelector("[data-module-row]")), window.localStorage.getItem("podgents.module.view.test-mod")]).toEqual([true, "list"]);
    mod.unmount();

    renderApp(<><DetailHeader media={<span>m</span>} title="结算中心" actions={<button type="button">编辑</button>} /><SectionCard title="最近任务" count={4} action={<button type="button">更多</button>}><p>row</p></SectionCard></>, { locale: "zh-CN", withSession: false });
    expect(screen.getByRole("heading", { level: 1, name: "结算中心" })).toBeTruthy();
    expect(screen.getByRole("heading", { level: 2, name: "最近任务" })).toBeTruthy();
  });
});

// Mobile primitives, touch polish, rich text, audit/fields & numeric card labels
describe("mobile touch polish, rich text toolbar, audit/fields panes, and numeric card labels", () => {
  it("guards touch drag/scroll in Composer, responsive dialogs, floating stage clamping, and tablet sidebar", () => {
    const prim = renderApp(
      <>
        <FormField label="Code" htmlFor="c" aside={<button type="button">Send</button>}><input id="c" /></FormField>
        <Command><CommandInput placeholder="Filter" /><CommandList /></Command>
        <Table><TableHeader><TableRow><TableHead>N</TableHead></TableRow></TableHeader><TableBody><TableRow><TableCell>A</TableCell></TableRow></TableBody></Table>
      </>,
      { locale: "en", withSession: false },
    );
    expect([screen.getByRole("button", { name: "Send" }).parentElement?.className.includes("absolute"), prim.container.querySelector(".bg-gradient-to-l")]).toEqual([false, null]);
    prim.unmount();
    const dlgPrim = renderApp(<Dialog open><DialogContent className="max-w-[680px]"><DialogTitle>Modal</DialogTitle></DialogContent></Dialog>, { locale: "en", withSession: false });
    expect(screen.getByRole("dialog").parentElement?.className).toContain("grid-cols-[minmax(0,1fr)]");
    dlgPrim.unmount();
    const cd = renderApp(<CommandDialog open title="Search"><CommandInput placeholder="Search" /><CommandList /></CommandDialog>, { locale: "en", withSession: false });
    expect(screen.getByRole("button", { name: /Close|关闭/i })).toBeTruthy();
    cd.unmount();
    withViewport(390, 844, (q) => q.includes("760px"), () => {
      const Probe = () => <span data-testid="mob">{String(useSidebar().openMobile)}</span>;
      const v = render(<SidebarProvider><SidebarTrigger /><Probe /></SidebarProvider>);
      fireEvent.click(screen.getByRole("button"));
      expect(screen.getByTestId("mob").textContent).toBe("true");
      v.unmount();
    });

    const agent = makeAgent({ id: "agent-1", name: "Gemini Neon", skills: [{ id: "s1", name: "agent-browser", version: 1, available: true }], mcp_servers: [{ connection_id: "c1", name: "linear", endpoint: "https://mcp.linear.app", available: true }] });
    const dir = buildDirectory(makeTopic({ participants: [{ kind: "agent", id: "agent-1", name: "Gemini Neon", role: "member" }] }), [], [agent]);
    const res: TopicResource[] = [{ kind: "file", created_at: "2026-12-14T08:00:00Z", file: makeAttachment({ file_id: "aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa", name: "spec.md", content_type: "text/markdown" }) }];
    const comp = renderApp(<Composer directory={dir} presence={new Map()} sending={false} failure={null} attachments={[]} onUpload={async () => {}} onRemoveAttachment={() => {}} topicResources={res} onSend={() => {}} onOpenSubtopic={() => {}} />, { locale: "zh-CN", withSession: false });
    const ed = screen.getByRole("textbox");
    typeInto(ed, "@");
    const opt = within(screen.getByRole("listbox")).getByRole("option", { name: /Gemini Neon/ });
    touchGesture(opt, 1, 60, 120, 60, 88);
    expect(editorText(ed)).toBe("@");
    touchGesture(opt, 2, 60, 120, 61, 121);
    expect(editorText(ed)).toBe("@Gemini Neon ");

    setEditorText(ed, "");
    typeInto(ed, "/");
    const mcpTab = screen.getByRole("tab", { name: "MCP" });
    touchGesture(mcpTab, 3, 120, 40);
    expect(mcpTab).toHaveAttribute("aria-selected", "true");
    touchGesture(screen.getByRole("option", { name: /linear/ }), 4, 100, 120);
    expect(editorText(ed)).toBe("/mcp:linear ");
    comp.unmount();

    const pm = renderApp(<PreviewModal attachment={makeAttachment()} onClose={vi.fn()} onDownload={vi.fn()}><div>ok</div></PreviewModal>, { locale: "zh-CN", withSession: false });
    expect(screen.getByRole("dialog").className.split(/\s+/)).toEqual(expect.arrayContaining(["w-full", "max-w-[880px]"]));
    pm.unmount();

    const cb = renderApp(<ConfirmBlockCard block={{ id: "c1", type: "confirm", title: "Rollback", confirm_text: "ROLLBACK", confirm_label: "Confirm", cancel_label: "Cancel" }} isOwner onSubmit={vi.fn(async () => {})} />, { locale: "zh-CN", withSession: false });
    expect([screen.getByRole("textbox").className.includes("min-w-0"), screen.getByRole("button", { name: "Confirm" }).parentElement?.className.includes("flex-wrap")]).toEqual([true, true]);
    cb.unmount();

    withViewport(375, 667, () => false, () => {
      const bf = renderApp(<BotFloatingStageWindow open agentName="Neon" stage={makeStage()} activeTakeover={null} onDock={vi.fn()} onExpand={vi.fn()} onClose={vi.fn()} />, { locale: "zh-CN", withSession: false });
      const el = bf.container.querySelector<HTMLElement>("[data-bot-floating-stage]")!;
      expect(parseFloat(el.style.left) + parseFloat(el.style.width)).toBeLessThanOrEqual(363);
      bf.unmount();

      const ts = renderApp(<TopicStageWindow presentation="floating" topicTitle="T" agent={{ id: "a1", name: "Neon", active: true, virtualDesktopEnabled: true }} agents={[{ id: "a1", name: "Neon", active: true, virtualDesktopEnabled: true }]} onSelectAgent={vi.fn()} surface="browser" surfaces={["browser"]} onSurfaceChange={vi.fn()} remoteStage={makeStage()} onDockEmbedded={vi.fn()} onToggleExpanded={vi.fn()} onSaveScreenshot={vi.fn()} onClose={vi.fn()} />, { locale: "zh-CN", withSession: false });
      const sec = ts.container.querySelector<HTMLElement>('[data-slot="topic-stage-window"]')!;
      vi.spyOn(sec, "getBoundingClientRect").mockReturnValue(new DOMRect(12, 159, 351, 420));
      dispatchPointer(sec.querySelector("header")!, "pointerdown", { pointerType: "touch", pointerId: 21, clientX: 100, clientY: 300 });
      dispatchPointer(window, "pointermove", { pointerType: "touch", pointerId: 21, clientX: 100, clientY: -400 });
      expect(sec.style.transform).toBe("translate3d(0px, -147px, 0)");
      dispatchPointer(window, "pointercancel", { pointerType: "touch", pointerId: 21, clientX: 100, clientY: -400 });
      act(() => { Object.defineProperty(window, "innerHeight", { configurable: true, writable: true, value: 520 }); window.dispatchEvent(new Event("resize")); });
      expect(sec.style.transform).toBe("translate3d(0px, 0px, 0)");
      ts.unmount();
    });

    withViewport(820, 1024, (q) => q.includes("hover: none") || q.includes("960px"), () => {
      const onOpenRail = vi.fn();
      const view = renderApp(
        <SidebarProvider hoverExpand>
          <Sidebar collapsible="icon"><SidebarMenu><SidebarMenuItem><SidebarMenuButton tooltip="话题"><SidebarMenuLabel>话题</SidebarMenuLabel></SidebarMenuButton></SidebarMenuItem></SidebarMenu></Sidebar>
          <TopicConversationPane config={{ baseUrl: "", workspaceId: "ws-1", token: "" }} topicId={null} creating stream={{ events: [], cursor: 0, status: "open", attempts: 0, resetReason: null, retry: () => {} }} currentUserId="u1" agents={[agent]} members={[]} machines={[]} groups={[]} projects={[]} projectName={() => undefined} canManageTopic={() => true} onOpenRail={onOpenRail} onSelectTopic={vi.fn()} onOpenRun={vi.fn()} onPreviewAttachment={vi.fn()} onDownloadAttachment={vi.fn()} />
        </SidebarProvider>,
        { locale: "zh-CN", withSession: false },
      );
      expect(view.container.querySelector('[data-slot="sidebar"]')).toHaveAttribute("data-touch-expanded", "true");
      const head = view.container.querySelector<HTMLElement>(".chat-head-minimal")!;
      expect(head).toHaveAttribute("data-compact-rail", "true");
      fireEvent.click(within(head).getByRole("button", { name: "话题" }));
      expect(onOpenRail).toHaveBeenCalledTimes(1);
      view.unmount();
    });
  });

  it("rewrites Markdown via rich-text toolbar, paginates AuditLogsPane, filters FieldsPane, and labels card metrics", async () => {
    const b1 = applyRichTextAction("结果很重要", { start: 0, end: 2 }, "bold");
    expect([
      b1.value, applyRichTextAction(b1.value, { start: b1.start, end: b1.end }, "bold").value,
      applyRichTextAction("先看这里", { start: 0, end: 2 }, "italic").value,
      applyRichTextAction("go test", { start: 0, end: 7 }, "code").value,
      applyRichTextAction("一\n二", { start: 0, end: 3 }, "bullet").value,
      applyRichTextAction("- 一", { start: 0, end: 3 }, "ordered").value,
      applyRichTextAction("看文档", { start: 0, end: 3 }, "link").value,
    ]).toEqual(["**结果**很重要", "结果很重要", "_先看_这里", "`go test`", "- 一\n- 二", "1. 一", "[看文档](https://)"]);

    const mb = render(<><MessageBody body="这里 _要强调_ 一句" bodyFormat="markdown" /><MessageBody body="log_follow_heartbeat 仍是死配置" bodyFormat="markdown" /></>);
    expect(mb.container.querySelectorAll("em")).toHaveLength(1);
    mb.unmount();

    const onRich = vi.fn();
    const rt = renderApp(<RichTextInput value="结论" onChange={onRich} ariaLabel="正文" />, { locale: "zh-CN", withSession: false });
    const ed = screen.getByLabelText("正文");
    act(() => { const v = editorOf(ed); v.dispatch({ selection: { anchor: 0, head: v.state.doc.length } }); });
    fireEvent.click(screen.getByLabelText("粗体"));
    expect(onRich).toHaveBeenCalledWith("**结论**");
    fireEvent.click(screen.getByRole("button", { name: "放大编辑" }));
    setEditorText(screen.getByRole("textbox", { name: "放大编辑" }), "展开内容");
    fireEvent.click(screen.getByText("完成"));
    expect(onRich).toHaveBeenCalledWith("展开内容");
    rt.unmount();

    window.localStorage.setItem("podgents.sessionToken", "tok");
    const page1 = { items: [{ id: 42, workspace_id: "ws-1", actor_kind: "user", actor_id: "u1", actor_name: "管理员", action: "project.created", target_kind: "project", target_id: "p1", target_name: "核心支付", request_id: "req-42", details: { apps: ["a1"] }, created_at: "2026-12-10T10:00:00Z" }], has_more: true, next_before_id: 42 };
    const page2 = { items: [{ id: 41, workspace_id: "ws-1", actor_kind: "agent", actor_id: "a1", actor_name: "值班助手", action: "topic.created", target_kind: "topic", target_id: "t1", target_name: "复盘", details: {}, created_at: "2026-12-10T09:00:00Z" }], has_more: false };
    installFetchMock([
      ["/api/v1/auth/session", makeSession({ user: makeUser({ locale: "zh-CN" }), workspaces: [makeWorkspace({ id: "ws-1", permissions: presetPermissionPoints("admin") })] })],
      [/\/audit-logs/, (call) => jsonResponse(call.url.includes("before_id=42") ? page2 : page1)],
      ["/fields", []],
    ]);
    const ap = renderApp(<AuditLogsPane />, { locale: "zh-CN" });
    expect(await screen.findByText("project.created")).toBeTruthy();
    fireEvent.click(screen.getByText("project.created"));
    expect(await screen.findByText("req-42")).toBeTruthy();
    fireEvent.click(screen.getByRole("button", { name: "下一页" }));
    expect(await screen.findByText("topic.created")).toBeTruthy();
    fireEvent.click(screen.getByRole("radio", { name: "30 天" }));
    expect(await screen.findByText("第 1 页")).toBeTruthy();
    ap.unmount();

    const fp = renderApp(<FieldsPane />, { locale: "zh-CN" });
    fireEvent.click((await screen.findAllByRole("button", { name: "新建字段" }))[0]!);
    expect(await screen.findByRole("dialog")).toBeTruthy();
    expect(screen.queryByText("应用")).toBeNull();
    fp.unmount();

    window.localStorage.setItem("podgents.module.view.infra-nodes", "list");
    const cl = { id: "c1", name: "prod", origin: "adopted", state: "ready", node_count: 3, ready_node_count: 3, environment_ids: [], version: 1, created_at: "2026-11-27T00:00:00Z", updated_at: "2026-11-27T00:00:00Z" } as unknown as Cluster;
    const node = { id: "n1", cluster_id: "c1", name: "node-1", role: "worker", state: "ready", ready: true, schedulable: true, pods: 14, cpu_millicores: 4000, memory_bytes: 16e9, last_observed_at: "2026-11-27T00:00:00Z" } as unknown as ClusterNode;
    const topic = makeTopic({ pending_work: 2, subtopic_progress: { total: 3, todo: 1, in_progress: 1, awaiting_feedback: 0, done: 1, cancelled: 0 } });
    renderApp(
      <div>
        <AgentCard agent={makeAgent({ runtime_pool: { scheduling_mode: "priority", failover: { enabled: true, allow_cross_tool: false, max_attempts: 2, cooldown_seconds: 60 }, slots: [{ id: "s1", enabled: true, priority: 1, weight: 1, runtime_kind: "machine", machine_id: "m1", tool: "antigravity", model: "", thinking_level: "", fast_mode: false, launch_args: [] }, { id: "s2", enabled: true, priority: 2, weight: 1, runtime_kind: "machine", machine_id: "m2", tool: "antigravity", model: "", thinking_level: "", fast_mode: false, launch_args: [] }] } })} creator="chen" machineName="Mac" machineState="online" week={{ key: "a1", name: "Atlas", runs: 8, succeeded: 8, failed: 0, unknown: 0, in_flight: 1, terminal: 8, success_rate: 100, tokens: { input_including_cache: 0, output: 0, total: 0, cache_read: 0, cache_creation: 0, attempts: 0, usage_samples: 0, completeness: "complete" }, releases: 0, rollbacks: 0 }} onStartTopic={vi.fn()} />
        <ModulePage loading={false} total={1} visible={1} moduleKey="infra-nodes" empty={{ title: "e" }}><NodeTable nodes={[node]} clusters={[cl]} onChanged={vi.fn()} /></ModulePage>
        <TopicRailHarness topics={[topic]} selectedId={null} loading={false} currentUserId="u1" projectName={() => undefined} onSelect={vi.fn()} onNew={vi.fn()} hasMore={false} loadingMore={false} onLoadMore={vi.fn()} />
        <TopicWidget topic={topic} size="2x2" />
        <MachineCard machine={makeMachine()} machineNodes={[node, { ...node, id: "n2" }]} onOpenTool={vi.fn()} />
        <ClusterCard cluster={cl} environmentNames={new Map()} />
        <EnvironmentCard environment={{ id: "e1", name: "prod", cluster_ids: [], app_scope_count: 5 } as unknown as Environment} clusters={[]} onDeploy={vi.fn()} />
        <ProjectWidget project={{ id: "p1", name: "交易", apps: [], topics: [{ id: "pt1", title: "对账", status: "todo", created_at: "2026-11-27T00:00:00Z" }] } as unknown as Project} size="1x1" />
        <WorkGroupWidget group={{ id: "g1", name: "SRE", members: [{ id: "a1", name: "Pi", available: true }] } as unknown as WorkGroup} size="1x1" />
        <QuotaOverviewCard quotas={{ summary: { total: 4, healthy: 3, warning: 1, exhausted: 0, unavailable: 0, unconfigured: 0 }, machine_quotas: [] }} />
      </div>,
      { locale: "zh-CN" },
    );
    expect(screen.queryByText("100%")).toBeNull();
    for (const text of ["1 个在跑", "+1 备选", "14 Pod", "2 个待处理", "2 个节点", "5 个应用", "充足", "余量偏低"]) {
      expect(screen.getByText(text)).toBeInTheDocument();
    }
  });

  it("keeps touch message actions visible, scopes sheet safe-top, guards slash shortcut, and decouples card updates from unread", () => {
    const dir = buildDirectory(makeTopic(), [], []);
    const msgView = renderApp(
      <MessageItem
        message={makeMessage({ body: "hello touch tablet", author_kind: "user", author_id: "u1" })}
        directory={dir}
        currentUserId="u1"
        runs={[]}
        onDownload={vi.fn()}
        onRecordDecision={vi.fn()}
      />,
      { locale: "zh-CN", withSession: false },
    );
    const copyBtn = screen.getByRole("button", { name: "复制" });
    const recBtn = screen.getByRole("button", { name: "记为决定" });
    expect(copyBtn.className).toContain("[@media(hover:hover)]:opacity-0");
    expect(copyBtn.className).not.toContain("desk:opacity-0");
    expect(recBtn.className).toContain("[@media(hover:hover)]:opacity-0");
    expect(recBtn.className).not.toContain("desk:opacity-0");
    msgView.unmount();

    const convCss = readFileSync(resolve(process.cwd(), "src/styles/conversation.css"), "utf8");
    expect(convCss).not.toContain("--yarl__");
    expect(convCss).toContain(".tl-item .tl-actions:not(:has(button:not(.tl-grip))) { display: none; }");
    expect(convCss).toContain(".tl-item:has(.tl-actions button:not(.tl-grip)) .t { padding-right: 30px; }");
    expect(convCss).toContain(".search-box input { font-size: 16px; }");

    const bottomSheet = renderApp(
      <Sheet open><SheetContent side="bottom"><SheetTitle>Bottom</SheetTitle></SheetContent></Sheet>,
      { locale: "zh-CN", withSession: false },
    );
    expect(screen.getByRole("button", { name: "关闭" }).className).not.toContain("--safe-top");
    bottomSheet.unmount();

    const rightSheet = renderApp(
      <Sheet open><SheetContent side="right"><SheetTitle>Right</SheetTitle></SheetContent></Sheet>,
      { locale: "zh-CN", withSession: false },
    );
    expect(screen.getByRole("button", { name: "关闭" }).className).toContain("--safe-top");
    rightSheet.unmount();

    const searchInput = document.createElement("input");
    document.body.appendChild(searchInput);
    const dragRef = { current: { topicId: "t1" } as unknown as never };
    const resizeRef = { current: null };
    const slashHook = renderHook(
      () =>
        useCardGridCanvasEffects({
          gridNode: null,
          searchInputRef: { current: searchInput },
          ghostRef: { current: null },
          hudRef: { current: null },
          lastHudTextRef: { current: "" },
          activeDragRef: dragRef,
          activeResizeRef: resizeRef,
          activeInteraction: null,
          highlightedTopicId: null,
          rects: {},
          onCanvasWidthChange: vi.fn(),
        }),
      { wrapper: ({ children }) => <I18nProvider preferred="zh-CN">{children}</I18nProvider> },
    );
    fireEvent.keyDown(window, { key: "/" });
    expect(document.activeElement).not.toBe(searchInput);
    dragRef.current = null as unknown as never;
    const tooltipPopper = document.createElement("div");
    tooltipPopper.setAttribute("data-radix-popper-content-wrapper", "");
    tooltipPopper.innerHTML = '<div data-slot="tooltip-content">Preview</div>';
    document.body.appendChild(tooltipPopper);
    fireEvent.keyDown(window, { key: "/" });
    expect(document.activeElement).toBe(searchInput);
    searchInput.blur();
    tooltipPopper.remove();
    const popoverPopper = document.createElement("div");
    popoverPopper.setAttribute("data-radix-popper-content-wrapper", "");
    popoverPopper.innerHTML = '<div data-slot="popover-content">Menu</div>';
    document.body.appendChild(popoverPopper);
    fireEvent.keyDown(window, { key: "/" });
    expect(document.activeElement).not.toBe(searchInput);
    popoverPopper.remove();
    const modalEl = document.createElement("div");
    modalEl.setAttribute("role", "dialog");
    document.body.appendChild(modalEl);
    fireEvent.keyDown(window, { key: "/" });
    expect(document.activeElement).not.toBe(searchInput);
    modalEl.remove();
    fireEvent.keyDown(window, { key: "/" });
    expect(document.activeElement).toBe(searchInput);
    slashHook.unmount();
    searchInput.remove();

    const composerHost = document.createElement("div");
    let mockComposerH = 128;
    vi.spyOn(composerHost, "getBoundingClientRect").mockImplementation(() => new DOMRect(0, window.innerHeight - mockComposerH, 393, mockComposerH));
    let roCallback: ResizeObserverCallback | null = null;
    class ComposerResizeStub {
      constructor(cb: ResizeObserverCallback) { roCallback = cb; }
      observe() {}
      disconnect() {}
      unobserve() {}
    }
    vi.stubGlobal("ResizeObserver", ComposerResizeStub);
    const heightHook = renderHook(() => useFloatingComposerHeight({ current: composerHost }, "t1"));
    expect(document.documentElement.style.getPropertyValue("--floating-composer-h")).toBe("128px");
    mockComposerH = 224;
    act(() => roCallback?.([], {} as ResizeObserver));
    expect(document.documentElement.style.getPropertyValue("--floating-composer-h")).toBe("224px");
    heightHook.unmount();
    expect(document.documentElement.style.getPropertyValue("--floating-composer-h")).toBe("");

    const scroller = document.createElement("div");
    Object.defineProperty(scroller, "scrollTop", { value: 300, writable: true });
    Object.defineProperty(scroller, "clientHeight", { value: 400, writable: true });
    scroller.scrollTo = vi.fn();
    const t1 = makeTopic({ id: "t-up", title: "Alpha", watermark: 1, last_message: { sequence: 1, kind: "agent", author_id: "a1", author_name: "Bot", body_format: "markdown", excerpt: "hi", attachments: 0, created_at: "2026-12-01T00:00:00Z" } });
    const t1Updated = makeTopic({ id: "t-up", title: "Alpha", watermark: 2, last_message: { sequence: 2, kind: "agent", author_id: "a1", author_name: "Bot", body_format: "markdown", excerpt: "new", attachments: 0, created_at: "2026-12-01T00:01:00Z" } });
    const rectMap = { "t-up": { col: 0, row: 0, colSpan: 1 as const, rowSpan: 2 as const, x: 0, y: 0, width: 320, height: 200, pinned: false } };
    const updHook = renderHook(
      ({ list }) =>
        usePendingCardUpdates({
          topics: list,
          visibleRootTopics: list,
          loading: false,
          filterSig: "f",
          currentUserId: "u1",
          activeDrawerTopicId: null,
          rects: rectMap,
          gridLayoutRef: { current: { rects: rectMap, cols: 2, rows: 2, colWidth: 320, rowUnit: 120, gap: 16, totalHeight: 600 } },
          scrollerRef: { current: scroller },
        }),
      { initialProps: { list: [t1] } },
    );
    updHook.rerender({ list: [t1Updated] });
    expect(updHook.result.current.pendingUpdates).toEqual([{ id: "t-up", title: "Alpha" }]);
    act(() => updHook.result.current.jumpToLatestUpdate());
    expect(updHook.result.current.pendingUpdates).toEqual([]);
    expect(updHook.result.current.arrivedTopicId).toBe("t-up");
    expect(scroller.scrollTo).toHaveBeenCalled();
    updHook.unmount();
  });
});
