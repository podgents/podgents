import { useEffect, useRef, useState } from "react";
import { findScrollParent } from "./useAsyncResource";

export function useReveal<T extends HTMLElement = HTMLDivElement>(threshold = 0.01) {
  const ref = useRef<T | null>(null);
  const [visible, setVisible] = useState(() => typeof IntersectionObserver === "undefined");
  useEffect(() => {
    const node = ref.current;
    if (!node || typeof IntersectionObserver === "undefined") { setVisible(true); return; }
    const r = node.getBoundingClientRect();
    if (r.top < window.innerHeight + 160 && r.bottom > -160) { setVisible(true); return; }
    const obs = new IntersectionObserver((es) => { if (es.some((e) => e.isIntersecting)) { setVisible(true); obs.disconnect(); } }, { root: findScrollParent(node), threshold, rootMargin: "160px 0px 160px 0px" });
    obs.observe(node);
    return () => obs.disconnect();
  }, [threshold]);
  return { ref, visible };
}
