import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { act, fireEvent, render, screen } from "@testing-library/react";

import {
  Sidebar,
  SidebarMenu,
  SidebarMenuButton,
  SidebarMenuItem,
  SidebarProvider,
} from "@/components/ui/sidebar";
import { I18nProvider } from "@/lib/i18n";
import { PreferencesProvider } from "@/providers/preferences";

/**
 * Regression: tooltips must not remain after the hover-expanded sidebar collapses.
 *
 * SidebarMenuButton keeps the Tooltip shell mounted to avoid remounting buttons and
 * only toggles Content. When expanded, Content is not rendered, so Radix's hover timer
 * can still open Root while pointer-leave handling depends on mounted Content; stale
 * Roots then render tooltips outside the collapsed sidebar.
 */

const LABELS = ["话题", "Agent", "工作群"];

function SidebarHarness({ hoverExpand = false }: { hoverExpand?: boolean }) {
  return (
    <PreferencesProvider>
      <I18nProvider available={["zh-CN", "en"]} preferred="zh-CN">
        <SidebarProvider hoverExpand={hoverExpand}>
          <Sidebar collapsible="icon">
            <SidebarMenu>
              {LABELS.map((label) => (
                <SidebarMenuItem key={label}>
                  <SidebarMenuButton tooltip={label}>{label}</SidebarMenuButton>
                </SidebarMenuItem>
              ))}
            </SidebarMenu>
          </Sidebar>
        </SidebarProvider>
      </I18nProvider>
    </PreferencesProvider>
  );
}

function tooltips(): HTMLElement[] {
  return [...document.querySelectorAll<HTMLElement>('[data-slot="tooltip-content"]')];
}

function menuButtons(): HTMLElement[] {
  return [...document.querySelectorAll<HTMLElement>('[data-sidebar="menu-button"]')];
}

describe("侧栏收起后的提示条残留", () => {
  beforeEach(() => {
    vi.useFakeTimers();
  });

  afterEach(() => {
    vi.useRealTimers();
  });

  it("展开态掠过后收起，不残留任何提示条", () => {
    render(<SidebarHarness hoverExpand />);
    const shell = document.querySelector<HTMLElement>('[data-slot="sidebar"]');
    expect(shell).toBeTruthy();
    expect(shell!.getAttribute("data-state")).toBe("collapsed");

    // Pointer enters collapsed sidebar: expand.
    act(() => {
      fireEvent.mouseEnter(shell!);
    });
    expect(shell!.getAttribute("data-state")).toBe("expanded");

    // Move over each menu item while expanded and wait past the tooltip delay.
    for (const button of menuButtons()) {
      act(() => {
        fireEvent.pointerMove(button);
      });
      act(() => {
        vi.advanceTimersByTime(320);
      });
    }
    // Expanded state should have no tooltips; buttons already show text.
    expect(tooltips()).toHaveLength(0);

    // Pointer leaves: collapse sidebar.
    act(() => {
      fireEvent.mouseLeave(shell!);
      vi.advanceTimersByTime(400);
    });
    expect(shell!.getAttribute("data-state")).toBe("collapsed");

    expect(tooltips()).toHaveLength(0);
    for (const button of menuButtons()) expect(button.getAttribute("data-state")).toBe("closed");
  });

  it("窄栏态下悬停仍会给出提示条", () => {
    render(<SidebarHarness />);
    const button = screen.getByText("话题").closest<HTMLElement>('[data-sidebar="menu-button"]');
    expect(button).toBeTruthy();

    act(() => {
      fireEvent.pointerMove(button!);
    });
    expect(tooltips()).toHaveLength(0);

    act(() => {
      vi.advanceTimersByTime(250);
    });
    const shown = tooltips();
    expect(shown).toHaveLength(1);
    expect(shown[0]).toHaveTextContent("话题");
  });

  it("悬停展开模式下，切回标签页时浏览器重放的 pointermove 不会点出提示条", () => {
    render(<SidebarHarness hoverExpand />);
    const shell = document.querySelector<HTMLElement>('[data-slot="sidebar"]');
    expect(shell!.getAttribute("data-state")).toBe("collapsed");
    const button = screen.getByText("话题").closest<HTMLElement>('[data-sidebar="menu-button"]');

    // On tab switch back, the browser replays the last pointer position as pointermove:
    // no mouseenter follows, the sidebar stays collapsed, and no tooltip may appear.
    act(() => {
      fireEvent.pointerMove(button!);
      vi.advanceTimersByTime(400);
    });

    expect(shell!.getAttribute("data-state")).toBe("collapsed");
    expect(tooltips()).toHaveLength(0);
    expect(button!.getAttribute("data-state")).toBe("closed");
  });
});

