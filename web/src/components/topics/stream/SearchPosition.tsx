import { useLayoutEffect, useRef, type RefObject } from "react";
import { useMessageScroller } from "@/components/ui/message-scroller";
import type { SearchView } from "@/hooks/useTopicMessageSearch";
import type { Message } from "@/lib/conversation";

const ROW = '[data-slot="message-group"] > [data-message-id]';

function capture(root: HTMLElement) {
  const top = root.getBoundingClientRect().top;
  const row = Array.from(root.querySelectorAll<HTMLElement>(ROW)).find((item) => item.getBoundingClientRect().bottom > top);
  return { id: row?.dataset.messageId, offset: (row?.getBoundingClientRect().top ?? top) - top, scrollTop: root.scrollTop };
}

function restore(root: HTMLElement, saved: ReturnType<typeof capture>) {
  const row = Array.from(root.querySelectorAll<HTMLElement>(ROW)).find((item) => item.dataset.messageId === saved.id);
  root.scrollTop = row ? root.scrollTop + row.getBoundingClientRect().top - root.getBoundingClientRect().top - saved.offset : saved.scrollTop;
}

// Highlight rendered text without modifying Markdown, links, code or selection.
function highlight(root: HTMLElement, term: string) {
  if (typeof Highlight === "undefined" || !CSS.highlights) return;
  const ranges: Range[] = [];
  let current: Range | undefined;
  const matches = CSS.highlights.get("topic-match") ?? new Highlight();
  const pattern = new RegExp(term.replace(/[.*+?^${}()|[\]\\]/g, "\\$&"), "giu");
  for (const row of root.querySelectorAll<HTMLElement>("[data-search-hit]")) {
    const body = row.querySelector('[data-slot="message-card"], [data-slot="marker-content"]') ?? row;
    const walker = document.createTreeWalker(body, NodeFilter.SHOW_TEXT);
    for (let node = walker.nextNode(); node; node = walker.nextNode()) {
      for (const match of (node.textContent ?? "").matchAll(pattern)) {
        const range = new Range();
        range.setStart(node, match.index);
        range.setEnd(node, match.index + match[0].length);
        if (row.dataset.searchHit === "current") current ??= range;
        matches.add(range);
        ranges.push(range);
      }
    }
  }
  CSS.highlights.set("topic-match", matches);
  return {
    current,
    clear() {
      for (const range of ranges) matches.delete(range);
      if (!matches.size) CSS.highlights.delete("topic-match");
    },
  };
}

interface Props {
  search?: SearchView;
  viewport: RefObject<HTMLDivElement | null>;
  messages: Message[];
  onReachLatest?: () => void;
}

export function SearchPosition({ search, viewport, messages, onReachLatest }: Props) {
  const activeRange = useRef<Range | undefined>(undefined);
  const saved = useRef<ReturnType<typeof capture> | null>(null);
  const { scrollToStart } = useMessageScroller();
  const searching = Boolean(search);
  useLayoutEffect(() => {
    const root = viewport.current;
    if (!root) return;
    if (searching) {
      saved.current ??= capture(root);
      return;
    }
    if (saved.current) {
      restore(root, saved.current);
      saved.current = null;
    }
    if (!onReachLatest) return;
    const check = () => {
      if (root.scrollHeight - root.clientHeight - root.scrollTop <= 8) onReachLatest();
    };
    check();
    root.addEventListener("scroll", check);
    return () => root.removeEventListener("scroll", check);
  }, [searching, viewport, onReachLatest]);

  useLayoutEffect(() => {
    const root = viewport.current;
    const marks = root && search?.currentId ? highlight(root, search.term) : undefined;
    activeRange.current = marks?.current;
    return marks?.clear;
  }, [viewport, search, messages]);

  useLayoutEffect(() => {
    const root = viewport.current;
    if (!root || !search) return;
    const row = root.querySelector<HTMLElement>('[data-search-hit="current"]');
    if (!row) {
      if (!search.ids.size && saved.current) restore(root, saved.current);
      return;
    }
    // Leave bottom-follow mode before replacing the window or restoring the anchor.
    scrollToStart();
    const top = root.getBoundingClientRect().top;
    const bottom = root.closest(".chat-stage")?.querySelector(".chat-composer")?.getBoundingClientRect().top;
    const height = bottom ? bottom - top : root.clientHeight;
    const box = row.getBoundingClientRect();
    const rect = box.height > height && activeRange.current ? activeRange.current.getBoundingClientRect() : box;
    root.scrollTop += rect.top - top - Math.max(12, (height - rect.height) / 2);
  }, [search, viewport, scrollToStart]);
  return null;
}
