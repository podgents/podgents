import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";

import { ToastProvider } from "@/components/ui/toast";
import { I18nProvider } from "@/lib/i18n";
import {
  listNotifications,
  markNotificationsForLink,
  RUN_NOTIFICATION_TYPES,
  type NotificationItem,
} from "@/lib/notifications";
import { NotificationProvider, useOptionalNotifications } from "@/providers/notifications";
import { PreferencesProvider } from "@/providers/preferences";

vi.mock("@/lib/notifications", async (importOriginal) => {
  const actual = await importOriginal<typeof import("@/lib/notifications")>();
  return {
    ...actual,
    listNotifications: vi.fn(),
    markNotificationsForLink: vi.fn(),
    streamNotifications: vi.fn(() => new Promise(() => undefined)),
  };
});

const CONFIG = { baseUrl: "", workspaceId: "ws-1", token: "t" };
const listNotificationsMock = vi.mocked(listNotifications);
const markNotificationsForLinkMock = vi.mocked(markNotificationsForLink);

function notice(id: string, link: string, type = "agent.run_succeeded"): NotificationItem {
  return {
    sequence: Number(id.slice(1)),
    id,
    category: type.startsWith("agent.run_") ? "run" : "agent",
    type,
    severity: "success",
    title: "Pi 运行完成",
    body: "话题",
    link,
    created_at: "2026-11-18T02:00:00Z",
  };
}

function Probe() {
  const notifications = useOptionalNotifications();
  return (
    <div>
      <span data-testid="unread">{notifications?.unread ?? 0}</span>
      <span data-testid="unread-topic">
        {notifications?.items.filter((item) => !item.read_at).map((item) => item.id).join(",") ?? ""}
      </span>
      <button
        type="button"
        onClick={() => void notifications?.markLinkRead("topics/t-1", RUN_NOTIFICATION_TYPES)}
      >
        read-topic
      </button>
    </div>
  );
}

beforeEach(() => {
  vi.clearAllMocks();
  listNotificationsMock.mockResolvedValue({
    items: [
      notice("n1", "topics/t-1"),
      notice("n2", "topics/t-1", "agent.operation_requested"),
      notice("n3", "topics/t-2"),
    ],
    unread: 3,
    cursor: 3,
    has_more: false,
  });
  markNotificationsForLinkMock.mockResolvedValue({ unread: 2 });
});

describe("话题已读同步通知", () => {
  it("只把指向该话题的运行通知标记已读", async () => {
    render(
      <I18nProvider available={["zh-CN"]} preferred="zh-CN">
        <PreferencesProvider>
          <ToastProvider>
            <NotificationProvider config={CONFIG} scope="ws-1|u1">
              <Probe />
            </NotificationProvider>
          </ToastProvider>
        </PreferencesProvider>
      </I18nProvider>,
    );

    await waitFor(() => expect(screen.getByTestId("unread")).toHaveTextContent("3"));
    fireEvent.click(screen.getByRole("button", { name: "read-topic" }));

    await waitFor(() =>
      expect(markNotificationsForLinkMock).toHaveBeenCalledWith(CONFIG, "topics/t-1", RUN_NOTIFICATION_TYPES),
    );
    expect(screen.getByTestId("unread")).toHaveTextContent("2");
    expect(screen.getByTestId("unread-topic")).toHaveTextContent("n2,n3");
  });
});
