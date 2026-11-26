import { beforeEach, describe, expect, it, vi } from "vitest";
import { fireEvent, render, screen, waitFor } from "@testing-library/react";

import { ParticipantDialog } from "@/components/topics/ParticipantDialog";
import { ToastProvider } from "@/components/ui/toast";
import { I18nProvider } from "@/lib/i18n";
import { PreferencesProvider } from "@/providers/preferences";
import type { Agent } from "@/lib/catalog";
import type { Member } from "@/lib/identity";
import type { Topic } from "@/lib/conversation";

const mocks = vi.hoisted(() => ({ updateTopic: vi.fn() }));

vi.mock("@/lib/conversation", async (importOriginal) => {
  const actual = await importOriginal<typeof import("@/lib/conversation")>();
  return {
    ...actual,
    updateTopic: (...args: Parameters<typeof mocks.updateTopic>) => mocks.updateTopic(...args),
  };
});

const SELF: Member = { user_id: "u1", role: "member", app_ids: [], display_name: "陈鹏" };
const OTHER: Member = { user_id: "u2", role: "member", app_ids: [], display_name: "苏禾" };
const AGENT = { id: "agent-1", name: "开发助手", enabled: true, can_use: true } as unknown as Agent;
const UNAVAILABLE_AGENT = { id: "agent-2", name: "停用助手", enabled: false, can_use: true } as unknown as Agent;

const TOPIC = {
  id: "t1",
  workspace_id: "ws-1",
  title: "结算对账",
  visibility: "private",
  mode: "directed",
  status: "in_progress",
  owner: { kind: "user", id: "u1" },
  participants: [
    { kind: "user", id: "u1", name: "陈鹏", role: "owner" },
    { kind: "agent", id: "agent-1", name: "开发助手", role: "member" },
  ],
  subtopics: [],
  watermark: 0,
  pending_work: 0,
  created_by: "u1",
  created_at: "2026-11-05T06:00:00Z",
  updated_at: "2026-11-05T06:00:00Z",
  version: 1,
} as unknown as Topic;

function renderDialog() {
  return render(
    <PreferencesProvider>
      <I18nProvider available={["zh-CN"]} preferred="zh-CN">
        <ToastProvider>
          <ParticipantDialog
            open
            config={{ baseUrl: "", token: "t", workspaceId: "w1" }}
            topic={TOPIC}
            agents={[AGENT, UNAVAILABLE_AGENT]}
            members={[SELF, OTHER]}
            currentUserId="u1"
            onClose={() => undefined}
            onUpdated={() => undefined}
            onFailure={() => undefined}
          />
        </ToastProvider>
      </I18nProvider>
    </PreferencesProvider>,
  );
}

beforeEach(() => {
  mocks.updateTopic.mockReset();
  mocks.updateTopic.mockResolvedValue(TOPIC);
});

describe("话题拉人", () => {
  it("不把自己列进可勾选项", () => {
    renderDialog();

    expect(screen.queryByRole("button", { name: /陈鹏/ })).toBeNull();
    expect(screen.getByRole("button", { name: /苏禾/ })).toBeTruthy();
  });

  it("不列出不能使用的 Agent", () => {
    renderDialog();

    expect(screen.queryByRole("button", { name: /停用助手/ })).toBeNull();
    expect(screen.getByRole("button", { name: /开发助手/ })).toBeTruthy();
  });

  it("提交时保留自己，不会把自己移出话题", async () => {
    renderDialog();

    fireEvent.click(screen.getByRole("button", { name: /苏禾/ }));
    fireEvent.click(screen.getByRole("button", { name: "保存" }));

    await waitFor(() => expect(mocks.updateTopic).toHaveBeenCalledTimes(1));
    const body = mocks.updateTopic.mock.calls[0]![2];
    expect(body.participants).toEqual([
      { kind: "agent", id: "agent-1" },
      { kind: "user", id: "u2" },
      { kind: "user", id: "u1" },
    ]);
  });
});
