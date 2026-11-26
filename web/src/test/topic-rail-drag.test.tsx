import { beforeEach, describe, expect, it, vi } from "vitest";
import { fireEvent, render, screen, within } from "@testing-library/react";

import { TopicRailHarness } from "@/test/support/TopicRailHarness";
import { I18nProvider } from "@/lib/i18n";
import type { Topic } from "@/lib/conversation";
import { PreferencesProvider } from "@/providers/preferences";

/**
 * Reordering writes a per-person order to this browser. The rows are dragged by their handle,
 * the whole row is what the browser drags, and the arrow keys move a focused row one step.
 */

const ORDER_KEY = "podgents.topicOrder:w1:u1";

function topic(id: string, hoursAgo: number): Topic {
  const created = new Date(Date.now() - hoursAgo * 60 * 60 * 1000).toISOString();
  return {
    id,
    workspace_id: "w1",
    title: `话题 ${id}`,
    visibility: "public",
    mode: "free",
    status: "in_progress",
    owner: { kind: "user", id: "u1" },
    participants: [{ kind: "user", id: "u1", name: "Alex", role: "owner" }],
    subtopics: [],
    watermark: 1,
    pending_work: 0,
    created_by: "u1",
    created_at: created,
    updated_at: created,
    version: 1,
  };
}

/** Newest first: c, b, a. All three stay in the same time bucket. */
const TOPICS: Topic[] = [topic("a", 3), topic("b", 2), topic("c", 1)];

function Rail() {
  return (
    <PreferencesProvider>
      <I18nProvider available={["zh-CN", "en"]} preferred="zh-CN">
        <TopicRailHarness
          topics={TOPICS}
          selectedId={null}
          loading={false}
          currentUserId="u1"
          projectName={() => undefined}
          onSelect={vi.fn()}
          onNew={vi.fn()}
          hasMore={false}
          loadingMore={false}
          onLoadMore={vi.fn()}
          canManage={() => true}
          orderScope="w1:u1"
        />
      </I18nProvider>
    </PreferencesProvider>
  );
}

function titles(): string[] {
  return [...document.querySelectorAll(".tl-item .t .ellipsis")].map((node) => node.textContent ?? "");
}

function row(title: string): HTMLElement {
  const node = screen.getByText(title).closest(".tl-item");
  if (!node) throw new Error(`row ${title} not found`);
  return node as HTMLElement;
}

function grip(title: string): HTMLElement {
  const handle = row(title).querySelector<HTMLElement>(".tl-grip");
  if (!handle) throw new Error(`grip ${title} not found`);
  return handle;
}

const dataTransfer = {
  setData: vi.fn(),
  getData: vi.fn(),
  setDragImage: vi.fn(),
  effectAllowed: "",
  dropEffect: "",
};

function dragEvent(type: string, clientY = 0): Event {
  const event = new MouseEvent(type, { bubbles: true, cancelable: true, clientY });
  Object.defineProperty(event, "dataTransfer", { value: dataTransfer });
  return event;
}

/** jsdom reports zero-size boxes; the drop side depends on the row's midpoint. */
function stubBox(element: HTMLElement, top: number, height = 60) {
  element.getBoundingClientRect = () =>
    ({ top, height, bottom: top + height, left: 0, right: 280, width: 280, x: 0, y: top, toJSON: () => ({}) }) as DOMRect;
}

beforeEach(() => {
  window.localStorage.clear();
  dataTransfer.setData.mockClear();
  dataTransfer.setDragImage.mockClear();
});

describe("话题列表拖动排序", () => {
  it("默认按最新回复排，拖到最前面后顺序与本地存储一起更新", () => {
    render(<Rail />);
    expect(titles()).toEqual(["话题 c", "话题 b", "话题 a"]);

    stubBox(row("话题 a"), 300);
    stubBox(row("话题 c"), 100);

    fireEvent(grip("话题 a"), dragEvent("dragstart", 320));
    expect(dataTransfer.setData).toHaveBeenCalledWith("text/plain", "a");
    expect(dataTransfer.setDragImage).toHaveBeenCalled();

    // Above the midpoint of the top row: the held row lands in front of it.
    fireEvent(row("话题 c"), dragEvent("dragover", 110));
    fireEvent(row("话题 c"), dragEvent("drop", 110));

    expect(titles()).toEqual(["话题 a", "话题 c", "话题 b"]);
    const saved = JSON.parse(window.localStorage.getItem(ORDER_KEY) ?? "{}");
    expect(saved.active).toEqual(["a", "c", "b"]);
    expect(saved.savedAt).toBeGreaterThan(0);
  });

  it("拖到行的下半部分则落在它后面", () => {
    render(<Rail />);
    stubBox(row("话题 a"), 300);
    stubBox(row("话题 c"), 100);

    fireEvent(grip("话题 a"), dragEvent("dragstart", 320));
    fireEvent(row("话题 c"), dragEvent("dragover", 145));
    fireEvent(row("话题 c"), dragEvent("drop", 145));

    expect(titles()).toEqual(["话题 c", "话题 a", "话题 b"]);
  });

  it("方向键可以把焦点所在的行上移或下移一位", () => {
    render(<Rail />);
    fireEvent.keyDown(grip("话题 b"), { key: "ArrowUp" });
    expect(titles()).toEqual(["话题 b", "话题 c", "话题 a"]);

    fireEvent.keyDown(grip("话题 b"), { key: "ArrowDown" });
    expect(titles()).toEqual(["话题 c", "话题 b", "话题 a"]);
  });

  it("保存过顺序后，筛选面板提供恢复默认", async () => {
    render(<Rail />);
    stubBox(row("话题 a"), 300);
    stubBox(row("话题 c"), 100);
    fireEvent(grip("话题 a"), dragEvent("dragstart", 320));
    fireEvent(row("话题 c"), dragEvent("dragover", 110));
    fireEvent(row("话题 c"), dragEvent("drop", 110));

    fireEvent.click(screen.getByRole("button", { name: "筛选话题" }));
    const panel = await screen.findByRole("dialog");
    fireEvent.click(within(panel).getByRole("button", { name: "恢复默认" }));

    expect(titles()).toEqual(["话题 c", "话题 b", "话题 a"]);
    expect(JSON.parse(window.localStorage.getItem(ORDER_KEY) ?? "{}").active).toEqual([]);
  });
});
