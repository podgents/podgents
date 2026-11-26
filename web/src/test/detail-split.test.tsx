import { describe, expect, it } from "vitest";
import { render, screen } from "@testing-library/react";
import type { ReactNode } from "react";

import { DetailSplit } from "@/components/shell/ModulePage";
import { PageScaffold } from "@/components/shell/AppShell";
import { I18nProvider } from "@/lib/i18n";
import { PreferencesProvider } from "@/providers/preferences";

/**
 * Detail pages fill the height below the header and give each column its own scroll region,
 * so a long list on one side never stretches the page or leaves the rail trailing.
 */

function wrap(node: ReactNode) {
  return render(
    <PreferencesProvider>
      <I18nProvider>{node}</I18nProvider>
    </PreferencesProvider>,
  );
}

const column = (role: "main" | "rail") => document.querySelector(`[data-detail-column="${role}"]`) as HTMLElement;

describe("详情页双列布局", () => {
  it("主区与侧栏各自成为滚动区，桌面上等高于页面", () => {
    wrap(
      <DetailSplit
        main={<p>主区</p>}
        rail={<p>侧栏</p>}
        columns="desk:grid-cols-[minmax(0,1fr)_360px]"
      />,
    );

    const main = column("main");
    const rail = column("rail");
    expect(main.textContent).toContain("主区");
    expect(rail.textContent).toContain("侧栏");
    for (const col of [main, rail]) {
      expect(col).toHaveClass("desk:min-h-0", "desk:overflow-y-auto", "desk:overscroll-contain");
    }
    // Cards keep their natural height inside the scroller instead of being squeezed by it.
    expect(main).toHaveClass("desk:[&>*]:shrink-0");
    expect(main.parentElement).toHaveClass("desk:grid", "desk:grid-cols-[minmax(0,1fr)_360px]", "desk:flex-1");
  });

  it("页面把高度交给内容区，整个页面不再滚动", () => {
    wrap(
      <PageScaffold
        fill
        header={<h1>标题</h1>}
        tabs={<span>tab</span>}
      >
        <div>内容</div>
      </PageScaffold>,
    );

    expect(document.querySelector("[data-page-scroll]")).toHaveClass("desk:overflow-hidden");
    expect(screen.getByText("内容").parentElement).toHaveClass("desk:h-full", "desk:flex", "desk:flex-col");
  });
});
