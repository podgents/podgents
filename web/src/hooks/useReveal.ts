import { useEffect, useRef, useState } from "react";

/**
 * Observes when a showcase section approaches the viewport to trigger an entrance transition.
 * Uses a generous rootMargin and low threshold so tall sections on short screens never stay hidden.
 */
export function useReveal<T extends HTMLElement = HTMLDivElement>(threshold = 0.01) {
  const ref = useRef<T | null>(null);
  const [visible, setVisible] = useState(() => typeof IntersectionObserver === "undefined");

  useEffect(() => {
    const node = ref.current;
    if (!node || typeof IntersectionObserver === "undefined") {
      setVisible(true);
      return;
    }

    const findScrollRoot = (el: HTMLElement): HTMLElement | null => {
      let cur = el.parentElement;
      while (cur) {
        const overflowY = window.getComputedStyle(cur).overflowY;
        if (overflowY === "auto" || overflowY === "scroll") return cur;
        cur = cur.parentElement;
      }
      return null;
    };

    const rect = node.getBoundingClientRect();
    if (rect.top < window.innerHeight + 160 && rect.bottom > -160) {
      setVisible(true);
      return;
    }

    const observer = new IntersectionObserver(
      (entries) => {
        if (entries.some((entry) => entry.isIntersecting)) {
          setVisible(true);
          observer.disconnect();
        }
      },
      { root: findScrollRoot(node), threshold, rootMargin: "160px 0px 160px 0px" },
    );

    observer.observe(node);
    return () => observer.disconnect();
  }, [threshold]);

  return { ref, visible };
}
