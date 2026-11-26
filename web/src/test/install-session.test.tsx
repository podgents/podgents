import { describe, expect, it, vi, beforeEach, afterEach } from "vitest";
import { act, render, screen } from "@testing-library/react";
import { fireEvent } from "@testing-library/react";

import { ConnectMachineDialog } from "@/components/infra/ConnectMachineDialog";
import { MIN_LOADING_MS } from "@/hooks/useMinimumVisible";
import { I18nProvider } from "@/lib/i18n";
import type { ConnectToken, InstallSession } from "@/lib/infra";
import { installPhase, installFailureReasonKey } from "@/lib/installSession";
import { PreferencesProvider } from "@/providers/preferences";
import { ToastProvider } from "@/components/ui/toast";

/**
 * Connect dialog behavior:
 * - Platform declarations come only from server `platforms`; Windows is not hard-coded.
 * - Success requires this session's `machine_id` with `machine_state=online`; waiting, reuse, expiry, revocation, and failure render separately.
 * - `reused` does not fall back to expired when the command countdown reaches zero.
 * - Closing the dialog stops polling; the command remains fully viewable and copyable.
 */

vi.mock("@/lib/session", () => ({
  useSession: () => ({
    config: { baseUrl: "", workspaceId: "ws-1", token: "session-token" },
    workspace: { id: "ws-1", name: "流明实验室" },
    can: () => true,
  }),
}));

const COMMAND =
  "curl -fsSL https://podgents.example.com/install.sh | sh -s -- --server https://podgents.example.com --workspace ws-1 --token one-time-token-value";

function token(overrides: Partial<ConnectToken> = {}): ConnectToken {
  return {
    token: "one-time-token-value",
    expires_at: new Date(Date.now() + 30 * 60_000).toISOString(),
    session_id: "session-1",
    install_command: COMMAND,
    installer_url: "https://podgents.example.com/install.sh",
    platforms: ["darwin/arm64", "linux/amd64", "linux/arm64"],
    ...overrides,
  };
}

function session(overrides: Partial<InstallSession> = {}): InstallSession {
  return {
    session_id: "session-1",
    expires_at: new Date(Date.now() + 30 * 60_000).toISOString(),
    state: "pending",
    machine_id: null,
    machine_state: null,
    last_seen_at: null,
    stage: null,
    failure: null,
    ...overrides,
  };
}

function json(body: unknown, status = 200) {
  return new Response(JSON.stringify(body), { status, headers: { "Content-Type": "application/json" } });
}

type Route = (url: string) => Response | Promise<Response>;

function stubApi(route: Route) {
  const fetchMock = vi.fn(async (input: RequestInfo | URL) => route(String(input)));
  vi.stubGlobal("fetch", fetchMock);
  return fetchMock;
}

function renderDialog() {
  const onConnected = vi.fn();
  const onClose = vi.fn();
  const view = render(
    <PreferencesProvider>
      <I18nProvider available={["zh-CN", "en"]} preferred="zh-CN">
        <ToastProvider>
          <ConnectMachineDialog open onClose={onClose} onConnected={onConnected} />
        </ToastProvider>
      </I18nProvider>
    </PreferencesProvider>,
  );
  return { ...view, onConnected, onClose };
}

async function tick(ms: number) {
  await act(async () => {
    await vi.advanceTimersByTimeAsync(ms);
  });
}

beforeEach(() => {
  vi.useFakeTimers();
  Object.defineProperty(navigator, "clipboard", {
    value: { writeText: vi.fn(async () => {}) },
    configurable: true,
  });
});

afterEach(() => {
  vi.useRealTimers();
  vi.unstubAllGlobals();
});

describe("失败原因码以后端权威枚举为准", () => {
  const CODES = [
    "checksum_mismatch",
    "download_failed",
    "version_mismatch",
    "target_unsupported",
    "permission_denied",
    "service_start_failed",
    "host_lock_conflict",
    "enroll_failed",
    "connect_token_invalid",
    "connect_token_used",
    "connect_token_expired",
    "unsupported_platform",
    "identity_unprovable",
    "user_manager_unavailable",
    "linger_unavailable",
    "service_privilege_required",
    "service_scope_unknown",
    "data_owner_mixed",
    "service_busy",
  ];

  it("19 个已知码各有独立文案，没有一个落进未知", () => {
    const keys = CODES.map((code) => installFailureReasonKey(code));
    expect(new Set(keys).size).toBe(CODES.length);
    for (const key of keys) expect(key).not.toBe("infra.connect.failReason.unknown");
  });

  it("自造别名与未登记码安全回退，不猜文案也不冒充成功", () => {
    for (const unknown of [
      "token_used",
      "token_expired",
      "service_unavailable",
      "network_error",
      "artifact_unavailable",
      "token_unusable",
    ]) {
      expect(installFailureReasonKey(unknown)).toBe("infra.connect.failReason.unknown");
    }
    expect(installFailureReasonKey(undefined)).toBe("infra.connect.failReason.unknown");
  });
});

