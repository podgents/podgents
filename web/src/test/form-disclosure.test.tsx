import { describe, expect, it, vi } from "vitest";
import { fireEvent, render, screen, waitFor } from "@testing-library/react";

import { AgentBasicFields } from "@/components/agents/AgentBasicFields";
import { AppCreateSheet } from "@/components/apps/AppCreateSheet";
import { emptyDraft } from "@/components/agents/draft";
import { NewTopicDialog } from "@/components/topics/NewTopicDialog";
import { FormDisclosure } from "@/components/ui/form-disclosure";
import { useAgentDelegation } from "@/components/create/delegation";
import { ToastProvider } from "@/components/ui/toast";
import { I18nProvider } from "@/lib/i18n";
import type { Agent, Machine } from "@/lib/catalog";
import { PreferencesProvider } from "@/providers/preferences";

/**
 * Create forms show required fields first and collapse secondary fields into "More settings".
 * Collapsed sections show a one-line summary, use Radix semantics, and cannot be tabbed into.
 * Agent creation still exposes every field.
 */

vi.mock("@/hooks/useMembers", () => ({
  useMembers: () => ({ members: [], loading: false, failure: null, reload: () => undefined }),
}));

vi.mock("@/hooks/useDelivery", () => ({
  useDeliveryConnections: () => ({ data: [], loading: false, failure: null, reload: () => undefined }),
}));

vi.mock("@/hooks/useCatalog", async (importOriginal) => {
  const actual = await importOriginal<typeof import("@/hooks/useCatalog")>();
  return {
    ...actual,
    useProjects: () => ({ data: [], loading: false, failure: null, reload: () => undefined }),
    useAgents: () => ({ data: [AGENT_FOR_DELEGATION], loading: false, failure: null, reload: () => undefined }),
  };
});

vi.mock("@/lib/session", async (importOriginal) => {
  const actual = await importOriginal<typeof import("@/lib/session")>();
  return {
    ...actual,
    useSession: () => ({
      config: { baseUrl: "", workspaceId: "w1", token: "t" },
      user: { id: "user-1", display_name: "林知远" },
    }),
  };
});

vi.mock("@/lib/conversation", async (importOriginal) => {
  const actual = await importOriginal<typeof import("@/lib/conversation")>();
  return { ...actual, createTopic: vi.fn(async () => ({ id: "topic-9" })) };
});

vi.mock("@/lib/router", async (importOriginal) => {
  const actual = await importOriginal<typeof import("@/lib/router")>();
  return { ...actual, navigate: vi.fn() };
});

function wrap(node: React.ReactNode) {
  return render(
    <PreferencesProvider>
      <I18nProvider preferred="zh-CN">{node}</I18nProvider>
    </PreferencesProvider>,
  );
}

function wrapWithToast(node: React.ReactNode) {
  return render(
    <PreferencesProvider>
      <I18nProvider preferred="zh-CN">
        <ToastProvider>{node}</ToastProvider>
      </I18nProvider>
    </PreferencesProvider>,
  );
}

const AGENT_FOR_DELEGATION = {
  id: "agent-9",
  name: "开发助手",
  visibility: "public",
  public: true,
  enabled: true,
  created_by: "user-1",
} as unknown as Agent;

const MACHINE = {
  id: "machine-1",
  name: "chenpeman-mac",
  os: "darwin",
  arch: "arm64",
  daemon_state: "online",
  tools: [{ tool: "claude-code", installed: true, version: "2.1.270", authenticated: true, capabilities: [], models: [] }],
  runtime_skills: [],
  registrations: [],
  created_at: "2026-11-01T00:00:00Z",
  version: 1,
} as unknown as Machine;

describe("折叠区（FormDisclosure）", () => {
  it("默认收起：给出摘要，子树 inert，展开后可见", async () => {
    wrap(
      <FormDisclosure label="更多设置" summary="公开 · 定向">
        <button type="button">内部动作</button>
      </FormDisclosure>,
    );

    const trigger = screen.getByRole("button", { name: /更多设置/ });
    expect(trigger.getAttribute("aria-expanded")).toBe("false");
    expect(screen.getByText("公开 · 定向")).toBeTruthy();

    const region = document.getElementById(trigger.getAttribute("aria-controls") ?? "");
    expect(region?.hasAttribute("inert")).toBe(true);

    fireEvent.click(trigger);
    await waitFor(() => expect(trigger.getAttribute("aria-expanded")).toBe("true"));
    expect(document.getElementById(trigger.getAttribute("aria-controls") ?? "")?.hasAttribute("inert")).toBe(false);
    expect(screen.getByRole("button", { name: "内部动作" })).toBeTruthy();
  });
});

