import { ensureSyntaxTree, syntaxTree } from "@codemirror/language";
import { Decoration, EditorView, WidgetType, type DecorationSet } from "@codemirror/view";
import { StateField, type EditorState, type Extension, type Range } from "@codemirror/state";
import type { SyntaxNode } from "@lezer/common";

/**
 * Live Markdown preview decorations for the editor.
 *
 * The document stays the Markdown source (unchanged server contract); this extension only
 * changes how it is drawn: syntax marks are hidden and their content is styled, so a
 * heading looks like a heading and bold text is bold while typing.
 *
 * A mark is shown raw as soon as the selection touches it, so markers remain editable
 * and a backspace never removes an invisible character.
 */

const HIDDEN = Decoration.replace({});

/** Attachment references are drawn as widgets by the composer; no Markdown decoration touches them. */
const ATTACHMENT_REF = /!?\[[^\]]*\]\(attachment:[^)\s]+\)/;

const HEADING_LEVEL: Record<string, string> = {
  ATXHeading1: "live-md-h1",
  ATXHeading2: "live-md-h2",
  ATXHeading3: "live-md-h3",
  ATXHeading4: "live-md-h4",
  ATXHeading5: "live-md-h5",
  ATXHeading6: "live-md-h6",
};

/**
 * Whether a mark must be drawn as source.
 *
 * The selection only reveals a mark when it intersects it or sits right after it: a caret
 * before the mark cannot delete it, while a caret after it can, and Backspace there must
 * hit visible characters.
 */
function revealed(state: EditorState, from: number, to: number): boolean {
  return state.selection.ranges.some((range) => {
    if (!range.empty) return range.from < to && range.to > from;
    return range.head === to || (range.head > from && range.head < to);
  });
}

/** Parent node of a mark, used to tell inline code from a code fence and ordered from bullet marks. */
function ancestor(node: SyntaxNode, name: string): SyntaxNode | null {
  for (let parent = node.parent; parent; parent = parent.parent) {
    if (parent.name === name) return parent;
  }
  return null;
}

/** Direct children of a node with one of these names, in document order. */
function childrenNamed(node: SyntaxNode, ...names: string[]): SyntaxNode[] {
  const found: SyntaxNode[] = [];
  for (let child = node.firstChild; child; child = child.nextSibling) {
    if (names.includes(child.name)) found.push(child);
  }
  return found;
}

class GlyphWidget extends WidgetType {
  constructor(
    readonly text: string,
    readonly className: string,
  ) {
    super();
  }

  eq(other: GlyphWidget): boolean {
    return other.text === this.text && other.className === this.className;
  }

  toDOM(): HTMLElement {
    const span = document.createElement("span");
    span.className = this.className;
    span.textContent = this.text;
    return span;
  }

  ignoreEvent(): boolean {
    return true;
  }
}

class RuleWidget extends WidgetType {
  eq(): boolean {
    return true;
  }

  toDOM(): HTMLElement {
    const rule = document.createElement("span");
    rule.className = "live-md-rule";
    return rule;
  }
}

/** GFM task marker: a checkbox that toggles the source between `[ ]` and `[x]`. */
class TaskWidget extends WidgetType {
  constructor(
    readonly from: number,
    readonly checked: boolean,
  ) {
    super();
  }

  eq(other: TaskWidget): boolean {
    return other.checked === this.checked;
  }

  toDOM(view: EditorView): HTMLElement {
    const box = document.createElement("span");
    box.className = this.checked ? "live-md-check live-md-check-on" : "live-md-check";
    box.setAttribute("role", "checkbox");
    box.setAttribute("aria-checked", String(this.checked));
    box.contentEditable = "false";
    box.addEventListener("mousedown", (event) => {
      event.preventDefault();
      const current = view.state.doc.sliceString(this.from, this.from + 3);
      if (!/^\[[ xX]\]$/.test(current)) return;
      view.dispatch({ changes: { from: this.from, to: this.from + 3, insert: this.checked ? "[ ]" : "[x]" } });
    });
    return box;
  }

  ignoreEvent(): boolean {
    return false;
  }
}

