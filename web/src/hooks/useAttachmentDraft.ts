import { useCallback, useRef, useState } from "react";

import type { ClientConfig } from "@/lib/api";
import type { ComposerAttachment } from "@/components/topics/Composer";
import { isImageAttachment } from "@/lib/attachmentRef";
import { fetchFileBlob, uploadFile } from "@/lib/conversation";

/** An attachment draft in the composer: uploading, ready, or failed. */
export interface DraftAttachment extends ComposerAttachment {
  /** Stable identity while the upload assigns the server file id. */
  draftId?: string;
  status: "uploading" | "ready" | "failed";
  /** Local file preview while uploading, before the server copy is available. */
  previewUrl?: string;
}

interface AttachmentDraft {
  items: DraftAttachment[];
  /** Placeholder appears immediately on select/paste, then becomes a ready attachment after upload. */
  upload: (files: FileList | File[]) => Promise<void>;
  remove: (id: string) => void;
  reset: () => void;
  /** Attachments restored from a local draft: replace all items and re-add image thumbnails. */
  restore: (items: DraftAttachment[]) => void;
  /** Add an already-uploaded server file (e.g. a topic resource) without replacing existing draft items. */
  attach: (item: DraftAttachment) => void;
}

function localId(): string {
  return `draft-${Date.now().toString(36)}-${Math.random().toString(36).slice(2, 8)}`;
}

/** Local preview URL; falls back to a file row when unavailable, without affecting upload. */
function previewOf(file: File): string | undefined {
  if (!file.type.startsWith("image/") || typeof URL.createObjectURL !== "function") return undefined;
  try {
    return URL.createObjectURL(file);
  } catch {
    return undefined;
  }
}

/**
 * Attachment draft shared by the composer and the first message of a new topic.
 *
 * Files are placed locally first (thumbnails for images, file rows otherwise), gain the
 * server file id after upload, and stay marked in the list on failure; sending carries the
 * ids through body references so attachments travel with the message.
 */
export function useAttachmentDraft(config: ClientConfig): AttachmentDraft {
  const [items, setItems] = useState<DraftAttachment[]>([]);
  const previews = useRef<string[]>([]);
  // Generation counter; thumbnails from a replaced draft must not be added back.
  const generation = useRef(0);

  const upload = useCallback(
    async (files: FileList | File[]) => {
      const list = [...files];
      if (list.length === 0) return;
      const pending = list.map((file) => {
        const previewUrl = previewOf(file);
        if (previewUrl) previews.current.push(previewUrl);
        const draftId = localId();
        return {
          id: draftId,
          draftId,
          name: file.name,
          size: file.size,
          contentType: file.type,
          status: "uploading" as const,
          previewUrl,
        };
      });
      setItems((current) => [...current, ...pending]);

      await Promise.all(
        list.map(async (file, index) => {
          const draft = pending[index]!;
          try {
            const uploaded = await uploadFile(config, file);
            setItems((current) =>
              current.map((item) =>
                item.id === draft.id
                  ? {
                      id: uploaded.id,
                      draftId: item.draftId,
                      name: uploaded.name,
                      size: uploaded.size_bytes,
                      contentType: uploaded.content_type,
                      status: "ready",
                      previewUrl: draft.previewUrl,
                    }
                  : item,
              ),
            );
          } catch {
            setItems((current) => current.map((item) => (item.id === draft.id ? { ...item, status: "failed" } : item)));
          }
        }),
      );
    },
    [config],
  );

  const remove = useCallback((id: string) => {
    setItems((current) => {
      const target = current.find((item) => item.id === id);
      if (target?.previewUrl) {
        URL.revokeObjectURL?.(target.previewUrl);
        previews.current = previews.current.filter((url) => url !== target.previewUrl);
      }
      return current.filter((item) => item.id !== id);
    });
  }, []);

  const reset = useCallback(() => {
    generation.current += 1;
    for (const url of previews.current) URL.revokeObjectURL?.(url);
    previews.current = [];
    setItems([]);
  }, []);

  // Restored attachments already have server ids; refetch image thumbnails from file content, falling back to a file row.
  const restore = useCallback(
    (list: DraftAttachment[]) => {
      generation.current += 1;
      const current = generation.current;
      for (const url of previews.current) URL.revokeObjectURL?.(url);
      previews.current = [];
      setItems(list);
      for (const item of list) {
        if (item.status !== "ready" || !isImageAttachment(item)) continue;
        void fetchFileBlob(config, item.id)
          .then((blob) => {
            const url = typeof URL.createObjectURL === "function" ? URL.createObjectURL(blob) : "";
            if (!url) return;
            if (generation.current !== current) {
              URL.revokeObjectURL?.(url);
              return;
            }
            previews.current.push(url);
            setItems((itemsNow) =>
              itemsNow.map((entry) => (entry.id === item.id ? { ...entry, previewUrl: url } : entry)),
            );
          })
          .catch(() => undefined);
      }
    },
    [config],
  );

  // Adds a single existing server file to the draft and loads its thumbnail if it is an image.
  const attach = useCallback(
    (item: DraftAttachment) => {
      const current = generation.current;
      const targetId = item.id.toLowerCase();
      setItems((prev) => {
        if (prev.some((entry) => entry.id.toLowerCase() === targetId)) return prev;
        return [...prev, { ...item, status: "ready" }];
      });
      if (item.previewUrl || !isImageAttachment(item)) return;
      void fetchFileBlob(config, item.id)
        .then((blob) => {
          const url = typeof URL.createObjectURL === "function" ? URL.createObjectURL(blob) : "";
          if (!url) return;
          if (generation.current !== current) {
            URL.revokeObjectURL?.(url);
            return;
          }
          let applied = false;
          setItems((itemsNow) =>
            itemsNow.map((entry) => {
              if (entry.id.toLowerCase() !== targetId || entry.previewUrl) return entry;
              applied = true;
              return { ...entry, previewUrl: url };
            }),
          );
          if (applied) previews.current.push(url);
          else URL.revokeObjectURL?.(url);
        })
        .catch(() => undefined);
    },
    [config],
  );

  return { items, upload, remove, reset, restore, attach };
}
