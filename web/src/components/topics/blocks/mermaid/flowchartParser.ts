export type NodeShape =
  | "rect"
  | "round"
  | "stadium"
  | "diamond"
  | "hex"
  | "circle"
  | "doubleCircle"
  | "subroutine"
  | "cylinder"
  | "parallelogram"
  | "asymmetric";

export interface FlowNode {
  id: string;
  label: string;
  shape: NodeShape;
  cluster?: string;
  fill?: string;
  stroke?: string;
  color?: string;
}

export interface FlowEdge {
  from: string;
  to: string;
  label?: string;
  style: "solid" | "dashed" | "thick";
  arrowEnd: "arrow" | "none" | "dot" | "cross";
  arrowStart: "arrow" | "none" | "dot" | "cross";
}

export interface FlowCluster {
  id: string;
  title: string;
  nodeIds: string[];
}

export interface ParsedFlowchart {
  direction: "TD" | "TB" | "BT" | "LR" | "RL";
  nodes: Map<string, FlowNode>;
  edges: FlowEdge[];
  clusters: FlowCluster[];
}

const NODE_TOKEN_RE =
  /^([A-Za-z0-9_.-]+)(?:\(\(\(([^)]*)\)\)\)|\(\(([^)]*)\)\)|\(\[([^\]]*)\]\)|\[\[([^\]]*)\]\]|\[\(([^)]*)\)\]|\{\{([^}]*)\}\}|\[\/([^/]*)\/\]|\[\\([^\\]*)\\\]|\[([^\]]*)\]|\(([^)]*)\)|\{([^}]*)\}|>([^\]]*)\])?(?::::([A-Za-z0-9_-]+))?$/;

const CONN_RE =
  /(?:<-->|<==>|<-.->|o--o|x--x|==>\|[^|]*\||-.->\|[^|]*\||-->\|[^|]*\||---\|[^|]*\||--\s+[^->=\n]+?\s+-->|-\.\s+[^.\-\n]+?\s+\.->|==\s+[^=\n]+?\s+==>|--\s+[^->=\n]+?\s+---|==>|-.->|-->|--x|--o|---|-\.-|===)/g;

function parseNodeToken(raw: string): { id: string; label?: string; shape?: NodeShape; className?: string } | null {
  const m = NODE_TOKEN_RE.exec(raw.trim());
  const id = m?.[1];
  if (!m || !id) return null;
  const className = m[14];
  if (m[2] !== undefined) return { id, label: m[2], shape: "doubleCircle", className };
  if (m[3] !== undefined) return { id, label: m[3], shape: "circle", className };
  if (m[4] !== undefined) return { id, label: m[4], shape: "stadium", className };
  if (m[5] !== undefined) return { id, label: m[5], shape: "subroutine", className };
  if (m[6] !== undefined) return { id, label: m[6], shape: "cylinder", className };
  if (m[7] !== undefined) return { id, label: m[7], shape: "hex", className };
  if (m[8] !== undefined || m[9] !== undefined) return { id, label: m[8] ?? m[9], shape: "parallelogram", className };
  if (m[10] !== undefined) return { id, label: m[10], shape: "rect", className };
  if (m[11] !== undefined) return { id, label: m[11], shape: "round", className };
  if (m[12] !== undefined) return { id, label: m[12], shape: "diamond", className };
  if (m[13] !== undefined) return { id, label: m[13], shape: "asymmetric", className };
  return { id, className };
}

function splitChainedStatement(stmt: string): { segments: string[]; connectors: string[] } {
  const segments: string[] = [];
  const connectors: string[] = [];
  let depth = 0;
  let inQuote = false;
  let lastSplit = 0;
  for (let i = 0; i < stmt.length; i++) {
    const ch = stmt[i];
    if (ch === '"') {
      inQuote = !inQuote;
      continue;
    }
    if (inQuote) continue;
    if (ch === "[" || ch === "(" || ch === "{") {
      depth++;
      continue;
    }
    if (ch === "]" || ch === ")" || ch === "}") {
      depth = Math.max(0, depth - 1);
      continue;
    }
    if (depth === 0) {
      CONN_RE.lastIndex = i;
      const match = CONN_RE.exec(stmt);
      if (match && match.index === i) {
        segments.push(stmt.slice(lastSplit, i).trim());
        connectors.push(match[0].trim());
        i += match[0].length - 1;
        lastSplit = i + 1;
      }
    }
  }
  segments.push(stmt.slice(lastSplit).trim());
  return { segments, connectors };
}

