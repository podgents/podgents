import { box, colAt, esc, ln, measureText, n, txt, wrapSvg, type Palette } from "./theme";

/** Renders Mermaid pie charts with slice percentages and a side legend. */
export function renderPie(lines: string[], id: string, p: Palette): string | null {
  const first = lines[0] ?? "";
  const head = /^pie(?:\s+showData)?(?:\s+title\s+(.+))?$/i.exec(first.trim());
  if (!head) return null;

  let title = head[1]?.trim() ?? "";
  const showData = /\bshowData\b/i.test(first);
  const slices: { label: string; value: number }[] = [];

  for (let i = 1; i < lines.length; i++) {
    const raw = (lines[i] ?? "").replace(/%%.*$/, "").trim();
    if (!raw) continue;
    const tm = /^title\s+(.+)$/i.exec(raw);
    if (tm?.[1]) {
      title = tm[1].trim();
      continue;
    }
    const im = /^"([^"]+)"\s*:\s*([0-9]+(?:\.[0-9]+)?)$/.exec(raw);
    if (im?.[1] && im[2] && Number(im[2]) > 0) slices.push({ label: im[1], value: Number(im[2]) });
  }
  if (!slices.length) return null;

  const total = slices.reduce((s, it) => s + it.value, 0);
  const r = 96;
  const cx = 132;
  const cy = (title ? 46 : 22) + r;
  const lx = cx + r + 38;
  const maxW = Math.max(90, ...slices.map((s) => measureText(`${s.label} (${showData ? s.value : "100%"})`, 12.5)));

  const parts: string[] = title ? [txt((lx + maxW + 24) / 2, 24, title, p.text, 14, ' text-anchor="middle" font-weight="700"')] : [];
  let angle = -Math.PI / 2;
  slices.forEach((s, i) => {
    const frac = s.value / total;
    const span = frac * Math.PI * 2;
    const col = colAt(p, i);
    if (slices.length === 1) parts.push(`<circle cx="${cx}" cy="${cy}" r="${r}" fill="${col}" stroke="${p.surface}" stroke-width="2"/>`);
    else
      parts.push(
        `<path d="M${cx},${cy} L${n(cx + r * Math.cos(angle))},${n(cy + r * Math.sin(angle))} A${r},${r} 0 ${span > Math.PI ? 1 : 0},1 ${n(cx + r * Math.cos(angle + span))},${n(cy + r * Math.sin(angle + span))}Z" fill="${col}" stroke="${p.surface}" stroke-width="2"/>`,
      );
    if (frac >= 0.06) {
      const mid = angle + span / 2;
      parts.push(txt(cx + r * 0.62 * Math.cos(mid), cy + r * 0.62 * Math.sin(mid), `${Math.round(frac * 100)}%`, "#fff", 11.5, ' text-anchor="middle" dominant-baseline="central" font-weight="700"'));
    }
    angle += span;
    const ly = cy - ((slices.length - 1) * 24) / 2 + i * 24;
    const suf = showData ? `${s.value} (${Math.round(frac * 100)}%)` : `${Math.round(frac * 100)}%`;
    parts.push(
      box(lx, ly - 6, 12, 12, 3, col),
      `<text x="${lx + 18}" y="${n(ly)}" dominant-baseline="central" font-size="12.5" fill="${p.text}">${esc(s.label)} <tspan fill="${p.textMuted}">${esc(suf)}</tspan></text>`,
    );
  });
  return wrapSvg(id, lx + maxW + 40, Math.max(cy + r + 24, cy + (slices.length * 24) / 2 + 24), parts.join(""), p);
}

