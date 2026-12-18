import { parseFlowchart, type FlowNode } from "./flowchartParser";
import { buildEdgePath, layoutGraph, type PositionedNode } from "./layout";
import { box, edgeBadge, esc, ln, measureLines, n, pth, sid, textLines, txt, wrapSvg, type Palette } from "./theme";

/** Renders parsed Mermaid flowcharts / graphs into themed SVG. */
export function renderFlowchart(lines: string[], id: string, p: Palette): string | null {
  const parsed = parseFlowchart(lines);
  if (!parsed) return null;
  const { direction, nodes, edges, clusters } = parsed;

  const layoutNodes = [...nodes.values()].map((node) => {
    const m = measureLines(node.label, 13);
    let width = Math.max(82, m.width + 28);
    let height = Math.max(38, m.height + 18);
    if (node.shape === "diamond") {
      width = Math.max(96, m.width + 52);
      height = Math.max(54, m.height + 36);
    } else if (node.shape === "circle" || node.shape === "doubleCircle") {
      width = height = Math.max(56, Math.max(m.width, m.height) + 28);
    } else if (node.shape === "cylinder") height += 12;
    else if (node.shape === "hex" || node.shape === "parallelogram") width += 20;
    return { id: node.id, width, height };
  });

  const layout = layoutGraph(layoutNodes, edges, direction, { padding: clusters.length ? 44 : 28 });
  const s = sid(id);
  const parts: string[] = [];

  for (const c of clusters) {
    const pos = c.nodeIds.map((nid) => layout.nodes.get(nid)).filter((v): v is PositionedNode => Boolean(v));
    if (!pos.length) continue;
    const x0 = Math.min(...pos.map((v) => v.x - v.width / 2)) - 18;
    const x1 = Math.max(...pos.map((v) => v.x + v.width / 2)) + 18;
    const y0 = Math.min(...pos.map((v) => v.y - v.height / 2)) - 30;
    const y1 = Math.max(...pos.map((v) => v.y + v.height / 2)) + 16;
    parts.push(
      box(x0, y0, x1 - x0, y1 - y0, 10, p.clusterFill, p.clusterStroke, 1.2, ' stroke-dasharray="5 3"') +
        txt(x0 + 12, y0 + 17, c.title, p.textMuted, 11.5, ' font-weight="600"'),
    );
  }

  const mk = (k: "arrow" | "none" | "dot" | "cross", a: string) =>
    k === "none" ? "" : ` ${a}="url(#${s}-${k === "arrow" ? "a" : k === "dot" ? "ad" : "ax"})"`;

  const counts = new Map<string, number>();
  for (const e of edges) {
    const from = layout.nodes.get(e.from);
    const to = layout.nodes.get(e.to);
    if (!from || !to) continue;
    const k = `${e.from}->${e.to}`;
    const idx = counts.get(k) ?? 0;
    counts.set(k, idx + 1);
    const { d, labelX, labelY } = buildEdgePath(from, to, layout.horizontal, idx);
    parts.push(
      pth(
        d,
        p.line,
        e.style === "thick" ? 2.6 : 1.5,
        `${e.style === "dashed" ? ' stroke-dasharray="5 4"' : ""}${mk(e.arrowStart, "marker-start")}${mk(e.arrowEnd, "marker-end")}`,
      ),
    );
    if (e.label) parts.push(edgeBadge(labelX, labelY, e.label, p));
  }

  for (const node of nodes.values()) {
    const pos = layout.nodes.get(node.id);
    if (pos) parts.push(renderNode(node, pos, p));
  }
  return wrapSvg(id, layout.width, layout.height, parts.join(""), p);
}

function renderNode(node: FlowNode, pos: PositionedNode, p: Palette): string {
  const { x, y, width: w, height: h } = pos;
  const x0 = x - w / 2;
  const y0 = y - h / 2;
  const fill = esc(node.fill ?? p.nodeFill);
  const stroke = esc(node.stroke ?? p.nodeStroke);
  const color = esc(node.color ?? p.text);
  const poly = (pts: string) => `<polygon points="${pts}" fill="${fill}" stroke="${stroke}" stroke-width="1.5"/>`;
  let shape = "";

  if (node.shape === "round") shape = box(x0, y0, w, h, 9, fill, stroke);
  else if (node.shape === "stadium") shape = box(x0, y0, w, h, h / 2, fill, stroke);
  else if (node.shape === "diamond") shape = poly(`${n(x)},${n(y0)} ${n(x0 + w)},${n(y)} ${n(x)},${n(y0 + h)} ${n(x0)},${n(y)}`);
  else if (node.shape === "hex")
    shape = poly(`${n(x0 + 12)},${n(y0)} ${n(x0 + w - 12)},${n(y0)} ${n(x0 + w)},${n(y)} ${n(x0 + w - 12)},${n(y0 + h)} ${n(x0 + 12)},${n(y0 + h)} ${n(x0)},${n(y)}`);
  else if (node.shape === "circle" || node.shape === "doubleCircle")
    shape =
      `<circle cx="${n(x)}" cy="${n(y)}" r="${n(w / 2)}" fill="${fill}" stroke="${stroke}" stroke-width="1.5"/>` +
      (node.shape === "doubleCircle" ? `<circle cx="${n(x)}" cy="${n(y)}" r="${n(w / 2 - 4)}" fill="none" stroke="${stroke}" stroke-width="1.3"/>` : "");
  else if (node.shape === "subroutine")
    shape = box(x0, y0, w, h, 4, fill, stroke) + ln(x0 + 8, y0, x0 + 8, y0 + h, stroke, 1.3) + ln(x0 + w - 8, y0, x0 + w - 8, y0 + h, stroke, 1.3);
  else if (node.shape === "cylinder")
    shape = `<path d="M${n(x0)},${n(y0 + 7)} A${n(w / 2)},7 0 0,1 ${n(x0 + w)},${n(y0 + 7)} V${n(y0 + h - 7)} A${n(w / 2)},7 0 0,1 ${n(x0)},${n(y0 + h - 7)}Z" fill="${fill}" stroke="${stroke}" stroke-width="1.5"/><ellipse cx="${n(x)}" cy="${n(y0 + 7)}" rx="${n(w / 2)}" ry="7" fill="${fill}" stroke="${stroke}" stroke-width="1.5"/>`;
  else if (node.shape === "parallelogram")
    shape = poly(`${n(x0 + 11)},${n(y0)} ${n(x0 + w)},${n(y0)} ${n(x0 + w - 11)},${n(y0 + h)} ${n(x0)},${n(y0 + h)}`);
  else if (node.shape === "asymmetric")
    shape = poly(`${n(x0)},${n(y0)} ${n(x0 + w - 10)},${n(y0)} ${n(x0 + w)},${n(y)} ${n(x0 + w - 10)},${n(y0 + h)} ${n(x0)},${n(y0 + h)} ${n(x0 + 10)},${n(y)}`);
  else shape = box(x0, y0, w, h, 5, fill, stroke);

  return shape + textLines(measureLines(node.label, 13).lines, x, node.shape === "cylinder" ? y + 4 : y, color);
}
