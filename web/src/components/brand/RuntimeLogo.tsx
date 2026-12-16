import type { AgentTool } from "@/lib/catalog";
import { cn } from "@/lib/cn";

/**
 * Brand mark of an execution tool, shared by every place that names a runtime:
 * machine tool tiles, runtime details and agent cards.
 */

// Brand icons are per-tool files under `public/runtimes`, taken from each tool's official
// site. A tool without one falls back to the generic runtime mark.
//
// Icons are standalone SVG/PNG files loaded via <img>. The monochrome ones below have no
// background of their own, and black in a dark theme is invisible, so they use mask to
// take the glyph and inherit the current text color.
export const RUNTIME_LOGOS: Partial<Record<AgentTool, string>> = {
  "claude-code": "/runtimes/claude-code.png",
  "codex": "/runtimes/codex.svg",
  "pi": "/runtimes/pi.svg",
  "gemini": "/runtimes/gemini.svg",
  "qoder": "/runtimes/qoder.svg",
  "qoderclicn": "/runtimes/qoder.svg",
  "cursor": "/runtimes/cursor.svg",
  "codebuddy": "/runtimes/codebuddy.svg",
  "qwen": "/runtimes/qwen.png",
  "kimi": "/runtimes/kimi.png",
  "copilot": "/runtimes/copilot.png",
  "opencode": "/runtimes/opencode.png",
  "deveco": "/runtimes/deveco.svg",
  "codearts": "/runtimes/codearts.svg",
  "openclaw": "/runtimes/openclaw.svg",
  "hermes": "/runtimes/hermes.png",
  "reasonix": "/runtimes/reasonix.svg",
  "kiro": "/runtimes/kiro.svg",
  "traecli": "/runtimes/traecli.png",
  "grok": "/runtimes/grok.png",
  "antigravity": "/runtimes/antigravity.svg",
  "qwenpaw": "/runtimes/qwenpaw.png",
  "mcode": "/runtimes/mcode.png",
  "dsh": "/runtimes/dsh.png",
  "dim": "/runtimes/dim.svg",
  "zeroclaw": "/runtimes/zeroclaw.svg",
  "cline": "/runtimes/cline.svg",
  "kilo": "/runtimes/kilo.svg",
  "goose": "/runtimes/goose.svg",
  "command-code": "/runtimes/command-code.svg",
  "mistral-vibe": "/runtimes/mistral-vibe.svg",
  "openhands": "/runtimes/openhands.svg",
};

export const MONOCHROME_LOGOS = new Set<AgentTool>(["grok", "cline", "goose", "command-code", "mistral-vibe", "openhands"]);

export function RuntimeLogo({ tool, className }: { tool: AgentTool; className?: string }) {
  const src = RUNTIME_LOGOS[tool] ?? "/runtimes/runtime.svg";
  const size = cn("h-[18px] w-[18px]", className);

  if (MONOCHROME_LOGOS.has(tool)) {
    return (
      <span
        role="presentation"
        aria-hidden="true"
        data-mono-logo={tool}
        className={cn("inline-block flex-none bg-current", size)}
        style={{
          maskImage: `url(${src})`,
          maskSize: "contain",
          maskRepeat: "no-repeat",
          maskPosition: "center",
          WebkitMaskImage: `url(${src})`,
          WebkitMaskSize: "contain",
          WebkitMaskRepeat: "no-repeat",
          WebkitMaskPosition: "center",
        }}
      />
    );
  }

  return <img src={src} alt="" aria-hidden="true" draggable={false} className={cn(size, "object-contain")} />;
}
