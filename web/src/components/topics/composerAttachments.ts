import { Prec, StateField, type Extension } from "@codemirror/state";
import { Decoration, EditorView, WidgetType, keymap, type DecorationSet } from "@codemirror/view";

import type { DraftAttachment } from "@/hooks/useAttachmentDraft";
import { cn } from "@/lib/cn";
import { isImageAttachment } from "@/lib/attachmentRef";
import { isLocalDraftAttachmentId } from "@/lib/composerDraft";

/**
 * Attachment references inside the composer body.
 *
 * The document keeps the Markdown reference (`![name](attachment:<id>)`), so sending and
 * draft saving use the same text as before; the reference is drawn as a thumbnail or file
 * chip and behaves as one block for the caret and for deletion.
 */

const REF_PATTERN = /(!?)\[([^\]\n]*)\]\(attachment:([^\s)]+)\)/g;

interface AttachmentRef {
  from: number;
  to: number;
  id: string;
  name: string;
  image: boolean;
}

/** Ordered attachment references of a document. */
export function attachmentRefs(text: string): AttachmentRef[] {
  const refs: AttachmentRef[] = [];
  for (const match of text.matchAll(REF_PATTERN)) {
    refs.push({
      from: match.index ?? 0,
      to: (match.index ?? 0) + match[0].length,
      id: (match[3] ?? "").toLowerCase(),
      name: match[2] ?? "",
      image: match[1] === "!",
    });
  }
  return refs;
}

/** Markdown reference for a draft attachment; the id is the server file id once the upload finished. */
export function attachmentRef(item: DraftAttachment): string {
  const image = isImageAttachment(item) ? "!" : "";
  return `${image}[${item.name}](attachment:${item.id})`;
}

const CHIP_ICON =
  '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" class="size-3"><path d="m21.44 11.05-9.19 9.19a6 6 0 0 1-8.49-8.49l8.57-8.57A4 4 0 1 1 18 8.84l-8.59 8.57a2 2 0 0 1-2.83-2.83l8.49-8.48"/></svg>';
const CHIP_CLOSE =
  '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" class="size-3"><path d="M18 6 6 18M6 6l12 12"/></svg>';

export interface AttachmentChipHandlers {
  remove: (id: string) => void;
  open: (id: string) => void;
}

class AttachmentWidget extends WidgetType {
  constructor(
    readonly item: DraftAttachment,
    readonly from: number,
    readonly to: number,
    readonly handlers: AttachmentChipHandlers,
  ) {
    super();
  }

  eq(other: AttachmentWidget): boolean {
    return (
      other.item.id === this.item.id &&
      other.item.status === this.item.status &&
      other.item.name === this.item.name &&
      other.item.previewUrl === this.item.previewUrl &&
      other.from === this.from
    );
  }