function parseConnector(raw: string): Omit<FlowEdge, "from" | "to"> {
  let label: string | undefined;
  const pipeMatch = /\|([^|]*)\|/.exec(raw);
  if (pipeMatch?.[1] !== undefined) {
    label = pipeMatch[1].trim();
  } else {
    const midMatch = /^(?:--|-\.|==)\s+(.+?)\s+(?:-->|\.->|==>|---)$/.exec(raw);
    if (midMatch?.[1]) label = midMatch[1].trim();
  }
  const style: FlowEdge["style"] = raw.includes("==") ? "thick" : raw.includes("-.") ? "dashed" : "solid";
  const arrowEnd: FlowEdge["arrowEnd"] = raw.includes(">")
    ? "arrow"
    : raw.endsWith("x")
      ? "cross"
      : raw.endsWith("o")
        ? "dot"
        : "none";
  const arrowStart: FlowEdge["arrowStart"] = raw.startsWith("<")
    ? "arrow"
    : raw.startsWith("x")
      ? "cross"
      : raw.startsWith("o")
        ? "dot"
        : "none";
  return { label: label || undefined, style, arrowEnd, arrowStart };
}

const SAFE_HEX_COLOR_RE = /^#[0-9a-fA-F]{3,8}$/;
const SAFE_FUNC_COLOR_RE = /^(?:rgba?|hsla?)\(\s*[\d.%+\-,\s/]+\)$/;
const SAFE_NAMED_COLOR_RE = /^[a-zA-Z]{1,24}$/;

/** Validates CSS color tokens against a strict allowlist to prevent SVG attribute injection. */
function sanitizeColor(raw: string | undefined): string | undefined {
  if (!raw) return undefined;
  const val = raw.trim();
  if (SAFE_HEX_COLOR_RE.test(val) || SAFE_FUNC_COLOR_RE.test(val) || SAFE_NAMED_COLOR_RE.test(val)) {
    return val;
  }
  return undefined;
}

function parseStyleProps(raw: string): { fill?: string; stroke?: string; color?: string } {
  const out: { fill?: string; stroke?: string; color?: string } = {};
  const parts: string[] = [];
  let depth = 0;
  let start = 0;
  for (let i = 0; i < raw.length; i++) {
    const ch = raw[i];
    if (ch === "(") depth++;
    else if (ch === ")") depth = Math.max(0, depth - 1);
    else if (ch === "," && depth === 0) {
      parts.push(raw.slice(start, i));
      start = i + 1;
    }
  }
  parts.push(raw.slice(start));
  for (const part of parts) {
    const colon = part.indexOf(":");
    if (colon === -1) continue;
    const k = part.slice(0, colon).trim();
    const v = sanitizeColor(part.slice(colon + 1));
    if (!v) continue;
    if (k === "fill") out.fill = v;
    else if (k === "stroke") out.stroke = v;
    else if (k === "color") out.color = v;
  }
  return out;
}

function splitOutsideBrackets(text: string, sep: string): string[] {
  const out: string[] = [];
  let depth = 0;
  let inQuote = false;
  let last = 0;
  for (let i = 0; i < text.length; i++) {
    const ch = text[i];
    if (ch === '"') inQuote = !inQuote;
    else if (!inQuote) {
      if (ch === "[" || ch === "(" || ch === "{") depth++;
      else if (ch === "]" || ch === ")" || ch === "}") depth = Math.max(0, depth - 1);
      else if (depth === 0 && ch === sep) {
        out.push(text.slice(last, i).trim());
        last = i + 1;
      }
    }
  }
  out.push(text.slice(last).trim());
  return out.filter(Boolean);
}

