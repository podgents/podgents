import * as React from "react"

/** Matches the prototype: ≤ 760px is narrow (Tailwind `desk` starts at 761px). */
const MOBILE_BREAKPOINT = 760

export function useIsMobile() {
  const [isMobile, setIsMobile] = React.useState<boolean>(() =>
    typeof window === "undefined" ? false : window.innerWidth <= MOBILE_BREAKPOINT,
  )

  React.useEffect(() => {
    const mql = window.matchMedia(`(max-width: ${MOBILE_BREAKPOINT}px)`)
    const onChange = () => setIsMobile(window.innerWidth <= MOBILE_BREAKPOINT)
    mql.addEventListener("change", onChange)
    onChange()
    return () => mql.removeEventListener("change", onChange)
  }, [])

  return isMobile
}

/**
 * Generic viewport threshold for layout decisions like "the detail panel doesn't fit".
 * The prototype has only one 760px breakpoint; the three-column layout at 761–1100px
 * squeezes the conversation until it can't be typed in, so the detail panel also
 * becomes a drawer at these widths while the main content stays usable.
 */
export function useBelow(px: number) {
  const [below, setBelow] = React.useState<boolean>(() =>
    typeof window === "undefined" ? false : window.innerWidth <= px,
  )

  React.useEffect(() => {
    const mql = window.matchMedia(`(max-width: ${px}px)`)
    const onChange = () => setBelow(window.innerWidth <= px)
    mql.addEventListener("change", onChange)
    onChange()
    return () => mql.removeEventListener("change", onChange)
  }, [px])

  return below
}