/** Renders Mermaid Gantt schedules with date ticks, task bars, and milestones. */
export function renderGantt(lines: string[], id: string, p: Palette): string | null {
  if (!/^gantt\b/i.test((lines[0] ?? "").trim())) return null;

  let title = "";
  const tasks: { label: string; start: number; end: number; status: string }[] = [];
  const ends = new Map<string, number>();
  const dayMs = 86_400_000;
  let curDay = 0;
  let origin: number | null = null;

  for (let i = 1; i < lines.length; i++) {
    const raw = (lines[i] ?? "").replace(/%%.*$/, "").trim();
    if (!raw || /^(dateFormat|axisFormat|excludes|tickInterval|todayMarker|section)\b/i.test(raw)) continue;
    const tm = /^title\s+(.+)$/i.exec(raw);
    if (tm?.[1]) {
      title = tm[1].trim();
      continue;
    }
    const ci = raw.indexOf(":");
    if (ci === -1) continue;
    let status = "normal";
    let tid: string | undefined;
    let start: number | null = null;
    let end: number | null = null;
    let dur: number | null = null;
    for (const tok of raw.slice(ci + 1).split(",").map((s) => s.trim()).filter(Boolean)) {
      const low = tok.toLowerCase();
      if (low === "done" || low === "active" || low === "crit" || low === "milestone") status = low;
      else if (/^after\s+/i.test(tok)) start = ends.get(tok.replace(/^after\s+/i, "").trim()) ?? curDay;
      else if (/^\d{4}-\d{1,2}-\d{1,2}$/.test(tok)) {
        const [yy, mm, dd] = tok.split("-").map(Number);
        const ms = Date.UTC(yy ?? 2026, (mm ?? 1) - 1, dd ?? 1);
        origin ??= ms;
        const d = (ms - origin) / dayMs;
        if (start === null) start = d;
        else end = d;
      } else {
        const dm = /^(\d+(?:\.\d+)?)\s*(d|w|h)$/i.exec(tok);
        if (dm?.[1] && dm[2]) dur = dm[2].toLowerCase() === "w" ? Number(dm[1]) * 7 : dm[2].toLowerCase() === "h" ? Math.max(0.25, Number(dm[1]) / 24) : Number(dm[1]);
        else if (!tid && /^[A-Za-z0-9_.-]+$/.test(tok)) tid = tok;
      }
    }
    const s = start ?? curDay;
    const e = end !== null ? Math.max(s + 0.5, end) : s + (dur ?? (status === "milestone" ? 0.5 : 3));
    curDay = e;
    if (tid) ends.set(tid, e);
    tasks.push({ label: raw.slice(0, ci).trim(), start: s, end: e, status });
  }
  if (!tasks.length) return null;

  const minD = Math.min(...tasks.map((t) => t.start));
  const maxD = Math.max(...tasks.map((t) => t.end), minD + 1);
  const labelW = Math.min(200, Math.max(120, ...tasks.map((t) => measureText(t.label, 12) + 24)));
  const topY = title ? 54 : 30;
  const rowH = 30;
  const totalW = labelW + 492;
  const totalH = topY + tasks.length * rowH + 24;
  const sx = (d: number) => labelW + ((d - minD) / (maxD - minD)) * 460;
  const svg: string[] = title ? [txt(totalW / 2, 22, title, p.text, 14, ' text-anchor="middle" font-weight="700"')] : [];

  for (let i = 0; i <= 5; i++) {
    const d = minD + ((maxD - minD) * i) / 5;
    const x = sx(d);
    const ts = origin !== null ? origin + d * dayMs : Number.NaN;
    const lbl = Number.isFinite(ts) && Math.abs(ts) <= 8.64e15 ? new Date(ts).toISOString().slice(5, 10) : `D${Math.round(d)}`;
    svg.push(ln(x, topY, x, totalH - 16, p.clusterStroke, 1, ' stroke-opacity=".4" stroke-dasharray="3 3"'), txt(x, topY - 8, lbl, p.textMuted, 10.5, ' text-anchor="middle"'));
  }

  tasks.forEach((t, i) => {
    const y = topY + i * rowH;
    const fill = t.status === "crit" ? colAt(p, 4) : t.status === "active" ? colAt(p, 1) : t.status === "done" ? p.clusterStroke : p.accent;
    const x1 = sx(t.start);
    const x2 = sx(t.end);
    svg.push(
      (i % 2 ? box(12, y, totalW - 24, rowH, 4, p.surfaceAlt) : "") +
        txt(labelW - 12, y + rowH / 2, t.label, p.text, 12, ' text-anchor="end" dominant-baseline="central"') +
        (t.status === "milestone"
          ? `<polygon points="${n(x1)},${y + 8} ${n(x1 + 7)},${y + 15} ${n(x1)},${y + 22} ${n(x1 - 7)},${y + 15}" fill="${fill}"/>`
          : box(x1, y + 6, Math.max(10, x2 - x1), rowH - 12, 5, fill)),
    );
  });
  return wrapSvg(id, totalW, totalH, svg.join(""), p);
}
