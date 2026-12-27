import { act, renderHook, waitFor } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { useTopicMessageActions } from "@/components/topics/useTopicMessageActions";
import { useAttachmentDraft } from "@/hooks/useAttachmentDraft";
import { useConversation } from "@/hooks/useConversation";
import * as api from "@/lib/conversation";
import { ApiFailure } from "@/lib/errors";
import { makeEnvelope, makeMessage, makeTopic, TEST_CONFIG } from "./fixtures";

vi.mock("@/lib/i18n", () => ({ useI18n: () => ({ t: (key: string) => key }) }));
vi.mock("@/components/ui/toast", () => ({ useToast: () => ({ toast: vi.fn() }) }));

const idle: Parameters<typeof useConversation>[2] = { events: [], cursor: 0, status: "open", attempts: 1, resetReason: null };
const msg = (sequence: number, topic_id = "t1") => makeMessage({ id: `m${sequence}`, sequence, topic_id });
const page = (...items: api.Message[]) => ({ items, after_sequence: items.at(-1)?.sequence ?? 0, has_more: false });
function deferred<T>() {
  let resolve!: (value: T) => void;
  const promise = new Promise<T>((done) => { resolve = done; });
  return { promise, resolve };
}
const initialProps = { config: TEST_CONFIG, id: "t1", stream: idle, quickDraft: "reply", hydrated: true };
const mutated = vi.fn(), setQuickDraft = vi.fn();
function renderConversation(props = initialProps) {
  return renderHook(({ config, id, stream, quickDraft, hydrated }) => {
    const conversation = useConversation(config, hydrated ? id : null, stream);
    const draft = useAttachmentDraft(config);
    const actions = useTopicMessageActions({ config, topic: makeTopic({ id }), conversation, attachmentDraft: draft,
      onTopicMutated: mutated, quickDraft, setQuickDraft, hydrated });
    return { ...conversation, draft, ui: actions };
  }, { initialProps: props });
}

beforeEach(() => {
  vi.spyOn(api, "getTopic").mockImplementation(async (cfg, id) => makeTopic({ id, workspace_id: cfg.workspaceId, watermark: 10 }));
  vi.spyOn(api, "listMessages").mockImplementation(async (_, id) => page(msg(10, id)));
  vi.spyOn(api, "listTopicWorkItems").mockResolvedValue([]);
  vi.spyOn(api, "listTopicRuns").mockResolvedValue([]);
  vi.spyOn(api, "postMessage").mockResolvedValue(msg(12));
});
afterEach(() => { vi.restoreAllMocks(); vi.clearAllMocks(); });

