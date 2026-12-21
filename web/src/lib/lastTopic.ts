import { readStorage, removeStorage, writeStorage } from "./storage";

const keyOf = (scope: string) => `podgents.lastTopic:${scope}`;

export const readLastTopic = (scope: string): string | null => readStorage(keyOf(scope));

export function rememberLastTopic(scope: string, topicId: string): void {
  const key = keyOf(scope);
  if (readStorage(key) !== topicId) writeStorage(key, topicId);
}

export const forgetLastTopic = (scope: string): void => removeStorage(keyOf(scope));
