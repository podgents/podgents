import { describe, expect, it, vi } from "vitest";
import { act, fireEvent, render, renderHook, screen, waitFor, within } from "@testing-library/react";

import { Composer } from "@/components/topics/Composer";
import { NewTopicStage } from "@/components/topics/NewTopicStage";
import { buildDirectory } from "@/components/topics/directory";
import { useAttachmentDraft } from "@/hooks/useAttachmentDraft";
import type { Agent } from "@/lib/catalog";
import type { Topic, TopicResource } from "@/lib/conversation";
import { I18nProvider } from "@/lib/i18n";
import { PreferencesProvider } from "@/providers/preferences";
import { editorText, typeInto } from "./editor";

const AGENT: Agent = {
  id: "agent-1",
  name: "Gemini Neon",
  visibility: "public",
  public: true,
  enabled: true,
  config_version: 1,
  runtime_kind: "machine",
  machine_id: "m-1",
  tool: "antigravity",
  model: "gemini",
  thinking_level: "",
  fast_mode: false,
  launch_args: [],
  role_prompt: "",
  work_dir: "",
  my_permission_points: [],
  grantable_permission_points: [],
  can_use: true,
  skills: [
    { id: "sk-1", name: "agent-browser", version: 1, available: true },
    { id: "sk-2", name: "lark-doc", version: 1, available: true },
  ],
  runtime_skills: [],
  mcp_servers: [
    { connection_id: "conn-1", name: "linear", endpoint: "https://mcp.linear.app", available: true },
  ],
  variables: [],
  avatar: "",
  created_by: "u-1",
  created_at: "",
  updated_at: "",
};

const TOPIC = {
  id: "topic-slash-1",
  workspace_id: "ws-1",
  title: "斜杠菜单",
  visibility: "public",
  mode: "free",
  status: "in_progress",
  owner: { kind: "user", id: "u-1" },
  participants: [
    { kind: "user", id: "u-1", name: "chenpeman", role: "owner" },
    { kind: "agent", id: "agent-1", name: "Gemini Neon", role: "member" },
  ],
  subtopics: [],
  watermark: 1,
  pending_work: 0,
  created_by: "u-1",
  created_at: "2026-12-09T09:00:00Z",
  updated_at: "2026-12-09T09:00:00Z",
  version: 1,
} as unknown as Topic;

const TOPIC_RESOURCES: TopicResource[] = [
  {
    kind: "file",
    created_at: "2026-12-09T09:00:00Z",
    file: {
      file_id: "aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa",
      name: "spec.md",
      content_type: "text/markdown",
      size_bytes: 4096,
      status: "attached",
    },
  },
];

const directory = buildDirectory(TOPIC, [], [AGENT]);

function renderComposer(overrides?: {
  onAttachExisting?: ReturnType<typeof vi.fn>;
  onOpenSubtopic?: ReturnType<typeof vi.fn>;
}) {
  const onAttachExisting = overrides?.onAttachExisting ?? vi.fn();
  const onOpenSubtopic = overrides?.onOpenSubtopic ?? vi.fn();
  const rendered = render(
    <PreferencesProvider>
      <I18nProvider available={["zh-CN"]} preferred="zh-CN">
        <Composer
          directory={directory}
          presence={new Map()}
          sending={false}
          failure={null}
          attachments={[]}
          onUpload={async () => undefined}
          onRemoveAttachment={() => undefined}
          onAttachExisting={onAttachExisting}
          topicResources={TOPIC_RESOURCES}
          onSend={() => undefined}
          onOpenSubtopic={onOpenSubtopic}
        />
      </I18nProvider>
    </PreferencesProvider>,
  );
  return { ...rendered, onAttachExisting, onOpenSubtopic };
}

