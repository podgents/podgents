import { describe, expect, it, vi } from "vitest";
import { render, screen, waitFor } from "@testing-library/react";

import { FormField } from "@/components/ui/form-field";
import { NewTopicDialog } from "@/components/topics/NewTopicDialog";
import { ToastProvider } from "@/components/ui/toast";
import { I18nProvider } from "@/lib/i18n";
import { PreferencesProvider } from "@/providers/preferences";

vi.mock("@/lib/conversation", async (importOriginal) => {
  const actual = await importOriginal<typeof import("@/lib/conversation")>();
  return { ...actual, createTopic: vi.fn() };
});

function wrap(node: React.ReactNode) {
  return (
    <I18nProvider available={["zh-CN", "en"]} preferred="zh-CN">
      <PreferencesProvider>
        <ToastProvider>{node}</ToastProvider>
      </PreferencesProvider>
    </I18nProvider>
  );
}

describe("新建话题的输入框", () => {
  it("隐藏的表单标签整块收起，不在输入框顶部留下半截文字", () => {
    render(
      wrap(
        <FormField label="首条内容" labelHidden required>
          <input aria-label="首条内容" />
        </FormField>,
      ),
    );

    const field = document.querySelector('[data-slot="field"]') as HTMLElement;
    const labelRow = field.firstElementChild as HTMLElement;
    expect(labelRow).toHaveClass("sr-only");
    // `relative` would cancel sr-only's absolute positioning and leave a 1px strip of glyphs.
    expect(labelRow).not.toHaveClass("relative");
  });

  it("打开对话框时焦点落在正文，而不是隐藏的附件选择框", async () => {
    render(
      wrap(
        <NewTopicDialog
          open
          config={{ baseUrl: "", token: "t", workspaceId: "w1" }}
          currentUserId="u1"
          agents={[]}
          members={[]}
          groups={[]}
          projects={[]}
          onClose={() => undefined}
          onCreated={() => undefined}
        />,
      ),
    );

    const editor = screen.getByRole("textbox", { name: /首条内容/ });
    await waitFor(() => expect(editor).toHaveFocus());
    expect(document.querySelector('input[type="file"]')).not.toHaveFocus();
  });
});
