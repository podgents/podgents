import { useCallback, useRef, useState } from "react";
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
const localId = () => `draft-${Date.now().toString(36)}-${Math.random().toString(36).slice(2, 8)}`;
const makePreview = (b: Blob) => { if (typeof URL.createObjectURL !== "function") return undefined; try { return URL.createObjectURL(b); } catch { return undefined; } };

export function useAttachmentDraft(config: ClientConfig) {
  const [items, setItems] = useState<DraftAttachment[]>([]);
  const itemsRef = useRef<DraftAttachment[]>(items);
  itemsRef.current = items;
  const previews = useRef<string[]>([]), genRef = useRef(0);
  const revokeAll = () => { previews.current.forEach((u) => URL.revokeObjectURL?.(u)); previews.current = []; };

  const loadThumb = useCallback((item: DraftAttachment, gen: number, match: (e: DraftAttachment) => boolean) => {
    if (!isImageAttachment(item) || isLocalDraftAttachmentId(item.id)) return;
    void fetchFileBlob(config, item.id).then((blob) => {
      const url = makePreview(blob); if (!url) return;
      if (genRef.current !== gen) { URL.revokeObjectURL?.(url); return; }
      previews.current.push(url); setItems((cur) => cur.map((e) => (match(e) ? { ...e, previewUrl: url } : e)));
    }).catch(() => undefined);
  }, [config]);

  const upload = useCallback(async (files: FileList | File[]) => {
    const list = [...files]; if (!list.length) return;
    const pending: DraftAttachment[] = list.map((f) => {
      const url = f.type.startsWith("image/") ? makePreview(f) : undefined;
      if (url) previews.current.push(url);
      const id = localId();
      return { id, draftId: id, name: f.name, size: f.size, contentType: f.type, status: "uploading", previewUrl: url, file: f };
    });
    setItems((cur) => [...cur, ...pending]);
    await Promise.all(list.map(async (f, i) => {
      const d = pending[i]!;
      try {
        const u = await uploadFile(config, f);
        setItems((c) => c.map((x) => (x.id === d.id ? { id: u.id, draftId: x.draftId, name: u.name, size: u.size_bytes, contentType: u.content_type, status: "ready", previewUrl: d.previewUrl } : x)));
      } catch {
        setItems((c) => c.map((x) => (x.id === d.id ? { ...x, status: "failed" } : x)));
      }
    }));
  }, [config]);

  const retry = useCallback(async (id: string) => {
    const target = itemsRef.current.find((x) => x.id === id);
    if (!target || target.status !== "failed" || !target.file) return;
    const file = target.file;
    setItems((c) => c.map((x) => (x.id === id ? { ...x, status: "uploading" } : x)));
    try {
      const u = await uploadFile(config, file);
      setItems((c) => c.map((x) => (x.id === id ? { id: u.id, draftId: x.draftId, name: u.name, size: u.size_bytes, contentType: u.content_type, status: "ready", previewUrl: x.previewUrl } : x)));
    } catch {
      setItems((c) => c.map((x) => (x.id === id ? { ...x, status: "failed" } : x)));
    }
  }, [config]);

  const remove = useCallback((id: string) => setItems((c) => { const url = c.find((x) => x.id === id)?.previewUrl; if (url) { URL.revokeObjectURL?.(url); previews.current = previews.current.filter((u) => u !== url); } return c.filter((x) => x.id !== id); }), []);
  const reset = useCallback(() => { genRef.current += 1; revokeAll(); setItems([]); }, []);
  const restore = useCallback((list: DraftAttachment[]) => { const gen = ++genRef.current; revokeAll(); setItems(list); for (const it of list) if (it.status === "ready" && !isLocalDraftAttachmentId(it.id)) loadThumb(it, gen, (e) => e.id === it.id); }, [loadThumb]);
  const attach = useCallback((item: DraftAttachment) => { const gen = genRef.current, tid = item.id.toLowerCase(); setItems((p) => (p.some((e) => e.id.toLowerCase() === tid) ? p : [...p, { ...item, status: "ready" }])); if (!item.previewUrl) loadThumb(item, gen, (e) => e.id.toLowerCase() === tid && !e.previewUrl); }, [loadThumb]);
  return { items, upload, retry, remove, reset, restore, attach };
}
