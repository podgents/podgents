import { createElement } from "react";
import { EditorState } from "@codemirror/state";
import { EditorView } from "@codemirror/view";
import { markdown as cmMarkdown } from "@codemirror/lang-markdown";
import { GFM } from "@lezer/markdown";
import { act, fireEvent, screen, waitFor, within } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

vi.mock("react-pdf", async () => {
  const React = await import("react");
  return {
    pdfjs: { GlobalWorkerOptions: { workerSrc: "" } },
    Document: ({ children, onLoadSuccess }: { children?: React.ReactNode; onLoadSuccess?: (d: { numPages: number }) => void }) => {
      React.useEffect(() => {
        const timer = window.setTimeout(() => onLoadSuccess?.({ numPages: 3 }), 0);
        return () => window.clearTimeout(timer);
      }, []);
      return React.createElement("div", { "data-testid": "pdf-document" }, children);
    },
    Page: ({ pageNumber, width }: { pageNumber: number; width: number }) =>
      React.createElement("div", { "data-testid": "pdf-page", "data-page": pageNumber, "data-width": width }),
  };
});

import { describeFile, isMarkdownFile, isPreviewableImage, MessageAttachments, previewKind } from "@/components/topics/AttachmentPreview";
import { AttachmentPreviewDialog } from "@/components/topics/AttachmentPreviewDialog";
import ImagePreviewLightbox from "@/components/topics/ImagePreviewLightbox";
import { Markdown } from "@/components/topics/Markdown";
import { MessageBlocks } from "@/components/topics/MessageBlocks";
import { MessageBody } from "@/components/topics/MessageBody";
import { MessageItem } from "@/components/topics/MessageItem";
import { TopicResources } from "@/components/topics/TopicResources";
import { MermaidDiagram } from "@/components/topics/blocks/MermaidDiagram";
import { Sheet, SheetContent, SheetTitle } from "@/components/ui/sheet";
import { renderMermaidSvg } from "@/components/topics/blocks/mermaid";
import { buildDirectory } from "@/components/topics/directory";
import { clearFileCache } from "@/lib/fileCache";
import { markdownLivePreview } from "@/lib/markdownLivePreview";
import { pinWidgetToConsole, splitBodyWithBlocks, type MessageBlock } from "@/lib/richBlocks";
import { makeAttachment, makeMessage, TEST_CONFIG } from "@/test/fixtures";
import { installFetchMock, mockClipboard, mockObjectUrl, renderApp } from "@/test/harness";
import { setMatchMedia } from "./setup";

const MERMAID_SAMPLES: Record<string, string> = {
  flowchart: "flowchart TD\n  subgraph Core [Control Plane]\n    A[Client] -->|HTTP| B{Auth?}\n    B -.->|No| C([Reject])\n    B ==>|Yes| D[(Database)]\n    D --> E((Done))\n    E --> F[[Audit]]\n  end",
  flowchartLR: "graph LR\n  S((Start)) --> P(Process)\n  P --> S",
  sequence: "sequenceDiagram\n  autonumber\n  actor U as User\n  participant API as Gateway\n  participant DB as Store\n  U->>API: POST /topics\n  alt valid token\n    API->>DB: insert()\n    DB-->>API: ok\n    Note over U,API: Session active\n  else expired\n    API--xU: 401\n  end\n  loop retry\n    API->>API: refresh\n  end",
  state: "stateDiagram-v2\n  [*] --> Idle\n  state Active {\n    Running --> Waiting : pause\n    Waiting --> Running : resume\n  }\n  Idle --> Active : start\n  Active --> [*] : stop",
  classDiagram: "classDiagram\n  class Agent {\n    <<service>>\n    +string id\n    +run() void\n  }\n  class Worker {\n    +int concurrency\n  }\n  Agent <|-- Worker : extends",
  erDiagram: "erDiagram\n  WORKSPACE ||--o{ TOPIC : contains\n  WORKSPACE {\n    uuid id PK\n    string name\n  }\n  TOPIC {\n    uuid id PK\n    uuid workspace_id FK\n  }",
  pie: 'pie showData title Bundle Breakdown\n  "Core" : 45\n  "Vendor" : 35\n  "Locale" : 20',
  gantt: "gantt\n  title Release Plan\n  dateFormat YYYY-MM-DD\n  section Build\n  Design :done, d1, 2026-01-01, 3d\n  Implement :active, after d1, 5d\n  Ship :milestone, 2026-01-10, 0d",
  gitGraph: 'gitGraph\n  commit id: "init"\n  branch feat/slim\n  checkout feat/slim\n  commit id: "native-svg" tag: "v1.0"\n  checkout main\n  merge feat/slim',
  mindmap: "mindmap\n  root((PodGents))\n    Web\n      Mermaid\n      Lightbox\n    Server\n      API",
  timeline: "timeline\n  title Roadmap\n  Q1 : Bootstrap : Core API\n  Q2 : Native SVG : Precompress",
};

