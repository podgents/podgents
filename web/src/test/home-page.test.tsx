import { describe, expect, it, vi } from "vitest";
import { fireEvent, render, screen, within } from "@testing-library/react";

import { HomePage } from "@/pages/HomePage";
import type { Plane } from "@/hooks/useControlPlane";
import { I18nProvider } from "@/lib/i18n";
import { SessionProvider } from "@/lib/session";
import { ToastProvider } from "@/components/ui/toast";
import { PreferencesProvider } from "@/providers/preferences";

function makePlane(): Plane {
  return {
    config: { baseUrl: "" },
    meta: { meta: null, loading: false, failure: null, reload: vi.fn() },
    stream: {
      status: "idle",
      events: [],
      cursor: 0,
      heartbeatAt: null,
      resetReason: null,
      failure: null,
      attempts: 0,
      retry: vi.fn(),
    },
    baseUrl: "",
    connect: vi.fn(),
    reset: vi.fn(),
  };
}

function renderHome() {
  return render(
    <PreferencesProvider>
      <I18nProvider available={["zh-CN", "en"]} preferred="zh-CN">
        <ToastProvider>
          <SessionProvider baseUrl="">
            <HomePage plane={makePlane()} />
          </SessionProvider>
        </ToastProvider>
      </I18nProvider>
    </PreferencesProvider>,
  );
}

describe("Official website HomePage", () => {
  it("renders the unified slogan and switches real workspace captures in the hero showcase", () => {
    renderHome();

    expect(screen.getByRole("heading", { level: 1 })).toHaveTextContent("把 AI 助手，变成并肩交付的团队。");
    const hero = screen.getByTestId("hero-showcase");
    expect(hero.id).toBe("hero-stage");
    const heroImg = within(hero).getByRole("img");
    expect(heroImg.getAttribute("src")).toContain("/showcase/console-zh-");

    fireEvent.click(within(hero).getByRole("tab", { name: /话题卡片墙/ }));
    expect(within(hero).getByRole("img").getAttribute("src")).toContain("/showcase/topics-cards-zh-");

    fireEvent.click(within(hero).getByRole("tab", { name: /深度协作线程/ }));
    expect(within(hero).getByRole("img").getAttribute("src")).toContain("/showcase/topics-split-zh-");

    fireEvent.click(within(hero).getByRole("tab", { name: /多集群发布/ }));
    expect(within(hero).getByRole("img").getAttribute("src")).toContain("/showcase/delivery-zh-");

    fireEvent.click(within(hero).getByRole("tab", { name: /自动运维/ }));
    expect(within(hero).getByRole("img").getAttribute("src")).toContain("/showcase/autoops-zh-");

    // Inspect lightbox moves focus in, exposes the original image link, and restores focus on close
    const inspectBtn = within(hero).getByRole("button", { name: /放大查看/ });
    inspectBtn.focus();
    fireEvent.click(inspectBtn);
    const dialog = screen.getByRole("dialog");
    const closeBtn = within(dialog).getByRole("button", { name: "关闭预览" });
    expect(document.activeElement).toBe(closeBtn);
    expect(within(dialog).getByRole("link", { name: "原图" }).getAttribute("href")).toContain(
      "/showcase/autoops-zh-",
    );
    fireEvent.click(closeBtn);
    expect(screen.queryByRole("dialog")).toBeNull();
    expect(document.activeElement).toBe(inspectBtn);
  });

  it("switches real product views across capability bands", () => {
    renderHome();

    const features = document.getElementById("features");
    expect(features).toBeTruthy();
    if (!features) return;

    fireEvent.click(within(features).getByRole("tab", { name: "分栏深挖" }));
    expect(within(features).getAllByRole("img")[0]?.getAttribute("src")).toContain("/showcase/topics-split-zh-");

    fireEvent.click(within(features).getByRole("tab", { name: "自动运维值守" }));
    expect(within(features).getAllByRole("img")[1]?.getAttribute("src")).toContain("/showcase/autoops-zh-");

    fireEvent.click(within(features).getByRole("tab", { name: "智能体与运行时池" }));
    expect(within(features).getAllByRole("img")[2]?.getAttribute("src")).toContain("/showcase/agents-zh-");
  });

  it("validates the cooperation form and provides copyable official email buttons", () => {
    renderHome();

    const copyButtons = screen.getAllByTestId("copy-email-button");
    expect(copyButtons.length).toBeGreaterThanOrEqual(3);

    fireEvent.click(screen.getByRole("button", { name: /发送合作意向/ }));
    expect(screen.getByRole("alert")).toHaveTextContent("请填写称呼、联系方式与合作需求说明");

    const partnershipRadio = screen.getByRole("radio", { name: "生态与商务合作" });
    const commercialRadio = screen.getByRole("radio", { name: "商业授权" });
    fireEvent.click(partnershipRadio);
    expect(partnershipRadio.getAttribute("aria-checked")).toBe("true");
    fireEvent.click(screen.getByRole("button", { name: "申请商业授权" }));
    expect(commercialRadio.getAttribute("aria-checked")).toBe("true");
  });
});
