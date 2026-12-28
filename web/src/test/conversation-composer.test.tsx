import { act, fireEvent, screen, waitFor } from "@testing-library/react";
import { afterEach, expect, it, vi } from "vitest";

import { Composer } from "@/components/topics/Composer";
import { buildDirectory } from "@/components/topics/directory";
import { useTopicMessageActions } from "@/components/topics/useTopicMessageActions";
import { useAttachmentDraft } from "@/hooks/useAttachmentDraft";
import { useConversation } from "@/hooks/useConversation";
import { editorText, typeInto } from "./editor";
import { makeMessage, makeTopic, TEST_CONFIG } from "./fixtures";
import { installFetchMock, jsonResponse, renderApp } from "./harness";

const topic = makeTopic();
const stream = { events: [], cursor: 0, status: "open", attempts: 1, resetReason: null };
const file = { id: "f1", name: "note.txt", status: "ready" as const };

function TestComposer({ onSent }: { onSent: () => void }) {
  const conversation = useConversation(TEST_CONFIG, topic.id, stream);
  const draft = useAttachmentDraft(TEST_CONFIG);
  const actions = useTopicMessageActions({ config: TEST_CONFIG, topic, conversation, attachmentDraft: draft, onTopicMutated: onSent });
  return <>
    <button onClick={() => draft.attach(file)}>Attach note</button>
    <Composer directory={buildDirectory(topic, [], [])} presence={new Map()} sending={actions.sending} failure={actions.sendError}
      attachments={draft.items} onUpload={draft.upload} onRemoveAttachment={draft.remove} onSend={actions.send} onOpenSubtopic={() => {}} />
  </>;
}

afterEach(() => { vi.unstubAllGlobals(); });

it("keeps the editor reference when the same file is reselected in the same position before acknowledgement", async () => {
  let acknowledge!: (response: Response) => void;
  const receipt = new Promise<Response>((resolve) => { acknowledge = resolve; });
  const sent = vi.fn();
  const net = installFetchMock([
    [/POST .*\/messages$/, () => receipt],
    [/GET .*\/messages\?/, { items: [], after_sequence: 0, has_more: false }],
    [/\/topics\/t1$/, topic],
  ]);
  renderApp(<TestComposer onSent={sent} />, { locale: "zh-CN", withSession: false });
  const editor = screen.getByRole("textbox");
  const attach = screen.getByRole("button", { name: "Attach note" });
  typeInto(editor, "See ");
  fireEvent.click(attach);
  const original = "See [note.txt](attachment:f1)";
  await waitFor(() => expect(editorText(editor)).toBe(original));
  fireEvent.click(screen.getByRole("button", { name: "发送" }));
  expect(net.calls.find((c) => c.method === "POST")?.body).toMatchObject({ body: original, attachment_ids: [file.id] });
  fireEvent.mouseDown(screen.getByRole("button", { name: "移除 note.txt" }));
  expect(editorText(editor)).toBe("See ");
  fireEvent.click(attach);
  expect(editorText(editor)).toBe(original);
  await act(async () => { acknowledge(jsonResponse(makeMessage({ body: original }))); });
  expect(sent).toHaveBeenCalledOnce();
  expect(editorText(editor)).toBe(original);
  expect(screen.getByRole("button", { name: "移除 note.txt" })).toBeInTheDocument();
});
