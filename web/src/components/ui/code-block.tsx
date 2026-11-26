import * as React from "react"
import { Check, Copy } from "lucide-react"
import { cva, type VariantProps } from "class-variance-authority"

import { Button } from "@/components/ui/button"
import { useI18nOptional } from "@/lib/i18n"
import { cn } from "@/lib/cn"

/**
 * Code and tool output (shadcn chat primitives).
 *
 * Keeps the prototype's dark code surface: the header names the language or file,
 * the body renders line by line, and added/removed diff lines are colored
 * individually. Colors come from tokens instead of scattered hex values.
 */
const codeBlockVariants = cva(
  "group/code-block relative my-2 flex w-full min-w-0 flex-col overflow-hidden rounded-lg border border-code-line bg-code-bg text-code-fg",
  {
    variants: {
      variant: {
        // Default is the dark code surface used in messages; `outline` is for
        // tool output in logs, sitting on light cards without drawing attention.
        default: "",
        outline: "border-line-soft bg-surface-2 text-ink-2",
        destructive: "border-err-line",
      },
    },
    defaultVariants: { variant: "default" },
  },
)

function CodeBlock({
  className,
  variant = "default",
  size = "default",
  ...props
}: React.ComponentProps<"div"> & VariantProps<typeof codeBlockVariants> & { size?: "default" | "sm" }) {
  return (
    <div
      data-slot="code-block"
      data-variant={variant}
      data-size={size}
      className={cn(codeBlockVariants({ variant }), className)}
      {...props}
    />
  )
}

function CodeBlockHeader({ className, ...props }: React.ComponentProps<"div">) {
  return (
    <div
      data-slot="code-block-header"
      className={cn(
        "flex min-w-0 shrink-0 items-center gap-2 border-b border-code-line bg-code-head px-3 py-2 text-tiny text-code-muted",
        "group-data-[variant=outline]/code-block:border-line-soft group-data-[variant=outline]/code-block:bg-transparent group-data-[variant=outline]/code-block:text-ink-3",
        className,
      )}
      {...props}
    />
  )
}

function CodeBlockTitle({ className, ...props }: React.ComponentProps<"div">) {
  return (
    <div
      data-slot="code-block-title"
      className={cn("min-w-0 truncate font-mono text-tiny text-code-muted", className)}
      {...props}
    />
  )
}

function CodeBlockActions({ className, ...props }: React.ComponentProps<"div">) {
  return (
    <div data-slot="code-block-actions" className={cn("ms-auto flex shrink-0 items-center gap-1", className)} {...props} />
  )
}

function CodeBlockCopyButton({
  value,
  className,
  onClick,
  ...props
}: React.ComponentProps<typeof Button> & { value: string }) {
  const i18n = useI18nOptional()
  const [copied, setCopied] = React.useState(false)
  const copyLabel = i18n ? i18n.t("common.copy") : "Copy"
  const copiedLabel = i18n ? i18n.t("common.copied") : "Copied"

  React.useEffect(() => {
    if (!copied) return
    const timeout = window.setTimeout(() => setCopied(false), 2000)
    return () => window.clearTimeout(timeout)
  }, [copied])

  return (
    <>
      <Button
        data-slot="code-block-copy-button"
        data-copied={copied || undefined}
        variant="ghost"
        size="icon-xs"
        aria-label={copied ? copiedLabel : copyLabel}
        title={copied ? copiedLabel : copyLabel}
        className={cn(
          "text-code-muted hover:bg-code-head hover:text-code-fg",
          "group-data-[variant=outline]/code-block:text-ink-3 group-data-[variant=outline]/code-block:hover:bg-surface-3 group-data-[variant=outline]/code-block:hover:text-ink",
          className,
        )}
        onClick={(event) => {
          onClick?.(event)
          void navigator.clipboard
            ?.writeText(value)
            .then(() => setCopied(true))
            .catch(() => undefined)
        }}
        {...props}
      >
        {copied ? <Check className="ic" aria-hidden="true" /> : <Copy className="ic" aria-hidden="true" />}
      </Button>
      <span aria-live="polite" className="sr-only">
        {copied ? copiedLabel : ""}
      </span>
    </>
  )
}

function CodeBlockContent({
  className,
  children,
  wrap = false,
  style,
  ...props
}: React.ComponentProps<"pre"> & { wrap?: boolean }) {
  const lines = typeof children === "string" ? children.replace(/\n$/, "").split("\n") : null
  return (
    <pre
      data-slot="code-block-content"
      data-wrap={wrap || undefined}
      dir="ltr"
      tabIndex={0}
      style={style}
      className={cn(
        "m-0 min-h-0 min-w-0 overflow-auto px-3.5 py-2.5 font-mono text-[12.5px] leading-[1.65] outline-none",
        "data-[wrap=true]:whitespace-pre-wrap data-[wrap=true]:break-words",
        className,
      )}
      {...props}
    >
      <code data-slot="code-block-code" className="block min-w-max [pre[data-wrap=true]_&]:min-w-0">
        {lines ? lines.map((line, index) => <CodeBlockLine key={index}>{line}</CodeBlockLine>) : children}
      </code>
    </pre>
  )
}

const codeBlockLineVariants = cva("relative -mx-3.5 block px-3.5", {
  variants: {
    variant: {
      default: "",
      added: "bg-code-add",
      removed: "bg-code-del text-code-del-fg",
      highlighted: "bg-code-head",
    },
  },
  defaultVariants: { variant: "default" },
})

function CodeBlockLine({
  className,
  variant = "default",
  children,
  ...props
}: React.ComponentProps<"span"> & VariantProps<typeof codeBlockLineVariants>) {
  // Keep a single space on empty lines so copies preserve them.
  const empty = children === undefined || children === null || children === ""
  return (
    <span data-slot="code-block-line" data-variant={variant} className={cn(codeBlockLineVariants({ variant }), className)} {...props}>
      {empty ? " " : children}
    </span>
  )
}

export {
  CodeBlock,
  CodeBlockHeader,
  CodeBlockTitle,
  CodeBlockActions,
  CodeBlockCopyButton,
  CodeBlockContent,
  CodeBlockLine,
}
