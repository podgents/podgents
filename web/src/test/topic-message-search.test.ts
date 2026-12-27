import { act, renderHook, waitFor } from "@testing-library/react";
import { afterEach, expect, it, vi } from "vitest";
import { useTopicMessageSearch } from "@/hooks/useTopicMessageSearch";
import { makeEnvelope, makeMessage, TEST_CONFIG } from "./fixtures";
import { installFetchMock, jsonResponse } from "./harness";

afterEach(() => vi.unstubAllGlobals());

it("pages only matching locations and reuses loaded context for local results", async () => {
  const live = Array.from({ length: 31 }, (_, i) => makeMessage({ sequence: 200 + i, id: i === 30 ? "end" : `m${i + 1}` }));
  const { calls } = installFetchMock([
    ["after_sequence=0", { items: [{ id: "m1", sequence: 200 }], has_more: true, after_sequence: 200 }],
    ["after_sequence=200", { items: [{ id: "end", sequence: 230 }], has_more: false }],
    ["to_sequence=212", { items: [live[0]], has_more: false }],
  ]);
  const { result } = renderHook(() => useTopicMessageSearch(TEST_CONFIG, "t1", "  Stage plan %_  ", { events: [] }, live, 230));
  await waitFor(() => expect(result.current.view?.currentId).toBe("m1"));
  expect(calls.map(({ url }) => Object.fromEntries(new URL(url).searchParams))).toEqual([
    { after_sequence: "0", query: "Stage plan %_", view: "locations", limit: "200" },
    { after_sequence: "200", query: "Stage plan %_", view: "locations", limit: "200" },
    { after_sequence: "187", to_sequence: "212", limit: "25" },
  ]);
  act(() => result.current.navigation.move(-1));
  expect(result.current.view?.currentId).toBe("end");
  expect(result.current.messages).toBe(live);
  expect(calls).toHaveLength(3);
});

it("fetches the full context when an isolated interaction makes the live window sparse", async () => {
  const range = (first: number, size: number) => Array.from({ length: size }, (_, i) =>
    makeMessage({ sequence: first + i, id: `m${first + i}` }));
  const live = [...range(27, 1), ...range(801, 100)];
  const context = range(793, 25);
  const { calls } = installFetchMock([
    ["view=locations", { items: [{ id: "m805", sequence: 805 }] }],
    ["to_sequence=817", { items: context }],
  ]);
  const { result } = renderHook(() => useTopicMessageSearch(TEST_CONFIG, "t1", "hello", { events: [] }, live));
  await waitFor(() => expect(result.current.view?.currentId).toBe("m805"));
  expect(result.current.messages.map((m) => m.sequence)).toEqual(context.map((m) => m.sequence));
  expect(calls).toHaveLength(2);
  expect(Object.fromEntries(new URL(calls[1]!.url).searchParams)).toEqual({
    after_sequence: "792", to_sequence: "817", limit: "25",
  });
});

it("moves between nearby matches without fetching the same context twice", async () => {
  const items = [makeMessage({ sequence: 10 }), makeMessage({ id: "second", sequence: 15 })];
  const { calls } = installFetchMock([["view=locations", { items }], ["to_sequence=22", { items }]]);
  const { result } = renderHook(() => useTopicMessageSearch(TEST_CONFIG, "t1", "hello", { events: [] }, []));
  await waitFor(() => expect(result.current.view?.currentId).toBe("m1"));
  act(() => result.current.navigation.move(1));
  expect(result.current.view?.currentId).toBe("second");
  expect(result.current.messages).toEqual(items);
  expect(calls).toHaveLength(2);
});

it("aborts obsolete requests and drops historical data on query, session, workspace or topic changes", async () => {
  const old = makeMessage({ id: "old", sequence: 7 });
  const live = [makeMessage({ id: "live", sequence: 500 })];
  let finish!: (response: Response) => void;
  let signal: AbortSignal | null | undefined;
  const { calls } = installFetchMock([
    ["query=old", { items: [old] }],
    ["to_sequence=19", (_call, init) => {
      signal = init.signal;
      return new Promise<Response>((resolve) => { finish = resolve; });
    }],
    ["query=new", { items: [live[0]] }],
    ["to_sequence=512", ({ url }) => jsonResponse({ items: [{ ...live[0], topic_id: url.includes("/topics/b/") ? "b" : "a" }] })],
  ]);
  const initial = { ...TEST_CONFIG, id: "a", query: "old" };
  const { result, rerender } = renderHook(({ id, query, ...config }) =>
    useTopicMessageSearch(config, id, query, { events: [] }, live), { initialProps: initial });
  await waitFor(() => expect(signal).toBeDefined());
  const next = { ...initial, query: "new" };
  rerender(next);
  expect(signal?.aborted).toBe(true);
  await waitFor(() => expect(result.current.view?.currentId).toBe("live"));
  await act(async () => finish(jsonResponse({ items: [old] })));
  expect(result.current.messages).toEqual([{ ...live[0], topic_id: "a" }]);
  for (const changed of [{ ...next, token: "other" }, { ...next, workspaceId: "other" }, { ...next, id: "b" }]) {
    rerender(changed);
    expect(result.current.view?.currentId).toBeUndefined();
    await waitFor(() => expect(result.current.view?.currentId).toBe("live"));
  }
  expect(calls.at(-1)?.url).toContain("/topics/b/messages");
  rerender({ ...next, query: "" });
  expect(result.current.view).toBeUndefined();
});

it("removes missing hits and refreshes on withdrawals without leaving stale context", async () => {
  const old = makeMessage({ id: "old", sequence: 12 });
  const gone = makeMessage({ id: "gone", sequence: 6 });
  const live = [makeMessage({ id: "live", sequence: 500 })];
  let hits = [gone, old];
  const { calls } = installFetchMock([
    ["view=locations", () => jsonResponse({ items: hits })],
    ["to_sequence=", { items: [old] }],
  ]);
  const { result, rerender } = renderHook((events: ReturnType<typeof makeEnvelope>[]) =>
    useTopicMessageSearch(TEST_CONFIG, "t1", "hello", { events }, live), { initialProps: [] as ReturnType<typeof makeEnvelope>[] });
  await waitFor(() => expect(result.current.view?.currentId).toBe("old"));
  expect(result.current.navigation.count).toBe(1);
  hits = [];
  rerender([makeEnvelope({ type: "message.withdrawn", sequence: 1, subject: { message_id: "old" } })]);
  await waitFor(() => expect(result.current.navigation).toMatchObject({ count: 0, loading: false, failed: false }));
  expect(result.current.messages).toBe(live);
  expect(calls.filter((call) => call.url.includes("view=locations"))).toHaveLength(2);
});