describe("conversation synchronization", () => {
  it.each(["topic", "workspace", "server", "round trip"])("ignores late send, withdrawal and form receipts after a %s switch", async (change) => {
    const post = deferred<api.Message>(), withdraw = deferred<api.Message>(), form = deferred<api.SubmitMessageInteractionResult>();
    vi.mocked(api.postMessage).mockReturnValueOnce(post.promise);
    vi.spyOn(api, "withdrawMessage").mockReturnValueOnce(withdraw.promise);
    vi.spyOn(api, "submitMessageInteraction").mockReturnValueOnce(form.promise);
    const { result, rerender } = renderConversation();
    await waitFor(() => expect(result.current.messages).toHaveLength(1));
    act(() => result.current.draft.attach({ id: "doc", name: "note.txt", status: "ready" }));
    let pending!: Promise<unknown[]>;
    act(() => {
      pending = Promise.all([result.current.ui.send("[note](attachment:doc)", [], "interrupt"),
        result.current.ui.withdrawUserMessage(msg(10)), result.current.ui.handleSubmitInteraction("m10", "form", {})]);
    });
    const next = { ...initialProps, id: change === "topic" || change === "round trip" ? "t2" : "t1",
      config: { ...TEST_CONFIG, ...(change === "workspace" ? { workspaceId: "other" } : change === "server" ? { baseUrl: "http://other.test" } : {}) } };
    rerender(next);
    if (change === "round trip") rerender(initialProps);
    await waitFor(() => expect(result.current.messages).toHaveLength(1));
    const calls = vi.mocked(api.getTopic).mock.calls.length;
    await act(async () => {
      post.resolve(msg(12));
      withdraw.resolve(msg(10));
      form.resolve({ message: msg(9), reply_message: msg(13) } as api.SubmitMessageInteractionResult);
      expect((await pending)[0]).toBe(false);
    });
    expect(result.current.messages.map((m) => m.sequence)).toEqual([10]);
    expect(result.current.draft.items).toHaveLength(1);
    expect(result.current.ui.restoreDraftRequest).toBeNull();
    expect(mutated).not.toHaveBeenCalled();
    expect(api.getTopic).toHaveBeenCalledTimes(calls);
    await act(() => result.current.actions.sync());
    expect(vi.mocked(api.listMessages).mock.calls.at(-1)?.[2]?.afterSequence).toBe(10);
  });

  it("queues a new reset while the first scan is waiting on runs", async () => {
    const runs = deferred<api.Run[]>();
    vi.mocked(api.listTopicRuns).mockReturnValueOnce(runs.promise);
    const { result, rerender } = renderConversation();
    await waitFor(() => expect(api.listTopicRuns).toHaveBeenCalledOnce());
    vi.mocked(api.listMessages).mockResolvedValue(page(msg(11)));
    const reset = { ...idle, cursor: 101, resetReason: "cursor_expired", resetCount: 1 };
    rerender({ ...initialProps, stream: reset });
    await act(async () => { runs.resolve([]); });
    expect(result.current.messages.map((m) => m.sequence)).toEqual([11]);
    expect(vi.mocked(api.listMessages).mock.calls.map(([, , o]) => o?.afterSequence)).toEqual([0, 0]);
    vi.mocked(api.listMessages).mockResolvedValue(page(msg(12)));
    await act(async () => { rerender({ ...initialProps, stream: { ...reset, cursor: 102, resetCount: 2 } }); });
    expect(result.current.messages.map((m) => m.sequence)).toEqual([12]);
  });

  it("discards interaction details fetched before a reset that skipped the withdrawal", async () => {
    const detail = deferred<api.Message>();
    vi.spyOn(api, "getMessage").mockReturnValueOnce(detail.promise);
    const { result, rerender } = renderConversation();
    await waitFor(() => expect(result.current.messages).toHaveLength(1));
    const event = makeEnvelope({ type: "message.interacted", sequence: 1, subject: { message_id: "m10" } });
    rerender({ ...initialProps, stream: { ...idle, cursor: 1, events: [event] } });
    expect(api.getMessage).toHaveBeenCalledOnce();
    const interaction = { id: "i", message_id: "m10", reply_message_id: "m11", block_id: "form", kind: "form" as const,
      actor_id: "u1", payload: {}, created_at: "", updated_at: "" };
    const sanitized = { ...msg(10), interactions: [interaction] };
    vi.mocked(api.listMessages).mockResolvedValue(page(sanitized));
    await act(async () => { rerender({ ...initialProps, stream: { ...idle, cursor: 99, resetReason: "cursor_expired" } }); });
    expect(result.current.messages).toEqual([sanitized]);
    await act(async () => { detail.resolve({ ...msg(10), interactions: [{ ...interaction, payload: { note: "secret" } }] }); });
    expect(result.current.messages).toEqual([sanitized]);
  });

  it("refreshes instead of merging message and form receipts that predate a reset", async () => {
    const post = deferred<api.Message>(), form = deferred<api.SubmitMessageInteractionResult>();
    vi.mocked(api.postMessage).mockReturnValueOnce(post.promise);
    vi.spyOn(api, "submitMessageInteraction").mockReturnValueOnce(form.promise);
    const { result, rerender } = renderConversation();
    await waitFor(() => expect(result.current.messages).toHaveLength(1));
    const pending = Promise.all([result.current.actions.send("old"), result.current.actions.submitInteraction("m10", "form", {})]);
    const current = { ...msg(10), body: "current" };
    vi.mocked(api.listMessages).mockResolvedValue(page(current));
    await act(async () => { rerender({ ...initialProps, stream: { ...idle, resetReason: "cursor_expired" } }); });
    expect(result.current.messages).toEqual([current]);
    const rescan = deferred<api.MessagePage>();
    vi.mocked(api.listMessages).mockReturnValueOnce(rescan.promise);
    await act(async () => {
      post.resolve(msg(11));
      form.resolve({ message: msg(10), reply_message: msg(12) } as api.SubmitMessageInteractionResult);
      await pending;
    });
    expect(result.current.messages).toEqual([current]);
    await act(async () => { rescan.resolve(page()); });
    expect(result.current.messages).toEqual([current]);
    expect(api.listMessages).toHaveBeenCalledTimes(4);
  });

  it("invalidates old history without releasing a newer request for the same window", async () => {
    vi.mocked(api.getTopic).mockResolvedValue(makeTopic({ watermark: 150 }));
    const old = deferred<api.MessagePage>(), fresh = deferred<api.MessagePage>();
    vi.mocked(api.listMessages).mockResolvedValueOnce(page(msg(150))).mockReturnValueOnce(old.promise)
      .mockResolvedValueOnce(page(msg(150))).mockReturnValueOnce(fresh.promise);
    const { result, rerender } = renderConversation();
    await waitFor(() => expect(result.current.hasEarlier).toBe(true));
    let pending!: Promise<boolean>;
    act(() => { pending = result.current.actions.loadUntilSequence(50); });
    await act(async () => { rerender({ ...initialProps, stream: { ...idle, cursor: 99, resetReason: "cursor_expired" } }); });
    act(() => { void result.current.actions.loadEarlier(); });
    await act(async () => { old.resolve(page(msg(50))); expect(await pending).toBe(false); });
    expect(result.current.messages.map((m) => m.sequence)).toEqual([150]);
    await act(() => result.current.actions.loadEarlier());
    expect(api.listMessages).toHaveBeenCalledTimes(4);
    await act(async () => { fresh.resolve(page(msg(49))); });
    expect(result.current.messages.map((m) => m.sequence)).toEqual([49, 150]);
  });

  it("accepts smaller event sequences after cursor_ahead", async () => {
    const { result, rerender } = renderConversation({ ...initialProps, stream: { ...idle, cursor: 500 } });
    await waitFor(() => expect(result.current.messages).toHaveLength(1));
    const reset = { ...idle, cursor: 2, resetReason: "cursor_ahead" };
    await act(async () => { rerender({ ...initialProps, stream: reset }); });
    const event = makeEnvelope({ type: "message.withdrawn", sequence: 3, subject: { message_id: "m10" } });
    rerender({ ...initialProps, stream: { ...reset, cursor: 3, events: [event] } });
    expect(result.current.messages).toEqual([]);
    expect(api.listMessages).toHaveBeenCalledTimes(2);
  });

  it("shows a receipt ahead of a missing message without advancing the scan cursor", async () => {
    const { result } = renderConversation();
    await waitFor(() => expect(result.current.messages).toHaveLength(1));
    await act(async () => { await result.current.ui.send("new", []); });
    expect(result.current.messages.map((m) => m.sequence)).toEqual([10, 12]);
    vi.mocked(api.listMessages).mockResolvedValueOnce(page(msg(11), msg(12)));
    await act(() => result.current.actions.sync());
    expect(vi.mocked(api.listMessages).mock.calls[1]?.[2]?.afterSequence).toBe(10);
    expect(result.current.messages.map((m) => m.sequence)).toEqual([10, 11, 12]);
  });

  it("backfills behind an interaction receipt and hides the source payload on withdrawal", async () => {
    const { result, rerender } = renderConversation();
    await waitFor(() => expect(result.current.messages).toHaveLength(1));
    const interaction = { id: "i", message_id: "m10", reply_message_id: "m12", block_id: "form", kind: "form" as const,
      actor_id: "u1", payload: { note: "sensitive" }, created_at: "", updated_at: "" };
    vi.spyOn(api, "submitMessageInteraction").mockResolvedValue({ interaction,
      message: { ...msg(10), interactions: [interaction] }, reply_message: msg(12) });
    vi.mocked(api.listMessages).mockResolvedValueOnce(page(msg(11), msg(12)));
    await act(() => result.current.ui.handleSubmitInteraction("m10", "form", interaction.payload));
    expect(vi.mocked(api.listMessages).mock.calls[1]?.[2]?.afterSequence).toBe(10);
    expect(result.current.messages.map((m) => m.sequence)).toEqual([10, 11, 12]);
    const event = makeEnvelope({ type: "message.withdrawn", sequence: 1, subject: { message_id: "m12" } });
    rerender({ ...initialProps, stream: { ...idle, cursor: 1, events: [event] } });
    expect(result.current.messages.map((m) => m.sequence)).toEqual([10, 11]);
    expect(result.current.messages[0]?.interactions?.[0]?.payload).toEqual({});
  });

  it("scans withdrawn gaps even when the initial or earlier window is empty", async () => {
    vi.mocked(api.getTopic).mockResolvedValue(makeTopic({ watermark: 350 }));
    vi.mocked(api.listMessages).mockResolvedValueOnce(page()).mockResolvedValueOnce(page())
      .mockResolvedValueOnce(page(msg(51))).mockResolvedValueOnce(page(msg(2))).mockResolvedValueOnce(page());
    const { result } = renderConversation();
    await waitFor(() => expect(result.current.hasEarlier).toBe(true));
    await act(() => result.current.actions.loadEarlier());
    await act(async () => { expect(await result.current.actions.loadUntilSequence(51)).toBe(true); });
    await act(() => result.current.actions.loadEarlier());
    expect(result.current.hasEarlier).toBe(false);
    await act(() => result.current.actions.loadEarlier());
    await act(() => result.current.actions.sync());
    expect(vi.mocked(api.listMessages).mock.calls.map(([, , o]) => [o?.afterSequence, o?.toSequence])).toEqual([
      [250, undefined], [150, 250], [50, 150], [0, 50], [350, undefined],
    ]);
  });

  it("does not reinsert a withdrawn message from a stale page or interaction fetch", async () => {
    const { result, rerender } = renderConversation();
    await waitFor(() => expect(result.current.messages).toHaveLength(1));
    const stale = deferred<api.MessagePage>(), detail = deferred<api.Message>();
    vi.mocked(api.listMessages).mockReturnValueOnce(stale.promise);
    vi.spyOn(api, "getMessage").mockReturnValueOnce(detail.promise);
    const event = (type: string, sequence: number) => makeEnvelope({ type, sequence, subject: { message_id: "m10" } });
    rerender({ ...initialProps, stream: { ...idle, cursor: 1, events: [event("message.interacted", 1)] } });
    const sync = result.current.actions.sync("full");
    await waitFor(() => expect(api.listMessages).toHaveBeenCalledTimes(2));
    rerender({ ...initialProps, stream: { ...idle, cursor: 2, events: [event("message.withdrawn", 2)] } });
    await act(async () => { stale.resolve(page(msg(10))); detail.resolve(msg(10)); await sync; });
    expect(result.current.messages).toEqual([]);
  });
});