describe("接入会话状态推导", () => {
  it("只有本会话机器在线才算连接成功", () => {
    expect(installPhase(session({ state: "pending" }), true)).toBe("waiting");
    expect(installPhase(session({ state: "enrolled", machine_id: "m1", machine_state: "unknown" }), true)).toBe("registered");
    expect(installPhase(session({ state: "enrolled", machine_id: "m1", machine_state: "offline" }), true)).toBe("registered");
    expect(installPhase(session({ state: "enrolled", machine_id: "m1", machine_state: "online" }), true)).toBe("connected");
    // A registered ID without an online state (e.g. before the first heartbeat) is not success.
    expect(installPhase(session({ state: "enrolled", machine_id: "m1", machine_state: null }), true)).toBe("registered");
  });

  it("复用与解绑是终态，不被在线状态或过期覆盖", () => {
    expect(installPhase(session({ state: "reused", machine_id: "m1", machine_state: "offline" }), true)).toBe("reused");
    expect(installPhase(session({ state: "reused", machine_id: "m1", machine_state: "online" }), true)).toBe("connected");
    expect(installPhase(session({ state: "revoked", machine_id: "m1", machine_state: "online" }), true)).toBe("revoked");
    expect(installPhase(session({ state: "expired" }), true)).toBe("expired");
  });

  it("脚本阶段与失败原因分开：失败不冒充成功，缺失不猜", () => {
    expect(installPhase(session({ state: "pending", stage: "downloaded" }), true)).toBe("installing");
    expect(
      installPhase(session({ state: "pending", failure: { stage: "download", reason: "checksum_mismatch" } }), true),
    ).toBe("failed");
  });

  it("会话端点不可用时如实标记为无法确认", () => {
    expect(installPhase(session(), false)).toBe("unavailable");
    expect(installPhase(null, true)).toBe("waiting");
  });
});

