import { describe, expect, it, vi } from "vitest";
import { render, screen } from "@testing-library/react";

import { Composer } from "@/components/topics/Composer";
import { buildDirectory } from "@/components/topics/directory";
import { I18nProvider } from "@/lib/i18n";
import { PreferencesProvider } from "@/providers/preferences";
import type { Agent } from "@/lib/catalog";
import type { Topic } from "@/lib/conversation";

vi.mock("@/lib/conversation", async (importOriginal) => {
  const actual = await importOriginal<typeof import("@/lib/conversation")>();
  return {
    ...actual,
    listRunLogs: vi.fn(async () => ({ items: [], last_id: 0, has_more: false })),
    streamRunLogs: vi.fn(async () => undefined),
  };
});

/** The composer shares the canvas background; top spacing keeps the floating input card's rounded border from being clipped at the bottom edge. */

const TOPIC = {
  id: "topic-1",
  workspace_id: "ws-1",
  title: "输入区",
  visibility: "public",
  mode: "directed",
  status: "in_progress",
  owner: { kind: "user", id: "u1" },
  participants: [
    { kind: "user", id: "u1", name: "陈鹏", role: "owner" },
    { kind: "agent", id: "agent-1", name: "pi", role: "member" },
  ],
  subtopics: [],
  watermark: 2,
  pending_work: 0,
  created_by: "u1",
  created_at: "2026-11-05T06:00:00Z",
  updated_at: "2026-11-05T06:00:00Z",
  version: 3,
} as unknown as Topic;

const AGENT = { id: "agent-1", name: "pi" } as unknown as Agent;
const directory = buildDirectory(TOPIC, [], [AGENT]);

function renderComposer() {
  window.localStorage.setItem("podgents.locale", "zh-CN");
  return render(
    <PreferencesProvider>
      <I18nProvider>
        <Composer
          directory={directory}
          presence={new Map()}
          sending={false}
          failure={null}
          attachments={[]}
          onUpload={async () => undefined}
          onRemoveAttachment={() => undefined}
          onSend={() => undefined}
          onOpenSubtopic={() => undefined}
        />
      </I18nProvider>
    </PreferencesProvider>,
  );
}

describe("输入区底色与间距", () => {
  it("输入区不再自带另一种底色，与画布同色", () => {
    const { container } = renderComposer();
    const strip = container.firstElementChild as HTMLElement;

    expect(strip.className).toContain("bg-surface");
    expect(strip.className).not.toContain("bg-sunken");
  });

  it("输入卡上方不再留固定边距，由渐隐带过渡到消息", () => {
    const { container } = renderComposer();
    const strip = container.firstElementChild as HTMLElement;
    const group = container.querySelector('[data-slot="input-group"]') as HTMLElement;

    // The floating composer draws no fixed gap: the conversation scrolls under a fade above the card.
    expect(strip.className).not.toContain("pt-3");
    // The input card is its own surface on the canvas: hairline border and generous rounded corners.
    expect(group.className).toContain("border-line-2");
    expect(group.className).toContain("rounded-[22px]");
    expect(screen.getByRole("textbox")).toBeInTheDocument();
  });
});
