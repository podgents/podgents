import { useEffect, useState } from "react";

export function useBelow(px: number) {
  const [below, setBelow] = useState(() => typeof window !== "undefined" && window.innerWidth <= px);
  useEffect(() => {
    const mql = window.matchMedia(`(max-width: ${px}px)`), onChange = () => setBelow(window.innerWidth <= px);
    mql.addEventListener("change", onChange); onChange();
    return () => mql.removeEventListener("change", onChange);
  }, [px]);
  return below;
}
export const useIsMobile = () => useBelow(760);
