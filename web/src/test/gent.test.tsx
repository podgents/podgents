import { render, screen } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import type { ReactNode } from "react";

import { AgentAvatar, AgentPresence } from "@/components/gent/AgentPresence";
import { Gent } from "@/components/gent/Gent";
import { GentLoader } from "@/components/gent/GentLoader";
import { GentFigure } from "@/components/gent/GentFigure";
import { LoadingPanel } from "@/components/ui/state-panel";
import { I18nProvider } from "@/lib/i18n";
import { PRESENCE_STATES } from "@/lib/presence";
import { PreferencesProvider } from "@/providers/preferences";
import { setMatchMedia } from "./setup";

function wrap(children: ReactNode) {
  return (
    <PreferencesProvider>
      <I18nProvider available={["zh-CN", "en"]} preferred="zh-CN">
        {children}
      </I18nProvider>
    </PreferencesProvider>
  );
}

describe("Gent 形象", () => {
  it("四块石片 + 表情 + 天线由同一套几何生成", () => {
    const { container } = render(wrap(<Gent expression="idle" />));
    expect(container.querySelectorAll("svg.gent .ts-s")).toHaveLength(4);
    expect(container.querySelector(".ts-face")).not.toBeNull();
    expect(container.querySelector(".ts-tip")).not.toBeNull();
  });

  it("动效类按契约挂载：thinking 使用 ts-anim-thinking，眼神漂移与天线脉冲都存在", () => {
    const { container } = render(wrap(<Gent expression="thinking" animation="thinking" />));
    const svg = container.querySelector("svg.gent");
    expect(svg).toHaveClass("ts-thinking", "ts-anim-thinking");
    expect(container.querySelector(".ts-look")).not.toBeNull();
    expect(container.querySelector(".ts-tip")).not.toBeNull();
  });

  it("≤22px 自动简化：去天线、去腮红，只留石片与眼睛", () => {
    const { container } = render(wrap(<Gent expression="idle" small />));
    expect(container.querySelector(".ts-tip")).toBeNull();
    expect(container.querySelectorAll("svg.gent .ts-s")).toHaveLength(4);
  });

  it("空状态插画可以缺一块拼片（404）", () => {
    const { container } = render(wrap(<GentFigure prop="tile" expression="surprised" missing />));
    const dashed = [...container.querySelectorAll("path")].filter((path) => path.getAttribute("stroke-dasharray") === "4 4");
    expect(dashed).toHaveLength(1);
  });
});

describe("Agent 头像与在场状态", () => {
  it("每个在场状态都有角标，文案来自 presence-map（不显示原始 key）", () => {
    const { container } = render(
      wrap(
        <div>
          {PRESENCE_STATES.map((state) => (
            <AgentAvatar key={state} who="beacon" size={32} state={state} />
          ))}
        </div>,
      ),
    );

    for (const state of PRESENCE_STATES) {
      if (state === "idle") continue;
      expect(container.querySelector(`.ava-badge.${state}`), state).not.toBeNull();
    }
    expect(screen.queryByText(/^agent\.presence\./)).toBeNull();
  });

  it("思考中显示打字点，处理中显示旋转外环", () => {
    const { container } = render(
      wrap(
        <>
          <AgentPresence who="atlas" state="thinking" />
          <AgentPresence who="forge" state="working" />
        </>,
      ),
    );
    expect(container.querySelectorAll(".typing i")).toHaveLength(3);
    expect(container.querySelector(".ava-ring.working")).not.toBeNull();
  });

  it("状态文案是本地化的，不是契约键", () => {
    render(wrap(<AgentPresence who="atlas" state="waiting" />));
    expect(screen.getByText("等待中")).toBeInTheDocument();
  });
});

describe("加载动效", () => {
  it("正常模式挂载拼合循环", () => {
    const { container } = render(wrap(<GentLoader label="正在拼合工作空间" />));
    expect(container.querySelector("svg.ts-assemble")).not.toBeNull();
    expect(screen.getByText("正在拼合工作空间")).toBeInTheDocument();
  });

  it("系统减少动态效果时不挂动画类，静态石片与文案保留", () => {
    setMatchMedia({ reduce: true });
    const { container } = render(wrap(<GentLoader label="正在拼合工作空间" />));
    expect(container.querySelector("svg.ts-assemble")).toBeNull();
    expect(container.querySelectorAll("svg.gent .ts-s")).toHaveLength(4);
    expect(screen.getByText("正在拼合工作空间")).toBeInTheDocument();
  });

  it("产品开关打开时同样静态化", () => {
    localStorage.setItem("podgents.reduceMotion", "true");
    const { container } = render(wrap(<GentLoader label="加载中" />));
    expect(container.querySelector("svg.ts-assemble")).toBeNull();
  });

  it("块级加载只保留图形，文案仅供辅助技术读取", () => {
    render(wrap(<LoadingPanel label="加载中" />));
    expect(screen.queryByText("加载中")).toBeNull();
    expect(screen.getByRole("status", { name: "加载中" })).toBeInTheDocument();
  });
});