function buildDecorations(state: EditorState): DecorationSet {
  const ranges: Range<Decoration>[] = [];
  const doc = state.doc;
  const quoteLines = new Set<number>();

  const hide = (from: number, to: number) => {
    if (to > from) ranges.push(HIDDEN.range(from, to));
  };
  const mark = (from: number, to: number, className: string) => {
    if (to > from) ranges.push(Decoration.mark({ class: className }).range(from, to));
  };
  const line = (pos: number, className: string) => {
    ranges.push(Decoration.line({ class: className }).range(doc.lineAt(pos).from));
  };
  const block = (from: number, to: number, widget?: WidgetType) => {
    if (to > from) ranges.push(Decoration.replace({ block: true, widget }).range(from, to));
  };

  // The parser may still be running when the field is computed; wait for a full tree so
  // decorations never depend on how much of the document was parsed before the first paint.
  const tree = ensureSyntaxTree(state, state.doc.length, 100) ?? syntaxTree(state);
  tree.iterate({
    enter: (node) => {
      const { name } = node;
      const from = node.from;
      const to = node.to;

      const heading = HEADING_LEVEL[name];
      if (heading) {
        line(from, heading);
        return;
      }

      switch (name) {
        case "Blockquote": {
          for (let cursor = from; cursor <= to; ) {
            const current = doc.lineAt(cursor);
            if (!quoteLines.has(current.from)) {
              quoteLines.add(current.from);
              line(current.from, "live-md-quote");
            }
            if (current.to >= doc.length) break;
            cursor = current.to + 1;
          }
          return;
        }
        case "QuoteMark": {
          if (revealed(state, from, to)) return;
          const space = doc.sliceString(to, to + 1) === " " ? 1 : 0;
          hide(from, to + space);
          return;
        }
        case "HeaderMark": {
          if (revealed(state, from, to)) return;
          // Hide the marker and the space that separates it from the text.
          const space = doc.sliceString(to, to + 1) === " " ? 1 : 0;
          hide(from, to + space);
          return;
        }
        case "ListMark": {
          const inOrdered = ancestor(node.node, "OrderedList") !== null;
          if (inOrdered) {
            mark(from, to, "live-md-listnum");
            return;
          }
          if (revealed(state, from, to)) return;
          // A task item draws its checkbox in place of the bullet.
          const item = ancestor(node.node, "ListItem");
          let task = false;
          for (let child = item?.firstChild ?? null; child; child = child.nextSibling) {
            if (child.name === "Task") task = true;
          }
          const space = doc.sliceString(to, to + 1) === " " ? 1 : 0;
          if (task) {
            hide(from, to + space);
          } else {
            ranges.push(Decoration.replace({ widget: new GlyphWidget("•", "live-md-bullet") }).range(from, to));
          }
          return;
        }
        case "TaskMarker": {
          if (revealed(state, from, to)) return;
          const space = doc.sliceString(to, to + 1) === " " ? 1 : 0;
          ranges.push(
            Decoration.replace({
              widget: new TaskWidget(from, /\[[xX]\]/.test(doc.sliceString(from, to))),
            }).range(from, to + space),
          );
          return;
        }
        case "StrongEmphasis":
        case "Emphasis":
        case "Strikethrough": {
          const className = name === "StrongEmphasis" ? "live-md-strong" : name === "Emphasis" ? "live-md-em" : "live-md-strike";
          mark(from, to, className);
          const marks = childrenNamed(node.node, "EmphasisMark", "StrikethroughMark");
          if (marks.some((child) => revealed(state, child.from, child.to))) return false;
          for (const child of marks) hide(child.from, child.to);
          return false;
        }
        case "InlineCode": {
          const marks = childrenNamed(node.node, "CodeMark");
          const first = marks[0];
          const last = marks[marks.length - 1];
          if (!first || !last || first === last) return false;
          if (marks.some((child) => revealed(state, child.from, child.to))) return false;
          hide(first.from, first.to);
          hide(last.from, last.to);
          mark(first.to, last.from, "live-md-code");
          return false;
        }
        case "FencedCode": {
          // Fences stay editable while the caret is on them.
          const fences = childrenNamed(node.node, "CodeMark", "CodeInfo");
          for (const child of fences) {
            const fenceLine = doc.lineAt(child.from);
            if (revealed(state, fenceLine.from, fenceLine.to)) return false;
          }
          const marks = childrenNamed(node.node, "CodeMark");
          const open = marks[0];
          if (!open) return false;
          const body = marks.length > 1 ? marks[marks.length - 1] : null;
          const openLine = doc.lineAt(open.from);
          const closeLine = body ? doc.lineAt(body.from) : null;
          const bodyEnd = closeLine ? closeLine.from : doc.length;
          const codeLines: number[] = [];
          for (let cursor = openLine.to + 1; cursor < bodyEnd; ) {
            const current = doc.lineAt(cursor);
            codeLines.push(current.from);
            cursor = current.to + 1;
          }
          codeLines.forEach((start, index) => {
            line(start, "live-md-code-line");
            if (index === 0) line(start, "live-md-code-first");
            if (index === codeLines.length - 1) line(start, "live-md-code-last");
          });
          // The opening and closing fences are irrelevant while reading: drop the whole line.
          block(openLine.from, openLine.to);
          if (closeLine) block(closeLine.from, closeLine.to);
          return false;
        }
        case "Link": {
          if (ATTACHMENT_REF.test(doc.sliceString(from, to))) return false;
          const marks = childrenNamed(node.node, "LinkMark", "URL");
          if (marks.some((child) => revealed(state, child.from, child.to))) return false;
          for (const child of marks) hide(child.from, child.to);
          mark(from, to, "live-md-link");
          return false;
        }
        case "Image":
          // Only attachment references are rendered (as widgets in the composer); external images stay source.
          return false;
        case "URL": {
          if (ancestor(node.node, "Link")) return;
          mark(from, to, "live-md-url");
          return;
        }
        case "HorizontalRule": {
          const current = doc.lineAt(from);
          if (revealed(state, current.from, current.to)) return false;
          block(current.from, current.to, new RuleWidget());
          return false;
        }
        case "Table":
          // Tables keep their source: cells cannot be rendered without a real layout.
          return false;
        default:
          return undefined;
      }
    },
  });

  return Decoration.set(ranges, true);
}

/** Block replacements (fences, rules) must come from a state field, so the whole set is kept here. */
export function markdownLivePreview(): Extension {
  const field = StateField.define<DecorationSet>({
    create: (state) => buildDecorations(state),
    update(decorations, transaction) {
      if (!transaction.docChanged && !transaction.selection) return decorations;
      return buildDecorations(transaction.state);
    },
    provide: (self) => EditorView.decorations.from(self),
  });
  return field;
}
