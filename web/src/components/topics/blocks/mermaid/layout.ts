import { n } from "./theme";

export type Direction = "TD" | "TB" | "BT" | "LR" | "RL";

export interface LayoutNodeInput {
  id: string;
  width: number;
  height: number;
}

export interface LayoutEdgeInput {
  from: string;
  to: string;
}

export interface PositionedNode extends LayoutNodeInput {
  x: number;
  y: number;
  rank: number;
}

export interface LayoutResult {
  nodes: Map<string, PositionedNode>;
  width: number;
  height: number;
  horizontal: boolean;
}

/** Shared Sugiyama-style layered DAG layout with cycle breaking and barycenter ordering. */
export function layoutGraph(
  inputs: LayoutNodeInput[],
  edges: LayoutEdgeInput[],
  direction: Direction = "TD",
  opts: { rankGap?: number; nodeGap?: number; padding?: number } = {},
): LayoutResult {
  const horizontal = direction === "LR" || direction === "RL";
  const reversed = direction === "BT" || direction === "RL";
  const rankGap = opts.rankGap ?? (horizontal ? 64 : 50);
  const nodeGap = opts.nodeGap ?? (horizontal ? 28 : 32);
  const pad = opts.padding ?? 28;

  const byId = new Map<string, LayoutNodeInput>();
  const idxMap = new Map<string, number>();
  const rawAdj = new Map<string, string[]>();
  const out = new Map<string, string[]>();
  const inc = new Map<string, string[]>();

  inputs.forEach((node, i) => {
    byId.set(node.id, node);
    idxMap.set(node.id, i);
    rawAdj.set(node.id, []);
    out.set(node.id, []);
    inc.set(node.id, []);
  });

  for (const e of edges) {
    if (e.from !== e.to && byId.has(e.from) && byId.has(e.to)) rawAdj.get(e.from)!.push(e.to);
  }

  const state = new Map<string, number>();
  const dfs = (u: string) => {
    state.set(u, 1);
    for (const v of rawAdj.get(u) ?? []) {
      const s = state.get(v) ?? 0;
      if (s === 1) continue;
      out.get(u)!.push(v);
      inc.get(v)!.push(u);
      if (s === 0) dfs(v);
    }
    state.set(u, 2);
  };
  for (const node of inputs) if (!state.get(node.id)) dfs(node.id);

  const rank = new Map<string, number>();
  const indeg = new Map<string, number>();
  const q: string[] = [];
  for (const node of inputs) {
    rank.set(node.id, 0);
    const d = inc.get(node.id)!.length;
    indeg.set(node.id, d);
    if (d === 0) q.push(node.id);
  }
  while (q.length) {
    const u = q.shift()!;
    const ru = rank.get(u) ?? 0;
    for (const v of out.get(u) ?? []) {
      if ((rank.get(v) ?? 0) < ru + 1) rank.set(v, ru + 1);
      const next = (indeg.get(v) ?? 1) - 1;
      indeg.set(v, next);
      if (next === 0) q.push(v);
    }
  }

  let maxR = 0;
  for (const r of rank.values()) if (r > maxR) maxR = r;
  const layers: string[][] = Array.from({ length: maxR + 1 }, () => []);
  for (const node of inputs) {
    const r = reversed ? maxR - (rank.get(node.id) ?? 0) : (rank.get(node.id) ?? 0);
    rank.set(node.id, r);
    layers[r]?.push(node.id);
  }

  const pos = new Map<string, number>();
  const sync = () => layers.forEach((l) => l.forEach((id, i) => pos.set(id, i)));
  const score = (id: string, m: Map<string, string[]>) => {
    const list = m.get(id) ?? [];
    return list.length ? list.reduce((s, k) => s + (pos.get(k) ?? 0), 0) / list.length : (idxMap.get(id) ?? 0) * 0.01;
  };
  sync();
  for (let pass = 0; pass < 2; pass++) {
    for (let r = 1; r < layers.length; r++) {
      layers[r]?.sort((a, b) => score(a, reversed ? out : inc) - score(b, reversed ? out : inc));
      sync();
    }
    for (let r = layers.length - 2; r >= 0; r--) {
      layers[r]?.sort((a, b) => score(a, reversed ? inc : out) - score(b, reversed ? inc : out));
      sync();
    }
  }

  const depths = layers.map((l) => Math.max(0, ...l.map((id) => (horizontal ? byId.get(id)!.width : byId.get(id)!.height))));
  const breadths = layers.map(
    (l) => l.reduce((s, id) => s + (horizontal ? byId.get(id)!.height : byId.get(id)!.width), 0) + Math.max(0, l.length - 1) * nodeGap,
  );
  const maxB = Math.max(120, ...breadths);
  const totalD = depths.reduce((a, b) => a + b, 0) + Math.max(0, layers.length - 1) * rankGap;

  const nodes = new Map<string, PositionedNode>();
  let dCur = pad;
  layers.forEach((l, r) => {
    const d = depths[r] ?? 0;
    let bCur = pad + (maxB - (breadths[r] ?? 0)) / 2;
    for (const id of l) {
      const node = byId.get(id)!;
      const cross = horizontal ? node.height : node.width;
      nodes.set(id, {
        ...node,
        x: horizontal ? dCur + d / 2 : bCur + cross / 2,
        y: horizontal ? bCur + cross / 2 : dCur + d / 2,
        rank: r,
      });
      bCur += cross + nodeGap;
    }
    dCur += d + rankGap;
  });

  return {
    nodes,
    width: (horizontal ? totalD : maxB) + pad * 2,
    height: (horizontal ? maxB : totalD) + pad * 2,
    horizontal,
  };
}

