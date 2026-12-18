import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { act, fireEvent, renderHook, screen, waitFor, within } from "@testing-library/react";

import { Composer } from "@/components/topics/Composer";
import { MessageItem } from "@/components/topics/MessageItem";
import { NewTopicDialog } from "@/components/topics/NewTopicDialog";
import { NewTopicStage } from "@/components/topics/NewTopicStage";
import { PendingReplyItem } from "@/components/topics/PendingReplyItem";
import { RunActivity } from "@/components/topics/RunActivity";
import { buildVisibleSlashLayout } from "@/components/topics/SlashMenu";
import { splitDoc } from "@/components/topics/composerDoc";
import { buildDirectory } from "@/components/topics/directory";
import type { PendingReply } from "@/components/topics/pendingReplies";
import { FormField } from "@/components/ui/form-field";
import { useAttachmentDraft, type DraftAttachment } from "@/hooks/useAttachmentDraft";
import type { Agent, RuntimeMCPServer, RuntimeSkill, Skill } from "@/lib/catalog";
import { cancelRun, type Message, type Run, type TopicResource } from "@/lib/conversation";
import type { Connection } from "@/lib/identity";
import type { WorkspaceRepository } from "@/lib/repositories";
import { buildSlashItems, extractSlashQuery, filterSlashItems, replaceSlashToken } from "@/lib/slashMenu";
import { editorOf, editorText, setEditorText, typeInto } from "./editor";
import { makeAgent, makeAttachment, makeMessage, makeTopic, TEST_CONFIG } from "./fixtures";
import { installFetchMock, jsonResponse, mockObjectUrl, renderApp } from "./harness";

const convMocks = vi.hoisted(() => ({ createTopic: vi.fn(), uploadFile: vi.fn(), fetchFileBlob: vi.fn() }));
vi.mock("@/lib/conversation", async (importOriginal) => ({
  ...(await importOriginal<typeof import("@/lib/conversation")>()),
  createTopic: (...a: unknown[]) => convMocks.createTopic(...a),
  uploadFile: (...a: unknown[]) => convMocks.uploadFile(...a),
  fetchFileBlob: (...a: unknown[]) => convMocks.fetchFileBlob(...a),
  listRunLogs: vi.fn(async () => ({ items: [], last_id: 0, has_more: false })),
  streamRunLogs: vi.fn(async () => undefined),
}));

const AGENT: Agent = makeAgent({
  id: "agent-1", name: "Pi", machine_id: "m-1", tool: "antigravity",
  skills: [{ id: "sk-1", name: "agent-browser", version: 1, available: true }, { id: "sk-2", name: "lark-doc", version: 1, available: true }, { id: "sk-missing", name: "stale-skill", version: 1, available: false }],
  runtime_skills: [{ tool: "antigravity", name: "disabled-skill", path: "/skills/disabled", enabled: false }],
  mcp_servers: [{ connection_id: "conn-1", name: "linear", endpoint: "https://mcp.linear.app/sse", available: true }],
});
const TOPIC = makeTopic({ id: "topic-1", mode: "directed", participants: [{ kind: "user", id: "u1", name: "Alice", role: "owner" }, { kind: "agent", id: "agent-1", name: "Pi", role: "member" }] });
const TOPIC_RESOURCES: TopicResource[] = [
  { kind: "file", created_at: "2026-12-09T09:00:00Z", file: makeAttachment({ file_id: "aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa", name: "spec.md", content_type: "text/markdown", size_bytes: 4096 }) },
  { kind: "file", created_at: "2026-12-09T08:00:00Z", file: makeAttachment({ file_id: "22222222-2222-4222-8222-222222222222", name: "deleted.pdf", content_type: "application/pdf", status: "missing" }) },
];
const directory = buildDirectory(TOPIC, [], [AGENT]);
const noop = () => undefined;
const renderZh = (ui: React.ReactElement) => renderApp(ui, { locale: "zh-CN", withSession: false });
const composerEl = (overrides: Partial<Parameters<typeof Composer>[0]> = {}) => (
  <Composer directory={directory} presence={new Map()} sending={false} failure={null} attachments={[]} onUpload={async () => undefined} onRemoveAttachment={noop} onSend={noop} onOpenSubtopic={noop} {...overrides} />
);
const makeRun = (overrides: Partial<Run> = {}): Run => ({
  id: "run-1", topic_id: "topic-1", agent_id: AGENT.id, work_item_id: "work-1", trigger: "mention", input_watermark: 2,
  state: "running", created_at: new Date(Date.now() - 5_000).toISOString(), updated_at: new Date().toISOString(), attempts: [], ...overrides,
} as Run);

