import { readFileSync } from "node:fs";
import { resolve } from "node:path";
import { describe, expect, it } from "vitest";
import { render } from "@testing-library/react";

import { Reasoning, ReasoningTrigger } from "@/components/ai-elements/reasoning";
import { Shimmer } from "@/components/ai-elements/shimmer";
import { I18nProvider } from "@/lib/i18n";

describe("Shimmer", () => {
  it("uses a repeating percentage gradient so text stays visible throughout the sweep", () => {
    const { container } = render(<Shimmer>思考中</Shimmer>);
    const node = container.querySelector('[data-slot="ai-shimmer"]') as HTMLElement | null;

    expect(node).not.toBeNull();
    expect(node?.className).toContain("animate-shimmer");
    expect(node?.className).toContain("bg-clip-text");
    expect(node?.style.backgroundRepeat).toBe("repeat");
    expect(node?.style.backgroundSize).toBe("200% 100%");
  });

  it("sweeps percentage background-position in gent.css keyframes", () => {
    const css = readFileSync(resolve(process.cwd(), "src/styles/gent.css"), "utf8");
    const match = css.match(/@keyframes\s+shimmer\s*\{[\s\S]*?\n\}/);

    expect(match).not.toBeNull();
    expect(match?.[0]).toContain("background-position: 200% 0");
    expect(match?.[0]).toContain("background-position: 0% 0");
    expect(match?.[0]).not.toContain("-400px");
  });

  it("renders streaming reasoning label inside Shimmer", () => {
    const { container } = render(
      <I18nProvider available={["zh-CN", "en"]} preferred="zh-CN">
        <Reasoning isStreaming>
          <ReasoningTrigger preview="正在检查代码" />
        </Reasoning>
      </I18nProvider>,
    );

    const shimmer = container.querySelector('[data-slot="ai-shimmer"]');
    expect(shimmer).toHaveTextContent("思考中");
  });
});
