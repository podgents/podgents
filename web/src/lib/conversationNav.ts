import type { Message } from "@/lib/conversation";

export interface HistoryMark { message: Message; stopIndex: number }
export const historyStops = (messages: Message[]) => messages.filter((m) => m.author_kind !== "system");

export function historyMarks(stops: Message[], limit: number): HistoryMark[] {
  const count = Math.min(Math.max(limit, 2), stops.length);
  const marks: HistoryMark[] = [];
  for (let i = 0; i < count; i++) {
    const stopIndex = count === 1 ? 0 : Math.round((i * (stops.length - 1)) / (count - 1));
    if (stops[stopIndex]) marks.push({ message: stops[stopIndex]!, stopIndex });
  }
  return marks;
}
export function topVisibleStop(stopIndexes: ReadonlyMap<string, number>, visibleIds: Iterable<string>): number | null {
  let top: number | null = null;
  for (const id of visibleIds) { const i = stopIndexes.get(id); if (i !== undefined && (top === null || i < top)) top = i; }
  return top;
}
export function markIndexAtOrAbove(marks: HistoryMark[], stopIndex: number | null): number | null {
  if (stopIndex === null || !marks.length) return null;
  let cur = 0;
  for (let i = 0; i < marks.length && marks[i]!.stopIndex <= stopIndex; i++) cur = i;
  return cur;
}
