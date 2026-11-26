import { beforeEach, describe, expect, it, vi } from "vitest";
import { fireEvent, render, screen, waitFor, within } from "@testing-library/react";

import { VersionHistoryPane } from "@/components/agents/VersionHistoryPane";
import { ToastProvider } from "@/components/ui/toast";
import { I18nProvider } from "@/lib/i18n";
import type { Agent, AgentConfigVersion } from "@/lib/catalog";
import { ApiFailure } from "@/lib/errors";
import { PreferencesProvider } from "@/providers/preferences";

/**
 * Version history and restore semantics:
 * - Each entry shows time, actor, and changed fields, never a version number.
 * - Restore appends a version with the current version as a precondition and returns the new config to the page.
 * - Sensitive variables with unavailable encrypted values are reported instead of claiming a complete restore.
 */

const mockSession = vi.hoisted(() => ({
  can: vi.fn(() => true),
  status: "authenticated" as const,
  config: { baseUrl: "http://control.test", workspaceId: "w1", token: "t" },
  user: { id: "u1", email: "u1@example.dev", display_name: "U1", locale: "zh-CN", timezone: "UTC" },
  workspaces: [{ id: "w1", name: "空间", role: "admin" }],
  workspace: { id: "w1", name: "空间", role: "admin" },
  token: "t",
  role: "admin",
}));

vi.mock("@/lib/session", () => ({
  useSession: () => mockSession,
  useOptionalSession: () => mockSession,
}));

const restoreMock = vi.hoisted(() => vi.fn());
vi.mock("@/lib/catalog", async (importOriginal) => {
  const actual = await importOriginal<typeof import("@/lib/catalog")>();
  return { ...actual, restoreAgentVersion: restoreMock };
});

const AGENT: Agent = {
  id: "a1",
  name: "Pi",
  visibility: "private",
  public: false,
  enabled: true,
  config_version: 3,
  machine_id: "m1",
  tool: "pi",
  model: "",
  thinking_level: "",
  fast_mode: false,
  launch_args: [],
  role_prompt: "你是助手",
  work_dir: "",
  my_permission_points: ["collab.topic.message"],
  grantable_permission_points: ["collab.topic.message"],
  can_use: true,
  skills: [],
  runtime_skills: [],
  mcp_servers: [],
  variables: [],
  avatar: "",
  created_by: "u1",
  created_at: "2026-11-01T10:00:00Z",
  updated_at: "2026-11-07T10:00:00Z",
};

const VERSIONS: AgentConfigVersion[] = [
  {
    version: 3,
    created_by: "u2",
    created_at: "2026-11-07T10:00:00Z",
    current: true,
    changes: ["role_prompt", "model"],
  },
  {
    version: 2,
    created_by: "u1",
    created_at: "2026-11-05T10:00:00Z",
    current: false,
    restored_from: 1,
    changes: ["skills"],
  },
  { version: 1, created_by: "u1", created_at: "2026-11-01T10:00:00Z", current: false, changes: [] },
];

const ACTORS: Record<string, string> = { u1: "陈鹏", u2: "林舟" };

function wrap(node: React.ReactNode) {
  return (
    <PreferencesProvider>
      <I18nProvider available={["zh-CN", "en"]} preferred="zh-CN">
        <ToastProvider>{node}</ToastProvider>
      </I18nProvider>
    </PreferencesProvider>
  );
}

/** Click "Restore" for the initial config in the list, then "Restore" in the confirmation dialog. */
function clickRevert() {
  const listButtons = screen.getAllByRole("button", { name: /恢复/ });
  fireEvent.click(listButtons[listButtons.length - 1]!);
  const dialog = screen.getByRole("dialog");
  fireEvent.click(within(dialog).getByRole("button", { name: /恢复/ }));
}

function renderPane(options: { canManage?: boolean; dirtyChanges?: number } = {}) {
  const onRestored = vi.fn(
    (_agent: Agent, _unrestored: string[]) => {},
  );
  render(
    wrap(
      <VersionHistoryPane
        agent={AGENT}
        versions={{ data: VERSIONS, loading: false, failure: null, reload: () => {} }}
        actorName={(id) => ACTORS[id] ?? id}
        canManage={options.canManage ?? true}
        dirtyChanges={options.dirtyChanges ?? 0}
        onRestored={onRestored}
      />,
    ),
  );
  return { onRestored };
}