beforeEach(() => {
  convMocks.createTopic.mockReset().mockResolvedValue({ id: "topic-9" });
  convMocks.uploadFile.mockReset().mockImplementation(async (_cfg: unknown, file: File) => ({
    id: `file-${file.name}`,
    name: file.name,
    content_type: file.type,
    size_bytes: file.size,
  }));
  convMocks.fetchFileBlob.mockReset().mockResolvedValue(new Blob(["png"], { type: "image/png" }));
  mockObjectUrl("blob:preview-");
});

afterEach(() => {
  vi.unstubAllGlobals();
});

describe("composerDoc and slashMenu logic", () => {
  it("splits markdown into ordered text and attachment segments", () => {
    expect(splitDoc("A ![img](attachment:FILE-1) B [doc](attachment:file-2) C")).toEqual([
      { kind: "text", text: "A " },
      { kind: "attachment", attachment: { id: "file-1", name: "img", kind: "image" } },
      { kind: "text", text: " B " },
      { kind: "attachment", attachment: { id: "file-2", name: "doc", kind: "file" } },
      { kind: "text", text: " C" },
    ]);
    expect(splitDoc("plain text only")).toEqual([{ kind: "text", text: "plain text only" }]);
  });

  it.each<[string, string | null]>([
    ["/", ""],
    ["/agent-browser", "agent-browser"],
    ["请帮我用 /mcp:linear", "mcp:linear"],
    ["帮我用/技能", "技能"],
    ["line 1\n/pdf", "pdf"],
    ["", null],
    ["hello", null],
    ["https://example.com/a", null],
    ["http://", null],
    ["//comment", null],
    ["src/components/App.tsx", null],
    ["./local", null],
    ["../parent", null],
    ["~/notes", null],
    ["/agent-browser ", null],
  ])("extractSlashQuery(%j) === %j", (input, expected) => {
    expect(extractSlashQuery(input)).toBe(expected);
  });

  it("replaces active slash tokens without duplicating trailing spaces", () => {
    expect(replaceSlashToken("/ag", "", "/agent-browser ")).toEqual({ value: "/agent-browser ", caret: 15 });
    expect(replaceSlashToken("use /ag", " to test", "/agent-browser ")).toEqual({
      value: "use /agent-browser to test",
      caret: "use /agent-browser ".length,
    });
    expect(replaceSlashToken("check /up", "", "")).toEqual({ value: "check ", caret: 6 });
  });

  it("builds, filters, caps, and ranks slash items across agents and workspace fallbacks", () => {
    const workspaceSkills: Skill[] = [
      { id: "sk-1", name: "agent-browser", description: "Automate browser tasks", content: "", version: 1, source: "builtin", auto_update: false, created_at: "", updated_at: "" },
      { id: "sk-2", name: "unbound-skill", description: "Workspace only", content: "", version: 1, source: "manual", auto_update: false, created_at: "", updated_at: "" },
    ];
    const workspaceMcp: Connection[] = [
      { id: "conn-1", kind: "mcp", name: "linear", endpoint: "https://mcp.linear.app/sse", secret_configured: true, created_at: "", updated_at: "" } as Connection,
      { id: "conn-2", kind: "mcp", name: "figma", endpoint: "https://mcp.figma.com", secret_configured: false, created_at: "", updated_at: "" } as Connection,
    ];
    const runtimeSkills = new Map<string, RuntimeSkill[]>([["m-1", [
      { tool: "antigravity", name: "agent-browser", description: "Duplicate", path: "/dup", hash: "1" },
      { tool: "antigravity", name: "lark-doc", description: "Read Lark docs", path: "/skills/lark-doc", hash: "2" },
      { tool: "antigravity", name: "disabled-skill", description: "Skip", path: "/skills/disabled", hash: "3" },
      { tool: "claude-code", name: "other-tool", description: "Wrong tool", path: "/skills/other", hash: "4" },
    ]]]);
    const runtimeMcp = new Map<string, RuntimeMCPServer[]>([["m-1", [
      { tool: "antigravity", name: "linear", transport: "http" },
      { tool: "antigravity", name: "github", transport: "stdio" },
      { tool: "claude-code", name: "codex-only", transport: "stdio" },
    ]]]);
    const repos: WorkspaceRepository[] = [{ id: "repo-1", name: "podgents", url: "https://github.com/podgents/podgents", default_branch: "main", worktree_count: 1, caches: [], machine_count: 1, created_at: "", updated_at: "" }];
    const baseArgs = { agents: [] as Agent[], workspaceSkills, workspaceMcp, runtimeSkillsByMachine: new Map<string, RuntimeSkill[]>(), runtimeMcpByMachine: new Map<string, RuntimeMCPServer[]>(), topicResources: [] as TopicResource[], repositories: [] as WorkspaceRepository[], uploadLabel: "上传文件" };
    const items = buildSlashItems({ ...baseArgs, agents: [AGENT], runtimeSkillsByMachine: runtimeSkills, runtimeMcpByMachine: runtimeMcp, topicResources: TOPIC_RESOURCES, repositories: repos, subtopicLabel: "新建子话题", canUpload: true, canOpenSubtopic: true });

    expect(items.filter((i) => i.category === "skill").map((i) => i.label)).toEqual(["/agent-browser", "/lark-doc"]);
    expect(items.filter((i) => i.category === "mcp").map((i) => [i.label, i.detail])).toEqual([
      ["linear", "mcp.linear.app"],
      ["github", "stdio"],
    ]);
    expect(items.filter((i) => i.category === "file").map((i) => i.label)).toEqual(["上传文件", "spec.md"]);
    expect(items.filter((i) => i.category === "repo").map((i) => i.label)).toEqual(["podgents"]);
    expect(items.filter((i) => i.category === "command").map((i) => i.label)).toEqual(["新建子话题"]);

    expect(filterSlashItems(items, "lark", "all").map((i) => i.label)).toEqual(["/lark-doc"]);
    expect(filterSlashItems(items, "mcp:git", "all").map((i) => i.label)).toEqual(["github"]);
    expect(filterSlashItems(items, "文件", "all").map((i) => i.label)).toEqual(["上传文件", "spec.md"]);

    // Fallback when no agents are selected.
    const fallback = buildSlashItems({ ...baseArgs, uploadLabel: "Upload" });
    expect(fallback.filter((i) => i.category === "skill").map((i) => i.label)).toEqual(["/agent-browser", "/unbound-skill"]);
    expect(fallback.filter((i) => i.category === "mcp").map((i) => i.label)).toEqual(["linear", "figma"]);

    // Overview caps long categories to 3 while tabs and searches include all.
    const manySkills: Skill[] = Array.from({ length: 8 }, (_, idx) => ({
      id: `sk-${idx}`,
      name: idx === 0 ? "domain-modeling" : `skill-${idx}`,
      content: "",
      version: 1,
      source: "manual",
      auto_update: false,
      created_at: "",
      updated_at: "",
    }));
    const cappedItems = buildSlashItems({ ...baseArgs, workspaceSkills: manySkills });
    const overview = buildVisibleSlashLayout(cappedItems, "", "all");
    const skillGroup = overview.groups.find((g) => g.category === "skill");
    expect(skillGroup?.items).toHaveLength(3);
    expect(skillGroup?.totalCount).toBe(8);
    expect(buildVisibleSlashLayout(cappedItems, "", "skill").flatItems).toHaveLength(8);
    expect(buildVisibleSlashLayout(cappedItems, "skill-7", "all").flatItems.map((i) => i.label)).toEqual(["/skill-7"]);

    // Prefix hits beat substring hits across categories.
    const ranked = buildVisibleSlashLayout(cappedItems, "lin", "all");
    expect(ranked.flatItems.map((i) => i.label)).toEqual(["linear", "/domain-modeling"]);
    expect(ranked.groups.map((g) => g.category)).toEqual(["mcp", "skill"]);
  });
});

