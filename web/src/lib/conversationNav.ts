/** History rail model: the messages worth marking and which mark the reader is currently on. */

import type { Message } from "@/lib/conversation";

/**
 * Stops are every message except system notes.
 *
 * System notes carry no one to preview and no reading anchor, while every message people and
 * agents write keeps its own stop.
 */
export function historyStops(messages: Message[]): Message[] {
  return messages.filter((message) => message.author_kind !== "system");
}

export interface HistoryMark {
  message: Message;
  /** Index of this message among the stops. */
  stopIndex: number;
}

/**
 * Marks shown on the rail.
 *
 * A short conversation keeps one mark per message. Once there are more messages than the rail can
 * carry at a comfortable pitch, marks are sampled evenly across the whole history (first and last
 * included), so the rail never keeps shrinking as history grows.
 */
export function historyMarks(stops: Message[], limit: number): HistoryMark[] {
  const count = Math.min(Math.max(limit, 2), stops.length);
  if (count <= 0) return [];

  const marks: HistoryMark[] = [];
  for (let index = 0; index < count; index += 1) {
    const stopIndex = count === 1 ? 0 : Math.round((index * (stops.length - 1)) / (count - 1));
    const stop = stops[stopIndex];
    if (stop) marks.push({ message: stop, stopIndex });
  }
  return marks;
}

/**
 * Index of the topmost visible stop, or null when no stop is on screen (empty state, or only
 * system notes).
 */
export function topVisibleStop(stopIndexes: ReadonlyMap<string, number>, visibleMessageIds: Iterable<string>): number | null {
  let top: number | null = null;
  for (const id of visibleMessageIds) {
    const index = stopIndexes.get(id);
    if (index !== undefined && (top === null || index < top)) top = index;
  }
  return top;
}

/** Mark at or above a stop, or null when the rail has no marks. */
export function markIndexAtOrAbove(marks: HistoryMark[], stopIndex: number | null): number | null {
  if (stopIndex === null || marks.length === 0) return null;
  let current = 0;
  for (let index = 0; index < marks.length; index += 1) {
    const mark = marks[index];
    if (mark && mark.stopIndex <= stopIndex) current = index;
    else break;
  }
  return current;
}