describe("新建话题：主项在前，次要项折叠", () => {
  it("首屏只有首条内容必填，标题自动生成，负责人/可见性等在更多设置里", () => {
    wrapWithToast(
      <NewTopicDialog
        open
        config={{ baseUrl: "", token: "t", workspaceId: "w1" }}
        currentUserId="user-1"
        agents={[]}
        members={[]}
        groups={[]}
        projects={[]}
        onClose={() => undefined}
        onCreated={() => undefined}
      />,
    );

    // Primary: first message is required; title is generated server-side and not shown.
    const labels = Array.from(document.querySelectorAll("label")).map((node) => node.textContent?.trim() ?? "");
    expect(labels.filter((text) => text.includes("必填"))).toHaveLength(1);
    expect(labels.some((text) => text.startsWith("标题"))).toBe(false);
    expect((screen.getByRole("button", { name: /创建并发送/ }) as HTMLButtonElement).disabled).toBe(true);

    // Secondary fields are collapsed by default; the summary shows their values.
    const more = screen.getByRole("button", { name: /更多设置/ });
    expect(more.getAttribute("aria-expanded")).toBe("false");
    expect(screen.getByText(/公开 · 自由发言/)).toBeTruthy();
  });
});

describe("新建 Agent：折叠区仍能填到全部字段", () => {
  it("可见性、工作目录与启动参数在更多设置内，展开后可编辑", async () => {
    const onChange = vi.fn();
    wrap(
      <AgentBasicFields
        layout="create"
        draft={{ ...emptyDraft(), machine_id: "machine-1", name: "" }}
        machines={[MACHINE]}
        errors={{}}
        onChange={onChange}
      />,
    );

    // Primary: name (placeholder only), responsibilities, and role prompt.
    expect(screen.getByPlaceholderText("例如：结算后端")).toBeTruthy();
    expect(screen.getByText("职责")).toBeTruthy();
    expect(screen.getByText("角色提示词")).toBeTruthy();

    fireEvent.change(screen.getByLabelText("职责"), { target: { value: "负责结算链路" } });
    expect(onChange).toHaveBeenCalledWith({ description: "负责结算链路" });

    const more = screen.getByRole("button", { name: /更多设置/ });
    expect(more.getAttribute("aria-expanded")).toBe("false");

    fireEvent.click(more);
    await waitFor(() => expect(more.getAttribute("aria-expanded")).toBe("true"));

    fireEvent.change(screen.getByLabelText("工作目录"), { target: { value: "workspaces/pay" } });
    expect(onChange).toHaveBeenCalledWith({ work_dir: "workspaces/pay" });
    expect(screen.getByLabelText("启动参数")).toBeTruthy();
    expect(screen.getByText("可见性")).toBeTruthy();
  });
});

describe("新建应用：交付来源与主干分支", () => {
  it("支持在仓库构建与已有镜像之间切换并显示对应字段", () => {
    wrapWithToast(<AppCreateSheet open onClose={() => undefined} onSaved={() => undefined} />);

    expect(screen.getByLabelText("名称")).toBeTruthy();
    expect(screen.getByLabelText("仓库地址")).toBeTruthy();
    expect(screen.getByLabelText("主干分支")).toBeTruthy();

    fireEvent.click(screen.getByRole("radio", { name: /镜像/ }));
    expect(screen.getByLabelText("镜像引用")).toBeTruthy();
    expect(screen.queryByLabelText("仓库地址")).toBeNull();
  });
});

describe("通过智能体新建", () => {
  function DelegationHarness() {
    const state = useAgentDelegation();
    return (
      <div>
        <button type="button" onClick={() => state.openPicker()}>
          打开选择
        </button>
        <button type="button" onClick={() => state.choose(AGENT_FOR_DELEGATION)}>
          选智能体
        </button>
        <button type="button" onClick={() => state.setBrief("要一个结算下单 API")}>
          写说明
        </button>
        <button
          type="button"
          onClick={() =>
            void state.submit({
              kind: "app",
              title: "新建应用：checkout-api",
              fields: [
                { label: "名称", value: "checkout-api" },
                { label: "说明", value: "" },
              ],
            })
          }
        >
          交给它
        </button>
      </div>
    );
  }

  it("创建一个指定发言的话题，首条消息 @ 智能体并带上表单值", async () => {
    const conversation = await import("@/lib/conversation");
    const router = await import("@/lib/router");
    wrapWithToast(<DelegationHarness />);

    fireEvent.click(screen.getByRole("button", { name: "打开选择" }));
    fireEvent.click(screen.getByRole("button", { name: "选智能体" }));
    fireEvent.click(screen.getByRole("button", { name: "写说明" }));
    fireEvent.click(screen.getByRole("button", { name: "交给它" }));

    await waitFor(() => expect(conversation.createTopic).toHaveBeenCalledTimes(1));
    const body = vi.mocked(conversation.createTopic).mock.calls[0]![1];
    expect(body.title).toBe("新建应用：checkout-api");
    expect(body.mode).toBe("directed");
    expect(body.participants).toEqual([{ kind: "agent", id: "agent-9" }]);
    expect(body.first_message.mentions).toEqual(["agent-9"]);
    expect(body.first_message.body).toContain("@开发助手");
    expect(body.first_message.body).toContain("名称：checkout-api");
    expect(body.first_message.body).toContain("要一个结算下单 API");
    // Omit empty values from the message to avoid sending empty fields.
    expect(body.first_message.body).not.toContain("说明：");
    await waitFor(() => expect(router.navigate).toHaveBeenCalledWith("topics/topic-9"));
  });
});

