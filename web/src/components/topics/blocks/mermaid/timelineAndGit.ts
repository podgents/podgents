import { box, colAt, ln, measureText, n, pth, txt, wrapSvg, type Palette } from "./theme";

/** Renders Mermaid gitGraph branch lanes, commits, merges, and tags. */
export function renderGitGraph(lines: string[], id: string, p: Palette): string | null {
  if (!/^gitGraph\b/i.test((lines[0] ?? "").trim())) return null;

  const branches = ["main"];
  const heads = new Map<string, number>();
  const commits: { id: string; branch: string; tag?: string; parents: number[]; hi: boolean }[] = [];
  let cur = "main";
  const cleanName = (s: string) => s.replace(/^"(.*)"$/, "$1");

  for (let i = 1; i < lines.length; i++) {
    const raw = (lines[i] ?? "").replace(/%%.*$/, "").trim();
    if (!raw) continue;
    const bm = /^(branch|checkout|switch)\s+([^\s]+)$/i.exec(raw);
    if (bm?.[1] && bm[2]) {
      const name = cleanName(bm[2]);
      if (!branches.includes(name)) branches.push(name);
      if (bm[1].toLowerCase() === "branch" && heads.has(cur)) heads.set(name, heads.get(cur)!);
      cur = name;
      continue;
    }
    const mm = /^merge\s+([^\s]+)(.*)$/i.exec(raw);
    if (mm?.[1]) {
      const src = cleanName(mm[1]);
      const rest = mm[2] ?? "";
      const parents = [heads.get(cur), heads.get(src)].filter((v): v is number => v !== undefined);
      const idx = commits.length;
      commits.push({ id: /id:\s*"([^"]+)"/.exec(rest)?.[1] ?? `m${idx + 1}`, branch: cur, tag: /tag:\s*"([^"]+)"/.exec(rest)?.[1], parents, hi: false });
      heads.set(cur, idx);
      continue;
    }
    if (/^(?:commit|cherry-pick)\b/i.test(raw)) {
      const idx = commits.length;
      commits.push({
        id: /id:\s*"([^"]+)"/.exec(raw)?.[1] ?? `c${idx + 1}`,
        branch: cur,
        tag: /tag:\s*"([^"]+)"/.exec(raw)?.[1],
        parents: heads.has(cur) ? [heads.get(cur)!] : [],
        hi: /type:\s*HIGHLIGHT/i.test(raw),
      });
      heads.set(cur, idx);
    }
  }
  if (!commits.length) return null;

  const leftPad = Math.max(96, ...branches.map((b) => measureText(b, 12) + 34));
  const laneOf = new Map(branches.map((b, i) => [b, i]));
  const px = (i: number) => leftPad + i * 68;
  const py = (b: string) => 38 + (laneOf.get(b) ?? 0) * 44;
  const col = (b: string) => colAt(p, laneOf.get(b) ?? 0);

  const parts: string[] = [];
  branches.forEach((b, i) => {
    const y = 38 + i * 44;
    const c = colAt(p, i);
    const bw = measureText(b, 11.5) + 18;
    parts.push(
      ln(leftPad - 12, y, px(commits.length - 1) + 20, y, c, 2, ' stroke-opacity=".22" stroke-dasharray="4 4"') +
        box(14, y - 11, bw, 22, 11, c) +
        txt(14 + bw / 2, y, b, "#fff", 11.5, ' text-anchor="middle" dominant-baseline="central" font-weight="600"'),
    );
  });

  commits.forEach((c, i) => {
    const x2 = px(i);
    const y2 = py(c.branch);
    for (const pi of c.parents) {
      const pr = commits[pi];
      if (!pr) continue;
      const x1 = px(pi);
      const y1 = py(pr.branch);
      const st = col(pr.branch === c.branch ? c.branch : pr.branch);
      parts.push(y1 === y2 ? ln(x1, y1, x2, y2, st, 2.4) : pth(`M${x1},${y1} C${(x1 + x2) / 2},${y1} ${(x1 + x2) / 2},${y2} ${x2},${y2}`, st, 2.2));
    }
  });

  commits.forEach((c, i) => {
    const x = px(i);
    const y = py(c.branch);
    const cl = col(c.branch);
    parts.push(
      `<circle cx="${x}" cy="${y}" r="${c.hi ? 8.5 : 7}" fill="${c.hi ? p.surface : cl}" stroke="${cl}" stroke-width="${c.hi ? 3 : 2}"/>` +
        txt(x, y + 18, c.id, p.textMuted, 10.5, ' text-anchor="middle"'),
    );
    if (c.tag) {
      const tw = measureText(c.tag, 10) + 12;
      parts.push(box(x - tw / 2, y - 28, tw, 17, 4, p.noteFill, p.noteStroke, 1) + txt(x, y - 19.5, c.tag, p.text, 10, ' text-anchor="middle" dominant-baseline="central" font-weight="600"'));
    }
  });
  return wrapSvg(id, px(commits.length - 1) + 48, 56 + branches.length * 44, parts.join(""), p);
}

interface MindNode {
  label: string;
  depth: number;
  children: MindNode[];
  x: number;
  y: number;
  w: number;
  h: number;
}