describe("composer slash menu", () => {
  it("opens on `/` with skills, MCP, files, and actions and inserts a selected skill", () => {
    renderComposer();
    const editor = screen.getByRole("textbox");
    typeInto(editor, "/");

    const listbox = screen.getByRole("listbox", { name: "命令与资源" });
    expect(within(listbox).getByRole("option", { name: /\/agent-browser/ })).toBeInTheDocument();
    expect(within(listbox).getByRole("option", { name: /linear/ })).toBeInTheDocument();
    expect(within(listbox).getByRole("option", { name: /上传文件/ })).toBeInTheDocument();
    expect(within(listbox).getByRole("option", { name: /spec\.md/ })).toBeInTheDocument();

    fireEvent.mouseDown(within(listbox).getByRole("option", { name: /\/agent-browser/ }));
    expect(screen.queryByRole("listbox")).toBeNull();
    expect(editorText(editor)).toBe("/agent-browser ");
  });

  it("filters by query and supports keyboard navigation with ArrowDown and Enter", () => {
    renderComposer();
    const editor = screen.getByRole("textbox");
    typeInto(editor, "帮我用 /");

    const listbox = screen.getByRole("listbox", { name: "命令与资源" });
    expect(within(listbox).getAllByRole("option")[0]).toHaveAttribute("aria-selected", "true");

    fireEvent.keyDown(editor, { key: "ArrowDown" });
    expect(within(listbox).getAllByRole("option")[1]).toHaveAttribute("aria-selected", "true");

    fireEvent.keyDown(editor, { key: "Enter" });
    expect(screen.queryByRole("listbox")).toBeNull();
    expect(editorText(editor)).toBe("帮我用 /lark-doc ");
  });

  it("inserts MCP reference with `/mcp:<name> ` using Tab", () => {
    renderComposer();
    const editor = screen.getByRole("textbox");
    typeInto(editor, "/lin");

    const listbox = screen.getByRole("listbox", { name: "命令与资源" });
    expect(within(listbox).getByRole("option", { name: /linear/ })).toBeInTheDocument();

    fireEvent.keyDown(editor, { key: "Tab" });
    expect(screen.queryByRole("listbox")).toBeNull();
    expect(editorText(editor)).toBe("/mcp:linear ");
  });

  it("inserts an existing topic file as an attachment reference and notifies onAttachExisting", () => {
    const onAttachExisting = vi.fn();
    renderComposer({ onAttachExisting });
    const editor = screen.getByRole("textbox");
    typeInto(editor, "/spec");

    const listbox = screen.getByRole("listbox", { name: "命令与资源" });
    fireEvent.mouseDown(within(listbox).getByRole("option", { name: /spec\.md/ }));

    expect(editorText(editor)).toBe("[spec.md](attachment:aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa) ");
    expect(onAttachExisting).toHaveBeenCalledWith(
      expect.objectContaining({
        id: "aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa",
        name: "spec.md",
        status: "ready",
      }),
    );
  });

  it("strips the slash token and opens the native file picker when selecting Upload file", () => {
    const { container } = renderComposer();
    const fileInput = container.querySelector('input[type="file"]') as HTMLInputElement;
    const clickSpy = vi.spyOn(fileInput, "click").mockImplementation(() => undefined);

    const editor = screen.getByRole("textbox");
    typeInto(editor, "附上 /上传");

    const listbox = screen.getByRole("listbox", { name: "命令与资源" });
    fireEvent.mouseDown(within(listbox).getByRole("option", { name: /上传文件/ }));

    expect(editorText(editor)).toBe("附上 ");
    expect(clickSpy).toHaveBeenCalledTimes(1);
    expect(screen.queryByRole("listbox")).toBeNull();
  });

  it("switches category tabs without closing the popover and closes on Escape", () => {
    renderComposer();
    const editor = screen.getByRole("textbox");
    typeInto(editor, "/");

    const mcpTab = screen.getByRole("tab", { name: "MCP" });
    fireEvent.mouseDown(mcpTab);

    const listbox = screen.getByRole("listbox", { name: "命令与资源" });
    expect(within(listbox).getByRole("option", { name: /linear/ })).toBeInTheDocument();
    expect(within(listbox).queryByRole("option", { name: /\/agent-browser/ })).toBeNull();

    fireEvent.keyDown(editor, { key: "Escape" });
    expect(screen.queryByRole("listbox")).toBeNull();
  });

  it("does not open on URLs or paths and opens from the toolbar slash button", () => {
    renderComposer();
    const editor = screen.getByRole("textbox");
    typeInto(editor, "https://example.com/a");
    expect(screen.queryByRole("listbox")).toBeNull();

    fireEvent.click(screen.getByRole("button", { name: "命令与资源" }));
    expect(screen.getByRole("listbox", { name: "命令与资源" })).toBeInTheDocument();
    expect(editorText(editor)).toBe("https://example.com/a /");

    // Clicking the toolbar slash button again while already in a slash query must not append another `/`.
    fireEvent.click(screen.getByRole("button", { name: "命令与资源" }));
    expect(editorText(editor)).toBe("https://example.com/a /");
    expect(screen.getByRole("listbox", { name: "命令与资源" })).toBeInTheDocument();
  });

  it("keeps image thumbnail blob URLs alive when attaching existing topic images", async () => {
    const createObjectURL = vi.fn(() => "blob:existing-image");
    const revokeObjectURL = vi.fn();
    const originalCreate = URL.createObjectURL;
    const originalRevoke = URL.revokeObjectURL;
    const originalFetch = globalThis.fetch;
    URL.createObjectURL = createObjectURL;
    URL.revokeObjectURL = revokeObjectURL;
    globalThis.fetch = vi.fn(async () => new Response(new Blob(["png"], { type: "image/png" }), { status: 200 })) as typeof fetch;

    try {
      const { result } = renderHook(() =>
        useAttachmentDraft({ baseUrl: "http://example.test", workspaceId: "ws-1", token: "tok" }),
      );
      act(() => {
        result.current.attach({
          id: "bbbbbbbb-bbbb-4bbb-8bbb-bbbbbbbbbbbb",
          name: "preview.png",
          contentType: "image/png",
          status: "ready",
        });
      });

      await waitFor(() => {
        expect(result.current.items[0]?.previewUrl).toBe("blob:existing-image");
      });
      expect(revokeObjectURL).not.toHaveBeenCalled();

      act(() => {
        result.current.reset();
      });
      expect(revokeObjectURL).toHaveBeenCalledWith("blob:existing-image");
    } finally {
      URL.createObjectURL = originalCreate;
      URL.revokeObjectURL = originalRevoke;
      globalThis.fetch = originalFetch;
    }
  });

  it("works in NewTopicStage as well", () => {
    render(
      <PreferencesProvider>
        <I18nProvider available={["zh-CN"]} preferred="zh-CN">
          <NewTopicStage
            config={{ baseUrl: "", workspaceId: "", token: "" }}
            currentUserId="u-1"
            agents={[AGENT]}
            members={[]}
            groups={[]}
            projects={[]}
            onCreated={() => undefined}
          />
        </I18nProvider>
      </PreferencesProvider>,
    );

    // Select Gemini Neon so its bound skills and MCP appear in NewTopicStage.
    fireEvent.click(screen.getByRole("button", { name: /添加参与者/ }));
    fireEvent.click(screen.getByRole("button", { name: /Gemini Neon/ }));
    fireEvent.click(screen.getByRole("button", { name: /添加参与者/ }));

    const editor = screen.getByRole("textbox");
    typeInto(editor, "/");

    const listbox = screen.getByRole("listbox", { name: "命令与资源" });
    expect(within(listbox).getByRole("option", { name: /\/agent-browser/ })).toBeInTheDocument();
    expect(within(listbox).getByRole("option", { name: /linear/ })).toBeInTheDocument();
    expect(within(listbox).getByRole("option", { name: /上传文件/ })).toBeInTheDocument();

    fireEvent.mouseDown(within(listbox).getByRole("option", { name: /linear/ }));
    expect(editorText(editor)).toBe("/mcp:linear ");
  });
});
