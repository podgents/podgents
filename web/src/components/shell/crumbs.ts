import { createContext, useCallback, useContext, useLayoutEffect, useState } from "react"

/**
 * Entity segment of the top-bar breadcrumb (`workspace / section / entity`).
 *
 * Workspace and section are derived centrally from the route; pages only add the
 * entity name they alone know (agent, topic, project, ...).
 * Written with `useLayoutEffect` before paint and tagged with the route key at
 * write time, so the old entity expires immediately on route change — no
 * leftover name from the previous page and no one-frame flicker.
 */
interface CrumbStore {
  routeKey: string
  setEntity: (next: { key: string; labels: string[] } | null) => void
}

export const CrumbContext = createContext<CrumbStore | null>(null)

export function usePageCrumb(labels: string | string[] | null | undefined) {
  const store = useContext(CrumbContext)
  const routeKey = store?.routeKey
  const setEntity = store?.setEntity
  const joined = Array.isArray(labels) ? labels.join("\u0000") : (labels ?? "")

  useLayoutEffect(() => {
    if (!setEntity || !routeKey) return
    setEntity({ key: routeKey, labels: joined ? joined.split("\u0000") : [] })
  }, [routeKey, joined, setEntity])
}

/** Read by AppFrame: only accepts the entity segment written for the current route. */
export function useCrumbEntity(routeKey: string) {
  const [entity, setEntity] = useState<{ key: string; labels: string[] } | null>(null)
  const setEntityStable = useCallback((next: { key: string; labels: string[] } | null) => setEntity(next), [])
  return { entity: entity && entity.key === routeKey ? entity.labels : [], setEntity: setEntityStable }
}