describe("接入弹窗", () => {
  it("生成指令期间先显示加载块，并且至少显示最小时长", async () => {
    stubApi(() => json(token()));
    renderDialog();
    await tick(10);

    expect(screen.getByText("正在生成接入指令…")).toBeInTheDocument();
    expect(screen.queryByText(COMMAND)).toBeNull();

    await tick(MIN_LOADING_MS);
    expect(screen.getByText(COMMAND)).toBeInTheDocument();
  });

  it("平台标签来自服务端 platforms，不再声明 Windows", async () => {
    stubApi(() => json(token()));
    renderDialog();
    await tick(MIN_LOADING_MS);

    expect(screen.getByText("macOS（Apple 芯片）")).toBeInTheDocument();
    expect(screen.getByText("Linux（x86_64）")).toBeInTheDocument();
    expect(screen.getByText("Linux（ARM64）")).toBeInTheDocument();
    expect(screen.queryByText(/Windows/)).toBeNull();
  });

  it("服务端未返回 platforms 时不声明任何平台", async () => {
    stubApi(() => json(token({ platforms: undefined })));
    renderDialog();
    await tick(10);

    expect(screen.queryByText(/macOS/)).toBeNull();
    expect(screen.queryByText(/Linux/)).toBeNull();
  });

  it("命令完整可读，复制的是同一条单行命令", async () => {
    stubApi(() => json(token()));
    renderDialog();
    await tick(MIN_LOADING_MS);

    expect(screen.getByText(COMMAND)).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "复制指令" }));
    await tick(0);

    expect(navigator.clipboard.writeText).toHaveBeenCalledWith(COMMAND);
    expect(COMMAND.includes("\n")).toBe(false);
  });

  it("先等待、再等心跳、最后由在线变已连接，且只通知一次", async () => {
    const states = [
      session({ state: "pending", stage: "manifest_ok" }),
      session({ state: "enrolled", machine_id: "m1", machine_state: "unknown" }),
      session({ state: "enrolled", machine_id: "m1", machine_state: "online" }),
      session({ state: "enrolled", machine_id: "m1", machine_state: "online" }),
    ];
    let index = 0;
    const fetchMock = stubApi((url) => {
      if (url.endsWith("/machines/connect-tokens")) return json(token());
      const next = states[Math.min(index, states.length - 1)];
      index += 1;
      return json(next);
    });

    const { onConnected } = renderDialog();
    await tick(MIN_LOADING_MS);
    expect(screen.getByText("等待执行安装命令")).toBeInTheDocument();

    await tick(1300);
    expect(screen.getByText("正在下载安装包")).toBeInTheDocument();
    expect(screen.queryByText("机器已连接")).toBeNull();

    await tick(2600);
    expect(screen.getByText("机器已登记，等待首次心跳")).toBeInTheDocument();
    expect(screen.queryByText("机器已连接")).toBeNull();

    await tick(2600);
    expect(screen.getByText("机器已连接")).toBeInTheDocument();
    expect(onConnected).toHaveBeenCalledTimes(1);

    const sessionCalls = fetchMock.mock.calls.filter(([url]) => String(url).includes("/install/sessions/")).length;
    await tick(8000);
    expect(fetchMock.mock.calls.filter(([url]) => String(url).includes("/install/sessions/")).length).toBe(sessionCalls);
    expect(onConnected).toHaveBeenCalledTimes(1);
  });

  it("复用的会话不因指令倒计时归零回落成过期", async () => {
    const expiredToken = token({ expires_at: new Date(Date.now() - 60_000).toISOString() });
    stubApi((url) =>
      url.endsWith("/machines/connect-tokens")
        ? json(expiredToken)
        : json(session({ state: "reused", machine_id: "m1", machine_state: "offline" })),
    );
    renderDialog();
    await tick(10);
    await tick(1300);

    expect(screen.getAllByText("已复用本机登记").length).toBeGreaterThan(0);
    expect(screen.queryAllByText("接入指令已失效")).toHaveLength(0);
    expect(screen.queryByText("机器已连接")).toBeNull();
  });

  it("解绑后显示明确状态，重新生成会取新指令", async () => {
    const fetchMock = stubApi((url) =>
      url.endsWith("/machines/connect-tokens") ? json(token()) : json(session({ state: "revoked", machine_id: "m1" })),
    );
    renderDialog();
    await tick(10);
    await tick(1300);

    expect(screen.getByText("接入已被解除")).toBeInTheDocument();
    const before = fetchMock.mock.calls.filter(([url]) => String(url).endsWith("/machines/connect-tokens")).length;

    fireEvent.click(screen.getByRole("button", { name: "重新生成" }));
    await tick(10);

    expect(fetchMock.mock.calls.filter(([url]) => String(url).endsWith("/machines/connect-tokens")).length).toBe(before + 1);
  });

  it("安装失败显示分段原因，完成按钮保持禁用", async () => {
    stubApi((url) =>
      url.endsWith("/machines/connect-tokens")
        ? json(token())
        : json(session({ failure: { stage: "download", reason: "checksum_mismatch" } })),
    );
    renderDialog();
    await tick(10);
    await tick(1300);

    expect(screen.getByText("下载安装包失败")).toBeInTheDocument();
    expect(screen.getByText("安装包内容与校验值不一致")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "完成" })).toBeDisabled();
  });

  it("后端真实码（service_start_failed / connect_token_used）显示分段原因", async () => {
    stubApi((url) =>
      url.endsWith("/machines/connect-tokens")
        ? json(token())
        : json(session({ failure: { stage: "service", reason: "service_start_failed" } })),
    );
    renderDialog();
    await tick(10);
    await tick(1300);

    expect(screen.getByText("后台服务启动失败")).toBeInTheDocument();
    expect(screen.getByText("后台服务未能启动")).toBeInTheDocument();
    expect(screen.queryByText("机器已连接")).toBeNull();
  });

  it("未登记的失败原因回退安全说明，不当作成功", async () => {
    stubApi((url) =>
      url.endsWith("/machines/connect-tokens")
        ? json(token())
        : json(session({ failure: { stage: "enroll", reason: "future_reason_not_documented" } })),
    );
    renderDialog();
    await tick(10);
    await tick(1300);

    expect(screen.getByText("登记机器失败")).toBeInTheDocument();
    expect(screen.getByText("请重新生成指令后重试")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "完成" })).toBeDisabled();
  });

  it("会话状态查不到时如实显示无法确认，不冒充成功", async () => {
    stubApi((url) =>
      url.endsWith("/machines/connect-tokens")
        ? json(token())
        : json(
            { error: { code: "not_found", message_key: "error.not_found", retryable: false, schema_version: "v1" } },
            404,
          ),
    );
    renderDialog();
    await tick(10);
    await tick(1300);

    expect(screen.getByText("暂时无法确认连接状态")).toBeInTheDocument();
    expect(screen.queryByText("机器已连接")).toBeNull();
  });

  it("服务端未给 session_id 时不轮询也不声称连接成功", async () => {
    const fetchMock = stubApi(() => json(token({ session_id: undefined })));
    renderDialog();
    await tick(MIN_LOADING_MS);

    expect(screen.getByText("暂时无法确认连接状态")).toBeInTheDocument();
    await tick(6000);
    expect(fetchMock.mock.calls.filter(([url]) => String(url).includes("/install/sessions/"))).toHaveLength(0);
  });

  it("关闭弹窗后停止会话轮询", async () => {
    const fetchMock = stubApi((url) =>
      url.endsWith("/machines/connect-tokens") ? json(token()) : json(session({ state: "pending" })),
    );
    const { rerender } = renderDialog();
    await tick(10);
    await tick(1300);
    const before = fetchMock.mock.calls.length;

    rerender(
      <PreferencesProvider>
        <I18nProvider available={["zh-CN", "en"]} preferred="zh-CN">
          <ToastProvider>
            <ConnectMachineDialog open={false} onClose={() => {}} onConnected={() => {}} />
          </ToastProvider>
        </I18nProvider>
      </PreferencesProvider>,
    );
    await tick(10_000);

    expect(fetchMock.mock.calls.length).toBe(before);
  });
});

