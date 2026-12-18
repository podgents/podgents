export type MermaidTheme = "light" | "dark";

export interface Palette {
  surface: string;
  surfaceAlt: string;
  nodeFill: string;
  nodeStroke: string;
  clusterFill: string;
  clusterStroke: string;
  text: string;
  textMuted: string;
  line: string;
  labelBg: string;
  noteFill: string;
  noteStroke: string;
  accent: string;
  accentSoft: string;
  series: readonly string[];
}

const LIGHT: Palette = {
  surface: "#fff",
  surfaceAlt: "#f4f7f5",
  nodeFill: "#f7faf8",
  nodeStroke: "#2b6b59",
  clusterFill: "rgba(43,107,89,.05)",
  clusterStroke: "#8cb0a5",
  text: "#122620",
  textMuted: "#516b63",
  line: "#4a6b61",
  labelBg: "#fff",
  noteFill: "#fef9e7",
  noteStroke: "#d4a63a",
  accent: "#1f7a61",
  accentSoft: "rgba(31,122,97,.14)",
  series: ["#1f7a61", "#3b82f6", "#d97706", "#8b5cf6", "#e11d48", "#0891b2", "#65a30d", "#ea580c"],
};

const DARK: Palette = {
  surface: "#16201d",
  surfaceAlt: "#1c2a26",
  nodeFill: "#1d2d28",
  nodeStroke: "#4db899",
  clusterFill: "rgba(77,184,153,.07)",
  clusterStroke: "#3e6f60",
  text: "#e9f2ee",
  textMuted: "#9cb5ac",
  line: "#87b0a2",
  labelBg: "#16201d",
  noteFill: "#332c19",
  noteStroke: "#c79a35",
  accent: "#4db899",
  accentSoft: "rgba(77,184,153,.18)",
  series: ["#4db899", "#60a5fa", "#f59e0b", "#a78bfa", "#fb7185", "#22d3ee", "#a3e635", "#fb923c"],
};

const FONT = '-apple-system,BlinkMacSystemFont,"Segoe UI",Roboto,"PingFang SC","Microsoft YaHei",sans-serif';

export const getPalette = (theme: MermaidTheme): Palette => (theme === "dark" ? DARK : LIGHT);
export const n = (v: number) => Math.round(v * 10) / 10;
export const sid = (id: string) => id.replace(/[^a-zA-Z0-9_-]/g, "") || "mmd";
export const colAt = (p: Palette, idx: number) => p.series[idx % p.series.length] ?? p.accent;

