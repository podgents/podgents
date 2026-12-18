import { ensureSyntaxTree, syntaxTree } from "@codemirror/language";
import { Decoration, EditorView, WidgetType, type DecorationSet } from "@codemirror/view";
import { StateField, type EditorState, type Extension, type Range } from "@codemirror/state";
import type { SyntaxNode } from "@lezer/common";

const HIDDEN = Decoration.replace({}), HIDDEN_BLOCK = Decoration.replace({ block: true });
const ATTACHMENT_REF = /!?\[[^\]]*\]\(attachment:[^)\s]+\)/;
const LINE_CLASS: Record<string, string> = { ATXHeading1: "live-md-h1", ATXHeading2: "live-md-h2", ATXHeading3: "live-md-h3", ATXHeading4: "live-md-h4", ATXHeading5: "live-md-h5", ATXHeading6: "live-md-h6" };
const INLINE_CLASS: Record<string, string> = { StrongEmphasis: "live-md-strong", Emphasis: "live-md-em", Strikethrough: "live-md-strike" };
const markCache = new Map<string, Decoration>(), lineCache = new Map<string, Decoration>();
const getMark = (c: string) => markCache.get(c) ?? markCache.set(c, Decoration.mark({ class: c })).get(c)!;
const getLine = (c: string) => lineCache.get(c) ?? lineCache.set(c, Decoration.line({ class: c })).get(c)!;

const revealed = (st: EditorState, from: number, to: number) => st.selection.ranges.some((r) => (!r.empty ? r.from < to && r.to > from : r.head === to || (r.head > from && r.head < to)));
const ancestor = (n: SyntaxNode, name: string) => { for (let p = n.parent; p; p = p.parent) if (p.name === name) return p; return null; };
const kids = (n: SyntaxNode, ...names: string[]) => { const o: SyntaxNode[] = []; for (let c = n.firstChild; c; c = c.nextSibling) if (names.includes(c.name)) o.push(c); return o; };

class SpanWidget extends WidgetType {
  constructor(readonly cls: string, readonly text = "") { super(); }
  eq(o: SpanWidget) { return o.cls === this.cls && o.text === this.text; }
  toDOM() { const s = document.createElement("span"); s.className = this.cls; if (this.text) s.textContent = this.text; return s; }
  ignoreEvent() { return true; }
}
class TaskWidget extends WidgetType {
  constructor(readonly from: number, readonly checked: boolean) { super(); }
  eq(o: TaskWidget) { return o.checked === this.checked; }
  toDOM(view: EditorView) {
    const b = document.createElement("span");
    b.className = this.checked ? "live-md-check live-md-check-on" : "live-md-check";
    b.setAttribute("role", "checkbox"); b.setAttribute("aria-checked", String(this.checked)); b.contentEditable = "false";
    b.addEventListener("mousedown", (e) => {
      e.preventDefault();
      if (/^\[[ xX]\]$/.test(view.state.doc.sliceString(this.from, this.from + 3))) view.dispatch({ changes: { from: this.from, to: this.from + 3, insert: this.checked ? "[ ]" : "[x]" } });
    });
    return b;
  }
  ignoreEvent() { return false; }
}
const BULLET_DECO = Decoration.replace({ widget: new SpanWidget("live-md-bullet", "•") });
const RULE_BLOCK_DECO = Decoration.replace({ block: true, widget: new SpanWidget("live-md-rule") });