describe("Composer keyboard, mentions, drafts, and stop controls", () => {
  it("uses Enter for newline, Ctrl/Cmd+Enter to send, omits reply hints, and toggles height", () => {
    const onSend = vi.fn();
    const { container } = renderZh(composerEl({ onSend }));
    const editor = screen.getByRole("textbox");

    expect(editor.querySelector(".cm-placeholder")?.textContent).toContain("⌘Enter 发送 · Enter 换行");
    expect(editor.getAttribute("aria-label")).toBe("发送消息，@ 提及成员或智能体…");
    expect(container.querySelector("kbd")).toBeNull();
    expect(screen.queryByText(/自主判断是否回应/)).toBeNull();

    typeInto(editor, "第一行");
    fireEvent.keyDown(editor, { key: "Enter", code: "Enter" });
    typeInto(editor, "第二行");
    expect(editorText(editor)).toBe("第一行\n第二行");
    expect(onSend).not.toHaveBeenCalled();

    fireEvent.keyDown(editor, { key: "Enter", code: "Enter", ctrlKey: true });
    expect(onSend).toHaveBeenCalledWith("第一行\n第二行", []);

    const surface = () => container.querySelector('[data-slot="composer-editor"]') as HTMLElement;
    expect(surface().className).toContain("min-h-[60px]");
    fireEvent.click(screen.getByRole("button", { name: "加高输入框" }));
    expect(screen.getByRole("button", { name: "收回输入框" })).toHaveAttribute("aria-pressed", "true");
    expect(surface().className).toContain("min-h-[180px]");
    fireEvent.click(screen.getByRole("button", { name: "收回输入框" }));
    expect(surface().className).toContain("min-h-[60px]");
  });

  it("opens and closes the @mention picker on selection or trailing space", () => {
    renderZh(composerEl());
    const editor = screen.getByRole("textbox");

    typeInto(editor, "@");
    const listbox = screen.getByRole("listbox");
    fireEvent.mouseDown(within(listbox).getByRole("option", { name: /Pi/ }));
    expect(screen.queryByRole("listbox")).toBeNull();
    expect(editorText(editor)).toBe("@Pi ");

    setEditorText(editor, "");
    typeInto(editor, "@");
    expect(screen.getByRole("listbox")).toBeInTheDocument();
    typeInto(editor, "Pi ");
    expect(screen.queryByRole("listbox")).toBeNull();
  });

  it("persists local drafts per topic across rerender/unmount, keeps on failed send, clears on success, and restores attachments", async () => {
    const { rerender, unmount } = renderZh(composerEl({ draftId: "topic-1" }));
    typeInto(screen.getByRole("textbox"), "话题一草稿");

    rerender(composerEl({ draftId: "topic-2" }));
    expect(editorText(screen.getByRole("textbox"))).toBe("");
    typeInto(screen.getByRole("textbox"), "话题二草稿");

    rerender(composerEl({ draftId: "topic-1" }));
    expect(editorText(screen.getByRole("textbox"))).toBe("话题一草稿");
    unmount();

    const failSend = vi.fn(async () => false);
    const second = renderZh(composerEl({ draftId: "topic-1", onSend: failSend }));
    expect(editorText(screen.getByRole("textbox"))).toBe("话题一草稿");
    fireEvent.click(screen.getByRole("button", { name: "发送" }));
    await waitFor(() => expect(failSend).toHaveBeenCalledTimes(1));
    expect(window.localStorage.getItem("podgents.draft.topic-1")).toBe("话题一草稿");

    const okSend = vi.fn(async () => true);
    second.rerender(composerEl({ draftId: "topic-1", onSend: okSend }));
    fireEvent.click(screen.getByRole("button", { name: "发送" }));
    await waitFor(() => expect(editorText(screen.getByRole("textbox"))).toBe(""));
    expect(window.localStorage.getItem("podgents.draft.topic-1")).toBeNull();
    second.unmount();

    window.localStorage.setItem("podgents.draft.topic-3", "看下![shot.png](attachment:file-shot)");
    const onRestoreAttachments = vi.fn();
    renderZh(composerEl({ draftId: "topic-3", onRestoreAttachments }));
    expect(screen.getByRole("textbox").querySelector('[data-attachment-id="file-shot"]')).not.toBeNull();
    expect(onRestoreAttachments).toHaveBeenCalledWith([
      { id: "file-shot", name: "shot.png", contentType: "image/*", status: "ready" },
    ]);
  });

  it("switches Composer send button to stop when active runs exist and wires run-card / cancelRun stop actions", async () => {
    const onStop = vi.fn();
    const { rerender } = renderZh(composerEl({ activeRuns: 1, onStop }));
    const stopBtn = screen.getByRole("button", { name: "停止执行" });
    expect(screen.queryByRole("button", { name: "发送" })).toBeNull();
    fireEvent.click(stopBtn);
    fireEvent.click(stopBtn);
    expect(onStop).toHaveBeenCalledTimes(2);

    const editor = screen.getByRole("textbox");
    typeInto(editor, "补充说明");
    expect(screen.getByRole("button", { name: "发送" })).toBeInTheDocument();
    setEditorText(editor, "");
    expect(screen.getByRole("button", { name: "停止执行" })).toBeInTheDocument();

    rerender(composerEl({ activeRuns: 2, onStop }));
    expect(screen.getByRole("button", { name: "停止全部执行" })).toBeInTheDocument();
    rerender(composerEl({ activeRuns: 0, onStop }));
    expect(screen.queryByRole("button", { name: /停止/ })).toBeNull();

    // RunActivity & PendingReplyItem stop buttons.
    const onStopRun = vi.fn();
    const pending: PendingReply = {
      key: "work-1",
      agentId: AGENT.id,
      phase: "working",
      reasonKey: "chat.wait.unknown",
      runs: [makeRun({ cancel_requested_at: new Date().toISOString() })],
    };
    renderZh(<PendingReplyItem pending={pending} directory={directory} config={undefined} onStopRun={onStopRun} />);
    expect(screen.getByText("正在停止…")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "停止这次执行" }));
    expect(onStopRun).toHaveBeenCalledWith(expect.objectContaining({ id: "run-1" }));

    renderZh(<RunActivity run={makeRun({ state: "cancelled" })} directory={directory} onStop={noop} />);
    expect(screen.getAllByRole("button", { name: "停止这次执行" })).toHaveLength(1);

    // cancelRun endpoint + Idempotency-Key header.
    const mock = installFetchMock([
      [/\/runs\/run-1\/cancel/, () => jsonResponse({ run: { id: "run-1" }, settled: false })],
    ]);
    const res = await cancelRun(TEST_CONFIG, "run-1");
    expect(mock.calls[0]?.method).toBe("POST");
    expect(mock.calls[0]?.headers["Idempotency-Key"]).toBeTruthy();
    expect(res.settled).toBe(false);
  });
});

