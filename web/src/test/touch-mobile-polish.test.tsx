import { describe, expect, it, vi } from "vitest";
import { act, fireEvent, render, screen, within } from "@testing-library/react";

import { BotFloatingStageWindow } from "@/components/bot/BotFloatingStageWindow";
import { Composer } from "@/components/topics/Composer";
import { PreviewModal } from "@/components/topics/PreviewModal";
import { TopicConversationPane } from "@/components/topics/TopicConversationPane";
import { TopicStageWindow } from "@/components/topics/TopicStageWindow";
import { ConfirmBlockCard } from "@/components/topics/blocks/ConfirmAndActionsBlocks";
import { buildDirectory } from "@/components/topics/directory";
import { Sidebar, SidebarMenu, SidebarMenuButton, SidebarMenuItem, SidebarMenuLabel, SidebarProvider } from "@/components/ui/sidebar";
import { ToastProvider } from "@/components/ui/toast";
import type { RemoteStageController } from "@/hooks/useBot";
import type { Agent } from "@/lib/catalog";
import type { MessageAttachment, Topic, TopicResource } from "@/lib/conversation";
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
  mcp_servers: [{ connection_id: "conn-1", name: "linear", endpoint: "https://mcp.linear.app", available: true }],
  variables: [],
  avatar: "",
  created_by: "u-1",
  created_at: "",
  updated_at: "",
};

const TOPIC = {
  id: "topic-touch-1",
  workspace_id: "ws-1",
  title: "Touch & Mobile",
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
  created_at: "2026-12-14T08:00:00Z",
  updated_at: "2026-12-14T08:00:00Z",
  version: 1,
} as unknown as Topic;