beforeEach(async () => {
  await clearFileCache();
  mockObjectUrl("blob:media-");
});

afterEach(() => {
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
  document.documentElement.removeAttribute("data-theme");
});

// Native SVG Mermaid engine & MermaidDiagram component
describe("native Mermaid engine and MermaidDiagram component", () => {
  it.each(Object.entries(MERMAID_SAMPLES))("renders %s in both light and dark themes", (_name, src) => {
    const light = renderMermaidSvg(src, { theme: "light", id: "t-light" });
    const dark = renderMermaidSvg(src, { theme: "dark", id: "t-dark" });
    expect(light).toContain("<svg");
    expect(light).toContain("</svg>");
    expect(dark).toContain("<svg");
    expect(light).not.toBe(dark);
  });

  it("sanitizes XSS/style injection, handles extreme gantt durations, and stays under 50ms budget", () => {
    const xss = renderMermaidSvg('flowchart TD\nA["<script>alert(1)</script>a & b < c"] --> B', { theme: "light", id: "xss" });
    expect(xss).not.toContain("<script>");
    expect(xss).toContain("a &amp; b &lt; c");
    expect(renderMermaidSvg("", { theme: "light", id: "e1" })).toBeNull();
    expect(renderMermaidSvg("notADiagram\nfoo bar", { theme: "light", id: "e2" })).toBeNull();

    const inj = renderMermaidSvg(
      'flowchart TD\nA[Node] --> B[Safe]\nstyle A fill:red"/><foreignObject><script>alert(1)</script></foreignObject>,stroke:#123456\nclassDef bad fill:"x" onload=alert(1),color:rgb(10, 20, 30)\nclass B bad',
      { theme: "light", id: "inj" },
    );
    expect(inj).not.toContain("<foreignObject");
    expect(inj).not.toContain("<script");
    expect(inj).not.toContain("onload=");
    expect(inj).toContain('stroke="#123456"');
    expect(inj).toContain('fill="rgb(10, 20, 30)"');

    expect(renderMermaidSvg("gantt\n  title Extreme\n  dateFormat YYYY-MM-DD\n  Huge :2026-01-01, 99999999999999d", { theme: "light", id: "g" })).toContain("<svg");

    const start = performance.now();
    for (const [name, src] of Object.entries(MERMAID_SAMPLES)) {
      expect(renderMermaidSvg(src, { theme: "light", id: `bench-${name}` })).toContain("<svg");
    }
    expect(performance.now() - start).toBeLessThan(50);
  });

  it("syncs MermaidDiagram theme, copies source, expands dialog with unique SVG id, toggles source, and falls back", async () => {
    const writeText = mockClipboard();
    document.documentElement.setAttribute("data-theme", "light");
    const view = renderApp(<MermaidDiagram source={MERMAID_SAMPLES.flowchart!} />, { locale: "en", withSession: false });

    await waitFor(() => expect(document.querySelector('[data-rich-block="mermaid"] svg[role="img"]')).not.toBeNull());
    expect(document.querySelector('[data-rich-block="mermaid"] svg[role="img"]')!.outerHTML).toContain("#f7faf8");
    act(() => { document.documentElement.setAttribute("data-theme", "dark"); });
    await waitFor(() => expect(document.querySelector('[data-rich-block="mermaid"] svg[role="img"]')!.outerHTML).toContain("#1d2d28"));

    fireEvent.click(screen.getByRole("button", { name: "Copy" }));
    expect(writeText).toHaveBeenCalledWith(MERMAID_SAMPLES.flowchart);

    const inlineId = document.querySelector('[data-rich-block="mermaid"] svg[role="img"]')?.id;
    const expandBtn = screen.getByRole("button", { name: "Expand" });
    expandBtn.focus();
    fireEvent.click(expandBtn);
    const dialog = screen.getByRole("dialog", { name: "mermaid" });
    expect(dialog.querySelector('svg[role="img"]')?.id).not.toBe(inlineId);
    expect(dialog.closest('[data-rich-block="mermaid"]')).toBeNull();
    await waitFor(() => expect(document.activeElement).toBe(within(dialog).getByRole("button", { name: "Close" })));
    fireEvent.keyDown(window, { key: "Escape" });
    expect(screen.queryByRole("dialog", { name: "mermaid" })).toBeNull();
    await waitFor(() => expect(document.activeElement).toBe(expandBtn));

    fireEvent.click(screen.getByRole("button", { name: "Source" }));
    expect(document.querySelector('[data-rich-block="mermaid"] pre')).not.toBeNull();
    fireEvent.click(screen.getByRole("button", { name: "Diagram" }));
    expect(document.querySelector('[data-rich-block="mermaid"] svg[role="img"]')).not.toBeNull();
    view.unmount();

    const onOuterOpenChange = vi.fn();
    const nested = renderApp(
      <Sheet open onOpenChange={onOuterOpenChange}>
        <SheetContent side="right">
          <SheetTitle>Outer</SheetTitle>
          <div className="tc-card" data-testid="contained-card">
            <MermaidDiagram source={MERMAID_SAMPLES.flowchart!} />
          </div>
        </SheetContent>
      </Sheet>,
      { locale: "en", withSession: false },
    );
    await waitFor(() => expect(document.querySelector('[data-rich-block="mermaid"] svg[role="img"]')).not.toBeNull());
    fireEvent.click(screen.getByRole("button", { name: "Expand" }));
    const portalDlg = screen.getByRole("dialog", { name: "mermaid" });
    expect(screen.getByTestId("contained-card").contains(portalDlg)).toBe(false);
    fireEvent.keyDown(portalDlg, { key: "Escape" });
    await waitFor(() => expect(screen.queryByRole("dialog", { name: "mermaid" })).toBeNull());
    expect(onOuterOpenChange).not.toHaveBeenCalled();
    nested.unmount();

    renderApp(<MermaidDiagram source={"unknownDiagram\nA -> B"} />, { locale: "en", withSession: false });
    await waitFor(() => {
      expect(document.querySelector('[data-rich-block="mermaid"]')).toBeNull();
      expect(document.body.textContent).toContain("unknownDiagram");
    });
  });
});