/** Renders indentation-based Mermaid mindmaps as a balanced horizontal tree. */
export function renderMindmap(lines: string[], id: string, p: Palette): string | null {
  if (!/^mindmap\b/i.test((lines[0] ?? "").trim())) return null;

  const stack: { indent: number; node: MindNode }[] = [];
  let root: MindNode | null = null;
  for (let i = 1; i < lines.length; i++) {
    const raw = (lines[i] ?? "").replace(/%%.*$/, "");
    if (!raw.trim()) continue;
    const indent = raw.search(/\S/);
    const clean = raw.trim().replace(/^(?:root)?(?:\(\(|\(\[|\{\{|\[|\()/, "").replace(/(?:\)\)|\]\)|\}\}|\]|\))$/, "").trim();
    if (!clean) continue;
    while (stack.length && (stack[stack.length - 1]?.indent ?? 0) >= indent) stack.pop();
    const depth = stack.length;
    const node: MindNode = { label: clean, depth, children: [], x: 0, y: 0, w: Math.max(78, measureText(clean, depth ? 12.5 : 13.5) + 26), h: depth ? 30 : 38 };
    if (!root) root = node;
    else stack[stack.length - 1]?.node.children.push(node);
    stack.push({ indent, node });
  }
  if (!root) return null;

  let leafY = 28;
  let maxX = 0;
  const place = (node: MindNode, x: number): number => {
    node.x = x;
    maxX = Math.max(maxX, x + node.w);
    if (!node.children.length) {
      node.y = leafY + node.h / 2;
      leafY += node.h + 14;
      return node.y;
    }
    const ys = node.children.map((ch) => place(ch, x + node.w + 44));
    return (node.y = ((ys[0] ?? 0) + (ys[ys.length - 1] ?? 0)) / 2);
  };
  place(root, 24);

  const parts: string[] = [];
  const draw = (node: MindNode, bc: string) => {
    node.children.forEach((ch, idx) => {
      const col = node.depth === 0 ? colAt(p, idx) : bc;
      const x1 = node.x + node.w;
      parts.push(pth(`M${n(x1)},${n(node.y)} C${n((x1 + ch.x) / 2)},${n(node.y)} ${n((x1 + ch.x) / 2)},${n(ch.y)} ${n(ch.x)},${n(ch.y)}`, col, 1.8));
      draw(ch, col);
    });
    const isRoot = node.depth === 0;
    parts.push(
      box(node.x, node.y - node.h / 2, node.w, node.h, isRoot ? 19 : 8, isRoot ? p.accent : p.nodeFill, isRoot ? p.accent : bc, 1.6) +
        txt(node.x + node.w / 2, node.y, node.label, isRoot ? "#fff" : p.text, isRoot ? 13.5 : 12.5, ` text-anchor="middle" dominant-baseline="central" font-weight="${isRoot ? 700 : 500}"`),
    );
  };
  draw(root, p.accent);
  return wrapSvg(id, maxX + 28, leafY + 18, parts.join(""), p);
}

/** Renders Mermaid timelines along a horizontal milestone spine. */
export function renderTimeline(lines: string[], id: string, p: Palette): string | null {
  if (!/^timeline\b/i.test((lines[0] ?? "").trim())) return null;

  let title = "";
  const items: { period: string; events: string[] }[] = [];
  for (let i = 1; i < lines.length; i++) {
    const raw = (lines[i] ?? "").replace(/%%.*$/, "").trim();
    if (!raw || /^section\s+/i.test(raw)) continue;
    const tm = /^title\s+(.+)$/i.exec(raw);
    if (tm?.[1]) {
      title = tm[1].trim();
      continue;
    }
    if (raw.startsWith(":") && items.length) items[items.length - 1]?.events.push(raw.slice(1).trim());
    else {
      const segs = raw.split(":").map((s) => s.trim()).filter(Boolean);
      if (segs[0]) items.push({ period: segs[0], events: segs.slice(1) });
    }
  }
  if (!items.length) return null;

  const colW = 152;
  const spineY = title ? 76 : 52;
  const totalW = 56 + items.length * colW + Math.max(0, items.length - 1) * 22;
  const parts: string[] = [
    ...(title ? [txt(totalW / 2, 24, title, p.text, 14, ' text-anchor="middle" font-weight="700"')] : []),
    ln(28 + colW / 2, spineY, 28 + (items.length - 1) * (colW + 22) + colW / 2, spineY, p.line, 2.2),
  ];

  let maxH = spineY + 46;
  items.forEach((it, idx) => {
    const x = 28 + idx * (colW + 22);
    const cx = x + colW / 2;
    const col = colAt(p, idx);
    parts.push(
      `<circle cx="${cx}" cy="${spineY}" r="7" fill="${col}" stroke="${p.surface}" stroke-width="2"/>` +
        box(x, spineY - 34, colW, 24, 7, p.accentSoft, col, 1.2) +
        txt(cx, spineY - 22, it.period, p.text, 12, ' text-anchor="middle" dominant-baseline="central" font-weight="700"'),
    );
    it.events.forEach((ev, ei) => {
      const ey = spineY + 20 + ei * 36;
      parts.push(box(x, ey, colW, 28, 6, p.nodeFill, p.clusterStroke, 1) + txt(cx, ey + 14, ev, p.text, 11.5, ' text-anchor="middle" dominant-baseline="central"'));
      maxH = Math.max(maxH, ey + 44);
    });
  });
  return wrapSvg(id, totalW, maxH, parts.join(""), p);
}