/** Parses Mermaid flowchart / graph syntax into nodes, edges, and subgraph clusters. */
export function parseFlowchart(lines: string[]): ParsedFlowchart | null {
  const header = /^(?:flowchart|graph)\s*(TD|TB|BT|LR|RL)?\b/i.exec((lines[0] ?? "").trim());
  if (!header) return null;
  const direction = (header[1] ?? "TD").toUpperCase() as ParsedFlowchart["direction"];

  const nodes = new Map<string, FlowNode>();
  const edges: FlowEdge[] = [];
  const clusters: FlowCluster[] = [];
  const clusterStack: FlowCluster[] = [];
  const classDefs = new Map<string, { fill?: string; stroke?: string; color?: string }>();
  const nodeClasses = new Map<string, string>();
  const nodeStyles = new Map<string, { fill?: string; stroke?: string; color?: string }>();

  const upsertNode = (token: string): string | null => {
    const parsed = parseNodeToken(token);
    if (!parsed) return null;
    const existing = nodes.get(parsed.id);
    const active = clusterStack[clusterStack.length - 1];
    if (existing) {
      if (parsed.label !== undefined) existing.label = parsed.label;
      if (parsed.shape !== undefined) existing.shape = parsed.shape;
      if (!existing.cluster && active) {
        existing.cluster = active.id;
        active.nodeIds.push(existing.id);
      }
    } else {
      nodes.set(parsed.id, {
        id: parsed.id,
        label: parsed.label ?? parsed.id,
        shape: parsed.shape ?? "rect",
        cluster: active?.id,
      });
      if (active) active.nodeIds.push(parsed.id);
    }
    if (parsed.className) nodeClasses.set(parsed.id, parsed.className);
    return parsed.id;
  };

  for (let i = 1; i < lines.length; i++) {
    const rawLine = (lines[i] ?? "").replace(/%%.*$/, "").trim();
    if (!rawLine) continue;
    for (const stmt of rawLine.split(";").map((s) => s.trim()).filter(Boolean)) {
      if (/^(direction|click|linkStyle)\s+/i.test(stmt)) continue;
      const subM = /^subgraph\s+(.*)$/i.exec(stmt);
      if (subM) {
        const rest = (subM[1] ?? "").trim();
        const bracketed = /^([A-Za-z0-9_.-]+)\s*\[(.+)\]$/.exec(rest);
        const cluster: FlowCluster = {
          id: bracketed?.[1] ?? `sub_${clusters.length}`,
          title: (bracketed?.[2] ?? rest).replace(/^"(.*)"$/, "$1"),
          nodeIds: [],
        };
        clusters.push(cluster);
        clusterStack.push(cluster);
        continue;
      }
      if (/^end$/i.test(stmt)) {
        clusterStack.pop();
        continue;
      }
      const cdM = /^classDef\s+([A-Za-z0-9_-]+)\s+(.+)$/i.exec(stmt);
      if (cdM?.[1] && cdM[2]) {
        classDefs.set(cdM[1], parseStyleProps(cdM[2]));
        continue;
      }
      const clsM = /^class\s+([A-Za-z0-9_,.-]+)\s+([A-Za-z0-9_-]+)$/i.exec(stmt);
      if (clsM?.[1] && clsM[2]) {
        for (const nid of clsM[1].split(",")) nodeClasses.set(nid.trim(), clsM[2]);
        continue;
      }
      const stM = /^style\s+([A-Za-z0-9_.-]+)\s+(.+)$/i.exec(stmt);
      if (stM?.[1] && stM[2]) {
        nodeStyles.set(stM[1], parseStyleProps(stM[2]));
        continue;
      }
      const { segments, connectors } = splitChainedStatement(stmt);
      if (connectors.length > 0) {
        const groups = segments.map((seg) =>
          splitOutsideBrackets(seg, "&").map((p) => upsertNode(p)).filter((x): x is string => Boolean(x)),
        );
        for (let c = 0; c < connectors.length; c++) {
          const meta = parseConnector(connectors[c] ?? "-->");
          for (const from of groups[c] ?? []) {
            for (const to of groups[c + 1] ?? []) edges.push({ from, to, ...meta });
          }
        }
      } else {
        upsertNode(stmt);
      }
    }
  }

  if (nodes.size === 0) return null;
  for (const node of nodes.values()) {
    const cls = nodeClasses.get(node.id);
    const props = { ...(cls ? classDefs.get(cls) : undefined), ...nodeStyles.get(node.id) };
    node.fill = props.fill;
    node.stroke = props.stroke;
    node.color = props.color;
  }
  return { direction, nodes, edges, clusters };
}