function buildDecorations(state: EditorState): DecorationSet {
  const ranges: Range<Decoration>[] = [], doc = state.doc, quoteLines = new Set<number>();
  const hide = (a: number, b: number) => { if (b > a) ranges.push(HIDDEN.range(a, b)); };
  const mark = (a: number, b: number, c: string) => { if (b > a) ranges.push(getMark(c).range(a, b)); };
  const line = (pos: number, c: string) => ranges.push(getLine(c).range(doc.lineAt(pos).from));
  const pad = (pos: number) => (doc.sliceString(pos, pos + 1) === " " ? 1 : 0);

  (ensureSyntaxTree(state, doc.length, 100) ?? syntaxTree(state)).iterate({
    enter: ({ name, from, to, node }) => {
      if (LINE_CLASS[name]) { line(from, LINE_CLASS[name]!); return; }
      if (INLINE_CLASS[name]) {
        mark(from, to, INLINE_CLASS[name]!);
        const ms = kids(node, "EmphasisMark", "StrikethroughMark");
        if (!ms.some((c) => revealed(state, c.from, c.to))) for (const c of ms) hide(c.from, c.to);
        return false;
      }
      if (name === "Blockquote") {
        for (let cur = from; cur <= to; ) { const ln = doc.lineAt(cur); if (!quoteLines.has(ln.from)) { quoteLines.add(ln.from); line(ln.from, "live-md-quote"); } if (ln.to >= doc.length) break; cur = ln.to + 1; }
      } else if (name === "QuoteMark" || name === "HeaderMark") {
        if (!revealed(state, from, to)) hide(from, to + pad(to));
      } else if (name === "ListMark") {
        if (ancestor(node, "OrderedList")) { mark(from, to, "live-md-listnum"); return; }
        if (revealed(state, from, to)) return;
        const isTask = kids(ancestor(node, "ListItem") ?? node, "Task").length > 0;
        if (isTask) hide(from, to + pad(to)); else ranges.push(BULLET_DECO.range(from, to));
      } else if (name === "TaskMarker") {
        if (!revealed(state, from, to)) ranges.push(Decoration.replace({ widget: new TaskWidget(from, /\[[xX]\]/.test(doc.sliceString(from, to))) }).range(from, to + pad(to)));
      } else if (name === "InlineCode") {
        const ms = kids(node, "CodeMark"), [first, last] = [ms[0], ms[ms.length - 1]];
        if (first && last && first !== last && !ms.some((c) => revealed(state, c.from, c.to))) { hide(first.from, first.to); hide(last.from, last.to); mark(first.to, last.from, "live-md-code"); }
        return false;
      } else if (name === "FencedCode") {
        if (kids(node, "CodeMark", "CodeInfo").some((c) => { const l = doc.lineAt(c.from); return revealed(state, l.from, l.to); })) return false;
        const ms = kids(node, "CodeMark");
        if (!ms[0]) return false;
        const openLn = doc.lineAt(ms[0].from), closeLn = ms.length > 1 ? doc.lineAt(ms[ms.length - 1]!.from) : null, starts: number[] = [];
        for (let cur = openLn.to + 1; cur < (closeLn ? closeLn.from : doc.length); ) { const ln = doc.lineAt(cur); starts.push(ln.from); cur = ln.to + 1; }
        starts.forEach((s, i) => { line(s, "live-md-code-line"); if (i === 0) line(s, "live-md-code-first"); if (i === starts.length - 1) line(s, "live-md-code-last"); });
        if (openLn.to > openLn.from) ranges.push(HIDDEN_BLOCK.range(openLn.from, openLn.to));
        if (closeLn && closeLn.to > closeLn.from) ranges.push(HIDDEN_BLOCK.range(closeLn.from, closeLn.to));
        return false;
      } else if (name === "Link") {
        if (ATTACHMENT_REF.test(doc.sliceString(from, to))) return false;
        const ms = kids(node, "LinkMark", "URL");
        if (!ms.some((c) => revealed(state, c.from, c.to))) { for (const c of ms) hide(c.from, c.to); mark(from, to, "live-md-link"); }
        return false;
      } else if (name === "URL") {
        if (!ancestor(node, "Link")) mark(from, to, "live-md-url");
      } else if (name === "HorizontalRule") {
        const ln = doc.lineAt(from);
        if (!revealed(state, ln.from, ln.to) && ln.to > ln.from) ranges.push(RULE_BLOCK_DECO.range(ln.from, ln.to));
        return false;
      } else if (name === "Image" || name === "Table") return false;
    },
  });
  return Decoration.set(ranges, true);
}

export function markdownLivePreview(): Extension {
  return StateField.define<DecorationSet>({
    create: buildDecorations,
    update: (prev, tr) => (!tr.docChanged && !tr.selection ? prev : buildDecorations(tr.state)),
    provide: (self) => EditorView.decorations.from(self),
  });
}