// Native ImagePreviewLightbox gestures, zoom, keyboard & fallback
describe("native ImagePreviewLightbox", () => {
  const imgA = makeAttachment({ file_id: "f1", name: "first.png" });
  const imgB = makeAttachment({ file_id: "f2", name: "second.png" });

  it("handles zoom, wheel, double-click pan, keyboard navigation, swipe vs backdrop click, reducedMotion, and error fallback", async () => {
    installFetchMock([
      ["/files/f-err/", () => new Response("err", { status: 404 })],
      ["/files/", () => new Response(new Blob(["img"], { type: "image/png" }))],
    ]);
    const onClose = vi.fn();
    const onDownload = vi.fn();
    const v1 = renderApp(<ImagePreviewLightbox attachment={imgA} gallery={[imgA, imgB]} config={TEST_CONFIG} onClose={onClose} onDownload={onDownload} />, { locale: "en", withSession: false });

    const first = await screen.findByAltText("first.png");
    expect(document.querySelector(".yarl__counter")?.textContent).toBe("1 / 2");
    fireEvent.click(screen.getByRole("button", { name: "Zoom in" }));
    expect(first.style.transform).toContain("scale(1.5)");
    fireEvent.click(screen.getByRole("button", { name: "Zoom out" }));
    expect(first.style.transform).toContain("scale(1)");

    // Double-click zoom -> drag pan -> double-click reset -> wheel zoom.
    fireEvent.doubleClick(first);
    expect(first.style.transform).toContain("scale(2)");
    const slideBackdrop = first.parentElement!;
    const viewport = slideBackdrop.parentElement!.parentElement!;
    fireEvent(viewport, new MouseEvent("pointerdown", { bubbles: true, button: 0, clientX: 100, clientY: 100 }));
    fireEvent(viewport, new MouseEvent("pointermove", { bubbles: true, clientX: 140, clientY: 125 }));
    fireEvent(viewport, new MouseEvent("pointerup", { bubbles: true, clientX: 140, clientY: 125 }));
    expect(first.style.transform).toContain("translate3d(40px, 25px, 0)");
    fireEvent.doubleClick(first);
    fireEvent.wheel(viewport, { deltaY: -100 });
    expect(first.style.transform).toContain("scale(1.25)");

    // Keyboard navigation + download.
    fireEvent.keyDown(window, { key: "ArrowRight" });
    await waitFor(() => expect(document.querySelector(".yarl__counter")?.textContent).toBe("2 / 2"));
    fireEvent.click(screen.getByRole("button", { name: "Download second.png" }));
    expect(onDownload).toHaveBeenCalledWith(imgB);
    fireEvent.keyDown(window, { key: "ArrowLeft" });
    await waitFor(() => expect(document.querySelector(".yarl__counter")?.textContent).toBe("1 / 2"));

    // Swipe followed by backdrop click does not close; plain backdrop click closes.
    fireEvent(viewport, new MouseEvent("pointerdown", { bubbles: true, button: 0, clientX: 200, clientY: 100 }));
    fireEvent(viewport, new MouseEvent("pointermove", { bubbles: true, clientX: 120, clientY: 100 }));
    fireEvent(viewport, new MouseEvent("pointerup", { bubbles: true, clientX: 120, clientY: 100 }));
    fireEvent.click(slideBackdrop);
    expect(onClose).not.toHaveBeenCalled();
    expect(document.querySelector(".yarl__counter")?.textContent).toBe("2 / 2");
    fireEvent.click(slideBackdrop);
    expect(onClose).toHaveBeenCalledTimes(1);
    v1.unmount();

    // Single-image reducedMotion mode hides navigation & counter.
    setMatchMedia({ reduce: true });
    const v2 = renderApp(<ImagePreviewLightbox attachment={makeAttachment({ file_id: "f-solo", name: "solo.png" })} config={TEST_CONFIG} onClose={vi.fn()} onDownload={vi.fn()} />, { locale: "en", withSession: false });
    const solo = await screen.findByAltText("solo.png");
    expect(solo.style.transition).toBe("none");
    expect(document.querySelector(".yarl__counter")).toBeNull();
    expect(screen.queryByRole("button", { name: "Next" })).toBeNull();
    v2.unmount();

    // Error fallback renders PreviewModal message.
    renderApp(<ImagePreviewLightbox attachment={makeAttachment({ file_id: "f-err", name: "broken.png" })} config={TEST_CONFIG} onClose={vi.fn()} onDownload={vi.fn()} />, { locale: "en", withSession: false });
    expect(await screen.findByText(/Preview unavailable/i)).toBeInTheDocument();
  });
});

