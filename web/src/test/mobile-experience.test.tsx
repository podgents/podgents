import { describe, expect, it } from "vitest";
import { fireEvent, render, screen } from "@testing-library/react";

import { I18nProvider } from "@/lib/i18n";
import { Command, CommandDialog, CommandInput, CommandList } from "@/components/ui/command";
import { Dialog, DialogContent, DialogTitle } from "@/components/ui/dialog";
import { FormField } from "@/components/ui/form-field";
import { SidebarProvider, SidebarTrigger, useSidebar } from "@/components/ui/sidebar";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";

function MobileSidebarProbe() {
  const { openMobile } = useSidebar();
  return <span data-testid="mobile-sidebar-open">{String(openMobile)}</span>;
}

describe("Mobile experience primitives", () => {
  it("renders FormField label and aside in a shared wrapping flow without absolute positioning", () => {
    render(
      <I18nProvider>
        <FormField label="Verification code" htmlFor="code" aside={<button type="button">Send code</button>}>
          <input id="code" />
        </FormField>
      </I18nProvider>,
    );

    const asideBtn = screen.getByRole("button", { name: "Send code" });
    const asideWrap = asideBtn.parentElement;
    const headerRow = asideWrap?.parentElement;
    expect(asideWrap?.className).not.toContain("absolute");
    expect(headerRow?.className).toContain("flex-wrap");
  });

  it("renders a mobile close button in CommandDialog without breaking standalone CommandInput", () => {
    const { rerender } = render(
      <Command>
        <CommandInput placeholder="Filter models" />
        <CommandList />
      </Command>,
    );
    expect(screen.queryByRole("button", { name: /关闭|Close/i })).toBeNull();

    rerender(
      <CommandDialog open title="Quick search">
        <CommandInput placeholder="Search workspace" />
        <CommandList />
      </CommandDialog>,
    );
    expect(screen.getByRole("button", { name: /关闭|Close/i })).toBeTruthy();
  });

  it("renders SidebarTrigger safely outside SidebarProvider and toggles mobile drawer inside it", () => {
    const { container } = render(<SidebarTrigger />);
    expect(container.firstChild).toBeNull();

    const originalMatchMedia = window.matchMedia;
    const originalInnerWidth = window.innerWidth;
    Object.defineProperty(window, "innerWidth", { configurable: true, writable: true, value: 390 });
    window.matchMedia = ((query: string) => ({
      matches: query.includes("760px"),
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
        <SidebarProvider>
          <SidebarTrigger />
          <MobileSidebarProbe />
        </SidebarProvider>,
      );

      expect(screen.getByTestId("mobile-sidebar-open").textContent).toBe("false");
      fireEvent.click(screen.getByRole("button"));
      expect(screen.getByTestId("mobile-sidebar-open").textContent).toBe("true");
    } finally {
      Object.defineProperty(window, "innerWidth", { configurable: true, writable: true, value: originalInnerWidth });
      window.matchMedia = originalMatchMedia;
    }
  });

  it("clamps DialogContent inside a single-column grid overlay for narrow viewports", () => {
    render(
      <Dialog open>
        <DialogContent className="max-w-[680px]">
          <DialogTitle>Responsive modal</DialogTitle>
        </DialogContent>
      </Dialog>,
    );

    const dialog = screen.getByRole("dialog");
    expect(dialog.parentElement?.className).toContain("grid-cols-[minmax(0,1fr)]");
  });

  it("omits the right-edge scroll fade on Table when content does not overflow", () => {
    const { container } = render(
      <Table>
        <TableHeader>
          <TableRow>
            <TableHead>Name</TableHead>
          </TableRow>
        </TableHeader>
        <TableBody>
          <TableRow>
            <TableCell>Alpha</TableCell>
          </TableRow>
        </TableBody>
      </Table>,
    );

    expect(container.querySelector(".bg-gradient-to-l")).toBeNull();
  });
});