/** Computes a smooth Bezier edge path and label anchor between two positioned nodes. */
export function buildEdgePath(from: PositionedNode, to: PositionedNode, horizontal: boolean, idx = 0) {
  if (from.id === to.id) {
    const x1 = from.x + from.width / 2;
    const y1 = from.y - from.height * 0.22;
    const y2 = from.y + from.height * 0.22;
    const lp = 34 + idx * 12;
    return {
      d: `M${n(x1)},${n(y1)} C${n(x1 + lp)},${n(y1 - 18)} ${n(x1 + lp)},${n(y2 + 18)} ${n(x1)},${n(y2)}`,
      labelX: x1 + lp * 0.85,
      labelY: from.y,
    };
  }

  const sp = idx ? (idx % 2 ? 1 : -1) * Math.ceil(idx / 2) * 18 : 0;
  const backOrSame = from.rank >= to.rank;

  if (horizontal) {
    if (backOrSame) {
      const arc = (from.rank > to.rank ? -1 : 1) * (Math.max(from.height, to.height) / 2 + 28 + Math.abs(sp));
      const sy = from.y + (arc > 0 ? from.height / 2 : -from.height / 2);
      const ey = to.y + (arc > 0 ? to.height / 2 : -to.height / 2);
      return {
        d: `M${n(from.x)},${n(sy)} Q${n((from.x + to.x) / 2)},${n((sy + ey) / 2 + arc)} ${n(to.x)},${n(ey)}`,
        labelX: (from.x + to.x) / 2,
        labelY: (sy + ey) / 2 + arc * 0.52,
      };
    }
    const sx = from.x + from.width / 2;
    const ex = to.x - to.width / 2;
    const dx = Math.max(24, (ex - sx) * 0.45);
    return {
      d: `M${n(sx)},${n(from.y)} C${n(sx + dx)},${n(from.y + sp * 0.5)} ${n(ex - dx)},${n(to.y + sp * 0.5)} ${n(ex)},${n(to.y)}`,
      labelX: (sx + ex) / 2,
      labelY: (from.y + to.y) / 2 + sp,
    };
  }

  if (backOrSame) {
    const arc = (from.rank > to.rank ? 1 : -1) * (Math.max(from.width, to.width) / 2 + 30 + Math.abs(sp));
    const sx = from.x + (arc > 0 ? from.width / 2 : -from.width / 2);
    const ex = to.x + (arc > 0 ? to.width / 2 : -to.width / 2);
    return {
      d: `M${n(sx)},${n(from.y)} Q${n((sx + ex) / 2 + arc)},${n((from.y + to.y) / 2)} ${n(ex)},${n(to.y)}`,
      labelX: (sx + ex) / 2 + arc * 0.52,
      labelY: (from.y + to.y) / 2,
    };
  }
  const sy = from.y + from.height / 2;
  const ey = to.y - to.height / 2;
  const dy = Math.max(22, (ey - sy) * 0.45);
  return {
    d: `M${n(from.x)},${n(sy)} C${n(from.x + sp * 0.5)},${n(sy + dy)} ${n(to.x + sp * 0.5)},${n(ey - dy)} ${n(to.x)},${n(ey)}`,
    labelX: (from.x + to.x) / 2 + sp * 0.4,
    labelY: (sy + ey) / 2,
  };
}
