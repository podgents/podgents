import { buildEdgePath, layoutGraph, type Direction } from "./layout";
import { box, edgeBadge, ln, measureText, n, pth, sid, txt, wrapSvg, type Palette } from "./theme";

interface UmlClass {
  id: string;
  stereo?: string;
  fields: string[];
  methods: string[];
}

const CLASS_REL_RE =
  /^([A-Za-z0-9_.-]+)(?:\s+"[^"]*")?\s*(<\|\.\.|<\|\-\-|\.\.\|>|\-\-\|>|\*--|--\*|o--|--o|<--|-->|<\.\.|\.\.>|<\.\.\.|\.\.\.|--|\.\.)\s*(?:"[^"]*"\s+)?([A-Za-z0-9_.-]+)(?:\s*:\s*(.+))?$/;

const headerCap = (x0: number, y0: number, w: number, h: number, fill: string) =>
  `<path d="M${n(x0)},${n(y0 + h)} V${n(y0 + 7)} Q${n(x0)},${n(y0)} ${n(x0 + 7)},${n(y0)} H${n(x0 + w - 7)} Q${n(x0 + w)},${n(y0)} ${n(x0 + w)},${n(y0 + 7)} V${n(y0 + h)}Z" fill="${fill}"/>`;

/** Renders Mermaid classDiagram UML boxes and relationships. */
export function renderClassDiagram(lines: string[], id: string, p: Palette): string | null {
  if (!/^classDiagram\b/i.test((lines[0] ?? "").trim())) return null;

  let dir: Direction = "TD";
  const classes = new Map<string, UmlClass>();
  const rels: { from: string; to: string; op: string; label?: string }[] = [];
  let cur: UmlClass | null = null;

  const ensure = (name: string) => {
    let c = classes.get(name);
    if (!c) classes.set(name, (c = { id: name, fields: [], methods: [] }));
    return c;
  };
  const addMember = (c: UmlClass, raw: string) => {
    const m = raw.trim();
    if (!m) return;
    const st = /^<<(.+)>>$/.exec(m);
    if (st?.[1]) c.stereo = st[1].trim();
    else (m.includes("(") ? c.methods : c.fields).push(m);
  };

  for (let i = 1; i < lines.length; i++) {
    const raw = (lines[i] ?? "").replace(/%%.*$/, "").trim();
    if (!raw) continue;
    if (cur) {
      if (raw === "}") cur = null;
      else addMember(cur, raw);
      continue;
    }
    const dm = /^direction\s+(TD|TB|BT|LR|RL)$/i.exec(raw);
    if (dm?.[1]) {
      dir = dm[1].toUpperCase() as Direction;
      continue;
    }
    if (/^note\s+/i.test(raw)) continue;
    const bs = /^class\s+([A-Za-z0-9_.-]+)(?:\s*~[^~]*~)?\s*\{$/i.exec(raw);
    if (bs?.[1]) {
      cur = ensure(bs[1]);
      continue;
    }
    const sc = /^class\s+([A-Za-z0-9_.-]+)$/i.exec(raw);
    if (sc?.[1]) {
      ensure(sc[1]);
      continue;
    }
    const si = /^<<([^>]+)>>\s+([A-Za-z0-9_.-]+)$/.exec(raw);
    if (si?.[1] && si[2]) {
      ensure(si[2]).stereo = si[1].trim();
      continue;
    }
    const rm = CLASS_REL_RE.exec(raw);
    if (rm?.[1] && rm[2] && rm[3]) {
      ensure(rm[1]);
      ensure(rm[3]);
      rels.push({ from: rm[1], to: rm[3], op: rm[2], label: rm[4]?.trim() || undefined });
      continue;
    }
    const ml = /^([A-Za-z0-9_.-]+)\s*:\s*(.+)$/.exec(raw);
    if (ml?.[1] && ml[2]) addMember(ensure(ml[1]), ml[2]);
  }
  if (!classes.size) return null;

  const rowH = 18;
  const inputs = [...classes.values()].map((c) => {
    const hw = Math.max(measureText(c.id, 13), c.stereo ? measureText(`«${c.stereo}»`, 11) : 0);
    const mw = Math.max(0, ...[...c.fields, ...c.methods].map((m) => measureText(m, 11.5)));
    return {
      id: c.id,
      width: Math.max(120, Math.max(hw, mw) + 26),
      height: (c.stereo ? 42 : 30) + (c.fields.length ? c.fields.length * rowH + 12 : 0) + (c.methods.length ? c.methods.length * rowH + 12 : 0),
    };
  });

  const layout = layoutGraph(inputs, rels, dir, { rankGap: 62, nodeGap: 36, padding: 28 });
  const s = sid(id);
  const parts: string[] = [];

  const mkFor = (op: string, start: boolean) => {
    const k = start
      ? op.startsWith("<|") ? "ah" : op.startsWith("*") ? "df" : op.startsWith("o") ? "do" : op.startsWith("<") ? "ao" : ""
      : op.endsWith("|>") ? "ah" : op.endsWith("*") ? "df" : op.endsWith("o") ? "do" : op.endsWith(">") ? "ao" : "";
    return k ? ` marker-${start ? "start" : "end"}="url(#${s}-${k})"` : "";
  };

  for (const r of rels) {
    const from = layout.nodes.get(r.from);
    const to = layout.nodes.get(r.to);
    if (!from || !to) continue;
    const { d, labelX, labelY } = buildEdgePath(from, to, layout.horizontal);
    parts.push(pth(d, p.line, 1.5, `${r.op.includes("..") ? ' stroke-dasharray="5 4"' : ""}${mkFor(r.op, true)}${mkFor(r.op, false)}`));
    if (r.label) parts.push(edgeBadge(labelX, labelY, r.label, p, 11));
  }

  for (const c of classes.values()) {
    const pos = layout.nodes.get(c.id);
    if (!pos) continue;
    const x0 = pos.x - pos.width / 2;
    const y0 = pos.y - pos.height / 2;
    const hh = c.stereo ? 42 : 30;
    let g = box(x0, y0, pos.width, pos.height, 7, p.nodeFill, p.nodeStroke) + headerCap(x0, y0, pos.width, hh, p.accentSoft);
    g += c.stereo
      ? txt(pos.x, y0 + 13, `«${c.stereo}»`, p.textMuted, 10.5, ' text-anchor="middle" font-style="italic"') +
        txt(pos.x, y0 + 30, c.id, p.text, 13, ' text-anchor="middle" font-weight="700"')
      : txt(pos.x, y0 + hh / 2, c.id, p.text, 13, ' text-anchor="middle" dominant-baseline="central" font-weight="700"');
    let cy = y0 + hh;
    for (const group of [c.fields, c.methods]) {
      if (!group.length) continue;
      g += ln(x0, cy, x0 + pos.width, cy, p.clusterStroke, 1);
      group.forEach((m, i) => (g += txt(x0 + 11, cy + 14 + i * rowH, m, p.text, 11.5, ' font-family="ui-monospace,monospace"')));
      cy += group.length * rowH + 12;
    }
    parts.push(g);
  }
  return wrapSvg(id, layout.width, layout.height, parts.join(""), p);
}

/** Renders Mermaid erDiagram entities, typed attributes, and crow's-foot relations. */
export function renderErDiagram(lines: string[], id: string, p: Palette): string | null {
  if (!/^erDiagram\b/i.test((lines[0] ?? "").trim())) return null;

  const entities = new Map<string, { id: string; attrs: { type: string; name: string; key?: string }[] }>();
  const rels: { from: string; to: string; left: string; right: string; dash: boolean; label: string }[] = [];
  let active: { id: string; attrs: { type: string; name: string; key?: string }[] } | null = null;
  const ensure = (name: string) => {
    let e = entities.get(name);
    if (!e) entities.set(name, (e = { id: name, attrs: [] }));
    return e;
  };

  for (let i = 1; i < lines.length; i++) {
    const raw = (lines[i] ?? "").replace(/%%.*$/, "").trim();
    if (!raw) continue;
    if (active) {
      if (raw === "}") active = null;
      else {
        const am = /^([^\s]+)\s+([^\s]+)(?:\s+(PK|FK|UK))?/.exec(raw);
        if (am?.[1] && am[2]) active.attrs.push({ type: am[1], name: am[2], key: am[3] });
      }
      continue;
    }
    const bs = /^([A-Za-z0-9_-]+)\s*\{$/.exec(raw);
    if (bs?.[1]) {
      active = ensure(bs[1]);
      continue;
    }
    const rm = /^([A-Za-z0-9_-]+)\s+([|}o]{1,2})(--|\.\.)([|{o]{1,2})\s+([A-Za-z0-9_-]+)\s*:\s*(.*)$/.exec(raw);
    if (rm?.[1] && rm[2] && rm[3] && rm[4] && rm[5]) {
      ensure(rm[1]);
      ensure(rm[5]);
      rels.push({ from: rm[1], to: rm[5], left: rm[2], dash: rm[3] === "..", right: rm[4], label: (rm[6] ?? "").replace(/^"(.*)"$/, "$1").trim() });
    }
  }
  if (!entities.size) return null;

  const rowH = 20;
  const inputs = [...entities.values()].map((e) => ({
    id: e.id,
    width: Math.max(124, measureText(e.id, 13) + 28, ...e.attrs.map((a) => measureText(`${a.type} ${a.name} ${a.key ?? ""}`, 11.5) + 42)),
    height: 32 + (e.attrs.length ? e.attrs.length * rowH + 8 : 0),
  }));

  const layout = layoutGraph(inputs, rels, "LR", { rankGap: 88, nodeGap: 36, padding: 28 });
  const parts: string[] = [];
  for (const r of rels) {
    const from = layout.nodes.get(r.from);
    const to = layout.nodes.get(r.to);
    if (!from || !to) continue;
    const { d, labelX, labelY } = buildEdgePath(from, to, layout.horizontal);
    parts.push(pth(d, p.line, 1.5, r.dash ? ' stroke-dasharray="5 4"' : "") + edgeBadge(labelX, labelY, `${r.left} ${r.label} ${r.right}`.trim(), p, 11));
  }

  for (const e of entities.values()) {
    const pos = layout.nodes.get(e.id);
    if (!pos) continue;
    const x0 = pos.x - pos.width / 2;
    const y0 = pos.y - pos.height / 2;
    const rows = e.attrs
      .map((a, idx) => {
        const ry = y0 + 32 + idx * rowH;
        const cy = ry + rowH / 2;
        return (
          (idx % 2 ? box(x0 + 1, ry, pos.width - 2, rowH, 0, p.surfaceAlt) : "") +
          txt(x0 + 10, cy, a.type, p.textMuted, 11.5, ' dominant-baseline="central"') +
          txt(x0 + 14 + measureText(a.type, 11.5), cy, a.name, p.text, 11.5, ' dominant-baseline="central" font-weight="500"') +
          (a.key ? txt(x0 + pos.width - 10, cy, a.key, p.accent, 10, ' text-anchor="end" dominant-baseline="central" font-weight="700"') : "")
        );
      })
      .join("");
    parts.push(
      box(x0, y0, pos.width, pos.height, 7, p.nodeFill, p.nodeStroke) +
        headerCap(x0, y0, pos.width, 32, p.accentSoft) +
        txt(pos.x, y0 + 16, e.id, p.text, 12.5, ' text-anchor="middle" dominant-baseline="central" font-weight="700"') +
        rows,
    );
  }
  return wrapSvg(id, layout.width, layout.height, parts.join(""), p);
}