describe("版本记录", () => {
  beforeEach(() => {
    restoreMock.mockReset();
  });

  it("按时间与人展示记录，不出现 v 版本号", () => {
    renderPane();

    expect(screen.getAllByText("生效中")[0]!).toBeInTheDocument();
    // Show each change for the current entry and relative time for historical entries.
    expect(screen.getByText("提示词")).toBeInTheDocument();
    expect(screen.getByText("模型")).toBeInTheDocument();
    // The initial config has no comparison target, so label it as initial instead of listing fields.
    expect(screen.getByText("初始配置")).toBeInTheDocument();
    expect(screen.getByText("由历史恢复")).toBeInTheDocument();
    expect(screen.getAllByText("陈鹏").length).toBeGreaterThan(0);
    expect(screen.getByText("林舟")).toBeInTheDocument();

    // Page text should not contain version numbers such as "v2/v3".
    expect(document.body.textContent).not.toMatch(/\bv[0-9]+\b/);
  });

  it("恢复需要确认，并按当前版本加前置条件", async () => {
    restoreMock.mockResolvedValue({ ...AGENT, config_version: 4, unrestored_secrets: [] });
    const { onRestored } = renderPane();

    const listButtons = screen.getAllByRole("button", { name: /恢复/ });
    fireEvent.click(listButtons[listButtons.length - 1]!);
    expect(screen.getByText("恢复这份配置？")).toBeInTheDocument();
    expect(screen.getByText(/后续运行使用恢复后的配置/)).toBeInTheDocument();

    const dialog = screen.getByRole("dialog");
    fireEvent.click(within(dialog).getByRole("button", { name: /恢复/ }));
    await waitFor(() => expect(restoreMock).toHaveBeenCalledTimes(1));
    expect(restoreMock.mock.calls[0]![3]).toBe(1);
    expect(restoreMock.mock.calls[0]![4]).toBe(3);
    await waitFor(() => expect(onRestored).toHaveBeenCalled());
    expect(onRestored.mock.calls[0]![0].config_version).toBe(4);
    expect(onRestored.mock.calls[0]![1]).toEqual([]);
  });

  it("恢复后密文不可用的敏感变量如实回报", async () => {
    restoreMock.mockResolvedValue({ ...AGENT, config_version: 4, unrestored_secrets: ["GITLAB_TOKEN"] });
    const { onRestored } = renderPane();

    clickRevert();

    await waitFor(() => expect(onRestored).toHaveBeenCalled());
    expect(onRestored.mock.calls[0]![1]).toEqual(["GITLAB_TOKEN"]);
    await waitFor(() => expect(screen.getByText(/GITLAB_TOKEN 的敏感值已不可用/)).toBeInTheDocument());
  });

  it("有未保存修改时先提示会被丢弃", () => {
    renderPane({ dirtyChanges: 2 });
    const listButtons = screen.getAllByRole("button", { name: /恢复/ });
    fireEvent.click(listButtons[listButtons.length - 1]!);
    expect(screen.getByText(/未保存的 2 项修改会被丢弃/)).toBeInTheDocument();
  });

  it("恢复失败时就地说明原因，不关闭确认框", async () => {
    restoreMock.mockRejectedValue(
      new ApiFailure({
        code: "precondition_failed",
        message_key: "error.precondition_failed",
        retryable: false,
        schema_version: "v1",
        details: {},
      }),
    );
    renderPane();

    clickRevert();

    await waitFor(() => expect(restoreMock).toHaveBeenCalled());
    await waitFor(() => expect(screen.getByText("恢复这份配置？")).toBeInTheDocument());
    expect(document.body.textContent).toMatch(/precondition_failed|前置条件/);
  });

  it("只读用户看不到恢复入口", () => {
    renderPane({ canManage: false });
    expect(screen.queryByRole("button", { name: /恢复/ })).toBeNull();
    expect(screen.getAllByText("生效中")[0]!).toBeInTheDocument();
  });
});

