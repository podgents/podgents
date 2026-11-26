import { beforeEach, describe, expect, it, vi } from "vitest";
import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import type { ReactNode } from "react";

const getSessionMock = vi.hoisted(() => vi.fn());
const updateMeMock = vi.hoisted(() => vi.fn());

vi.mock("@/lib/api", async (importOriginal) => {
  const actual = await importOriginal<typeof import("@/lib/api")>();
  return { ...actual, getSession: getSessionMock, updateMe: updateMeMock };
});

import { PreferencesPane } from "@/components/settings/PreferencesPane";
import { ToastProvider } from "@/components/ui/toast";
import { I18nProvider } from "@/lib/i18n";
import { SessionProvider } from "@/lib/session";
import { PreferencesProvider } from "@/providers/preferences";

const SESSION = {
  user: {
    id: "u1",
    email: "chen@example.dev",
    display_name: "陈鹏",
    locale: "zh-CN" as const,
    timezone: "Asia/Shanghai",
    avatar: "",
  },
  workspaces: [{ id: "w1", name: "示例空间", role: "member" as const }],
};

function wrap(node: ReactNode) {
  return (
    <PreferencesProvider>
      <I18nProvider available={["zh-CN", "en"]} preferred="zh-CN">
        <ToastProvider>
          <SessionProvider>{node}</SessionProvider>
        </ToastProvider>
      </I18nProvider>
    </PreferencesProvider>
  );
}

beforeEach(() => {
  getSessionMock.mockReset();
  updateMeMock.mockReset();
  window.localStorage.setItem("podgents.sessionToken", "token");
  getSessionMock.mockResolvedValue(SESSION);
  updateMeMock.mockImplementation(async (_config, patch: Record<string, unknown>) => ({ ...SESSION.user, ...patch }));
});

/**
 * Account avatar: the profile card edits the draft and saves avatar + display name together
 * via `PATCH /me`, so the picker never writes on its own.
 */
describe("个人资料头像", () => {
  it("选择头像后与显示名一起保存", async () => {
    render(wrap(<PreferencesPane />));
    await waitFor(() => expect(screen.getByDisplayValue("陈鹏")).toBeInTheDocument());
    expect(screen.getByRole("button", { name: "保存" })).toBeDisabled();

    fireEvent.click(screen.getByRole("button", { name: "添加头像" }));
    fireEvent.click(screen.getByRole("button", { name: "圆球天线 · 陶土橙" }));
    expect(screen.getByRole("button", { name: "保存" })).not.toBeDisabled();

    fireEvent.click(screen.getByRole("button", { name: "保存" }));
    await waitFor(() => expect(updateMeMock).toHaveBeenCalled());
    const [, patch] = updateMeMock.mock.calls[0]!;
    expect(patch).toEqual({
      display_name: "陈鹏",
      avatar: "set:agent:agent-01-ball-terra",
    });
  });

  it("已有头像时直接显示更换入口", async () => {
    getSessionMock.mockResolvedValue({ ...SESSION, user: { ...SESSION.user, avatar: "emoji:🐳" } });
    render(wrap(<PreferencesPane />));
    await waitFor(() => expect(screen.getByDisplayValue("陈鹏")).toBeInTheDocument());
    expect(screen.getByRole("button", { name: "更换头像" })).toBeInTheDocument();
  });
});
