import { describe, expect, it } from "vitest";
import { render, screen } from "@testing-library/react";

import { TopicDetailSkeleton } from "@/components/topics/TopicDetailSkeleton";
import { I18nProvider } from "@/lib/i18n";
import { PreferencesProvider } from "@/providers/preferences";

function wrap(node: React.ReactNode) {
  return (
    <I18nProvider available={["zh-CN"]} preferred="zh-CN">
      <PreferencesProvider>{node}</PreferencesProvider>
    </I18nProvider>
  );
}

describe("话题详情栏加载", () => {
  it("话题未到时保留详情栏并显示加载骨架", () => {
    const { container } = render(wrap(<TopicDetailSkeleton />));
    expect(container.querySelector('[data-slot="topic-detail-skeleton"]')).not.toBeNull();
    expect(screen.getByRole("status", { name: "加载中" })).toBeInTheDocument();
    expect(container.querySelectorAll(".animate-pulse-soft").length).toBeGreaterThan(0);
  });
});
