import { box, ln, measureLines, measureText, n, pth, sid, textLines, txt, wrapSvg, type Palette } from "./theme";

interface Participant {
  id: string;
  label: string;
  actor: boolean;
}

type SeqEvent =
  | { k: "m"; from: string; to: string; label: string; dash: boolean; arrow: "a" | "ao" | "ax"; idx?: number }
  | { k: "n"; place: "left" | "right" | "over"; actors: string[]; text: string }
  | { k: "bs"; kw: string; label: string }
  | { k: "bd"; label: string }
  | { k: "be" };

const MSG_RE = /^([A-Za-z0-9_.]+(?:-[A-Za-z0-9_.]+)*)\s*(-->>|->>|-->|->|--x|-x|--\)|-\))[+-]?\s*([A-Za-z0-9_.]+(?:-[A-Za-z0-9_.]+)*)\s*:\s*(.*)$/;

/** Renders Mermaid sequenceDiagram participants, messages, notes, and alt/loop/opt blocks. */
export function renderSequence(lines: string[], id: string, p: Palette): string | null {
  if (!/^sequenceDiagram\b/i.test((lines[0] ?? "").trim())) return null;

  const list: Participant[] = [];
  const pMap = new Map<string, Participant>();
  const events: SeqEvent[] = [];
  let auto = false;
  let seq = 0;

  const ensure = (pid: string, label?: string, actor = false) => {
    const cur = pMap.get(pid);
    if (cur) {
      if (label) cur.label = label;
      if (actor) cur.actor = true;
      return;
    }
    const entry = { id: pid, label: label ?? pid, actor };
    pMap.set(pid, entry);
    list.push(entry);
  };

  for (let i = 1; i < lines.length; i++) {
    const raw = (lines[i] ?? "").replace(/%%.*$/, "").trim();
    if (!raw || /^(activate|deactivate)\s+/i.test(raw)) continue;
    if (/^autonumber$/i.test(raw)) {
      auto = true;
      continue;
    }
    const pm = /^(participant|actor)\s+([A-Za-z0-9_.-]+)(?:\s+as\s+(.+))?$/i.exec(raw);
    if (pm?.[1] && pm[2]) {
      ensure(pm[2], pm[3]?.trim(), pm[1].toLowerCase() === "actor");
      continue;
    }
    const nm = /^Note\s+(left of|right of|over)\s+([^:]+):\s*(.*)$/i.exec(raw);
    if (nm?.[1] && nm[2]) {
      const actors = nm[2].split(",").map((s) => s.trim()).filter(Boolean);
      actors.forEach((a) => ensure(a));
      const pl = nm[1].toLowerCase();
      events.push({ k: "n", place: pl.startsWith("l") ? "left" : pl.startsWith("r") ? "right" : "over", actors, text: (nm[3] ?? "").trim() });
      continue;
    }
    const bs = /^(alt|loop|opt|par|critical|break|rect)\b\s*(.*)$/i.exec(raw);
    if (bs?.[1]) {
      events.push({ k: "bs", kw: bs[1].toLowerCase(), label: (bs[2] ?? "").trim() });
      continue;
    }
    const bd = /^(?:else|and|option)\b\s*(.*)$/i.exec(raw);
    if (bd) {
      events.push({ k: "bd", label: (bd[1] ?? "").trim() });
      continue;
    }
    if (/^end$/i.test(raw)) {
      events.push({ k: "be" });
      continue;
    }
    const mm = MSG_RE.exec(raw);
    if (mm?.[1] && mm[2] && mm[3]) {
      ensure(mm[1]);
      ensure(mm[3]);
      seq++;
      events.push({
        k: "m",
        from: mm[1],
        to: mm[3],
        label: (mm[4] ?? "").trim(),
        dash: mm[2].startsWith("--"),
        arrow: mm[2].endsWith("x") ? "ax" : mm[2].endsWith(">>") ? "a" : "ao",
        idx: auto ? seq : undefined,
      });
    }
  }
  if (!list.length) return null;

  const boxH = 40;
  const widths = list.map((it) => Math.max(106, measureLines(it.label, 12.5).width + 28));
  const xs: number[] = [];
  let cur = 36;
  widths.forEach((w) => {
    xs.push(cur + w / 2);
    cur += w + 44;
  });

  const idxOf = new Map(list.map((it, i) => [it.id, i]));
  for (const ev of events) {
    if (ev.k !== "m" || ev.from === ev.to) continue;
    const lo = Math.min(idxOf.get(ev.from) ?? 0, idxOf.get(ev.to) ?? 0);
    const hi = Math.max(idxOf.get(ev.from) ?? 0, idxOf.get(ev.to) ?? 0);
    const need = measureText(ev.label, 12) + 36;
    const span = (xs[hi] ?? 0) - (xs[lo] ?? 0);
    if (need > span) for (let k = hi; k < xs.length; k++) xs[k] = (xs[k] ?? 0) + (need - span);
  }

  const s = sid(id);
  let y = 88;
  const body: string[] = [];
  const blocks: { kw: string; label: string; y0: number; depth: number; divs: { y: number; label: string }[] }[] = [];

  for (const ev of events) {
    if (ev.k === "bs") {
      blocks.push({ kw: ev.kw, label: ev.label, y0: y, depth: blocks.length, divs: [] });
      y += 28;
    } else if (ev.k === "bd") {
      blocks[blocks.length - 1]?.divs.push({ y, label: ev.label });
      y += 24;
    } else if (ev.k === "be") {
      const done = blocks.pop();
      if (!done) continue;
      const pad = 16 - Math.min(done.depth * 4, 12);
      const x0 = Math.max(12, (xs[0] ?? 0) - (widths[0] ?? 106) / 2 - pad);
      const x1 = (xs[xs.length - 1] ?? 0) + (widths[widths.length - 1] ?? 106) / 2 + pad;
      const tw = Math.max(46, measureText(done.kw, 11) + 18);
      let g =
        box(x0, done.y0, x1 - x0, y - done.y0 + 10, 6, p.clusterFill, p.clusterStroke, 1.2) +
        `<path d="M${n(x0)},${n(done.y0)} H${n(x0 + tw)} L${n(x0 + tw - 6)},${n(done.y0 + 20)} H${n(x0)}Z" fill="${p.accentSoft}" stroke="${p.clusterStroke}"/>` +
        txt(x0 + 8, done.y0 + 10.5, done.kw, p.text, 11, ' dominant-baseline="central" font-weight="600"');
      if (done.label) g += txt(x0 + tw + 8, done.y0 + 10.5, `[${done.label}]`, p.textMuted, 11, ' dominant-baseline="central"');
      for (const d of done.divs) {
        g += ln(x0, d.y, x1, d.y, p.clusterStroke, 1.1, ' stroke-dasharray="4 3"');
        if (d.label) g += txt(x0 + 10, d.y + 12, `[${d.label}]`, p.textMuted, 11, ' dominant-baseline="central"');
      }
      body.unshift(g);
      y += 18;
    } else if (ev.k === "n") {
      const m = measureLines(ev.text, 11.5);
      let nw = Math.max(90, m.width + 22);
      const nh = Math.max(28, m.height + 14);
      const ids = ev.actors.map((a) => idxOf.get(a) ?? 0);
      const fx = xs[ids[0] ?? 0] ?? 0;
      let nx = ev.place === "left" ? fx - nw - 14 : ev.place === "right" ? fx + 14 : fx - nw / 2;
      if (ev.place === "over" && ids.length > 1) {
        const loX = xs[Math.min(...ids)] ?? 0;
        const hiX = xs[Math.max(...ids)] ?? 0;
        nw = Math.max(nw, hiX - loX + 40);
        nx = (loX + hiX) / 2 - nw / 2;
      }
      nx = Math.max(12, nx);
      body.push(box(nx, y, nw, nh, 5, p.noteFill, p.noteStroke, 1.2) + textLines(m.lines, nx + nw / 2, y + nh / 2, p.text, 11.5));
      y += nh + 16;
    } else {
      const x1 = xs[idxOf.get(ev.from) ?? 0] ?? 0;
      const x2 = xs[idxOf.get(ev.to) ?? 0] ?? 0;
      const lbl = ev.idx ? `${ev.idx}. ${ev.label}` : ev.label;
      const ex = `${ev.dash ? ' stroke-dasharray="5 4"' : ""} marker-end="url(#${s}-${ev.arrow})"`;
      if (ev.from === ev.to) {
        body.push(pth(`M${n(x1)},${n(y + 12)} H${n(x1 + 38)} V${n(y + 38)} H${n(x1 + 2)}`, p.line, 1.5, ex) + txt(x1 + 8, y + 4, lbl, p.text, 12));
        y += 56;
      } else {
        body.push(txt((x1 + x2) / 2, y + 10, lbl, p.text, 12, ' text-anchor="middle"') + ln(x1, y + 18, x2, y + 18, p.line, 1.5, ex));
        y += 42;
      }
    }
  }

  const botY = y + 8;
  const header = (it: Participant, cx: number, top: number, w: number) =>
    it.actor
      ? `<circle cx="${n(cx)}" cy="${top + 6}" r="5.5" fill="${p.nodeFill}" stroke="${p.nodeStroke}" stroke-width="1.5"/>` +
        pth(`M${n(cx)},${top + 11.5} V${top + 22} M${n(cx - 7)},${top + 16} H${n(cx + 7)} M${n(cx)},${top + 22} L${n(cx - 5)},${top + 28} M${n(cx)},${top + 22} L${n(cx + 5)},${top + 28}`, p.nodeStroke, 1.5, ' stroke-linecap="round"') +
        txt(cx, top + boxH + 1, it.label, p.text, 12, ' text-anchor="middle" font-weight="600"')
      : box(cx - w / 2, top, w, boxH, 7, p.nodeFill, p.nodeStroke) + textLines(measureLines(it.label, 12.5).lines, cx, top + boxH / 2, p.text, 12.5, 600);

  const frame = list
    .map((it, i) => {
      const cx = xs[i] ?? 0;
      const w = widths[i] ?? 106;
      return ln(cx, 64, cx, botY, p.clusterStroke, 1.2, ' stroke-dasharray="5 4"') + header(it, cx, 24, w) + header(it, cx, botY, w);
    })
    .join("");

  const last = list.length - 1;
  return wrapSvg(id, (xs[last] ?? 0) + (widths[last] ?? 106) / 2 + 44, botY + boxH + 24, frame + body.join(""), p);
}