describe("message retries", () => {
  const sent = () => vi.mocked(api.postMessage).mock.calls.map(([, , body]) => body.client_message_id);
  it("reuses only the uncertain submission with the same body, recipients, attachments and delivery mode", async () => {
    const { result } = renderConversation();
    await waitFor(() => expect(result.current.topic).not.toBeNull());
    const fail = async (body: string, mentions = ["a1"], mode?: api.MessageDeliveryMode) => {
      vi.mocked(api.postMessage).mockRejectedValueOnce(new TypeError("offline"));
      await act(async () => { expect(await result.current.ui.send(body, mentions, mode)).toBe(false); });
    };
    await fail("one");
    await fail("one");
    await fail("two");
    await fail("two", ["a2"]);
    await fail("two", ["a2"], "interrupt");
    const text = "[doc](attachment:f1)";
    await fail(text);
    act(() => result.current.draft.attach({ id: "f1", status: "ready", name: "doc" }));
    await fail(text);
    await act(async () => { expect(await result.current.ui.send(text, ["a1"])).toBe(true); });
    expect(result.current.draft.items).toHaveLength(0);
    act(() => result.current.draft.attach({ id: "f1", status: "ready", name: "doc" }));
    await act(async () => { await result.current.ui.send(text, ["a1"]); });
    const ids = sent();
    expect(ids.every(Boolean)).toBe(true);
    expect(ids[0]).toBe(ids[1]);
    expect(ids[6]).toBe(ids[7]);
    expect(new Set(ids).size).toBe(7);
    vi.mocked(api.postMessage).mockRejectedValueOnce(new ApiFailure({ schema_version: "v1", code: "invalid_argument", message_key: "error.invalid_argument", retryable: false }));
    await act(async () => { await result.current.ui.send("bad", []); await result.current.ui.send("bad", []); });
    expect(sent().at(-1)).not.toBe(sent().at(-2));
  });

  it("keeps the original ID through rate limiting until the send succeeds", async () => {
    const { result } = renderConversation();
    await waitFor(() => expect(result.current.topic).not.toBeNull());
    const limited = new ApiFailure({ schema_version: "v1", code: "rate_limited", message_key: "error.rate_limited", retryable: true, details: { status: 429 } });
    vi.mocked(api.postMessage).mockRejectedValueOnce(new TypeError("lost response")).mockRejectedValueOnce(limited);
    await act(async () => {
      for (const success of [false, false, true, true]) expect(await result.current.ui.send("one", [])).toBe(success);
    });
    const [first, retry, confirmed, next] = sent();
    expect([retry, confirmed]).toEqual([first, first]);
    expect(next).not.toBe(first);
  });

  it("retires only the withdrawn client ID when two uncertain sends have identical text", async () => {
    const { result } = renderConversation();
    await waitFor(() => expect(result.current.topic).not.toBeNull());
    const lost = new TypeError("lost response");
    vi.mocked(api.postMessage).mockRejectedValueOnce(lost).mockRejectedValueOnce(lost);
    await act(async () => { await result.current.ui.send("reply", []); await result.current.ui.submitQuickReply(); });
    const [original, quick] = sent();
    const posted = { ...msg(11), body: "reply" };
    vi.mocked(api.listMessages).mockResolvedValueOnce(page(posted));
    await act(() => result.current.actions.sync());
    vi.spyOn(api, "withdrawMessage").mockResolvedValue({ ...posted, body: "", client_message_id: original });
    await act(() => result.current.ui.withdrawUserMessage(result.current.messages.at(-1)!));
    await act(async () => { await result.current.ui.send("reply", []); await result.current.ui.submitQuickReply(); });
    expect(sent()[2]).not.toBe(original);
    expect(sent()[3]).toBe(quick);
  });

  it("does not revive a withdrawn ID when the send times out after withdrawal", async () => {
    const { result } = renderConversation();
    await waitFor(() => expect(result.current.topic).not.toBeNull());
    const post = deferred<api.Message>();
    vi.mocked(api.postMessage).mockReturnValueOnce(post.promise.then(() => { throw new TypeError("lost response"); }));
    let pending!: Promise<boolean>;
    act(() => { pending = result.current.ui.send("one", []); });
    vi.spyOn(api, "withdrawMessage").mockResolvedValue({ ...msg(11), client_message_id: sent()[0] });
    await act(() => result.current.ui.withdrawUserMessage(msg(11)));
    await act(async () => { post.resolve(msg(11)); expect(await pending).toBe(false); });
    await act(async () => { expect(await result.current.ui.send("one", [])).toBe(true); });
    expect(sent()[1]).not.toBe(sent()[0]);
  });

  it("ends an uncertain retry only when the server confirms withdrawal", async () => {
    const { result } = renderConversation();
    await waitFor(() => expect(result.current.topic).not.toBeNull());
    const missing = (reason?: string) => new ApiFailure({ schema_version: "v1", code: "not_found",
      message_key: "error.not_found", retryable: false, details: { reason } });
    vi.mocked(api.postMessage).mockRejectedValueOnce(new TypeError("lost response"))
      .mockRejectedValueOnce(missing()).mockRejectedValueOnce(missing("message_withdrawn"));
    await act(async () => {
      for (const success of [false, false, false, true]) expect(await result.current.ui.send("one", [])).toBe(success);
    });
    const [original, unknown, withdrawn, next] = sent();
    expect([unknown, withdrawn]).toEqual([original, original]);
    expect(next).not.toBe(original);
  });

  it("keeps independent retries for the composer, card and each reply target", async () => {
    const { result } = renderConversation();
    await waitFor(() => expect(result.current.topic).not.toBeNull());
    const lost = new TypeError("lost response");
    vi.mocked(api.postMessage).mockRejectedValueOnce(lost).mockRejectedValueOnce(lost).mockRejectedValueOnce(lost);
    await act(async () => {
      await result.current.ui.send("reply", []);
      await result.current.ui.submitQuickReply();
      await expect(result.current.ui.handleQuickReply("reply", msg(9))).rejects.toBe(lost);
      await result.current.ui.handleQuickReply("reply", msg(10));
      await result.current.ui.handleQuickReply("reply", msg(9));
      await result.current.ui.submitQuickReply();
      await result.current.ui.send("reply", []);
    });
    expect(new Set(sent().slice(0, 4)).size).toBe(4);
    expect(sent().slice(4)).toEqual(sent().slice(0, 3).reverse());
  });

  it("keeps later attachments including a reselected copy of the same file", async () => {
    const { result } = renderConversation();
    await waitFor(() => expect(result.current.topic).not.toBeNull());
    const post = deferred<api.Message>();
    vi.mocked(api.postMessage).mockReturnValueOnce(post.promise);
    const attach = (id: string) => result.current.draft.attach({ id, name: id, status: "ready" });
    act(() => { attach("f1"); attach("f2"); });
    let pending!: Promise<boolean>;
    act(() => { pending = result.current.ui.send("[one](attachment:f1)[two](attachment:f2)", []); });
    act(() => { result.current.draft.remove("f2"); attach("f2"); attach("f3"); });
    await act(async () => { post.resolve(msg(12)); await pending; });
    expect(result.current.draft.items.map((item) => item.id)).toEqual(["f2", "f3"]);
  });

  it("retries across card hydration and preserves a quick draft edited in flight", async () => {
    const { result, rerender } = renderConversation({ ...initialProps, hydrated: false });
    vi.mocked(api.postMessage).mockRejectedValueOnce(new TypeError("offline"));
    await act(() => result.current.ui.submitQuickReply());
    rerender(initialProps);
    await waitFor(() => expect(result.current.topic).not.toBeNull());
    const post = deferred<api.Message>();
    vi.mocked(api.postMessage).mockReturnValueOnce(post.promise);
    let pending!: Promise<void>;
    act(() => { pending = result.current.ui.submitQuickReply(); });
    rerender({ ...initialProps, quickDraft: "another message" });
    await act(async () => { post.resolve(msg(12)); await pending; });
    expect(sent()[1]).toBe(sent()[0]);
    expect(setQuickDraft).not.toHaveBeenCalled();
  });
});
