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
      resetCount: 0,
      failure: null,
      attempts: 0,
      retry: vi.fn(),
    },
    baseUrl: "",
    connect: vi.fn(),
    reset: vi.fn(),
  };
}

function renderHome(preferred: "zh-CN" | "en" = "zh-CN") {
  return render(
    <PreferencesProvider>
      <I18nProvider available={["zh-CN", "en"]} preferred={preferred}>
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
  it("renders live interactive vector PodGents workspaces in the hero showcase", () => {
    renderHome();

    expect(screen.getByRole("heading", { level: 1 })).toHaveTextContent("把 AI 助手，变成并肩交付的团队。");
    const hero = screen.getByTestId("hero-showcase");
    expect(hero.id).toBe("hero-stage");

    // Default Spatial Console view renders live telemetry and working inline reply
    expect(within(hero).getByText("主机 CPU 使用率")).toBeTruthy();
    const consoleInput = within(hero).getByPlaceholderText("回复或输入 @ 提及...");
    fireEvent.change(consoleInput, { target: { value: "确认华东节点状态" } });
    fireEvent.submit(consoleInput.closest("form")!);
    expect(within(hero).getByText("确认华东节点状态")).toBeTruthy();

    // Switch across all five live workspace views
    fireEvent.click(within(hero).getByRole("tab", { name: /话题卡片墙/ }));
    expect(within(hero).getByText("2 运行中")).toBeTruthy();

    fireEvent.click(within(hero).getByRole("tab", { name: /深度协作线程/ }));
    expect(within(hero).getByText("话题广场")).toBeTruthy();

    fireEvent.click(within(hero).getByRole("tab", { name: /多集群发布/ }));
    expect(within(hero).getByText("发布记录")).toBeTruthy();
    expect(within(hero).getByText("cn-hangzhou")).toBeTruthy();

    fireEvent.click(within(hero).getByRole("tab", { name: /自动运维/ }));
    expect(within(hero).getByText("执行操作明细")).toBeTruthy();
  });

  it("supports interactive capability bands including real GroupFlow and runtime pool failover", () => {
    renderHome();

    const features = document.getElementById("features");
    expect(features).toBeTruthy();
    if (!features) return;

    // Band 1: switch to split thread and send a reply
    fireEvent.click(within(features).getByRole("tab", { name: "分栏深挖" }));
    const composer = within(features).getByPlaceholderText(/发一句话给小队/);
    fireEvent.change(composer, { target: { value: "帮我看下 sg-prod 延迟" } });
    fireEvent.submit(composer.closest("form")!);
    expect(within(features).getByText("帮我看下 sg-prod 延迟")).toBeTruthy();

    // Band 2: switch to Auto-Ops and replay autonomous actions
    fireEvent.click(within(features).getByRole("tab", { name: "自动运维值守" }));
    expect(within(features).getByText("诊断与处置结论")).toBeTruthy();

    // Band 3: verify GroupFlow renders and switch to Agents runtime pool failover
    expect(within(features).getAllByText("核心研发交付群").length).toBeGreaterThanOrEqual(1);
    fireEvent.click(within(features).getByRole("tab", { name: "智能体与运行时池" }));
    expect(within(features).getByText("claude-opus-4-6")).toBeTruthy();
    fireEvent.click(within(features).getByRole("button", { name: /\+2 备选/ }));
    expect(within(features).getAllByText("gpt-5.3-codex")).toHaveLength(2);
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

  it("defaults desktop download instructions to dl.podgents.com/desktop when disconnected from control plane in zh-CN and en", () => {
    const first = renderHome("zh-CN");
    const zhSelfHost = document.getElementById("self-host")!;
    fireEvent.click(within(zhSelfHost).getByRole("button", { name: "桌面端" }));
    expect(within(zhSelfHost).getByText(/https:\/\/dl\.podgents\.com\/desktop/)).toBeTruthy();
    first.unmount();

    renderHome("en");
    const enSelfHost = document.getElementById("self-host")!;
    fireEvent.click(within(enSelfHost).getByRole("button", { name: "Desktop App" }));
    expect(within(enSelfHost).getByText(/https:\/\/dl\.podgents\.com\/desktop/)).toBeTruthy();
  });

  it("exposes official Discord and X community links in the site header and footer", () => {
    renderHome("en");

    const header = document.querySelector("header")!;
    const footer = document.querySelector("footer")!;

    const headerDiscord = within(header).getByRole("link", { name: "Discord" });
    const headerX = within(header).getByRole("link", { name: "X (@usepodgents)" });
    expect(headerDiscord.getAttribute("href")).toBe("https://discord.gg/pbvfu7vTm");
    expect(headerDiscord.getAttribute("target")).toBe("_blank");
    expect(headerDiscord.getAttribute("rel")).toBe("noopener noreferrer");
    expect(headerX.getAttribute("href")).toBe("https://x.com/usepodgents");
    expect(headerX.getAttribute("target")).toBe("_blank");
    expect(headerX.getAttribute("rel")).toBe("noopener noreferrer");

    const footerDiscord = within(footer).getByRole("link", { name: "Discord" });
    const footerX = within(footer).getByRole("link", { name: "X (@usepodgents)" });
    expect(footerDiscord.getAttribute("href")).toBe("https://discord.gg/pbvfu7vTm");
    expect(footerDiscord.getAttribute("target")).toBe("_blank");
    expect(footerDiscord.getAttribute("rel")).toBe("noopener noreferrer");
    expect(footerX.getAttribute("href")).toBe("https://x.com/usepodgents");
    expect(footerX.getAttribute("target")).toBe("_blank");
    expect(footerX.getAttribute("rel")).toBe("noopener noreferrer");
  });
});
