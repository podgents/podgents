import { describe, expect, it } from "vitest";
import { fireEvent, render, screen, within } from "@testing-library/react";

import { Composer } from "@/components/topics/Composer";
import { buildDirectory } from "@/components/topics/directory";
import { I18nProvider } from "@/lib/i18n";
import { PreferencesProvider } from "@/providers/preferences";
import type { Agent } from "@/lib/catalog";
import type { Topic } from "@/lib/conversation";
import { editorText, typeInto } from "./editor";

const TOPIC = {
  id: "topic-1",
  workspace_id: "ws-1",
  title: "提及",
  visibility: "public",
  mode: "directed",
  status: "in_progress",
  owner: { kind: "user", id: "u1" },
  participants: [
    { kind: "user", id: "u1", name: "陈鹏", role: "owner" },
    { kind: "agent", id: "agent-1", name: "Pi", role: "member" },
  ],
  subtopics: [],
  watermark: 1,
  pending_work: 0,
  created_by: "u1",
  created_at: "2026-11-11T09:00:00Z",
  updated_at: "2026-11-11T09:00:00Z",
  version: 1,
} as unknown as Topic;

const AGENT = { id: "agent-1", name: "Pi" } as unknown as Agent;
const directory = buildDirectory(TOPIC, [], [AGENT]);

function renderComposer() {
  return render(
    <PreferencesProvider>
      <I18nProvider available={["zh-CN"]} preferred="zh-CN">
        <Composer
          directory={directory}
          presence={new Map()}
          sending={false}
          failure={null}
          attachments={[]}
          onUpload={async () => undefined}
          onRemoveAttachment={() => undefined}
          onSend={() => undefined}
          onOpenSubtopic={() => undefined}
        />
      </I18nProvider>
    </PreferencesProvider>,
  );
}

/** Type text and leave the caret right after it, as a real keypress would. */
function typeAtEnd(editor: HTMLElement, text: string) {
  typeInto(editor, text);
}

describe("composer mentions", () => {
  it("closes the picker once a person is chosen", () => {
    renderComposer();
    const editor = screen.getByRole("textbox");
    typeAtEnd(editor, "@");

    const listbox = screen.getByRole("listbox");
    fireEvent.mouseDown(within(listbox).getByRole("option", { name: /Pi/ }));

    expect(screen.queryByRole("listbox")).toBeNull();
    // The inserted mention keeps its trailing space; the picker must not reopen on that text.
    expect(editorText(editor)).toBe("@Pi ");
  });

  it("closes the picker when the mention ends with a space", () => {
    renderComposer();
    const editor = screen.getByRole("textbox");
    typeAtEnd(editor, "@");
    expect(screen.queryByRole("listbox")).not.toBeNull();

    typeAtEnd(editor, "Pi ");
    expect(screen.queryByRole("listbox")).toBeNull();
  });
});
