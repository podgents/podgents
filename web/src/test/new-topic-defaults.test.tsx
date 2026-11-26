import { beforeEach, describe, expect, it, vi } from "vitest";
import { fireEvent, render, screen, waitFor } from "@testing-library/react";

import { NewTopicDialog } from "@/components/topics/NewTopicDialog";
import { ToastProvider } from "@/components/ui/toast";
import { I18nProvider } from "@/lib/i18n";
import { PreferencesProvider } from "@/providers/preferences";
import type { Agent, WorkGroup } from "@/lib/catalog";
import type { Member } from "@/lib/identity";
import { typeInto } from "./editor";

const mocks = vi.hoisted(() => ({ createTopic: vi.fn() }));

vi.mock("@/lib/conversation", async (importOriginal) => {
  const actual = await importOriginal<typeof import("@/lib/conversation")>();
  return {
    ...actual,
    createTopic: (...args: Parameters<typeof mocks.createTopic>) => mocks.createTopic(...args),
  };
});

const AGENTS = [
  { id: "agent-1", name: "开发助手", enabled: true, can_use: true },
  { id: "agent-2", name: "别人的助手", enabled: true, can_use: false },
  { id: "agent-3", name: "停用助手", enabled: false, can_use: true },
] as unknown as Agent[];
const MEMBERS = [
  { user_id: "user-1", display_name: "陈鹏", email: "chen@example.dev" },
  { user_id: "user-2", display_name: "小林", email: "lin@example.dev" },
] as unknown as Member[];
const GROUPS = [
  {
    id: "group-1",
    name: "开发牛马",
    members: [{ id: "agent-1", name: "开发助手", enabled: true, available: true }],
    routing_rules: [],
  },
  {
    id: "group-2",
    name: "含不可用成员",
    members: [{ id: "agent-2", name: "别人的助手", enabled: true, available: false }],
    routing_rules: [],
  },
] as unknown as WorkGroup[];

function renderDialog() {
  return render(
    <PreferencesProvider>
      <I18nProvider available={["zh-CN"]} preferred="zh-CN">
        <ToastProvider>
          <NewTopicDialog
            open
            config={{ baseUrl: "", token: "t", workspaceId: "w1" }}
            currentUserId="user-1"
            agents={AGENTS}
            members={MEMBERS}
            groups={GROUPS}
            projects={[]}
            onClose={() => undefined}
            onCreated={() => undefined}
          />
        </ToastProvider>
      </I18nProvider>
    </PreferencesProvider>,
  );
}

async function createTopicWith(body: string) {
  const editor = screen.getByRole("textbox", { name: /首条内容/ });
  typeInto(editor, body);
  fireEvent.click(screen.getByRole("button", { name: /创建并发送/ }));
  await waitFor(() => expect(mocks.createTopic).toHaveBeenCalledTimes(1));
  return mocks.createTopic.mock.calls[0]![1];
}

beforeEach(() => {
  mocks.createTopic.mockReset();
  mocks.createTopic.mockResolvedValue({ id: "topic-9" });
});

describe("新话题的默认取值与本地记忆", () => {
  it("没有记忆时按自由发言、公开创建", async () => {
    renderDialog();

    const body = await createTopicWith("给归档页补一个空状态");
    expect(body.mode).toBe("free");
    expect(body.visibility).toBe("public");
    expect(body.participants).toEqual([]);
  });

  it("沿用上次创建用的参与者、发言模式与可见性", async () => {
    window.localStorage.setItem(
      "podgents.newTopicDefaults.w1",
      JSON.stringify({ visibility: "private", mode: "directed", participants: [{ kind: "agent", id: "agent-1" }] }),
    );
    renderDialog();

    expect(await screen.findByText("开发助手")).toBeTruthy();
    const body = await createTopicWith("按上次的名单再叫一次");
    expect(body.mode).toBe("directed");
    expect(body.visibility).toBe("private");
    expect(body.participants).toEqual([{ kind: "agent", id: "agent-1" }]);
  });

  it("自己不在候选名单里，已经不存在的参与者不会被带出", async () => {
    window.localStorage.setItem(
      "podgents.newTopicDefaults.w1",
      JSON.stringify({
        visibility: "public",
        mode: "free",
        participants: [
          { kind: "agent", id: "agent-1" },
          { kind: "user", id: "user-gone" },
        ],
      }),
    );
    renderDialog();

    fireEvent.click(screen.getByRole("button", { name: /添加参与者/ }));
    expect(await screen.findByText("小林")).toBeTruthy();
    expect(screen.queryByText("陈鹏")).toBeNull();

    const body = await createTopicWith("把上次的名单带过来");
    expect(body.participants).toEqual([{ kind: "agent", id: "agent-1" }]);
  });

  it("参与者候选只列出能用的 Agent", async () => {
    renderDialog();

    fireEvent.click(screen.getByRole("button", { name: /添加参与者/ }));
    expect(await screen.findByText("开发助手")).toBeTruthy();
    expect(screen.queryByText("别人的助手")).toBeNull();
    expect(screen.queryByText("停用助手")).toBeNull();
  });

  it("工作群候选只列出成员都能用的", async () => {
    renderDialog();

    fireEvent.click(screen.getByRole("button", { name: /更多设置/ }));
    fireEvent.click(screen.getByRole("combobox", { name: "工作群" }));
    expect(await screen.findByRole("option", { name: /开发牛马/ })).toBeTruthy();
    expect(screen.queryByRole("option", { name: /含不可用成员/ })).toBeNull();
  });

  it("创建成功后把这次的选择记下来", async () => {
    renderDialog();

    fireEvent.click(screen.getByRole("button", { name: /添加参与者/ }));
    fireEvent.click(await screen.findByText("开发助手"));
    await createTopicWith("记住这次的名单");

    const saved = JSON.parse(window.localStorage.getItem("podgents.newTopicDefaults.w1") ?? "{}");
    expect(saved).toEqual({ visibility: "public", mode: "free", participants: [{ kind: "agent", id: "agent-1" }] });
  });
});