const TOPIC_RESOURCES: TopicResource[] = [
  {
    kind: "file",
    created_at: "2026-12-14T08:00:00Z",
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

function makeRemoteStage(): RemoteStageController {
  return {
    supported: true,
    unsupportedReason: null,
    active: true,
    connectionState: "open",
    streamState: "live",
    sessionName: "bot-agent1",
    machineName: "mac-studio",
    viewerCount: 1,
    controller: null,
    youAreController: false,
    frame: null,
    frameUrl: "https://example.com",
    frameTitle: "Example",
    frameWidth: 1280,
    frameHeight: 720,
    errorReason: null,
    controlBusy: false,
    screenshotBusy: false,
    acquireControl: vi.fn(),
    releaseControl: vi.fn(),
    sendInput: vi.fn(),
    requestScreenshot: vi.fn(),
    saveScreenshot: vi.fn(async () => "shot.jpg"),
    reconnect: vi.fn(),
  };
}

function renderComposer() {
  return render(
    <PreferencesProvider>
      <I18nProvider available={["zh-CN", "en"]} preferred="zh-CN">
        <Composer
          directory={directory}
          presence={new Map()}
          sending={false}
          failure={null}
          attachments={[]}
          onUpload={async () => undefined}
          onRemoveAttachment={() => undefined}
          topicResources={TOPIC_RESOURCES}
          onSend={() => undefined}
          onOpenSubtopic={() => undefined}
        />
      </I18nProvider>
    </PreferencesProvider>,
  );
}

function dispatchPointer(
  target: Element,
  type: "pointerdown" | "pointermove" | "pointerup" | "pointercancel",
  init: { pointerType: string; pointerId: number; clientX: number; clientY: number },
) {
  const event = new Event(type, { bubbles: true, cancelable: true });
  Object.assign(event, init);
  fireEvent(target, event);
}

describe("Touch and mobile UX polish", () => {
  it("does not select a mention option on touch pointerdown or drag, and selects cleanly on tap", () => {
    renderComposer();
    const editor = screen.getByRole("textbox");
    typeInto(editor, "@");

    const listbox = screen.getByRole("listbox");
    const option = within(listbox).getByRole("option", { name: /Gemini Neon/ });

    // Starting a touch gesture must not select or close the mention popover.
    dispatchPointer(option, "pointerdown", { pointerType: "touch", pointerId: 1, clientX: 60, clientY: 120 });
    expect(screen.getByRole("listbox")).toBeInTheDocument();
    expect(editorText(editor)).toBe("@");

    // Dragging vertically cancels tap activation so scrolling works without accidental selection.
    dispatchPointer(option, "pointermove", { pointerType: "touch", pointerId: 1, clientX: 60, clientY: 88 });
    dispatchPointer(option, "pointerup", { pointerType: "touch", pointerId: 1, clientX: 60, clientY: 88 });
    fireEvent.click(option);
    expect(screen.getByRole("listbox")).toBeInTheDocument();
    expect(editorText(editor)).toBe("@");

    // Scrolling the listbox also cancels tap activation.
    dispatchPointer(option, "pointerdown", { pointerType: "touch", pointerId: 2, clientX: 60, clientY: 120 });
    fireEvent.scroll(listbox);
    dispatchPointer(option, "pointerup", { pointerType: "touch", pointerId: 2, clientX: 60, clientY: 120 });
    fireEvent.click(option);
    expect(screen.getByRole("listbox")).toBeInTheDocument();
    expect(editorText(editor)).toBe("@");

    // A stationary touch tap inserts the mention and closes the popover.
    dispatchPointer(option, "pointerdown", { pointerType: "touch", pointerId: 3, clientX: 60, clientY: 120 });
    dispatchPointer(option, "pointerup", { pointerType: "touch", pointerId: 3, clientX: 61, clientY: 121 });
    fireEvent.mouseDown(option);
    fireEvent.click(option);
    expect(screen.queryByRole("listbox")).toBeNull();
    expect(editorText(editor)).toBe("@Gemini Neon ");
  });

  it("allows touch scrolling inside SlashMenu tabs and options without premature selection", () => {
    renderComposer();
    const editor = screen.getByRole("textbox");
    typeInto(editor, "/");

    const mcpTab = screen.getByRole("tab", { name: "MCP" });
    dispatchPointer(mcpTab, "pointerdown", { pointerType: "touch", pointerId: 3, clientX: 120, clientY: 40 });
    expect(mcpTab).toHaveAttribute("aria-selected", "false");

    // Horizontal swipe across the category bar does not switch tabs.
    dispatchPointer(mcpTab, "pointermove", { pointerType: "touch", pointerId: 3, clientX: 80, clientY: 40 });
    dispatchPointer(mcpTab, "pointerup", { pointerType: "touch", pointerId: 3, clientX: 80, clientY: 40 });
    fireEvent.click(mcpTab);
    expect(mcpTab).toHaveAttribute("aria-selected", "false");

    // Stationary tap switches the tab while keeping the menu open.
    dispatchPointer(mcpTab, "pointerdown", { pointerType: "touch", pointerId: 4, clientX: 120, clientY: 40 });
    dispatchPointer(mcpTab, "pointerup", { pointerType: "touch", pointerId: 4, clientX: 120, clientY: 40 });
    fireEvent.click(mcpTab);
    expect(mcpTab).toHaveAttribute("aria-selected", "true");

    const option = screen.getByRole("option", { name: /linear/ });
    dispatchPointer(option, "pointerdown", { pointerType: "touch", pointerId: 5, clientX: 100, clientY: 120 });
    expect(screen.getByRole("listbox")).toBeInTheDocument();
    dispatchPointer(option, "pointerup", { pointerType: "touch", pointerId: 5, clientX: 100, clientY: 120 });
    fireEvent.click(option);
    expect(screen.queryByRole("listbox")).toBeNull();
    expect(editorText(editor)).toBe("/mcp:linear ");
  });

  it("uses responsive w-full max-w-[880px] sizing in PreviewModal instead of a fixed width", () => {
    const attachment: MessageAttachment = {
      file_id: "f-1",
      name: "architecture.md",
      content_type: "text/markdown",
      size_bytes: 2048,
      status: "attached",
    };

    render(
      <PreferencesProvider>
        <I18nProvider available={["zh-CN"]} preferred="zh-CN">
          <PreviewModal attachment={attachment} onClose={vi.fn()} onDownload={vi.fn()}>
            <div>Preview body</div>
          </PreviewModal>
        </I18nProvider>
      </PreferencesProvider>,
    );

    const dialog = screen.getByRole("dialog");
    const tokens = dialog.className.split(/\s+/);
    expect(tokens).toContain("w-full");
    expect(tokens).toContain("max-w-[880px]");
    expect(tokens).not.toContain("w-[880px]");
  });

  it("wraps ConfirmBlockCard actions and avoids fixed 240px input minimum width on 320px viewports", () => {
    render(
      <PreferencesProvider>
        <I18nProvider available={["zh-CN"]} preferred="zh-CN">
          <ConfirmBlockCard
            block={{
              id: "confirm-1",
              type: "confirm",
              title: "Roll back production release",
              confirm_text: "ROLLBACK",
              confirm_label: "Confirm destructive rollback",
              cancel_label: "Keep current release",
            }}
            isOwner
            onSubmit={vi.fn(async () => undefined)}
          />
        </I18nProvider>
      </PreferencesProvider>,
    );

    const input = screen.getByRole("textbox");
    expect(input.className).toContain("min-w-0");
    expect(input.className).not.toContain("min-w-[240px]");

    const confirmBtn = screen.getByRole("button", { name: "Confirm destructive rollback" });
    expect(confirmBtn.parentElement?.className).toContain("flex-wrap");
    expect(confirmBtn.parentElement?.className).toContain("max-w-full");
  });

  it("clamps BotFloatingStageWindow width and position inside narrow mobile viewports", () => {
    const originalWidth = window.innerWidth;
    const originalHeight = window.innerHeight;
    Object.defineProperty(window, "innerWidth", { configurable: true, writable: true, value: 375 });
    Object.defineProperty(window, "innerHeight", { configurable: true, writable: true, value: 667 });

    try {
      const { container } = render(
        <PreferencesProvider>
          <I18nProvider available={["zh-CN"]} preferred="zh-CN">
            <BotFloatingStageWindow
              open
              agentName="Gemini Neon"
              stage={makeRemoteStage()}
              activeTakeover={null}
              onDock={vi.fn()}
              onExpand={vi.fn()}
              onClose={vi.fn()}
            />
          </I18nProvider>
        </PreferencesProvider>,
      );

      const floating = container.querySelector<HTMLElement>("[data-bot-floating-stage]");
      expect(floating).toBeTruthy();
      const left = parseFloat(floating!.style.left);
      const width = parseFloat(floating!.style.width);
      expect(left).toBeGreaterThanOrEqual(12);
      expect(left + width).toBeLessThanOrEqual(375 - 12);

      // Resize down to 320px and confirm right edge stays inside viewport.
      act(() => {
        Object.defineProperty(window, "innerWidth", { configurable: true, writable: true, value: 320 });
        window.dispatchEvent(new Event("resize"));
      });
      const narrowLeft = parseFloat(floating!.style.left);
      const narrowWidth = parseFloat(floating!.style.width);
      expect(narrowLeft).toBeGreaterThanOrEqual(12);
      expect(narrowLeft + narrowWidth).toBeLessThanOrEqual(320 - 12);
    } finally {
      Object.defineProperty(window, "innerWidth", { configurable: true, writable: true, value: originalWidth });
      Object.defineProperty(window, "innerHeight", { configurable: true, writable: true, value: originalHeight });
    }
  });

  it("uses dvh height and wrapping header in TopicStageWindow expanded mode", () => {
    render(
      <PreferencesProvider>
        <I18nProvider available={["zh-CN"]} preferred="zh-CN">
          <TopicStageWindow
            presentation="expanded"
            topicTitle="移动端弹窗与顶栏校验"
            agent={{ id: "agent-1", name: "Gemini Neon", active: true, virtualDesktopEnabled: true }}
            agents={[{ id: "agent-1", name: "Gemini Neon", active: true, virtualDesktopEnabled: true }]}
            onSelectAgent={vi.fn()}
            surface="browser"
            surfaces={["browser", "virtual"]}
            onSurfaceChange={vi.fn()}
            remoteStage={makeRemoteStage()}
            onDockEmbedded={vi.fn()}
            onToggleExpanded={vi.fn()}
            onSaveScreenshot={vi.fn()}
            onClose={vi.fn()}
          />
        </I18nProvider>
      </PreferencesProvider>,
    );

    const dialog = screen.getByRole("dialog");
    expect(dialog.className).toContain("90dvh");
    expect(dialog.className).not.toContain("90vh");
    const header = dialog.querySelector("header");
    expect(header?.className).toContain("flex-wrap");
  });

  it("keeps hoverExpand Sidebar fixed expanded on wide hoverless (tablet touch) devices", () => {
    const originalMatchMedia = window.matchMedia;
    const originalInnerWidth = window.innerWidth;
    Object.defineProperty(window, "innerWidth", { configurable: true, writable: true, value: 1024 });
    window.matchMedia = ((query: string) => ({
      matches: query.includes("hover: none"),
      media: query,
      onchange: null,
      addEventListener: () => {},
      removeEventListener: () => {},
      addListener: () => {},
      removeListener: () => {},
      dispatchEvent: () => false,
    })) as typeof window.matchMedia;

    try {
      render(
        <PreferencesProvider>
          <I18nProvider available={["zh-CN"]} preferred="zh-CN">
            <SidebarProvider hoverExpand>
              <Sidebar collapsible="icon">
                <SidebarMenu>
                  <SidebarMenuItem>
                    <SidebarMenuButton tooltip="话题">
                      <SidebarMenuLabel>话题</SidebarMenuLabel>
                    </SidebarMenuButton>
                  </SidebarMenuItem>
                </SidebarMenu>
              </Sidebar>
            </SidebarProvider>
          </I18nProvider>
        </PreferencesProvider>,
      );

      const sidebar = document.querySelector<HTMLElement>('[data-slot="sidebar"]');
      expect(sidebar?.getAttribute("data-state")).toBe("expanded");
      expect(sidebar?.getAttribute("data-collapsible")).toBe("");
      expect(sidebar?.getAttribute("data-touch-expanded")).toBe("true");
      const gap = document.querySelector<HTMLElement>('[data-slot="sidebar-gap"]');
      expect(gap?.className).toContain("w-[--sidebar-width]");
      expect(gap?.className).not.toContain("w-[--sidebar-width-icon]");
    } finally {
      Object.defineProperty(window, "innerWidth", { configurable: true, writable: true, value: originalInnerWidth });
      window.matchMedia = originalMatchMedia;
    }
  });

  it("resets popover interaction state after momentum scroll or mouse-down unmount so blur still closes reopened menus", () => {
    vi.useFakeTimers();
    try {
      renderComposer();
      const editor = screen.getByRole("textbox");
      typeInto(editor, "@");

      const listbox = screen.getByRole("listbox");
      const option = within(listbox).getByRole("option", { name: /Gemini Neon/ });

      // Touch start -> browser cancels pointer for native scroll -> momentum scroll fires after cancel.
      dispatchPointer(option, "pointerdown", { pointerType: "touch", pointerId: 10, clientX: 60, clientY: 120 });
      dispatchPointer(option, "pointercancel", { pointerType: "touch", pointerId: 10, clientX: 60, clientY: 90 });
      fireEvent.scroll(listbox);

      // Blurring the editor after momentum scroll must still close the popover.
      fireEvent.blur(editor);
      act(() => {
        vi.advanceTimersByTime(150);
      });
      expect(screen.queryByRole("listbox")).toBeNull();

      // Reopen and pick with mouse (unmounting the popover before pointerup).
      typeInto(editor, "@");
      const option2 = screen.getByRole("option", { name: /Gemini Neon/ });
      dispatchPointer(option2, "pointerdown", { pointerType: "mouse", pointerId: 11, clientX: 60, clientY: 120 });
      fireEvent.mouseDown(option2);
      expect(screen.queryByRole("listbox")).toBeNull();

      // Reopen again and blur: interaction flag must not be stuck from the unmounted mousedown.
      typeInto(editor, "@");
      expect(screen.getByRole("listbox")).toBeInTheDocument();
      fireEvent.blur(editor);
      act(() => {
        vi.advanceTimersByTime(150);
      });
      expect(screen.queryByRole("listbox")).toBeNull();
    } finally {
      vi.useRealTimers();
    }
  });

  it("clamps TopicStageWindow floating drag by measured height, handles pointercancel, and reclamps on resize", () => {
    const originalWidth = window.innerWidth;
    const originalHeight = window.innerHeight;
    Object.defineProperty(window, "innerWidth", { configurable: true, writable: true, value: 375 });
    Object.defineProperty(window, "innerHeight", { configurable: true, writable: true, value: 667 });

    try {
      const { container } = render(
        <PreferencesProvider>
          <I18nProvider available={["zh-CN"]} preferred="zh-CN">
            <TopicStageWindow
              presentation="floating"
              topicTitle="浮窗限位测试"
              agent={{ id: "agent-1", name: "Gemini Neon", active: true, virtualDesktopEnabled: true }}
              agents={[
                { id: "agent-1", name: "Gemini Neon", active: true, virtualDesktopEnabled: true },
                { id: "agent-2", name: "Static Reviewer", active: false, virtualDesktopEnabled: false },
              ]}
              onSelectAgent={vi.fn()}
              surface="browser"
              surfaces={["browser", "virtual"]}
              onSurfaceChange={vi.fn()}
              remoteStage={makeRemoteStage()}
              onDockEmbedded={vi.fn()}
              onToggleExpanded={vi.fn()}
              onSaveScreenshot={vi.fn()}
              onClose={vi.fn()}
            />
          </I18nProvider>
        </PreferencesProvider>,
      );

      const section = container.querySelector<HTMLElement>('[data-slot="topic-stage-window"]')!;
      const header = section.querySelector("header")!;
      vi.spyOn(section, "getBoundingClientRect").mockReturnValue(new DOMRect(12, 159, 351, 420));

      // Drag far upward: naturalTop = 667 - 88 - 420 = 159, so minY = 12 - 159 = -147 keeps header >= 12px from top.
      dispatchPointer(header, "pointerdown", { pointerType: "touch", pointerId: 21, clientX: 100, clientY: 300 });
      dispatchPointer(window as unknown as Element, "pointermove", { pointerType: "touch", pointerId: 21, clientX: 100, clientY: -400 });
      expect(section.style.transform).toBe("translate3d(0px, -147px, 0)");

      // Cancelling the pointer stops tracking further moves.
      dispatchPointer(window as unknown as Element, "pointercancel", { pointerType: "touch", pointerId: 21, clientX: 100, clientY: -400 });
      dispatchPointer(window as unknown as Element, "pointermove", { pointerType: "touch", pointerId: 21, clientX: 100, clientY: 600 });
      expect(section.style.transform).toBe("translate3d(0px, -147px, 0)");

      // Shrinking the viewport height (e.g. device rotation) re-clamps so the top bar stays >= 12px inside.
      act(() => {
        Object.defineProperty(window, "innerHeight", { configurable: true, writable: true, value: 520 });
        window.dispatchEvent(new Event("resize"));
      });
      // naturalTop = 520 - 88 - 420 = 12, so minY = 0 -> offset.y reclamps from -147 to 0.
      expect(section.style.transform).toBe("translate3d(0px, 0px, 0)");
    } finally {
      Object.defineProperty(window, "innerWidth", { configurable: true, writable: true, value: originalWidth });
      Object.defineProperty(window, "innerHeight", { configurable: true, writable: true, value: originalHeight });
    }
  });

  it("keeps the topics rail trigger visible on the new-topic stage in compact tablet rail mode", () => {
    const originalMatchMedia = window.matchMedia;
    const originalInnerWidth = window.innerWidth;
    Object.defineProperty(window, "innerWidth", { configurable: true, writable: true, value: 820 });
    window.matchMedia = ((query: string) => ({
      matches: query.includes("hover: none") || query.includes("960px"),
      media: query,
      onchange: null,
      addEventListener: () => {},
      removeEventListener: () => {},
      addListener: () => {},
      removeListener: () => {},
      dispatchEvent: () => false,
    })) as typeof window.matchMedia;

    try {
      const onOpenRail = vi.fn();
      const { container } = render(
        <PreferencesProvider>
          <I18nProvider available={["zh-CN"]} preferred="zh-CN">
            <ToastProvider>
              <SidebarProvider hoverExpand>
                <TopicConversationPane
                  config={{ baseUrl: "", workspaceId: "ws-1", token: "" }}
                  topicId={null}
                  creating
                  stream={{ events: [], cursor: 0, status: "open", attempts: 0, resetReason: null, retry: () => {} }}
                  currentUserId="u-1"
                  agents={[AGENT]}
                  members={[]}
                  machines={[]}
                  groups={[]}
                  projects={[]}
                  projectName={() => undefined}
                  canManageTopic={() => true}
                  onOpenRail={onOpenRail}
                  onSelectTopic={vi.fn()}
                  onOpenRun={vi.fn()}
                  onPreviewAttachment={vi.fn()}
                  onDownloadAttachment={vi.fn()}
                />
              </SidebarProvider>
            </ToastProvider>
          </I18nProvider>
        </PreferencesProvider>,
      );

      const minimalHead = container.querySelector<HTMLElement>(".chat-head-minimal");
      expect(minimalHead).toBeTruthy();
      expect(minimalHead?.getAttribute("data-compact-rail")).toBe("true");
      expect(minimalHead?.className).not.toContain("desk:hidden");

      const topicsBtn = within(minimalHead!).getByRole("button", { name: "话题" });
      expect(topicsBtn.parentElement?.className).not.toContain("desk:hidden");
      fireEvent.click(topicsBtn);
      expect(onOpenRail).toHaveBeenCalledTimes(1);
    } finally {
      Object.defineProperty(window, "innerWidth", { configurable: true, writable: true, value: originalInnerWidth });
      window.matchMedia = originalMatchMedia;
    }
  });
});