// Rich message blocks, forms, confirm, dataviz, receipts & pinning
describe("rich message blocks and console pinning", () => {
  const richMsg = (blocks: MessageBlock[], overrides = {}) =>
    makeMessage({ id: "msg-rich-1", author_kind: "agent", author_id: "a1", body: "", blocks, ...overrides });

  it("splits :::block directives, validates/submits forms & confirm guards, and handles all rich block types", async () => {
    const split = splitBodyWithBlocks("Intro\n:::block k1\n```md\n:::block k2\n```\nOutro", [
      { id: "k1", type: "callout", tone: "info", body: "Inline" },
      { id: "k2", type: "actions", items: [{ label: "Continue", kind: "reply" }] },
    ]);
    expect(split.map((s) => (s.kind === "block" ? `block:${s.block.id}` : "md"))).toEqual(["md", "block:k1", "md", "block:k2"]);

    // InteractiveFormBlock validation -> submit -> receipt mode + out-of-range block + quick-reply failure.
    const onSubmit = vi.fn().mockResolvedValue(undefined);
    const formBlock: MessageBlock = {
      id: "form_1", type: "form", title: "Release Options",
      fields: [
        { name: "strategy", label: "Strategy", type: "option_cards", required: true, options: [{ value: "canary", label: "Canary", recommended: true }, { value: "full", label: "Full" }] },
        { name: "replicas", label: "Replicas", type: "number", default: 3, min: 1, max: 10 },
        { name: "notify", label: "Notify", type: "toggle", default: true },
      ],
    };
    const fView = renderApp(<MessageBlocks message={richMsg([formBlock])} isTopicOwner onSubmitInteraction={onSubmit} />, { locale: "en" });
    fireEvent.click(screen.getByRole("button", { name: /Submit|提交/ }));
    expect(onSubmit).not.toHaveBeenCalled();
    fireEvent.click(screen.getByRole("radio", { name: /Canary/ }));
    fireEvent.click(screen.getByRole("button", { name: /Submit|提交/ }));
    await waitFor(() => expect(onSubmit).toHaveBeenCalledWith("msg-rich-1", "form_1", { values: { strategy: "canary", replicas: 3, notify: true }, labels: { strategy: "Canary", replicas: "3" } }));

    fView.rerender(
      <MessageBlocks
        compactLayout
        message={richMsg([formBlock], {
          interactions: [{ id: "int-1", message_id: "msg-rich-1", block_id: "form_1", kind: "form", actor_id: "u1", actor_name: "Alice", payload: { values: { strategy: "canary" }, labels: { strategy: "Canary" } }, created_at: "2026-12-10T10:01:00Z", updated_at: "2026-12-10T10:01:00Z" }],
        })}
        isTopicOwner
        onSubmitInteraction={onSubmit}
      />,
    );
    expect(fView.container.querySelector('[data-rich-block="form"][data-state="submitted"]')).toHaveClass("rich-block-container", "overflow-hidden");
    expect(screen.queryByRole("button", { name: /Submit|提交/ })).toBeNull();
    fView.unmount();

    // Confirm guard + all interactive/data blocks + key_value + GitHub alert + pinWidgetToConsole.
    const onQuickReply = vi.fn().mockResolvedValueOnce(undefined).mockRejectedValueOnce(new Error("net"));
    const blocks: MessageBlock[] = [
      { id: "c1", type: "confirm", title: "Deploy prod", severity: "danger", confirm_text: "prod", details: [{ label: "Version", value: "v2.4", mono: true }] },
      { id: "act1", type: "actions", items: [{ id: "a1", label: "Merge PR", kind: "reply", reply_text: "Please merge" }, { id: "a2", label: "Retry", kind: "reply" }] },
      { id: "m1", type: "metrics", title: "Latency", items: [{ label: "P99", value: "38ms", delta: "-14%", tone: "ok", sparkline: [50, 44, 38] }] },
      { id: "ch1", type: "chart", title: "Slow", chart_type: "rank", unit: "ms", items: [{ label: "/api/orders", value: 182 }] },
      { id: "d1", type: "diff", title: "Patch", files: [{ path: "deploy.yaml", added: 1, removed: 1, patch: "-replicas: 1\n+replicas: 3" }] },
      { id: "cl1", type: "checklist", title: "Pre-flight", interactive: true, items: [{ id: "i1", label: "Backup taken" }] },
      { id: "tl1", type: "timeline", title: "Incident", items: [{ time: "14:02", title: "CPU spike", tone: "err" }] },
      { id: "col1", type: "collapsible", title: "Raw Stack", body: "panic: nil" },
      { id: "tab1", type: "tabs", items: [{ id: "t1", label: "Cause", body: "Missing lock" }, { id: "t2", label: "Fix", body: "Add mutex" }] },
      { id: "kv1", type: "key_value", title: "Runtime", items: [{ label: "Repo", value: "https://example.com", copyable: true }] },
      { id: "fnum", type: "form", title: "Scale", fields: [{ name: "count", label: "Count", type: "number", min: 1, max: 5, default: 9 }] },
    ];
    const allView = renderApp(<MessageBlocks compactLayout message={richMsg(blocks)} isTopicOwner onQuickReply={onQuickReply} onSubmitInteraction={onSubmit} />, { locale: "en" });
    const confirmBtn = screen.getByRole("button", { name: /Confirm|确认执行/ });
    expect(confirmBtn).toBeDisabled();
    fireEvent.change(screen.getByRole("textbox"), { target: { value: "prod" } });
    fireEvent.click(confirmBtn);
    await waitFor(() => expect(onSubmit).toHaveBeenCalledWith("msg-rich-1", "c1", { decision: "confirmed", confirm_text: "prod" }));

    fireEvent.click(screen.getByRole("button", { name: "Merge PR" }));
    await waitFor(() => expect(onQuickReply).toHaveBeenCalledWith("Please merge", expect.objectContaining({ id: "msg-rich-1" })));
    fireEvent.click(screen.getByRole("button", { name: /Raw Stack/ }));
    expect(screen.getByText("panic: nil")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("tab", { name: "Fix" }));
    expect(screen.getByText("Add mutex")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Backup taken" }));
    fireEvent.click(screen.getByRole("button", { name: /Submit checklist|提交验收结果/ }));
    await waitFor(() => expect(onSubmit).toHaveBeenCalledWith("msg-rich-1", "cl1", { checked: ["i1"] }));

    // Out-of-range number + rejected quick reply both surface alerts; kv uses grid-cols-1.
    fireEvent.click(screen.getByRole("button", { name: /^(Submit|提交)$/ }));
    fireEvent.click(screen.getByRole("button", { name: "Retry" }));
    await waitFor(() => expect(screen.getAllByRole("alert").length).toBeGreaterThanOrEqual(2));
    expect(allView.container.querySelector('[data-rich-block="key_value"] dl')).toHaveClass("grid-cols-1");
    allView.unmount();

    // GitHub alert blockquote, pinWidgetToConsole, and human bubble w-full expansion.
    const misc = renderApp(
      <>
        <Markdown source={"> [!WARNING]\n> Check migrations."} />
        <MessageItem message={richMsg([{ id: "kv", type: "key_value", items: [{ label: "Env", value: "prod" }] }], { author_kind: "user", author_id: "u1" })} directory={buildDirectory(null, [], [])} currentUserId="u1" runs={[]} onDownload={vi.fn()} />
      </>,
      { locale: "en" },
    );
    expect(screen.getByText("Check migrations.")).toBeInTheDocument();
    expect(misc.container.querySelector('[data-slot="message-card"]')).toHaveClass("w-full");
    expect(pinWidgetToConsole("ws-test", "user-test", { kind: "app", targetId: "app-1", size: "3x2" }, "Custom")).toBe(true);
  });
});

// Markdown GFM rendering, mentions, safety & CodeMirror live preview
describe("Markdown rendering and CodeMirror live preview", () => {
  it("renders GFM structures, mentions, XSS guards, and message vs doc line breaks", () => {
    const gfm = renderApp(
      <MessageBody
        body={"## 结论\n\n| 项 | 状态 |\n| --- | --- |\n| 构建 | 通过 |\n\n- [x] 已复现\n- [ ] 待确认\n\n~~旧口径~~\n\n1. 第一步\n   - 子项 A\n2. 第二步\n\n```diff\n+ add\n- del\n```\n\n见 [手册](https://example.com) [x](javascript:alert(1))\n\n<img src=x onerror=alert(1)>"}
        bodyFormat="markdown"
      />,
      { locale: "zh-CN", withSession: false },
    );
    expect(gfm.container.querySelector(".md-table table")).not.toBeNull();
    expect(gfm.container.querySelector("h2")?.textContent).toBe("结论");
    expect((gfm.container.querySelectorAll('input[type="checkbox"]')[0] as HTMLInputElement).checked).toBe(true);
    expect(gfm.container.querySelector("del")?.textContent).toBe("旧口径");
    expect(gfm.container.querySelectorAll('[data-slot="code-block-line"][data-variant="added"]')).toHaveLength(1);
    expect(gfm.container.querySelectorAll('[data-slot="code-block-line"][data-variant="removed"]')).toHaveLength(1);
    const links = [...gfm.container.querySelectorAll("a")];
    expect(links[0]).toHaveAttribute("rel", "noreferrer noopener");
    expect(links.every((a) => !(a.getAttribute("href") ?? "").includes("javascript:"))).toBe(true);
    expect(gfm.container.querySelector("img")).toBeNull();
    gfm.unmount();

    const mentions = renderApp(
      <>
        <MessageBody body="请 @Static Reviewer 和 @后端开发 看 `@bot`" bodyFormat="markdown" mentionNames={["开发", "后端开发", "Static Reviewer"]} />
        <MessageBody body={"第一行\n第二行"} bodyFormat="markdown" />
        <Markdown source={"# 发布清单\n\n第一行\n第二行"} variant="doc" />
      </>,
      { locale: "zh-CN", withSession: false },
    );
    expect([...mentions.container.querySelectorAll(".mention")].map((n) => n.textContent)).toEqual(["@Static Reviewer", "@后端开发"]);
    expect(mentions.container.querySelector("code .mention")).toBeNull();
    expect(mentions.container.querySelector(".md p br")).not.toBeNull();
    expect(mentions.container.querySelector(".md-doc br")).toBeNull();
  });

  it("hides Markdown syntax in live preview and reveals markers when caret touches them", () => {
    const mountEditor = (doc: string, cursor = 0) => {
      const host = document.createElement("div");
      document.body.appendChild(host);
      const view = new EditorView({
        state: EditorState.create({ doc, selection: { anchor: cursor }, extensions: [cmMarkdown({ extensions: [GFM] }), markdownLivePreview()] }),
        parent: host,
      });
      return { view, content: host.querySelector(".cm-content") as HTMLElement, destroy: () => { view.destroy(); host.remove(); } };
    };

    const e1 = mountEditor("# 标题\n\n**粗体** _斜体_ `code` [文档](https://example.com)\n\n- 一\n- [x] 二\n\n> 引用\n\n```go\nfmt.Println(1)\n```\n\n---");
    expect(e1.content.querySelector(".live-md-strong")?.textContent).toBe("粗体");
    expect(e1.content.querySelector(".live-md-check-on")).not.toBeNull();
    expect(e1.content.querySelector(".live-md-rule")).not.toBeNull();
    expect(e1.content.textContent).not.toContain("**");
    expect(e1.content.textContent).not.toContain("```");
    expect(e1.view.state.doc.toString()).toContain("**粗体**");
    e1.destroy();

    const doc = "结论 **重要** 收尾";
    const e2 = mountEditor(doc, doc.indexOf(" 收尾"));
    expect(e2.content.textContent).toContain("**");
    e2.view.dispatch({ selection: { anchor: doc.length } });
    expect(e2.content.textContent).not.toContain("**");
    e2.destroy();

    const attDoc = "看下 ![shot.png](attachment:file-1)";
    const e3 = mountEditor(attDoc, attDoc.length);
    expect(e3.content.textContent).toContain("![shot.png](attachment:file-1)");
    e3.destroy();
  });
});

// Attachment type detection, preview dialog, loading overlay & recovery
describe("attachment previews, loading overlay, and chunk error recovery", () => {
  const img = (o = {}) => makeAttachment({ file_id: "f-img", name: "screenshot.png", content_type: "image/png", size_bytes: 258_935, ...o });
  const pdf = () => makeAttachment({ file_id: "f-pdf", name: "方案 v2.pdf", content_type: "application/pdf", size_bytes: 1_204_000 });
  const md = (o = {}) => makeAttachment({ file_id: "f-md", name: "发布清单.md", content_type: "text/markdown", size_bytes: 4_711, ...o });
  const zip = () => makeAttachment({ file_id: "f-zip", name: "产物.zip", content_type: "application/zip", size_bytes: 8_400_000 });

  it("classifies file types and routes MessageAttachments clicks to preview or download", async () => {
    expect([isPreviewableImage("shot.png", "image/png"), isPreviewableImage("logo.svg", "image/svg+xml"), isPreviewableImage("截图.PNG")]).toEqual([true, false, true]);
    expect([previewKind("a.pdf", "application/pdf"), previewKind("a.md", "text/markdown"), previewKind("a.zip", "application/zip")]).toEqual(["pdf", "text", null]);
    expect([isMarkdownFile("a.md", "text/plain"), isMarkdownFile("README.MARKDOWN", "application/octet-stream"), isMarkdownFile("a.log", "text/plain")]).toEqual([true, true, false]);
    expect([describeFile("application/pdf", "a.pdf"), describeFile("", "a.tar.gz")]).toEqual(["PDF", "GZ"]);

    installFetchMock([
      ["/files/f-bad/", () => new Response("err", { status: 403 })],
      ["/files/", () => new Response(new Blob(["x"], { type: "image/png" }))],
    ]);
    const onPreview = vi.fn();
    const onDownload = vi.fn();
    const view = renderApp(
      <MessageAttachments attachments={[img(), pdf(), md(), zip(), img({ file_id: "f-bad", name: "bad.png" }), img({ file_id: "f-miss", status: "missing" })]} config={TEST_CONFIG} onPreview={onPreview} onDownload={onDownload} />,
      { locale: "zh-CN", withSession: false },
    );
    fireEvent.click(await screen.findByRole("button", { name: /预览 screenshot.png/ }));
    fireEvent.click(screen.getByRole("button", { name: /方案 v2.pdf/ }));
    fireEvent.click(screen.getByRole("button", { name: /发布清单.md/ }));
    fireEvent.click(screen.getByRole("button", { name: /产物.zip/ }));
    expect(onPreview).toHaveBeenCalledTimes(3);
    expect(onDownload).toHaveBeenCalledWith(zip());
    expect(await screen.findByText("无法预览，可直接下载")).toBeInTheDocument();
    expect(screen.getByText("文件已不可用")).toBeInTheDocument();
    view.unmount();
  });

  it("previews PDF, Markdown raw toggle, oversized guard, multi-image gallery, and TopicResources", async () => {
    installFetchMock([
      ["/files/f-pdf/", () => new Response("%PDF", { headers: { "Content-Type": "application/pdf" } })],
      ["/files/f-md/", () => new Response("# 发布清单\n\n- api", { headers: { "Content-Type": "text/plain" } })],
      ["/files/f-txt/", () => new Response("plain 原文", { headers: { "Content-Type": "text/plain" } })],
      ["/files/", () => new Response("x", { headers: { "Content-Type": "image/png" } })],
    ]);

    const pdfView = renderApp(<AttachmentPreviewDialog attachment={pdf()} config={TEST_CONFIG} onClose={vi.fn()} onDownload={vi.fn()} />, { locale: "zh-CN", withSession: false });
    expect(await screen.findByText("1 / 3")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "下一页" }));
    expect(await screen.findByText("2 / 3")).toBeInTheDocument();
    const w0 = Number(screen.getByTestId("pdf-page").getAttribute("data-width"));
    fireEvent.click(screen.getByRole("button", { name: "放大" }));
    await waitFor(() => expect(Number(screen.getByTestId("pdf-page").getAttribute("data-width"))).toBeGreaterThan(w0));
    pdfView.unmount();

    const mdView = renderApp(<AttachmentPreviewDialog attachment={md({ content_type: "application/octet-stream" })} config={TEST_CONFIG} onClose={vi.fn()} onDownload={vi.fn()} />, { locale: "zh-CN", withSession: false });
    expect(await screen.findByRole("heading", { level: 1, name: "发布清单" })).toBeInTheDocument();
    fireEvent.click(screen.getByRole("radio", { name: "原文" }));
    expect(document.querySelector(".attach-text")?.textContent).toContain("# 发布清单");
    fireEvent.click(screen.getByRole("radio", { name: "渲染" }));
    expect(screen.getByRole("heading", { level: 1, name: "发布清单" })).toBeInTheDocument();
    mdView.unmount();

    const bigView = renderApp(<AttachmentPreviewDialog attachment={md({ file_id: "f-big", size_bytes: 2_000_000 })} config={TEST_CONFIG} onClose={vi.fn()} onDownload={vi.fn()} />, { locale: "zh-CN", withSession: false });
    expect(await screen.findByText(/文件较大/)).toBeInTheDocument();
    bigView.unmount();

    // Multi-image gallery keeps active slide on parent rerender, and TopicResources opens full image gallery.
    const second = img({ file_id: "f-img-2", name: "second.png" });
    const gallery = [img(), second];
    const galView = renderApp(<AttachmentPreviewDialog attachment={img()} gallery={gallery} config={TEST_CONFIG} onClose={vi.fn()} onDownload={vi.fn()} />, { locale: "zh-CN", withSession: false });
    expect(await screen.findByAltText("screenshot.png")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "下一张" }));
    await waitFor(() => expect(document.querySelector(".yarl__counter")?.textContent).toBe("2 / 2"));
    galView.rerender(<AttachmentPreviewDialog attachment={img()} gallery={gallery} config={TEST_CONFIG} onClose={vi.fn()} onDownload={vi.fn()} />);
    expect(document.querySelector(".yarl__counter")?.textContent).toBe("2 / 2");
    galView.unmount();

    const onPreview = vi.fn();
    renderApp(
      <TopicResources state={{ items: [{ kind: "file", created_at: "2026-11-17T00:00:00Z", file: img() }, { kind: "file", created_at: "2026-11-17T00:00:00Z", file: second }, { kind: "file", created_at: "2026-11-17T00:00:00Z", file: zip() }], loading: false, failed: false, settled: true, reload: vi.fn() }} config={TEST_CONFIG} onPreview={onPreview} onDownload={vi.fn()} />,
      { locale: "zh-CN", withSession: false },
    );
    fireEvent.click(await screen.findByRole("button", { name: "预览 second.png" }));
    expect(onPreview).toHaveBeenCalledWith(second, gallery);
  });

  it("keeps stalled loading overlay closable without closing underlying Sheet and recovers failed viewer on retry", async () => {
    installFetchMock([["/files/", () => new Response("x", { headers: { "Content-Type": "image/png" } })]]);

    // Stalled viewer chunk leaves a closable overlay that does not dismiss the underlying Sheet.
    vi.resetModules();
    vi.doMock("../components/topics/ImagePreviewLightbox", () => new Promise(() => {}));
    const loadFresh = async () => {
      const [{ zhCN }, { registerLocaleMessages }, { renderApp: freshRender }, { AttachmentPreviewDialog: FreshDialog }, { Sheet: FreshSheet, SheetContent: FreshSheetContent, SheetTitle: FreshSheetTitle }] = await Promise.all([
        import("virtual:podgents-locale/zh-CN"),
        import("@/lib/messages"),
        import("@/test/harness"),
        import("@/components/topics/AttachmentPreviewDialog"),
        import("@/components/ui/sheet"),
      ]);
      registerLocaleMessages("zh-CN", zhCN);
      return { freshRender, FreshDialog, FreshSheet, FreshSheetContent, FreshSheetTitle };
    };
    const hangMod = await loadFresh();

    const onSheet = vi.fn();
    const onClose = vi.fn();
    const view = hangMod.freshRender(
      <hangMod.FreshSheet open onOpenChange={onSheet}><hangMod.FreshSheetContent showClose={false}><hangMod.FreshSheetTitle>话题侧栏</hangMod.FreshSheetTitle></hangMod.FreshSheetContent></hangMod.FreshSheet>,
      { locale: "zh-CN", withSession: false },
    );
    await new Promise((r) => window.setTimeout(r, 10));
    view.rerender(
      <>
        <hangMod.FreshSheet open onOpenChange={onSheet}><hangMod.FreshSheetContent showClose={false}><hangMod.FreshSheetTitle>话题侧栏</hangMod.FreshSheetTitle></hangMod.FreshSheetContent></hangMod.FreshSheet>
        <hangMod.FreshDialog attachment={img({ file_id: "f-hang" })} config={TEST_CONFIG} onClose={onClose} onDownload={vi.fn()} />
      </>,
    );
    const loadingDlg = document.querySelector<HTMLElement>('[role="dialog"][aria-modal="true"]')!;
    expect(loadingDlg).not.toBeNull();
    const closeBtn = within(loadingDlg).getByRole("button", { name: "关闭", hidden: true });
    fireEvent.pointerDown(closeBtn, { button: 0 });
    fireEvent.click(closeBtn);
    fireEvent.keyDown(loadingDlg, { key: "Escape" });
    expect(onClose).toHaveBeenCalledTimes(2);
    expect(onSheet).not.toHaveBeenCalled();
    view.unmount();

    // Failed viewer chunk degrades inside PreviewModal and recovers on retry without crashing host page.
    vi.resetModules();
    let failChunk = true;
    vi.doMock("../components/topics/ImagePreviewLightbox", () => {
      if (failChunk) throw new Error("chunk_failed");
      return { default: () => createElement("div", { "data-testid": "lightbox-stub" }) };
    });
    const recMod = await loadFresh();
    const errSpy = vi.spyOn(console, "error").mockImplementation(() => {});
    recMod.freshRender(
      <>
        <span>page still here</span>
        <recMod.FreshDialog attachment={img({ file_id: "f-fail" })} config={TEST_CONFIG} onClose={vi.fn()} onDownload={vi.fn()} />
      </>,
      { locale: "zh-CN", withSession: false },
    );
    expect(await screen.findByText("无法预览，可直接下载")).toBeInTheDocument();
    expect(screen.getByText("page still here")).toBeInTheDocument();
    failChunk = false;
    fireEvent.click(screen.getByRole("button", { name: "重试" }));
    expect(await screen.findByTestId("lightbox-stub")).toBeInTheDocument();
    errSpy.mockRestore();
    vi.doUnmock("../components/topics/ImagePreviewLightbox");
  });
});
