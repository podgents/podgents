import { useCallback, useEffect, useRef, useState } from "react"

import type { ClientConfig } from "@/lib/api"
import { ApiFailure } from "@/lib/errors"
import { useI18n } from "@/lib/i18n"
import { listRunLogs, streamRunLogs, type RunLogChunk } from "@/lib/conversation"
import { redactSecrets } from "@/lib/redact"

/** Max lines kept in the UI: older logs remain on the server, just not rendered, so long runs don't slow the browser. */
const MAX_RENDERED_LINES = 4000

export interface RunLogView {
  chunks: RunLogChunk[]
  loading: boolean
  /** Localized failure message; clicking it reconnects. */
  failure: string | null
  retry: () => void
}

/**
 * Transcript of a single run.
 *
 * On open it reads by cursor: the run detail starts from the first chunk to keep
 * the whole transcript, while the inline card reads only the latest page. It then
 * follows the live stream while the run is active and reconnects by cursor after
 * a drop. A terminal run only does one incremental read, since the final logs may
 * land after the state settles. The conversation transcript and the run dialog
 * share this logic; they differ only in `enabled`: a finished run in the
 * conversation waits for the user to expand it instead of subscribing up front.
 */
export function useRunLog({
  config,
  runId,
  active,
  enabled = true,
  tailLimit = 400,
  full = false,
}: {
  config?: ClientConfig
  runId: string
  active: boolean
  enabled?: boolean
  tailLimit?: number
  /** Read the whole transcript from the first chunk instead of only the latest page (run detail). */
  full?: boolean
}): RunLogView {
  const { t } = useI18n()
  const [chunks, setChunks] = useState<RunLogChunk[]>([])
  const [loading, setLoading] = useState(false)
  const [failure, setFailure] = useState<string | null>(null)
  const [nonce, setNonce] = useState(0)
  const cursorRef = useRef(0)
  const generationRef = useRef(0)
  const seenIdsRef = useRef(new Set<number>())
  const activeRef = useRef(active)
  activeRef.current = active
  const baseUrl = config?.baseUrl ?? ""
  const workspaceId = config?.workspaceId ?? ""
  const token = config?.token ?? ""
  const ready = Boolean(workspaceId && token)

  const retry = useCallback(() => {
    setFailure(null)
    setNonce((current) => current + 1)
  }, [])

  // Reset the cursor when the run changes: logs from different runs must not be merged.
  useEffect(() => {
    generationRef.current += 1
    cursorRef.current = 0
    seenIdsRef.current.clear()
    setChunks([])
    setFailure(null)
    setLoading(Boolean(enabled && ready))
  }, [runId, enabled, ready])

  useEffect(() => {
    if (!enabled || !ready) return
    const generation = generationRef.current
    const connection = { baseUrl, workspaceId, token }
    const controller = new AbortController()
    let disposed = false
    let retries = 0
    let timer = 0
    let flushTimer = 0
    let pendingStreamChunks: RunLogChunk[] = []
    let resync = false

    const reportFailure = (error: unknown) => {
      if (generation !== generationRef.current) return
      const apiFailure = error instanceof ApiFailure ? error : null
      setFailure(t(apiFailure?.messageKey ?? "chat.run.logFailed"))
    }

    const applyChunks = (incoming: RunLogChunk[]) => {
      if (generation !== generationRef.current || incoming.length === 0) return
      let last = cursorRef.current
      const fresh: RunLogChunk[] = []
      const seen = seenIdsRef.current
      for (const chunk of incoming) {
        if (chunk.id > last) last = chunk.id
        if (seen.has(chunk.id)) continue
        seen.add(chunk.id)
        const redacted = redactSecrets(chunk.content)
        fresh.push(redacted === chunk.content ? chunk : { ...chunk, content: redacted })
      }
      cursorRef.current = last
      if (fresh.length > 0) {
        setChunks((current) => {
          const merged = current.length === 0 ? fresh : [...current, ...fresh]
          if (full) return merged
          const trimmed = trimChunks(merged)
          if (trimmed.length < merged.length) {
            const dropped = merged.length - trimmed.length
            for (let i = 0; i < dropped; i += 1) {
              seen.delete(merged[i]!.id)
            }
          }
          return trimmed
        })
      }
      setFailure(null)
    }

    const flushPendingChunks = () => {
      flushTimer = 0
      if (pendingStreamChunks.length === 0) return
      const batch = pendingStreamChunks
      pendingStreamChunks = []
      applyChunks(batch)
    }

    const enqueueStreamChunk = (chunk: RunLogChunk) => {
      pendingStreamChunks.push(chunk)
      if (flushTimer !== 0) return
      flushTimer = window.setTimeout(flushPendingChunks, 50)
    }

    const readPage = async (tail: boolean) => {
      // The detail view reads the complete transcript; the inline card keeps only the latest page.
      if (full && tail) {
        for (;;) {
          const before = cursorRef.current
          const page = await listRunLogs(
            connection,
            runId,
            { after: before, limit: 500 },
            controller.signal,
          )
          applyChunks(page.items)
          // Stop when the server says it is done, or when a page did not advance the cursor.
          if (!page.has_more || page.items.length === 0 || cursorRef.current === before) break
        }
        return
      }
      const page = await listRunLogs(
        connection,
        runId,
        tail ? { tail: true, limit: tailLimit } : { after: cursorRef.current, limit: 300 },
        controller.signal,
      )
      applyChunks(page.items)
    }

    const follow = async () => {
      if (disposed || generation !== generationRef.current) return
      try {
        await streamRunLogs(connection, runId, {
          after: cursorRef.current,
          signal: controller.signal,
          onChunk: enqueueStreamChunk,
          onReset: () => {
            resync = true
          },
        })
        flushPendingChunks()
        if (disposed || generation !== generationRef.current) return
        retries = 0
        if (resync) {
          // The server declared the cursor unreliable: reread everything instead of merging old and new chunks.
          resync = false
          seenIdsRef.current.clear()
          setChunks([])
          cursorRef.current = 0
          await readPage(true)
        }
        if (disposed || !activeRef.current) return
        timer = window.setTimeout(() => void follow(), 400)
      } catch (error) {
        if (disposed || controller.signal.aborted) return
        retries += 1
        if (retries > 4) {
          reportFailure(error)
          return
        }
        timer = window.setTimeout(() => void follow(), Math.min(5000, 400 * 2 ** retries))
      }
    }

    const start = async () => {
      setLoading(true)
      try {
        await readPage(cursorRef.current === 0)
      } catch (error) {
        if (!controller.signal.aborted) reportFailure(error)
      } finally {
        if (!disposed) setLoading(false)
      }
      if (disposed || !activeRef.current) return
      void follow()
    }

    if (!active) {
      // Terminal state: wait a beat for the executor's final logs to land, then read incrementally once.
      timer = window.setTimeout(() => void start(), cursorRef.current === 0 ? 0 : 1200)
    } else {
      void start()
    }

    return () => {
      disposed = true
      window.clearTimeout(timer)
      if (flushTimer !== 0) window.clearTimeout(flushTimer)
      pendingStreamChunks = []
      controller.abort()
    }
  }, [enabled, ready, baseUrl, workspaceId, token, runId, active, tailLimit, full, nonce, t])

  return { chunks, loading, failure, retry }
}

/** Keep only the most recent lines: logs keep growing, so the UI needn't retain what has scrolled past. */
function trimChunks(chunks: RunLogChunk[]): RunLogChunk[] {
  let lines = 0
  let index = chunks.length
  while (index > 0 && lines < MAX_RENDERED_LINES) {
    index -= 1
    lines += (chunks[index]?.content.match(/\n/g)?.length ?? 0) + 1
  }
  return index === 0 ? chunks : chunks.slice(index)
}
