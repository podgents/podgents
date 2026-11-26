import { beforeEach, describe, expect, it, vi } from "vitest";
import { fireEvent, render, screen, waitFor } from "@testing-library/react";

const getSessionMock = vi.hoisted(() => vi.fn());
const loginMock = vi.hoisted(() => vi.fn());

vi.mock("@/lib/api", async (importOriginal) => {
  const actual = await importOriginal<typeof import("@/lib/api")>();
  return { ...actual, getSession: getSessionMock, login: loginMock };
});

import { SessionProvider, useSession } from "@/lib/session";

const SESSION = {
  user: {
    id: "u1",
    email: "chen@example.com",
    display_name: "陈鹏",
    locale: "zh-CN" as const,
    timezone: "Asia/Shanghai",
  },
  workspaces: [{ id: "w1", name: "示例空间", role: "member" as const }],
};

function Probe() {
  const session = useSession();
  return (
    <div>
      <span>{session.status}</span>
      <span>{session.user?.display_name ?? ""}</span>
      <button type="button" onClick={() => void session.login("password", { email: "chen@example.com", password: "secret" })}>
        login
      </button>
    </div>
  );
}

beforeEach(() => {
  getSessionMock.mockReset();
  loginMock.mockReset();
});

/**
 * Session persistence: the token lives in localStorage, so a reload, a reopened tab
 * or an installed web app restores the login instead of dropping it with the tab session.
 */
describe("登录状态持久化", () => {
  it("重新打开页面时从 localStorage 恢复会话", async () => {
    getSessionMock.mockResolvedValue(SESSION);
    window.localStorage.setItem("podgents.sessionToken", "saved-token");

    render(
      <SessionProvider>
        <Probe />
      </SessionProvider>,
    );

    await waitFor(() => expect(screen.getByText("authenticated")).toBeInTheDocument());
    expect(screen.getByText("陈鹏")).toBeInTheDocument();
    expect(getSessionMock).toHaveBeenCalledWith({ baseUrl: "", token: "saved-token" });
    expect(window.localStorage.getItem("podgents.sessionToken")).toBe("saved-token");
  });

  it("登录成功后把令牌写入 localStorage", async () => {
    getSessionMock.mockResolvedValueOnce(SESSION);
    loginMock.mockResolvedValue({ token: "fresh-token", expires_at: "2026-12-11T00:00:00Z" });

    render(
      <SessionProvider>
        <Probe />
      </SessionProvider>,
    );

    await waitFor(() => expect(screen.getByText("anonymous")).toBeInTheDocument());
    fireEvent.click(screen.getByRole("button", { name: "login" }));

    await waitFor(() => expect(screen.getByText("authenticated")).toBeInTheDocument());
    expect(window.localStorage.getItem("podgents.sessionToken")).toBe("fresh-token");
  });
});