export function esc(s: string): string {
  return s.replace(/[&<>"']/g, (c) => ({ "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;", "'": "&#39;" })[c] ?? c);
}

export function norm(raw: string): string {
  return raw.trim().replace(/^"(.*)"$/s, "$1").replace(/<br\s*\/?>|\\n/gi, "\n").replace(/<\/?[a-z][^>]*>/gi, "");
}

/** CJK-aware text width estimate in pixels without DOM measurement. */
export function measureText(s: string, size = 13): number {
  let w = 0;
  for (let i = 0; i < s.length; i++) {
    const c = s.charCodeAt(i);
    w +=
      (c >= 0x2e80 && c <= 0x9fff) || (c >= 0xff00 && c <= 0xffef)
        ? size * 1.02
        : c >= 65 && c <= 90
          ? size * 0.68
          : "ilI.,".includes(s[i] ?? "")
            ? size * 0.34
            : size * 0.58;
  }
  return Math.ceil(w);
}

export function measureLines(raw: string, size = 13): { lines: string[]; width: number; height: number } {
  const lines = norm(raw).split("\n");
  return {
    lines,
    width: Math.max(size, ...lines.map((l) => measureText(l, size))),
    height: Math.ceil(lines.length * size * 1.35),
  };
}

export const box = (x: number, y: number, w: number, h: number, rx: number, fill: string, stroke?: string, sw = 1.5, ex = "") =>
  `<rect x="${n(x)}" y="${n(y)}" width="${n(w)}" height="${n(h)}"${rx ? ` rx="${n(rx)}"` : ""} fill="${fill}"${stroke ? ` stroke="${stroke}" stroke-width="${sw}"` : ""}${ex}/>`;

export const ln = (x1: number, y1: number, x2: number, y2: number, stroke: string, sw = 1.5, ex = "") =>
  `<line x1="${n(x1)}" y1="${n(y1)}" x2="${n(x2)}" y2="${n(y2)}" stroke="${stroke}" stroke-width="${sw}"${ex}/>`;

export const pth = (d: string, stroke: string, sw = 1.5, ex = "") =>
  `<path d="${d}" fill="none" stroke="${stroke}" stroke-width="${sw}"${ex}/>`;

export const txt = (x: number, y: number, s: string, fill: string, size = 12, ex = "") =>
  `<text x="${n(x)}" y="${n(y)}" font-size="${size}" fill="${fill}"${ex}>${esc(s)}</text>`;

export function textLines(lines: string[], cx: number, cy: number, fill: string, size = 13, weight?: number): string {
  const wt = weight ? ` font-weight="${weight}"` : "";
  if (lines.length <= 1) return txt(cx, cy, lines[0] ?? "", fill, size, ` text-anchor="middle" dominant-baseline="central"${wt}`);
  const lh = size * 1.35;
  const y0 = cy - ((lines.length - 1) * lh) / 2;
  return `<text text-anchor="middle" font-size="${size}"${wt} fill="${fill}">${lines.map((l, i) => `<tspan x="${n(cx)}" y="${n(y0 + i * lh)}" dominant-baseline="central">${esc(l)}</tspan>`).join("")}</text>`;
}

export function edgeBadge(x: number, y: number, label: string, p: Palette, size = 11.5): string {
  const w = measureText(label, size) + 12;
  return (
    box(x - w / 2, y - 10, w, 20, 6, p.labelBg, p.clusterStroke, 0.8) +
    txt(x, y, label, p.textMuted, size, ' text-anchor="middle" dominant-baseline="central"')
  );
}

export function wrapSvg(id: string, width: number, height: number, body: string, p: Palette): string {
  const w = Math.max(120, Math.ceil(width));
  const h = Math.max(60, Math.ceil(height));
  const s = sid(id);
  const m = (k: string, vb: string, rx: number, mw: number, mh: number, inner: string, ori = "auto-start-reverse") =>
    `<marker id="${s}-${k}" viewBox="${vb}" refX="${rx}" refY="5" markerWidth="${mw}" markerHeight="${mh}" orient="${ori}">${inner}</marker>`;
  const defs = `<defs>${
    m("a", "0 0 10 10", 8.5, 7, 7, `<path d="M1,1.5 L9,5 L1,8.5Z" fill="${p.line}"/>`) +
    m("ao", "0 0 10 10", 8.5, 7.5, 7.5, `<path d="M1.5,1.5 L8.5,5 L1.5,8.5" fill="none" stroke="${p.line}" stroke-width="1.6"/>`) +
    m("ax", "0 0 10 10", 5, 7, 7, `<path d="M2,2 L8,8 M8,2 L2,8" stroke="${p.line}" stroke-width="1.8"/>`, "auto") +
    m("ad", "0 0 10 10", 5, 6.5, 6.5, `<circle cx="5" cy="5" r="3.2" fill="${p.line}"/>`, "auto") +
    m("ah", "0 0 12 10", 10.5, 9, 9, `<path d="M1,1 L10.5,5 L1,9Z" fill="${p.surface}" stroke="${p.line}" stroke-width="1.4"/>`) +
    m("df", "0 0 14 10", 12, 10, 8, `<path d="M1,5 L6.5,1.5 L12,5 L6.5,8.5Z" fill="${p.line}"/>`) +
    m("do", "0 0 14 10", 12, 10, 8, `<path d="M1,5 L6.5,1.5 L12,5 L6.5,8.5Z" fill="${p.surface}" stroke="${p.line}" stroke-width="1.4"/>`)
  }</defs>`;
  return `<svg xmlns="http://www.w3.org/2000/svg" id="${s}" viewBox="0 0 ${w} ${h}" width="${w}" height="${h}" role="img" style="font-family:${FONT};max-width:100%;height:auto">${defs}${body}</svg>`;
}