describe("Composer slash menu UI and NewTopicStage integration", () => {
  it("inserts skills, MCP via Tab, topic files, triggers upload, switches tabs, and respects toolbar trigger", () => {
    const onAttachExisting = vi.fn();
    const { container } = renderZh(composerEl({ onAttachExisting, topicResources: TOPIC_RESOURCES }));
    const editor = screen.getByRole("textbox");

    // Skills + keyboard navigation.
    typeInto(editor, "用 /");
    const listbox = screen.getByRole("listbox", { name: "命令与资源" });
    expect(within(listbox).getByRole("option", { name: /\/agent-browser/ })).toBeInTheDocument();
    fireEvent.keyDown(editor, { key: "ArrowDown" });
    fireEvent.keyDown(editor, { key: "Enter" });
    expect(editorText(editor)).toBe("用 /lark-doc ");

    // Tab inserts MCP reference.
    setEditorText(editor, "");
    typeInto(editor, "/lin");
    fireEvent.keyDown(editor, { key: "Tab" });
    expect(editorText(editor)).toBe("/mcp:linear ");

    // Selecting topic file inserts markdown attachment ref and notifies callback.
    setEditorText(editor, "");
    typeInto(editor, "/spec");
    fireEvent.mouseDown(within(screen.getByRole("listbox", { name: "命令与资源" })).getByRole("option", { name: /spec\.md/ }));
    expect(editorText(editor)).toBe("[spec.md](attachment:aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa) ");
    expect(onAttachExisting).toHaveBeenCalledWith(expect.objectContaining({ id: "aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa", status: "ready" }));

    // Upload file action strips slash token and clicks native input.
    const fileInput = container.querySelector('input[type="file"]') as HTMLInputElement;
    const clickSpy = vi.spyOn(fileInput, "click").mockImplementation(noop);
    setEditorText(editor, "");
    typeInto(editor, "附上 /上传");
    fireEvent.mouseDown(within(screen.getByRole("listbox", { name: "命令与资源" })).getByRole("option", { name: /上传文件/ }));
    expect(editorText(editor)).toBe("附上 ");
    expect(clickSpy).toHaveBeenCalledTimes(1);

    // Tab filtering + Escape close + URL ignored + idempotent toolbar button.
    setEditorText(editor, "");
    typeInto(editor, "/");
    fireEvent.mouseDown(screen.getByRole("tab", { name: "MCP" }));
    expect(within(screen.getByRole("listbox", { name: "命令与资源" })).queryByRole("option", { name: /\/agent-browser/ })).toBeNull();
    fireEvent.keyDown(editor, { key: "Escape" });
    expect(screen.queryByRole("listbox")).toBeNull();

    setEditorText(editor, "");
    typeInto(editor, "https://example.com/a");
    expect(screen.queryByRole("listbox")).toBeNull();
    fireEvent.click(screen.getByRole("button", { name: "命令与资源" }));
    fireEvent.click(screen.getByRole("button", { name: "命令与资源" }));
    expect(editorText(editor)).toBe("https://example.com/a /");
  });

  it("keeps image blob URLs alive in useAttachmentDraft until reset and works in NewTopicStage", async () => {
    const urls = mockObjectUrl("blob:existing-");
    const { result } = renderHook(() => useAttachmentDraft(TEST_CONFIG));
    act(() => {
      result.current.attach({ id: "bbbbbbbb-bbbb-4bbb-8bbb-bbbbbbbbbbbb", name: "preview.png", contentType: "image/png", status: "ready" });
    });
    await waitFor(() => expect(result.current.items[0]?.previewUrl).toBe("blob:existing-1"));
    expect(urls.revokeObjectURL).not.toHaveBeenCalled();
    act(() => result.current.reset());
    expect(urls.revokeObjectURL).toHaveBeenCalledWith("blob:existing-1");

    renderZh(
      <NewTopicStage config={TEST_CONFIG} currentUserId="u1" agents={[AGENT]} members={[]} groups={[]} projects={[]} onCreated={noop} />,
    );
    fireEvent.click(screen.getByRole("button", { name: /添加参与者/ }));
    fireEvent.click(screen.getByRole("button", { name: /Pi/ }));
    fireEvent.click(screen.getByRole("button", { name: /添加参与者/ }));

    const editor = screen.getByRole("textbox");
    typeInto(editor, "/");
    fireEvent.mouseDown(within(screen.getByRole("listbox", { name: "命令与资源" })).getByRole("option", { name: /linear/ }));
    expect(editorText(editor)).toBe("/mcp:linear ");
  });
});

