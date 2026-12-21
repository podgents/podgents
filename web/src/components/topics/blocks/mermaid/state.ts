import { buildEdgePath, layoutGraph, type Direction } from "./layout";
import { box, edgeBadge, ln, measureLines, measureText, n, pth, sid, textLines, txt, wrapSvg, type Palette } from "./theme";

interface StateNode {
  id: string;
  label: string;
  kind: "normal" | "start" | "end" | "choice";
  desc: string[];
  parent?: string;
}

/** Renders Mermaid stateDiagram / stateDiagram-v2 with composite states and transitions. */
export function renderState(lines: string[], id: string, p: Palette): string | null {
  if (!/^stateDiagram(?:-v2)?\b/i.test((lines[0] ?? "").trim())) return null;

  let dir: Direction = "TD";
  const nodes = new Map<string, StateNode>();
  const edges: { from: string; to: string; label?: string }[] = [];
  const groups: { id: string; title: string; members: string[] }[] = [];
  const stack: typeof groups = [];
  let sc = 0;
  let ec = 0;

  const ensure = (rawId: string, src: boolean): string => {
    const parent = stack[stack.length - 1];
    if (rawId === "[*]") {
      const nid = src ? `__s${sc++}` : `__e${ec++}`;
      nodes.set(nid, { id: nid, label: "", kind: src ? "start" : "end", desc: [], parent: parent?.id });
      parent?.members.push(nid);
      return nid;
    }
    const cur = nodes.get(rawId);
    if (cur) {
      if (!cur.parent && parent) {
        cur.parent = parent.id;
        parent.members.push(rawId);
      }
      return rawId;
    }
    nodes.set(rawId, { id: rawId, label: rawId, kind: "normal", desc: [], parent: parent?.id });
    parent?.members.push(rawId);
    return rawId;
  };

  for (let i = 1; i < lines.length; i++) {
    const raw = (lines[i] ?? "").replace(/%%.*$/, "").trim();
    if (!raw || raw === "--" || /^(?:note\s+|end note$)/i.test(raw)) continue;
    const dm = /^direction\s+(TD|TB|BT|LR|RL)$/i.exec(raw);
    if (dm?.[1]) {
      dir = dm[1].toUpperCase() as Direction;
      continue;
    }
    if (raw === "}") {
      stack.pop();
      continue;
    }
    const cm = /^state\s+(?:"([^"]+)"\s+as\s+)?([A-Za-z0-9_.-]+)\s*\{$/i.exec(raw);
    if (cm?.[2]) {
      const g = { id: cm[2], title: cm[1] ?? cm[2], members: [] as string[] };
      groups.push(g);
      stack.push(g);
      continue;
    }
    const am = /^state\s+"([^"]+)"\s+as\s+([A-Za-z0-9_.-]+)(?:\s*<<(\w+)>>)?$/i.exec(raw);
    if (am?.[1] && am[2]) {
      const node = nodes.get(ensure(am[2], true))!;
      node.label = am[1];
      if (am[3]?.toLowerCase() === "choice") node.kind = "choice";
      continue;
    }
    const sm = /^state\s+([A-Za-z0-9_.-]+)\s*<<(\w+)>>$/i.exec(raw);
    if (sm?.[1] && sm[2]) {
      if (sm[2].toLowerCase() === "choice") nodes.get(ensure(sm[1], true))!.kind = "choice";
      continue;
    }
    const tm = /^(\[\*\]|[A-Za-z0-9_.-]+)\s*-->\s*(\[\*\]|[A-Za-z0-9_.-]+)(?:\s*:\s*(.+))?$/.exec(raw);
    if (tm?.[1] && tm[2]) {
      edges.push({ from: ensure(tm[1], true), to: ensure(tm[2], false), label: tm[3]?.trim() || undefined });
      continue;
    }
    const dsm = /^([A-Za-z0-9_.-]+)\s*:\s*(.+)$/.exec(raw);
    if (dsm?.[1] && dsm[2]) nodes.get(ensure(dsm[1], true))!.desc.push(dsm[2].trim());
  }
  if (!nodes.size) return null;

  const inputs = [...nodes.values()].map((node) => {
    if (node.kind === "start" || node.kind === "end") return { id: node.id, width: 22, height: 22 };
    if (node.kind === "choice") return { id: node.id, width: 32, height: 32 };
    const m = measureLines(node.label, 13);
    const dw = Math.max(0, ...node.desc.map((d) => measureText(d, 11.5)));
    return {
      id: node.id,
      width: Math.max(88, Math.max(m.width, dw) + 28),
      height: node.desc.length ? m.height + 20 + node.desc.length * 17 : Math.max(38, m.height + 18),
    };
  });

  const layout = layoutGraph(inputs, edges, dir, { padding: groups.length ? 44 : 28 });
  const s = sid(id);
  const parts: string[] = [];

  for (const g of groups) {
    const ms = g.members.map((m) => layout.nodes.get(m)).filter(Boolean);
    if (!ms.length) continue;
    const x0 = Math.min(...ms.map((v) => v!.x - v!.width / 2)) - 18;
    const x1 = Math.max(...ms.map((v) => v!.x + v!.width / 2)) + 18;
    const y0 = Math.min(...ms.map((v) => v!.y - v!.height / 2)) - 30;
    const y1 = Math.max(...ms.map((v) => v!.y + v!.height / 2)) + 16;
    parts.push(box(x0, y0, x1 - x0, y1 - y0, 12, p.clusterFill, p.clusterStroke, 1.3) + txt(x0 + 12, y0 + 17, g.title, p.textMuted, 12, ' font-weight="600"'));
  }

  const counts = new Map<string, number>();
  for (const e of edges) {
    const from = layout.nodes.get(e.from);
    const to = layout.nodes.get(e.to);
    if (!from || !to) continue;
    const k = `${e.from}->${e.to}`;
    const idx = counts.get(k) ?? 0;
    counts.set(k, idx + 1);
    const { d, labelX, labelY } = buildEdgePath(from, to, layout.horizontal, idx);
    parts.push(pth(d, p.line, 1.5, ` marker-end="url(#${s}-a)"`));
    if (e.label) parts.push(edgeBadge(labelX, labelY, e.label, p));
  }

  for (const node of nodes.values()) {
    const pos = layout.nodes.get(node.id);
    if (!pos) continue;
    if (node.kind === "start") parts.push(`<circle cx="${n(pos.x)}" cy="${n(pos.y)}" r="9" fill="${p.nodeStroke}"/>`);
    else if (node.kind === "end")
      parts.push(`<circle cx="${n(pos.x)}" cy="${n(pos.y)}" r="10" fill="none" stroke="${p.nodeStroke}" stroke-width="2"/><circle cx="${n(pos.x)}" cy="${n(pos.y)}" r="5.5" fill="${p.nodeStroke}"/>`);
    else if (node.kind === "choice")
      parts.push(`<polygon points="${n(pos.x)},${n(pos.y - 14)} ${n(pos.x + 14)},${n(pos.y)} ${n(pos.x)},${n(pos.y + 14)} ${n(pos.x - 14)},${n(pos.y)}" fill="${p.nodeFill}" stroke="${p.nodeStroke}" stroke-width="1.5"/>`);
    else {
      const x0 = pos.x - pos.width / 2;
      const y0 = pos.y - pos.height / 2;
      const m = measureLines(node.label, 13);
      if (!node.desc.length) {
        parts.push(box(x0, y0, pos.width, pos.height, 10, p.nodeFill, p.nodeStroke) + textLines(m.lines, pos.x, pos.y, p.text, 13, 600));
      } else {
        const hh = m.height + 14;
        parts.push(
          box(x0, y0, pos.width, pos.height, 10, p.nodeFill, p.nodeStroke) +
            textLines(m.lines, pos.x, y0 + hh / 2, p.text, 13, 600) +
            ln(x0, y0 + hh, x0 + pos.width, y0 + hh, p.clusterStroke, 1) +
            node.desc.map((d, i) => txt(x0 + 12, y0 + hh + 12 + i * 17, d, p.textMuted, 11.5)).join(""),
        );
      }
    }
  }
  return wrapSvg(id, layout.width, layout.height, parts.join(""), p);
}
