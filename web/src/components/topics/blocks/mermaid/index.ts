import { renderGantt, renderPie } from "./charts";
import { renderClassDiagram, renderErDiagram } from "./classAndEr";
import { renderFlowchart } from "./flowchart";
import { renderSequence } from "./sequence";
import { renderState } from "./state";
import { getPalette, type MermaidTheme } from "./theme";
import { renderGitGraph, renderMindmap, renderTimeline } from "./timelineAndGit";

export type { MermaidTheme };

export interface RenderMermaidOptions {
  theme: MermaidTheme;
  id: string;
}

/**
 * Zero-dependency native SVG Mermaid renderer supporting flowcharts, sequence,
 * state, class, ER, pie, gantt, gitGraph, mindmap, and timeline diagrams.
 * Returns null when the source cannot be parsed so callers can fall back cleanly.
 */
export function renderMermaidSvg(source: string, options: RenderMermaidOptions): string | null {
  const cleaned = source.replace(/%%\{[\s\S]*?\}%%/g, "").trim();
  if (!cleaned) return null;

  const lines = cleaned.split(/\r?\n/).filter((line) => {
    const trimmed = line.trim();
    return trimmed.length > 0 && !trimmed.startsWith("%%");
  });
  if (lines.length === 0) return null;

  const head = (lines[0] ?? "").trim();
  const palette = getPalette(options.theme);

  if (/^(?:flowchart|graph)\b/i.test(head)) return renderFlowchart(lines, options.id, palette);
  if (/^sequenceDiagram\b/i.test(head)) return renderSequence(lines, options.id, palette);
  if (/^stateDiagram(?:-v2)?\b/i.test(head)) return renderState(lines, options.id, palette);
  if (/^classDiagram\b/i.test(head)) return renderClassDiagram(lines, options.id, palette);
  if (/^erDiagram\b/i.test(head)) return renderErDiagram(lines, options.id, palette);
  if (/^pie\b/i.test(head)) return renderPie(lines, options.id, palette);
  if (/^gantt\b/i.test(head)) return renderGantt(lines, options.id, palette);
  if (/^gitGraph\b/i.test(head)) return renderGitGraph(lines, options.id, palette);
  if (/^mindmap\b/i.test(head)) return renderMindmap(lines, options.id, palette);
  if (/^timeline\b/i.test(head)) return renderTimeline(lines, options.id, palette);

  return null;
}