describe("NewTopicDialog focus, drafts, and inline attachments", () => {
  it("hides FormField label with sr-only, focuses editor on open, persists draft, and handles paste/file upload", async () => {
    const fieldView = renderZh(
      <FormField label="首条内容" labelHidden required>
        <input aria-label="首条内容" />
      </FormField>,
    );
    const labelRow = fieldView.container.querySelector('[data-slot="field"]')?.firstElementChild as HTMLElement;
    expect(labelRow).toHaveClass("sr-only");
    expect(labelRow).not.toHaveClass("relative");
    fieldView.unmount();

    const dialogProps = { open: true, config: TEST_CONFIG, currentUserId: "u1", agents: [] as Agent[], members: [], groups: [], projects: [], onClose: noop, onCreated: noop };

    const first = renderZh(<NewTopicDialog {...dialogProps} />);
    const editor1 = screen.getByRole("textbox", { name: /首条内容/ });
    await waitFor(() => expect(editor1).toHaveFocus());
    expect(document.querySelector('input[type="file"]')).not.toHaveFocus();
    typeInto(editor1, "看下这张截图");
    first.unmount();

    // Reopen restores draft, paste image embeds inline, file picker adds chip, create clears draft.
    renderZh(<NewTopicDialog {...dialogProps} />);
    const editor = screen.getByRole("textbox");
    expect(editorText(editor)).toBe("看下这张截图");

    const shot = new File(["png"], "shot.png", { type: "image/png" });
    const pasteImg = new Event("paste", { bubbles: true, cancelable: true });
    Object.defineProperty(pasteImg, "clipboardData", { value: { files: [shot], items: [{ kind: "file", getAsFile: () => shot }] } });
    editor.dispatchEvent(pasteImg);

    await waitFor(() => expect(convMocks.uploadFile).toHaveBeenCalledTimes(1));
    await waitFor(() => expect(editor.querySelector('[data-draft-id="file-shot.png"]')?.getAttribute("data-state")).toBe("ready"));
    expect(editor.textContent).not.toContain("attachment:");

    const zip = new File(["zip"], "build.zip", { type: "application/zip" });
    fireEvent.change(document.querySelector('input[type="file"]') as HTMLInputElement, { target: { files: [zip] } });
    await waitFor(() => expect(screen.getByText("build.zip")).toBeInTheDocument());

    fireEvent.click(screen.getByRole("button", { name: /创建并发送/ }));
    await waitFor(() => expect(convMocks.createTopic).toHaveBeenCalledTimes(1));
    expect(convMocks.createTopic.mock.calls[0]?.[1].first_message.body).toContain("![shot.png](attachment:file-shot.png)");
    await waitFor(() => expect(window.localStorage.getItem("podgents.draft.new-topic")).toBeNull());
  });

  it("renders inline message attachments stably without duplicating groups and sends composer inline attachments in order", async () => {
    const onPreview = vi.fn();
    const onDownload = vi.fn();
    const imgAtt = makeAttachment({ file_id: "file-1", name: "截图.png", content_type: "image/png" });
    const zipAtt = makeAttachment({ file_id: "file-2", name: "构建.zip", content_type: "application/zip" });

    const msgEl = (cfg = TEST_CONFIG) => (
      <MessageItem
        message={makeMessage({ body: "前\n\n![截图.png](attachment:file-1)\n\n[构建.zip](attachment:file-2)", attachments: [imgAtt, zipAtt] })}
        directory={directory}
        currentUserId="u1"
        runs={[]}
        config={cfg}
        onDownload={onDownload}
        onPreviewAttachment={onPreview}
      />
    );
    const msgView = renderZh(msgEl());
    await waitFor(() => expect(msgView.container.querySelector("img")).not.toBeNull());
    const firstImg = msgView.container.querySelector("img");
    expect(msgView.container.querySelector('[data-slot="attachment-group"]')).toBeNull();

    // Rerender with fresh object identities preserves the img element and avoids extra blob fetches.
    await act(async () => {
      msgView.rerender(msgEl({ ...TEST_CONFIG }));
    });
    expect(msgView.container.querySelector("img")).toBe(firstImg);
    expect(convMocks.fetchFileBlob).toHaveBeenCalledTimes(1);
    fireEvent.click(firstImg!);
    expect(onPreview).toHaveBeenCalledWith(expect.objectContaining({ file_id: "file-1" }), expect.any(Array));
    fireEvent.click(screen.getByRole("button", { name: "下载 构建.zip" }));
    expect(onDownload).toHaveBeenCalledWith(expect.objectContaining({ file_id: "file-2" }));
    msgView.unmount();

    // Missing reference shows disabled button; unreferenced attachment_only keeps attachment-group.
    const edgeView = renderZh(
      <>
        <MessageItem message={makeMessage({ body: "缺失：![](attachment:file-9)", attachments: [] })} directory={directory} currentUserId="u1" runs={[]} config={TEST_CONFIG} onDownload={noop} />
        <MessageItem message={makeMessage({ id: "m2", body: "", body_format: "attachment_only", attachments: [imgAtt] }) as Message} directory={directory} currentUserId="u1" runs={[]} config={TEST_CONFIG} onDownload={noop} />
      </>,
    );
    expect(screen.getByRole("button", { name: "文件已不可用" })).toBeDisabled();
    expect(edgeView.container.querySelector('[data-slot="attachment-group"]')).not.toBeNull();
    edgeView.unmount();

    // Composer inline attachments: uploading blocks send; ready sends in document order.
    const onSend = vi.fn();
    const uploading: DraftAttachment[] = [{ id: "d1", name: "shot.png", size: 2048, contentType: "image/png", status: "uploading", previewUrl: "blob:local" }];
    const compView = renderZh(composerEl({ attachments: uploading, onSend }));
    expect(screen.getByRole("button", { name: "发送" })).toBeDisabled();

    const ready: DraftAttachment[] = [
      { id: "file-shot", name: "shot.png", size: 2048, contentType: "image/png", status: "ready", previewUrl: "blob:local" },
      { id: "file-zip", name: "build.zip", size: 4096, contentType: "application/zip", status: "ready" },
    ];
    compView.rerender(composerEl({ attachments: ready, onSend }));
    const editor = screen.getByRole("textbox");
    act(() => {
      editorOf(editor).dispatch({ changes: { from: 0, insert: "看图" }, selection: { anchor: 2 } });
    });
    fireEvent.click(screen.getByRole("button", { name: "发送" }));
    expect(onSend).toHaveBeenCalledWith("看图![shot.png](attachment:file-shot)[build.zip](attachment:file-zip)", []);
  });
});
