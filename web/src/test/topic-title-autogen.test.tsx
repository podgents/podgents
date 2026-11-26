import { describe, expect, it, vi } from "vitest";
import { fireEvent, render, screen, waitFor } from "@testing-library/react";

import { NewTopicDialog } from "@/components/topics/NewTopicDialog";
import { typeInto } from "./editor";
import { ToastProvider } from "@/components/ui/toast";
import { I18nProvider } from "@/lib/i18n";
import { PreferencesProvider } from "@/providers/preferences";
import type { Topic } from "@/lib/conversation";

vi.mock("@/lib/conversation", async (importOriginal) => {
  const actual = await importOriginal<typeof import("@/lib/conversation")>();
  return {
    ...actual,
    createTopic: vi.fn(),
  };
});

const TOPIC = {
  id: "topic-1",
  workspace_id: "w1",
  title: "父话题",
  visibility: "public",
  status: "todo",
  mode: "directed",
  owner: { kind: "user", id: "u1", name: "林澈" },
  participants: [],
  subtopics: [],
  watermark: 0,
  pending_work: 0,
  created_by: "u1",
  created_at: "2026-11-04T10:00:00Z",
  updated_at: "2026-11-04T10:00:00Z",
  version: 1,
} as unknown as Topic;

function wrap(node: React.ReactNode) {
  return (
    <I18nProvider available={["zh-CN", "en"]} preferred="zh-CN">
      <PreferencesProvider>
        <ToastProvider>{node}</ToastProvider>
      </PreferencesProvider>
    </I18nProvider>
  );
}

describe("话题标题自动生成", () => {
  it("新建话题不再要求标题，创建负载不包含手工标题", async () => {
    const conversation = await import("@/lib/conversation");
    vi.mocked(conversation.createTopic).mockResolvedValueOnce(TOPIC);
    const created = vi.fn();

    render(
      wrap(
        <NewTopicDialog
          open
          config={{ baseUrl: "", token: "t", workspaceId: "w1" }}
          currentUserId="u1"
          agents={[]}
          members={[]}
          groups={[]}
          projects={[]}
          onClose={() => undefined}
          onCreated={created}
        />,
      ),
    );

    expect(screen.queryByRole("textbox", { name: /标题/ })).toBeNull();
    const editor = screen.getByRole("textbox", { name: /首条内容/ });
    typeInto(editor, "修复登录跳转后无法进入首页");
    fireEvent.click(screen.getByRole("button", { name: "创建并发送" }));

    await waitFor(() => expect(conversation.createTopic).toHaveBeenCalledTimes(1));
    const call = vi.mocked(conversation.createTopic).mock.calls.at(0);
    if (!call) throw new Error("createTopic was not called");
    const payload = call[1];
    expect(payload.title).toBeUndefined();
    expect(payload.first_message.body).toBe("修复登录跳转后无法进入首页");
    await waitFor(() => expect(created).toHaveBeenCalledWith(TOPIC));
  });
});
