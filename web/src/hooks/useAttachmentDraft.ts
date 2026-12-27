import { useCallback, useEffect, useRef, useState } from "react";
import type { ComposerAttachment } from "@/components/topics/Composer";
import type { ClientConfig } from "@/lib/api";
import { isImageAttachment } from "@/lib/attachmentRef";
import { isLocalDraftAttachmentId } from "@/lib/composerDraft";
import { fetchFileBlob, uploadFile } from "@/lib/conversation";

export interface DraftAttachment extends ComposerAttachment {
  draftId?: string;
  status: "uploading" | "ready" | "failed";
  previewUrl?: string;
  /** Original file retained in memory while uploading/failed so failed uploads can be retried in place. */
  file?: File;
  /** True when a local draft-* placeholder was restored after reload and must be reselected. */
  reselectRequired?: boolean;
}
const EMPTY_ITEMS: DraftAttachment[] = [];
const localId = () => `draft-${Date.now().toString(36)}-${Math.random().toString(36).slice(2, 8)}`;
const makePreview = (b: Blob) => { if (typeof URL.createObjectURL !== "function") return undefined; try { return URL.createObjectURL(b); } catch { return undefined; } };

export function useAttachmentDraft(config: ClientConfig, scopeKey?: string) {
  const [state, setState] = useState<{ scope: string | undefined; items: DraftAttachment[] }>({ scope: scopeKey, items: EMPTY_ITEMS });
  const items = state.scope === scopeKey ? state.items : EMPTY_ITEMS;
  const scopeRef = useRef<string | undefined>(scopeKey);
  scopeRef.current = scopeKey;
  const prevScopeRef = useRef<string | undefined>(scopeKey);
  const itemsRef = useRef<DraftAttachment[]>(items);
  itemsRef.current = items;
  const previews = useRef<string[]>([]), genRef = useRef(0);
  const revokeAll = useCallback(() => { previews.current.forEach((u) => URL.revokeObjectURL?.(u)); previews.current = []; }, []);

  // Reset pending/ready attachments and invalidate in-flight upload/retry callbacks on scope switch.
  useEffect(() => {
    if (prevScopeRef.current === scopeKey) return;
    prevScopeRef.current = scopeKey;
    genRef.current += 1;
    revokeAll();
    setState((cur) => (cur.scope === scopeKey ? cur : { scope: scopeKey, items: EMPTY_ITEMS }));
  }, [scopeKey, revokeAll]);

  const loadThumb = useCallback((item: DraftAttachment, gen: number, targetScope: string | undefined, match: (e: DraftAttachment) => boolean) => {
    if (!isImageAttachment(item) || isLocalDraftAttachmentId(item.id)) return;
    void fetchFileBlob(config, item.id).then((blob) => {
      const url = makePreview(blob); if (!url) return;
      if (genRef.current !== gen || scopeRef.current !== targetScope) { URL.revokeObjectURL?.(url); return; }
      previews.current.push(url);
      setState((cur) => (cur.scope !== targetScope ? cur : { scope: cur.scope, items: cur.items.map((e) => (match(e) ? { ...e, previewUrl: url } : e)) }));
    }).catch(() => undefined);
  }, [config]);

  const upload = useCallback(async (files: FileList | File[]) => {
    const list = [...files]; if (!list.length) return;
    const gen = genRef.current;
    const targetScope = scopeRef.current;
    const pending: DraftAttachment[] = list.map((f) => {
      const url = f.type.startsWith("image/") ? makePreview(f) : undefined;
      if (url) previews.current.push(url);
      const id = localId();
      return { id, draftId: id, name: f.name, size: f.size, contentType: f.type, status: "uploading", previewUrl: url, file: f };
    });
    setState((cur) => ({ scope: targetScope, items: [...(cur.scope === targetScope ? cur.items : EMPTY_ITEMS), ...pending] }));
    await Promise.all(list.map(async (f, i) => {
      const d = pending[i]!;
      try {
        const u = await uploadFile(config, f);
        if (genRef.current !== gen || scopeRef.current !== targetScope) return;
        setState((cur) => (cur.scope !== targetScope ? cur : {
          scope: cur.scope,
          items: cur.items.map((x) => (x.id === d.id ? { id: u.id, draftId: x.draftId, name: u.name, size: u.size_bytes, contentType: u.content_type, status: "ready", previewUrl: d.previewUrl } : x)),
        }));
      } catch {
        if (genRef.current !== gen || scopeRef.current !== targetScope) return;
        setState((cur) => (cur.scope !== targetScope ? cur : {
          scope: cur.scope,
          items: cur.items.map((x) => (x.id === d.id ? { ...x, status: "failed" } : x)),
        }));
      }
    }));
  }, [config]);

  const retry = useCallback(async (id: string) => {
    const target = itemsRef.current.find((x) => x.id === id);
    if (!target || target.status !== "failed" || !target.file) return;
    const file = target.file;
    const gen = genRef.current;
    const targetScope = scopeRef.current;
    setState((cur) => (cur.scope !== targetScope ? cur : {
      scope: cur.scope,
      items: cur.items.map((x) => (x.id === id ? { ...x, status: "uploading" } : x)),
    }));
    try {
      const u = await uploadFile(config, file);
      if (genRef.current !== gen || scopeRef.current !== targetScope) return;
      setState((cur) => (cur.scope !== targetScope ? cur : {
        scope: cur.scope,
        items: cur.items.map((x) => (x.id === id ? { id: u.id, draftId: x.draftId, name: u.name, size: u.size_bytes, contentType: u.content_type, status: "ready", previewUrl: x.previewUrl } : x)),
      }));
    } catch {
      if (genRef.current !== gen || scopeRef.current !== targetScope) return;
      setState((cur) => (cur.scope !== targetScope ? cur : {
        scope: cur.scope,
        items: cur.items.map((x) => (x.id === id ? { ...x, status: "failed" } : x)),
      }));
    }
  }, [config]);

  const removeMatching = useCallback((match: (item: DraftAttachment) => boolean) => {
    const targetScope = scopeRef.current;
    setState((cur) => {
      if (cur.scope !== targetScope) return cur;
      const keep = cur.items.filter((item) => !match(item));
      if (keep.length === cur.items.length) return cur;
      for (const item of cur.items) {
        if (!item.previewUrl || !match(item)) continue;
        URL.revokeObjectURL?.(item.previewUrl);
        previews.current = previews.current.filter((url) => url !== item.previewUrl);
      }
      return { scope: cur.scope, items: keep };
    });
  }, []);

  const remove = useCallback((id: string) => removeMatching((item) => item.id === id), [removeMatching]);
  const removeSubmitted = useCallback((submitted: DraftAttachment[]) => {
    const ids = new Set(submitted.map((item) => item.draftId));
    if (ids.size) removeMatching((item) => !!item.draftId && ids.has(item.draftId));
  }, [removeMatching]);

  const reset = useCallback(() => {
    const targetScope = scopeRef.current;
    prevScopeRef.current = targetScope;
    genRef.current += 1;
    revokeAll();
    setState({ scope: targetScope, items: EMPTY_ITEMS });
  }, [revokeAll]);

  const restore = useCallback((list: DraftAttachment[]) => {
    const targetScope = scopeRef.current;
    prevScopeRef.current = targetScope;
    const gen = ++genRef.current;
    revokeAll();
    const restored = list.map((item) => ({ ...item, draftId: item.draftId ?? localId() }));
    setState({ scope: targetScope, items: restored });
    for (const it of restored) {
      if (it.status === "ready" && !isLocalDraftAttachmentId(it.id)) {
        loadThumb(it, gen, targetScope, (e) => e.draftId === it.draftId);
      }
    }
  }, [loadThumb, revokeAll]);

  const attach = useCallback((item: DraftAttachment) => {
    const targetScope = scopeRef.current;
    const gen = genRef.current, tid = item.id.toLowerCase(), draftId = localId();
    setState((cur) => {
      const base = cur.scope === targetScope ? cur.items : EMPTY_ITEMS;
      return base.some((e) => e.id.toLowerCase() === tid)
        ? { scope: targetScope, items: base }
        : { scope: targetScope, items: [...base, { ...item, draftId, status: "ready" }] };
    });
    if (!item.previewUrl) loadThumb(item, gen, targetScope, (e) => e.draftId === draftId && !e.previewUrl);
  }, [loadThumb]);

  return { items, upload, retry, remove, removeSubmitted, reset, restore, attach };
}
