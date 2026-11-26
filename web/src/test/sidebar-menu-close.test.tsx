import { useState } from "react";
import { describe, expect, it } from "vitest";
import { act, fireEvent, render, screen, waitFor } from "@testing-library/react";

import { Menu, MenuItem } from "@/components/ui/menu";
import { SidebarProvider, Sidebar, useSidebar } from "@/components/ui/sidebar";

/**
 * Sidebar menu item click leaves the sidebar stuck expanded.
 * The sidebar pins itself expanded via `onOpenChange` (including when the pointer enters the portal panel),
 * so closing the panel must notify the same callback or the pinned count never decrements.
 */
describe("侧栏菜单关闭", () => {
  it("菜单项调用 close() 时同时通知 onOpenChange(false)", async () => {
    function Harness() {
      const [pin, setPin] = useState(0);
      return (
        <>
          <span data-testid="pin">{pin}</span>
          <Menu
            onOpenChange={(open) => setPin((count) => Math.max(0, count + (open ? 1 : -1)))}
            trigger={({ open }) => (
              <button type="button" aria-expanded={open}>
                账号
              </button>
            )}
          >
            {({ close }) => <MenuItem onSelect={close}>个人偏好</MenuItem>}
          </Menu>
        </>
      );
    }

    render(<Harness />);
    const trigger = screen.getByRole("button", { name: "账号" });
    trigger.focus();
    fireEvent.keyDown(trigger, { key: "Enter" });

    const item = await screen.findByRole("menuitem", { name: "个人偏好" });
    expect(screen.getByTestId("pin")).toHaveTextContent("1");

    fireEvent.click(item);
    await waitFor(() => expect(screen.queryByRole("menuitem", { name: "个人偏好" })).not.toBeInTheDocument());
    expect(screen.getByTestId("pin")).toHaveTextContent("0");
  });

  it("选完菜单项、指针离开侧栏后，展开的侧栏能收回", async () => {
    function AccountMenu() {
      const { pinSidebar } = useSidebar();
      return (
        <Menu
          onOpenChange={pinSidebar}
          trigger={({ open }) => (
            <button type="button" aria-expanded={open}>
              账号
            </button>
          )}
        >
          {({ close }) => <MenuItem onSelect={close}>个人偏好</MenuItem>}
        </Menu>
      );
    }

    const { container } = render(
      <SidebarProvider hoverExpand>
        <Sidebar collapsible="icon">
          <AccountMenu />
        </Sidebar>
      </SidebarProvider>,
    );
    const shell = container.querySelector('[data-slot="sidebar"]') as HTMLElement;

    fireEvent.mouseEnter(shell);
    await waitFor(() => expect(shell).toHaveAttribute("data-state", "expanded"));

    const trigger = screen.getByRole("button", { name: "账号" });
    // Focusing moves the sidebar into focusWithin (keyboard use keeps it expanded), so wrap this in act too.
    await act(async () => {
      trigger.focus();
    });
    fireEvent.keyDown(trigger, { key: "Enter" });
    const item = await screen.findByRole("menuitem", { name: "个人偏好" });

    // Selection, focus return, and hover collapse update with delays; run them all inside act.
    await act(async () => {
      fireEvent.click(item);
      await new Promise((resolve) => setTimeout(resolve, 50));
      (document.activeElement as HTMLElement | null)?.blur();
      fireEvent.mouseLeave(shell);
      await new Promise((resolve) => setTimeout(resolve, 250));
    });
    expect(screen.queryByRole("menuitem", { name: "个人偏好" })).not.toBeInTheDocument();

    expect(shell).toHaveAttribute("data-state", "collapsed");
  });
});

