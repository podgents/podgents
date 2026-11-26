import { beforeEach, describe, expect, it, vi } from "vitest";
import { fireEvent, render, screen } from "@testing-library/react";

import { RAIL_WIDTH_DEFAULT, RailSplitter, useRailWidth } from "@/components/topics/RailSplitter";
import { I18nProvider } from "@/lib/i18n";

/**
 * The handle between the rail and the conversation: dragging writes the column width straight
 * onto the layout, releasing commits it, and the arrows and double-click cover keyboard users.
 */

function Harness({ onResize = vi.fn() }: { onResize?: (width: number) => void }) {
  const rail = useRailWidth();
  return (
    <I18nProvider available={["zh-CN", "en"]} preferred="zh-CN">
      <div className="chat-layout" style={{ "--rail-w": `${rail.width}px` } as React.CSSProperties}>
        <RailSplitter width={rail.width} onResize={(width) => { rail.resize(width); onResize(width); }} />
      </div>
    </I18nProvider>
  );
}

function handle(): HTMLElement {
  return screen.getByRole("separator");
}

/** jsdom has no pointer capture; the handle only needs the gesture to keep flowing. */
function pointer(type: string, clientX: number): Event {
  const event = new MouseEvent(type, { bubbles: true, cancelable: true, clientX, button: 0 });
  Object.defineProperty(event, "pointerId", { value: 1 });
  return event;
}

beforeEach(() => {
  window.localStorage.clear();
  Element.prototype.setPointerCapture = vi.fn();
  Element.prototype.releasePointerCapture = vi.fn();
});

describe("拖动话题栏宽度", () => {
  it("拖动时列宽跟着指针，松手后保存宽度", () => {
    const onResize = vi.fn();
    render(<Harness onResize={onResize} />);
    const layout = document.querySelector<HTMLElement>(".chat-layout");
    expect(layout?.style.getPropertyValue("--rail-w")).toBe(`${RAIL_WIDTH_DEFAULT}px`);

    fireEvent(handle(), pointer("pointerdown", 288));
    fireEvent(handle(), pointer("pointermove", 348));
    expect(layout?.style.getPropertyValue("--rail-w")).toBe("348px");
    expect(onResize).not.toHaveBeenCalled();

    fireEvent(handle(), pointer("pointerup", 348));
    expect(onResize).toHaveBeenCalledWith(348);
    expect(window.localStorage.getItem("podgents.topicRailWidth")).toBe("348");
  });

  it("超出范围时收在最窄或最宽处", () => {
    const onResize = vi.fn();
    render(<Harness onResize={onResize} />);

    fireEvent(handle(), pointer("pointerdown", 288));
    fireEvent(handle(), pointer("pointerup", 40));
    expect(onResize).toHaveBeenLastCalledWith(232);

    fireEvent(handle(), pointer("pointerdown", 232));
    fireEvent(handle(), pointer("pointerup", 900));
    expect(onResize).toHaveBeenLastCalledWith(480);
  });

  it("方向键调整，双击回到默认宽度", () => {
    const onResize = vi.fn();
    render(<Harness onResize={onResize} />);

    fireEvent.keyDown(handle(), { key: "ArrowRight" });
    expect(onResize).toHaveBeenLastCalledWith(RAIL_WIDTH_DEFAULT + 16);
    fireEvent.keyDown(handle(), { key: "ArrowLeft" });
    expect(onResize).toHaveBeenLastCalledWith(RAIL_WIDTH_DEFAULT);

    fireEvent.doubleClick(handle());
    expect(onResize).toHaveBeenLastCalledWith(RAIL_WIDTH_DEFAULT);
  });

  it("刷新后沿用上次的宽度", () => {
    window.localStorage.setItem("podgents.topicRailWidth", "360");
    render(<Harness />);
    expect(document.querySelector<HTMLElement>(".chat-layout")?.style.getPropertyValue("--rail-w")).toBe("360px");
  });
});
