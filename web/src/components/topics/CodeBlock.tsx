import { Code } from "lucide-react"

import {
  CodeBlock as CodeBlockRoot,
  CodeBlockActions,
  CodeBlockContent,
  CodeBlockCopyButton,
  CodeBlockHeader,
  CodeBlockLine,
  CodeBlockTitle,
} from "@/components/ui/code-block"

function isDiff(lines: string[]): boolean {
  let markers = 0
  for (const line of lines) if (/^[+-]\s/.test(line)) markers += 1
  return markers >= 2
}

export interface CodeBlockProps {
  language?: string
  lines: string[]
  /** Optional title (file path) and stats for diff snippets reported by the agent. */
  title?: string
  diffStat?: string
}

/**
 * Code block inside a message.
 *
 * Structure follows shadcn's `CodeBlock` (header + body + copy); the look is PodGents's dark
 * code surface; diff snippets are colored per line, and the copy button gets the full text.
 */
export function CodeBlock({ language, lines, title, diffStat }: CodeBlockProps) {
  const diff = language === "diff" || isDiff(lines)
  return (
    <CodeBlockRoot size="sm">
      <CodeBlockHeader>
        <Code className="ic" aria-hidden="true" />
        <CodeBlockTitle>{title ?? (language || "snippet")}</CodeBlockTitle>
        {diffStat ? <CodeBlockTitle className="ms-auto">{diffStat}</CodeBlockTitle> : null}
        <CodeBlockActions className={diffStat ? "ms-0" : undefined}>
          <CodeBlockCopyButton value={lines.join("\n")} />
        </CodeBlockActions>
      </CodeBlockHeader>
      <CodeBlockContent>
        {lines.map((line, index) => (
          <CodeBlockLine key={index} variant={diff ? diffVariant(line) : "default"}>
            {line}
          </CodeBlockLine>
        ))}
      </CodeBlockContent>
    </CodeBlockRoot>
  )
}

function diffVariant(line: string): "added" | "removed" | "default" {
  if (line.startsWith("+")) return "added"
  if (line.startsWith("-")) return "removed"
  return "default"
}