  toDOM(view: EditorView): HTMLElement {
    const { item } = this;
    const hasThumb = isImageAttachment(item) && Boolean(item.previewUrl);
    const chip = document.createElement("span");
    chip.contentEditable = "false";
    chip.dataset.draftId = item.id;
    chip.dataset.attachmentId = item.status === "ready" ? item.id : "";
    chip.dataset.attachmentName = item.name;
    chip.dataset.state = item.status;
    chip.className = cn(
      "mx-0.5 inline-flex max-w-[240px] select-none items-center gap-1.5 rounded-md border px-1.5 py-0.5 align-middle text-tiny",
      item.status === "failed" ? "border-err-line bg-err-bg text-err" : "border-line bg-surface-2 text-ink-2",
      hasThumb && "relative p-0.5",
    );
    if (item.status === "uploading") chip.setAttribute("aria-busy", "true");

    if (hasThumb && item.previewUrl) {
      const preview = document.createElement("img");
      preview.src = item.previewUrl;
      preview.alt = item.name;
      preview.className = "h-12 w-12 rounded object-cover";
      chip.append(preview);
    } else {
      const icon = document.createElement("span");
      icon.className = "flex size-3 flex-none items-center justify-center text-ink-4";
      icon.innerHTML = CHIP_ICON;
      chip.append(icon);
      const label = document.createElement("span");
      label.className = "min-w-0 truncate font-medium";
      label.textContent = item.name;
      chip.append(label);
    }

    if (item.status === "uploading") {
      const spinner = document.createElement("span");
      spinner.dataset.slot = "chip-uploading";
      spinner.className = "size-2.5 flex-none animate-spin rounded-full border border-current border-t-transparent";
      chip.append(spinner);
    }

    const remove = document.createElement("button");
    remove.type = "button";
    remove.dataset.remove = item.id;
    remove.className = hasThumb
      ? "absolute -end-1 -top-1 flex size-4 items-center justify-center rounded-full bg-[rgba(10,20,17,0.72)] text-white hover:bg-err"
      : "flex size-4 flex-none items-center justify-center rounded text-ink-4 hover:bg-surface-3 hover:text-ink";
    remove.innerHTML = CHIP_CLOSE;
    remove.setAttribute("aria-label", `移除 ${item.name}`);
    remove.addEventListener("mousedown", (event) => {
      event.preventDefault();
      event.stopPropagation();
      view.dispatch({ changes: { from: this.from, to: this.to, insert: "" } });
      this.handlers.remove(item.id);
    });
    chip.append(remove);

    chip.addEventListener("mousedown", (event) => {
      if (item.status !== "ready") return;
      event.preventDefault();
      this.handlers.open(item.id);
    });

    return chip;
  }

  ignoreEvent(event: Event): boolean {
    return event.type === "mousedown";
  }
}

/** Decoration set of attachment chips plus caret/deletion behavior for the references. */
export function attachmentChips(items: readonly DraftAttachment[], handlers: AttachmentChipHandlers): Extension {
  const byId = new Map<string, DraftAttachment>();
  for (const item of items) byId.set(item.id, item);

  const build = (text: string): DecorationSet => {
    const ranges = attachmentRefs(text).map((ref) => {
      const localDraft = isLocalDraftAttachmentId(ref.id);
      const item =
        byId.get(ref.id) ??
        ({
          id: ref.id,
          name: ref.name,
          status: localDraft ? "failed" : "ready",
          ...(localDraft ? { reselectRequired: true } : {}),
          contentType: ref.image ? "image/*" : undefined,
        } as DraftAttachment);
      return Decoration.replace({ widget: new AttachmentWidget(item, ref.from, ref.to, handlers) }).range(
        ref.from,
        ref.to,
      );
    });
    return Decoration.set(ranges, true);
  };

  const field = StateField.define<DecorationSet>({
    create(state) {
      return build(state.doc.toString());
    },
    update(decorations, transaction) {
      return transaction.docChanged ? build(transaction.state.doc.toString()) : decorations;
    },
    provide: (self) => [
      EditorView.decorations.from(self),
      // The whole reference moves as one unit: arrows step over it and the selection never lands inside.
      EditorView.atomicRanges.of((view) => view.state.field(self)),
    ],
  });

  /** Backspace/Delete next to a chip removes the whole reference, never a single hidden character. */
  const removeNextTo = (backward: boolean) => (view: EditorView) => {
    const range = view.state.selection.main;
    if (!range.empty) return false;
    const refs = attachmentRefs(view.state.doc.toString());
    const target = backward
      ? refs.find((ref) => ref.to === range.head || (ref.from < range.head && range.head < ref.to))
      : refs.find((ref) => ref.from === range.head || (ref.from < range.head && range.head < ref.to));
    if (!target) return false;
    view.dispatch({ changes: { from: target.from, to: target.to, insert: "" } });
    handlers.remove(target.id);
    return true;
  };

  return [
    field,
    Prec.high(
      keymap.of([
        { key: "Backspace", run: removeNextTo(true) },
        { key: "Delete", run: removeNextTo(false) },
      ]),
    ),
  ];
}
