import type { KeyboardEvent as ReactKeyboardEvent } from "react";

type KeyboardEventLike = KeyboardEvent | ReactKeyboardEvent<HTMLElement>;

/** True while an IME composition session is active (includes Safari/WebKit keyCode 229). */
export function isImeComposing(event: KeyboardEventLike): boolean {
  const native = "nativeEvent" in event ? event.nativeEvent : event;
  return Boolean(native.isComposing || native.keyCode === 229 || event.key === "Process");
}
