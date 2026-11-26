import { act } from "@testing-library/react";
import { EditorView } from "@codemirror/view";

/**
 * Markdown editor test helpers.
 *
 * The composer and the Markdown inputs are CodeMirror documents now: jsdom cannot type into
 * them with DOM text nodes, so tests dispatch document changes through the view.
 */

export function editorOf(element: HTMLElement): EditorView {
  const view = EditorView.findFromDOM(element);
  if (!view) throw new Error("元素里没有 Markdown 编辑器");
  return view;
}

/** Append text at the end of the document and leave the caret after it. */
export function typeInto(element: HTMLElement, text: string): void {
  const view = editorOf(element);
  act(() => {
    const at = view.state.doc.length;
    view.dispatch({ changes: { from: at, insert: text }, selection: { anchor: at + text.length } });
  });
}

/** Replace the whole document with `text`. */
export function setEditorText(element: HTMLElement, text: string): void {
  const view = editorOf(element);
  act(() => {
    view.dispatch({ changes: { from: 0, to: view.state.doc.length, insert: text } });
  });
}

/** Current Markdown source. */
export function editorText(element: HTMLElement): string {
  return editorOf(element).state.doc.toString();
}
