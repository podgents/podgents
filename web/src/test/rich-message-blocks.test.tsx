import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import type { ReactNode } from "react";
import { describe, expect, it, vi } from "vitest";

import { MessageBlocks } from "@/components/topics/MessageBlocks";
import { MessageItem } from "@/components/topics/MessageItem";
import { Markdown } from "@/components/topics/Markdown";
import { buildDirectory } from "@/components/topics/directory";
import { ToastProvider } from "@/components/ui/toast";
import type { Message } from "@/lib/conversation";
import { I18nProvider } from "@/lib/i18n";
import { pinWidgetToConsole, splitBodyWithBlocks, type MessageBlock } from "@/lib/richBlocks";
import { SessionProvider } from "@/lib/session";
import { PreferencesProvider } from "@/providers/preferences";

function Wrapper({ children }: { children: ReactNode }) {
  return (
    <PreferencesProvider>
      <I18nProvider>
        <SessionProvider>
          <ToastProvider>{children}</ToastProvider>
        </SessionProvider>
      </I18nProvider>
    </PreferencesProvider>
  );
}

function makeRichMessage(blocks: MessageBlock[], overrides: Partial<Message> = {}): Message {
  return {
    id: "msg-rich-1",
    topic_id: "topic-1",
    sequence: 5,
    state: "processed",
    author_kind: "agent",
    author_id: "agent-1",
    body_format: "markdown",
    body: "",
    blocks,
    created_at: "2026-12-10T10:00:00Z",
    ...overrides,
  };
}

describe("splitBodyWithBlocks", () => {
  it("interleaves inline :::block directives and appends unreferenced blocks while ignoring fenced code", () => {
    const blocks: MessageBlock[] = [
      { id: "k1", type: "callout", tone: "info", body: "Inline notice" },
      { id: "k2", type: "actions", items: [{ label: "Continue", kind: "reply" }] },
    ];
    const body = [
      "Intro paragraph",
      ":::block k1",
      "```md",
      ":::block k2",
      "```",
      "Outro paragraph",
    ].join("\n");

    const segments = splitBodyWithBlocks(body, blocks);
    expect(segments.map((s) => (s.kind === "block" ? `block:${s.block.id}` : "md"))).toEqual([
      "md",
      "block:k1",
      "md",
      "block:k2",
    ]);
  });
});

describe("InteractiveFormBlock", () => {
  it("validates required fields, submits values, and switches to receipt mode when interaction exists", async () => {
    const onSubmit = vi.fn().mockResolvedValue(undefined);
    const formBlock: MessageBlock = {
      id: "form_1",
      type: "form",
      title: "Release Options",
      fields: [
        {
          name: "strategy",
          label: "Rollout Strategy",
          type: "option_cards",
          required: true,
          options: [
            { value: "canary", label: "Canary", description: "10% first", recommended: true },
            { value: "full", label: "Full" },
          ],
        },
        { name: "replicas", label: "Replicas", type: "number", default: 3, min: 1, max: 10 },
        { name: "notify", label: "Notify team", type: "toggle", default: true },
      ],
    };

    const { rerender } = render(
      <Wrapper>
        <MessageBlocks message={makeRichMessage([formBlock])} isTopicOwner onSubmitInteraction={onSubmit} />
      </Wrapper>,
    );

    // Submitting before picking required strategy shows validation error.
    fireEvent.click(screen.getByRole("button", { name: /提交|Submit/ }));
    expect(onSubmit).not.toHaveBeenCalled();

    // Select Canary card and submit.
    fireEvent.click(screen.getByRole("radio", { name: /Canary/ }));
    fireEvent.click(screen.getByRole("button", { name: /提交|Submit/ }));

    await waitFor(() =>
      expect(onSubmit).toHaveBeenCalledWith("msg-rich-1", "form_1", {
        values: { strategy: "canary", replicas: 3, notify: true },
        labels: { strategy: "Canary", replicas: "3" },
      }),
    );

    // Rerender with recorded interaction -> shows compact read-only receipt.
    rerender(
      <Wrapper>
        <MessageBlocks
          message={makeRichMessage([formBlock], {
            interactions: [
              {
                id: "int-1",
                message_id: "msg-rich-1",
                block_id: "form_1",
                kind: "form",
                actor_id: "u-1",
                actor_name: "Alice",
                payload: { values: { strategy: "canary", replicas: 3 }, labels: { strategy: "Canary" } },
                created_at: "2026-12-10T10:01:00Z",
                updated_at: "2026-12-10T10:01:00Z",
              },
            ],
          })}
          isTopicOwner
          onSubmitInteraction={onSubmit}
        />
      </Wrapper>,
    );

    expect(screen.getByText("Canary")).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: /提交|Submit/ })).not.toBeInTheDocument();
  });
});

