import { FileText, Globe, PenLine, Search, SquareTerminal, Wrench } from "lucide-react";

/**
 * Return a recognizable icon for a tool based on its name.
 * Shared by the session timeline and run details so a tool looks the same in both.
 */
export function toolIcon(tool: string | undefined) {
  const name = (tool ?? "").toLowerCase();
  if (name.includes("bash") || name.includes("shell") || name.includes("terminal") || name.includes("exec")) {
    return <SquareTerminal aria-hidden="true" />;
  }
  if (name.includes("read") || name.includes("cat") || name.includes("file")) return <FileText aria-hidden="true" />;
  if (name.includes("edit") || name.includes("write") || name.includes("patch") || name.includes("apply")) {
    return <PenLine aria-hidden="true" />;
  }
  if (name.includes("grep") || name.includes("glob") || name.includes("search")) return <Search aria-hidden="true" />;
  if (name.includes("fetch") || name.includes("web") || name.includes("http")) return <Globe aria-hidden="true" />;
  return <Wrench aria-hidden="true" />;
}
