import "@testing-library/jest-dom/vitest";
import { afterEach, beforeEach, vi } from "vitest";
import { cleanup } from "@testing-library/react";

import { clearFileCache } from "@/lib/fileCache";
import { registerLocaleMessages } from "@/lib/messages";
import { en } from "virtual:podgents-locale/en";
import { zhCN } from "virtual:podgents-locale/zh-CN";

registerLocaleMessages("zh-CN", zhCN);
registerLocaleMessages("en", en);

/**
 * jsdom has no matchMedia, so tests use this to simulate system theme and reduced motion.
 * Nothing matches by default; enable with `setMatchMedia({ reduce: true })`.
 */
type MediaState = { reduce?: boolean; dark?: boolean };
let mediaState: MediaState = {};

export function setMatchMedia(next: MediaState) {
  mediaState = next;
}

if (!window.matchMedia) {
  Object.defineProperty(window, "matchMedia", {
    writable: true,
    value: (query: string) => ({
      matches: query.includes("prefers-reduced-motion") ? Boolean(mediaState.reduce) : query.includes("prefers-color-scheme: dark") ? Boolean(mediaState.dark) : false,
      media: query,
      onchange: null,
      addEventListener: vi.fn(),
      removeEventListener: vi.fn(),
      addListener: vi.fn(),
      removeListener: vi.fn(),
      dispatchEvent: vi.fn(),
    }),
  });
}

/**
 * jsdom has no ResizeObserver or scrollIntoView; cmdk uses them to measure and scroll its list,
 * so opening a searchable list would throw without them.
 */
if (!("ResizeObserver" in globalThis)) {
  class ResizeObserverStub {
    observe() {}
    unobserve() {}
    disconnect() {}
  }
  globalThis.ResizeObserver = ResizeObserverStub as unknown as typeof ResizeObserver;
}

if (!Element.prototype.scrollIntoView) {
  Element.prototype.scrollIntoView = () => {};
}

/** jsdom has no pointer capture; Radix Select needs it before a trigger opens its list. */
if (!Element.prototype.hasPointerCapture) {
  Element.prototype.hasPointerCapture = () => false;
  Element.prototype.setPointerCapture = () => {};
  Element.prototype.releasePointerCapture = () => {};
}

/**
 * jsdom has no layout, so Range rectangles are missing; the Markdown editor measures text
 * ranges to place the caret and would throw inside its animation frame without these.
 */
if (!Range.prototype.getClientRects) {
  Range.prototype.getClientRects = () => [] as unknown as DOMRectList;
}

if (!Range.prototype.getBoundingClientRect) {
  Range.prototype.getBoundingClientRect = () => new DOMRect();
}

/** jsdom Blob omits `.text()` in some Node versions; delegate through FileReader when missing. */
if (typeof Blob !== "undefined" && !Blob.prototype.text) {
  Blob.prototype.text = function text(this: Blob): Promise<string> {
    return new Promise((resolve, reject) => {
      const reader = new FileReader();
      reader.onload = () => resolve(String(reader.result ?? ""));
      reader.onerror = () => reject(reader.error ?? new Error("blob_read_failed"));
      reader.readAsText(this);
    });
  };
}

beforeEach(async () => {
  // Each test starts from cold storage, like a fresh sign-in on this device.
  await clearFileCache();
});

afterEach(() => {
  cleanup();
  mediaState = {};
  localStorage.clear();
});