describe("Confirm, Actions, DataViz, and Engineering blocks", () => {
  it("enforces confirm_text guard and submits confirmation", async () => {
    const onSubmit = vi.fn().mockResolvedValue(undefined);
    const confirmBlock: MessageBlock = {
      id: "c1",
      type: "confirm",
      title: "Deploy to prod",
      severity: "danger",
      confirm_text: "prod",
      details: [{ label: "Version", value: "v2.4.0", mono: true }],
    };

    render(
      <Wrapper>
        <MessageBlocks message={makeRichMessage([confirmBlock])} isTopicOwner onSubmitInteraction={onSubmit} />
      </Wrapper>,
    );

    const confirmBtn = screen.getByRole("button", { name: /确认执行|Confirm/ });
    expect(confirmBtn).toBeDisabled();

    fireEvent.change(screen.getByRole("textbox"), { target: { value: "prod" } });
    expect(confirmBtn).not.toBeDisabled();
    fireEvent.click(confirmBtn);

    await waitFor(() =>
      expect(onSubmit).toHaveBeenCalledWith("msg-rich-1", "c1", {
        decision: "confirmed",
        confirm_text: "prod",
      }),
    );
  });

  it("renders quick reply actions, metrics, charts, diff, checklist, timeline, collapsible, and tabs", async () => {
    const onQuickReply = vi.fn().mockResolvedValue(undefined);
    const onSubmit = vi.fn().mockResolvedValue(undefined);

    const blocks: MessageBlock[] = [
      {
        id: "act1",
        type: "actions",
        items: [
          { id: "a1", label: "Merge PR", kind: "reply", style: "primary", reply_text: "Please merge now" },
          { id: "a2", label: "Open App", kind: "link", url: "#/apps/app-1" },
        ],
      },
      {
        id: "m1",
        type: "metrics",
        title: "Latency Summary",
        items: [{ label: "P99", value: "38ms", delta: "-14%", tone: "ok", sparkline: [50, 44, 41, 38] }],
      },
      {
        id: "ch1",
        type: "chart",
        title: "Top Slow Endpoints",
        chart_type: "rank",
        unit: "ms",
        items: [
          { label: "/api/orders", value: 182 },
          { label: "/api/search", value: 94 },
        ],
      },
      {
        id: "d1",
        type: "diff",
        title: "Config Patch",
        files: [{ path: "deploy.yaml", added: 1, removed: 1, patch: "-replicas: 1\n+replicas: 3" }],
      },
      {
        id: "cl1",
        type: "checklist",
        title: "Pre-flight",
        interactive: true,
        items: [
          { id: "i1", label: "Backup taken" },
          { id: "i2", label: "Alerts silenced" },
        ],
      },
      {
        id: "tl1",
        type: "timeline",
        title: "Incident Timeline",
        items: [{ time: "14:02", title: "CPU spike", tone: "err" }],
      },
      {
        id: "col1",
        type: "collapsible",
        title: "Raw Stack Trace",
        badge: "3 lines",
        body: "panic: nil pointer",
      },
      {
        id: "tab1",
        type: "tabs",
        items: [
          { id: "t1", label: "Root Cause", body: "Missing lock" },
          { id: "t2", label: "Fix", body: "Add mutex" },
        ],
      },
    ];

    render(
      <Wrapper>
        <MessageBlocks
          message={makeRichMessage(blocks)}
          isTopicOwner
          onQuickReply={onQuickReply}
          onSubmitInteraction={onSubmit}
        />
      </Wrapper>,
    );

    expect(screen.getByText("38ms")).toBeInTheDocument();
    expect(screen.getByText("/api/orders")).toBeInTheDocument();
    expect(screen.getByText("deploy.yaml")).toBeInTheDocument();
    expect(screen.getByText("CPU spike")).toBeInTheDocument();

    // Quick reply click sends reply_text.
    fireEvent.click(screen.getByRole("button", { name: "Merge PR" }));
    await waitFor(() => expect(onQuickReply).toHaveBeenCalledWith("Please merge now", expect.objectContaining({ id: "msg-rich-1" })));

    // Collapsible expands on click.
    expect(screen.queryByText("panic: nil pointer")).not.toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: /Raw Stack Trace/ }));
    expect(screen.getByText("panic: nil pointer")).toBeInTheDocument();

    // Tabs switch content.
    expect(screen.getByText("Missing lock")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("tab", { name: "Fix" }));
    expect(screen.getByText("Add mutex")).toBeInTheDocument();

    // Interactive checklist toggle & submit.
    fireEvent.click(screen.getByRole("button", { name: "Backup taken" }));
    fireEvent.click(screen.getByRole("button", { name: /提交验收结果|Submit checklist/ }));
    await waitFor(() => expect(onSubmit).toHaveBeenCalledWith("msg-rich-1", "cl1", { checked: ["i1"] }));
  });

  it("renders GitHub alert blockquotes in Markdown", () => {
    render(
      <Wrapper>
        <Markdown source={"> [!WARNING]\n> Check migrations before merging."} />
      </Wrapper>,
    );
    expect(screen.getByText("Check migrations before merging.")).toBeInTheDocument();
  });

  it("pins a console widget to localStorage desktop state", () => {
    localStorage.clear();
    const ok = pinWidgetToConsole("ws-test", "user-test", { kind: "app", targetId: "app-1", size: "3x2" }, "Custom");
    expect(ok).toBe(true);
  });

  it("blocks out-of-range numeric submissions and handles quick-reply errors cleanly", async () => {
    const onSubmit = vi.fn().mockResolvedValue(undefined);
    const onQuickReply = vi.fn().mockRejectedValue(new Error("network"));
    const blocks: MessageBlock[] = [
      {
        id: "form_num",
        type: "form",
        title: "Scale",
        fields: [{ name: "count", label: "Count", type: "number", min: 1, max: 5, default: 9 }],
      },
      {
        id: "act_err",
        type: "actions",
        items: [{ id: "a1", label: "Retry deploy", kind: "reply" }],
      },
    ];

    render(
      <Wrapper>
        <MessageBlocks
          message={makeRichMessage(blocks)}
          isTopicOwner
          onSubmitInteraction={onSubmit}
          onQuickReply={onQuickReply}
        />
      </Wrapper>,
    );

    fireEvent.click(screen.getByRole("button", { name: /提交|Submit/ }));
    expect(onSubmit).not.toHaveBeenCalled();
    expect(screen.getByRole("alert")).toBeInTheDocument();

    fireEvent.click(screen.getByRole("button", { name: "Retry deploy" }));
    await waitFor(() => expect(screen.getAllByRole("alert").length).toBeGreaterThanOrEqual(2));
  });

  it("renders submitted form receipts, confirm details, and key-value blocks with container-responsive wrapping tiles", () => {
    const blocks: MessageBlock[] = [
      {
        id: "form_long",
        type: "form",
        title: "确认：仓库、形态与能力范围",
        fields: [
          {
            name: "repo",
            label: "GitLab 仓库路径 (gitlab.qima-inc.com/...)",
            type: "text",
          },
          {
            name: "codex_ver",
            label: "本机 Codex 版本处理（当前 0.177.4，最新稳定版 0.178.0）",
            type: "radio",
            options: [{ value: "keep", label: "保持当前 0.177.4，后续再升级" }],
          },
        ],
      },
      {
        id: "confirm_long",
        type: "confirm",
        title: "Deploy release",
        details: [
          {
            label: "Target environment cluster endpoint",
            value: "prod-cn-east-1.internal.example.com",
            mono: true,
          },
          {
            label: "Release artifact digest",
            value: "sha256:abcdef1234567890",
            mono: true,
          },
        ],
      },
      {
        id: "kv_long",
        type: "key_value",
        title: "Runtime Details",
        items: [
          {
            label: "Repository upstream mirror URL",
            value: "https://gitlab.qima-inc.com/platform/codex-llm-proxy-plugin",
            copyable: true,
          },
          {
            label: "Active version",
            value: "0.177.4",
            mono: true,
          },
        ],
      },
    ];

    const { container } = render(
      <Wrapper>
        <MessageBlocks
          compactLayout
          message={makeRichMessage(blocks, {
            interactions: [
              {
                id: "int-long-1",
                message_id: "msg-rich-1",
                block_id: "form_long",
                kind: "form",
                actor_id: "u-1",
                actor_name: "chenpeman",
                payload: {
                  values: {
                    repo: "gitlab.qima-inc.com/team/codex-proxy",
                    codex_ver: "keep",
                  },
                  labels: {
                    codex_ver: "保持当前 0.177.4，后续再升级",
                  },
                },
                created_at: "2026-12-10T10:01:00Z",
                updated_at: "2026-12-10T10:01:00Z",
              },
            ],
          })}
          isTopicOwner
        />
      </Wrapper>,
    );

    const formReceipt = container.querySelector('[data-rich-block="form"][data-state="submitted"]');
    expect(formReceipt).toHaveClass("rich-block-container", "overflow-hidden");
    expect(formReceipt?.querySelector("dl")).toHaveClass("rich-kv-grid");
    expect(screen.getByText("本机 Codex 版本处理（当前 0.177.4，最新稳定版 0.178.0）")).toBeInTheDocument();
    expect(screen.getByText("保持当前 0.177.4，后续再升级")).toBeInTheDocument();

    for (const dt of container.querySelectorAll("dt")) {
      expect(dt.className).not.toContain("flex-none");
      expect(dt.className).toContain("min-w-0");
    }

    const confirmCard = container.querySelector('[data-rich-block="confirm"]');
    expect(confirmCard).toHaveClass("rich-block-container");
    expect(confirmCard?.querySelector("dl")).toHaveClass("rich-kv-grid");

    const kvCard = container.querySelector('[data-rich-block="key_value"]');
    expect(kvCard).toHaveClass("rich-block-container");
    expect(kvCard?.querySelector("dl")).toHaveClass("grid-cols-1");
  });

  it("expands human message bubbles to full available width when rendering container-queried blocks", () => {
    const directory = buildDirectory(null, [], []);
    const humanBlockMsg = makeRichMessage(
      [
        {
          id: "kv_human",
          type: "key_value",
          items: [{ label: "Env", value: "prod" }],
        },
      ],
      {
        author_kind: "user",
        author_id: "user-1",
        body: "",
      },
    );

    const { container } = render(
      <Wrapper>
        <MessageItem
          message={humanBlockMsg}
          directory={directory}
          currentUserId="user-1"
          runs={[]}
          onDownload={vi.fn()}
        />
      </Wrapper>,
    );

    const card = container.querySelector('[data-slot="message-card"]');
    expect(card).toHaveClass("w-full");
    expect(card).not.toHaveClass("w-fit");
  });
});
