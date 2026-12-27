import { useCallback, useRef, useState } from "react";
import type { ComposerAttachment } from "@/components/topics/Composer";
import type { ClientConfig } from "@/lib/api";
import { isImageAttachment } from "@/lib/attachmentRef";
import { fetchFileBlob, uploadFile } from "@/lib/conversation";

export interface DraftAttachment extends ComposerAttachment { draftId?: string; status: "uploading" | "ready" | "failed"; previewUrl?: string; }
const localId = () => `draft-${Date.now().toString(36)}-${Math.random().toString(36).slice(2, 8)}`;
const makePreview = (b: Blob) => { if (typeof URL.createObjectURL !== "function") return undefined; try { return URL.createObjectURL(b); } catch { return undefined; } };

export function useAttachmentDraft(config: ClientConfig) {
  const [items, setItems] = useState<DraftAttachment[]>([]);
  const previews = useRef<string[]>([]), genRef = useRef(0);
  const revokeAll = () => { previews.current.forEach((u) => URL.revokeObjectURL?.(u)); previews.current = []; };

  const loadThumb = useCallback((item: DraftAttachment, gen: number, match: (e: DraftAttachment) => boolean) => {
    if (!isImageAttachment(item)) return;
    void fetchFileBlob(config, item.id).then((blob) => {
      const url = makePreview(blob); if (!url) return;
      if (genRef.current !== gen) { URL.revokeObjectURL?.(url); return; }
      previews.current.push(url); setItems((cur) => cur.map((e) => (match(e) ? { ...e, previewUrl: url } : e)));
    }).catch(() => undefined);
  }, [config]);

  const upload = useCallback(async (files: FileList | File[]) => {
    const list = [...files]; if (!list.length) return;
    const pending: DraftAttachment[] = list.map((f) => { const url = f.type.startsWith("image/") ? makePreview(f) : undefined; if (url) previews.current.push(url); const id = localId(); return { id, draftId: id, name: f.name, size: f.size, contentType: f.type, status: "uploading", previewUrl: url }; });
    setItems((cur) => [...cur, ...pending]);
    await Promise.all(list.map(async (f, i) => {
      const d = pending[i]!;
      try { const u = await uploadFile(config, f); setItems((c) => c.map((x) => (x.id === d.id ? { id: u.id, draftId: x.draftId, name: u.name, size: u.size_bytes, contentType: u.content_type, status: "ready", previewUrl: d.previewUrl } : x))); }
      catch { setItems((c) => c.map((x) => (x.id === d.id ? { ...x, status: "failed" } : x))); }
    }));
  }, [config]);

  const removeMatching = useCallback((match: (item: DraftAttachment) => boolean) => {
    setItems((items) => {
      const keep = items.filter((item) => !match(item));
      if (keep.length === items.length) return items;
      for (const item of items) {
        if (!item.previewUrl || !match(item)) continue;
        URL.revokeObjectURL?.(item.previewUrl);
        previews.current = previews.current.filter((url) => url !== item.previewUrl);
      }
      return keep;
    });
  }, []);
  const remove = useCallback((id: string) => removeMatching((item) => item.id === id), [removeMatching]);
  const removeSubmitted = useCallback((submitted: DraftAttachment[]) => {
    const ids = new Set(submitted.map((item) => item.draftId));
    if (ids.size) removeMatching((item) => !!item.draftId && ids.has(item.draftId));
  }, [removeMatching]);
  const reset = useCallback(() => { genRef.current += 1; revokeAll(); setItems([]); }, []);
  const restore = useCallback((list: DraftAttachment[]) => {
    const gen = ++genRef.current;
    revokeAll();
    const restored = list.map((item) => ({ ...item, draftId: localId() }));
    setItems(restored);
    for (const it of restored) if (it.status === "ready") loadThumb(it, gen, (e) => e.draftId === it.draftId);
  }, [loadThumb]);
  const attach = useCallback((item: DraftAttachment) => {
    const tid = item.id.toLowerCase(), draftId = localId();
    setItems((p) => (p.some((e) => e.id.toLowerCase() === tid) ? p : [...p, { ...item, draftId, status: "ready" }]));
    if (!item.previewUrl) loadThumb(item, genRef.current, (e) => e.draftId === draftId && !e.previewUrl);
  }, [loadThumb]);
  return { items, upload, remove, removeSubmitted, reset, restore, attach };
}
