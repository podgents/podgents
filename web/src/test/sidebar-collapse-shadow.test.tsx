import { describe, expect, it } from "vitest";
import { act, fireEvent, render, screen, waitFor } from "@testing-library/react";

import { Sidebar, SidebarMenu, SidebarMenuButton, SidebarMenuItem, SidebarProvider } from "@/components/ui/sidebar";

/**
 * Collapsing the hover-expand rail must also drop its shadow.
 *
 * The shadow marks the expanded menu floating over the page content. Binding it to
 * `focus-within` also matched a nav item clicked with the mouse (focus stays on the button after
 * navigating), so the shadow stayed beside the collapsed rail until the next click elsewhere.
 */
describe("侧栏折叠阴影", () => {
  it("折叠后侧栏面板只按展开状态决定阴影", async () => {
    const { container } = render(
      <SidebarProvider hoverExpand>
        <Sidebar collapsible="icon">
          <SidebarMenu>
            <SidebarMenuItem>
              <SidebarMenuButton>话题</SidebarMenuButton>
            </SidebarMenuItem>
          </SidebarMenu>
        </Sidebar>
      </SidebarProvider>,
    );
    const shell = container.querySelector('[data-slot="sidebar"]') as HTMLElement;
    const panel = container.querySelector('[data-slot="sidebar-panel"]') as HTMLElement;

    // Hover expands the rail; the floating menu carries the shadow.
    fireEvent.mouseEnter(shell);
    await waitFor(() => expect(shell).toHaveAttribute("data-state", "expanded"));
    expect(panel.className).toContain("group-data-[state=expanded]:shadow-lg");

    // Clicking an item navigates and leaves focus on the button; leaving collapses the rail.
    fireEvent.click(screen.getByRole("button", { name: "话题" }));
    await act(async () => {
      fireEvent.mouseLeave(shell);
      await new Promise((resolve) => setTimeout(resolve, 250));
    });
    expect(shell).toHaveAttribute("data-state", "collapsed");

    // Focus can still be inside the panel here; a focus-driven shadow would survive the collapse.
    expect(panel.className).not.toMatch(/focus-within:.*shadow/);
  });
});
