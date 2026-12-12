import { describe, expect, it, vi } from "vitest";
import { fireEvent, render, screen } from "@testing-library/react";

import { HistoryRailView } from "@/components/topics/HistoryRail";
import { buildDirectory } from "@/components/topics/directory";
import type { Message, Topic } from "@/lib/conversation";
import { historyMarks, historyStops, markIndexAtOrAbove, topVisibleStop } from "@/lib/conversationNav";
import { I18nProvider } from "@/lib/i18n";
import { PreferencesProvider } from "@/providers/preferences";

const topic = {
  id: "topic",
  workspace_id: "ws",
  title: "历史对话导航",
  visibility: "public",
  status: "in_progress",
  mode: "free",
  owner: { kind: "user", id: "u1" },
  participants: [
    { kind: "user", id: "u1", name: "陈鹏", role: "owner" },
    { kind: "agent", id: "a1", name: "Pi", role: "member" },
  ],
  subtopics: [],
  watermark: 0,
  pending_work: 0,
  created_by: "u1",
  created_at: "2026-11-13T04:00:00Z",
  updated_at: "2026-11-13T04:00:00Z",
  version: 1,
} as Topic;

const directory = buildDirectory(topic, [], []);

function message(
  id: string,
  sequence: number,
  author: Message["author_kind"],
  body: string,
  overrides: Partial<Message> = {},
): Message {
  return {
    id,
    topic_id: "topic",
    state: "delivered",
    sequence,
    author_kind: author,
    author_id: author === "user" ? "u1" : author === "agent" ? "a1" : "system",
    body_format: "markdown",
    body,
    created_at: "2026-11-13T04:00:00Z",
    ...overrides,
  };
}

const messages = [
  message("m1", 1, "user", "话题里加一个历史导航条"),
  message("m2", 2, "agent", "先说结论"),
  message("m3", 3, "system", "Agent 交接"),
  message("m4", 4, "user", "悬停要能看到内容"),
  message("m5", 5, "agent", "已经加上"),
];
const stops = historyStops(messages);
const stopIndexes = new Map(stops.map((stop, index) => [stop.id, index]));
const marks = historyMarks(stops, 32);

function rail(onJump = vi.fn()) {
  const utils = render(
    <PreferencesProvider>
      <I18nProvider available={["zh-CN", "en"]} preferred="zh-CN">
        <div className="relative h-[600px]">
          <HistoryRailView marks={marks} activeIndex={1} directory={directory} onJump={onJump} />
        </div>
      </I18nProvider>
    </PreferencesProvider>,
  );
  const track = utils.container.querySelector<HTMLElement>('[data-slot="history-rail-track"]');
  if (!track) throw new Error("history track is missing");
  track.getBoundingClientRect = () =>
    ({
      x: 0,
      y: 0,
      top: 0,
      left: 0,
      right: 14,
      bottom: 36,
      width: 14,
      height: 36,
      toJSON: () => ({}),
    }) as DOMRect;
  return utils;
}

function nav(): HTMLElement {
  return screen.getByRole("navigation", { name: /历史对话导航/ });
}

describe("conversation history stops", () => {
  it("keeps every message with an author as a stop, in order", () => {
    expect(stops.map((stop) => stop.id)).toEqual(["m1", "m2", "m4", "m5"]);
  });

  it("finds the topmost stop on screen", () => {
    expect(topVisibleStop(stopIndexes, ["m4", "m2"])).toBe(1);
    expect(topVisibleStop(stopIndexes, ["m4"])).toBe(2);
    expect(topVisibleStop(stopIndexes, [])).toBeNull();
  });

  it("does not count system notes as visible stops", () => {
    expect(topVisibleStop(stopIndexes, ["m3"])).toBeNull();
  });
});

describe("history marks", () => {
  it("keeps one mark per stop while they fit", () => {
    expect(marks).toHaveLength(4);
    expect(marks.map((mark) => mark.message.id)).toEqual(["m1", "m2", "m4", "m5"]);
  });

  it("samples a long history down to the mark limit without losing the ends", () => {
    const long = Array.from({ length: 100 }, (_, index) =>
      message(`x${index}`, index + 1, index % 2 === 0 ? "user" : "agent", `消息 ${index}`),
    );
    const sampled = historyMarks(historyStops(long), 32);

    expect(sampled).toHaveLength(32);
    expect(sampled[0]?.stopIndex).toBe(0);
    expect(sampled.at(-1)?.stopIndex).toBe(99);
    for (let index = 1; index < sampled.length; index += 1) {
      expect((sampled[index]?.stopIndex ?? 0) > (sampled[index - 1]?.stopIndex ?? 0)).toBe(true);
    }
  });

  it("marks the sampled stop at or above the reading position", () => {
    expect(markIndexAtOrAbove(marks, 2)).toBe(2);
    expect(markIndexAtOrAbove(marks, 3)).toBe(3);
    expect(markIndexAtOrAbove(marks, null)).toBeNull();
  });
});

describe("history rail", () => {
  it("maps marks to ticks and marks the current one", () => {
    const { container } = rail();

    expect(container.querySelectorAll('[data-slot="history-tick"]')).toHaveLength(marks.length);
    expect(container.querySelectorAll('[data-slot="history-tick"][data-current="true"]')).toHaveLength(1);
  });

  it("previews the visible stop on focus and walks the marks with arrow keys", () => {
    rail();
    const control = nav();

    fireEvent.focus(control);
    expect(screen.getByText("先说结论")).toBeInTheDocument();

    fireEvent.keyDown(control, { key: "ArrowDown" });
    expect(screen.getByText("悬停要能看到内容")).toBeInTheDocument();

    fireEvent.keyDown(control, { key: "End" });
    expect(screen.getByText("已经加上")).toBeInTheDocument();
  });

  it("jumps to the previewed stop with Enter", () => {
    const onJump = vi.fn();
    rail(onJump);
    const control = nav();

    fireEvent.focus(control);
    fireEvent.keyDown(control, { key: "ArrowDown" });
    fireEvent.keyDown(control, { key: "Enter" });

    expect(onJump).toHaveBeenCalledWith("m4");
  });

  it("follows the pointer and jumps to the nearest mark on click", () => {
    const onJump = vi.fn();
    const { container } = rail(onJump);
    const control = nav();
    const track = container.querySelector<HTMLElement>('[data-slot="history-rail-track"]');

    fireEvent.mouseMove(control, { clientY: 36 });
    expect(screen.getByText("已经加上")).toBeInTheDocument();

    fireEvent.click(track as HTMLElement, { clientY: 36 });

    expect(onJump).toHaveBeenCalledWith("m5");
  });

  it("stays out of the way when there are too few marks to navigate", () => {
    const short = historyMarks(historyStops([message("m1", 1, "user", "只有一条"), message("m2", 2, "agent", "回应")]), 32);
    const { container } = render(
      <PreferencesProvider>
        <I18nProvider available={["zh-CN", "en"]} preferred="zh-CN">
          <HistoryRailView marks={short} activeIndex={null} directory={directory} onJump={vi.fn()} />
        </I18nProvider>
      </PreferencesProvider>,
    );

    expect(container.querySelector("nav")).toBeNull();
  });
});
