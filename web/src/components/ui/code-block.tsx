import { useEffect, useState, type ComponentProps } from "react"
import { Check, Copy } from "lucide-react"
import { cva, type VariantProps } from "class-variance-authority"
import { Button } from "@/components/ui/button"
import { useOptionalToast } from "@/components/ui/toast"
import { copyTextToClipboard } from "@/lib/clipboard"
import { useI18nOptional } from "@/lib/i18n"
import { cn } from "@/lib/cn"
import { styled } from "./_factory"

const blockVariants = /*#__PURE__*/ cva("group/code-block relative my-2 flex w-full min-w-0 flex-col overflow-hidden rounded-lg border border-code-line bg-code-bg text-code-fg", {
  variants: { variant: { default: "", outline: "border-line-soft bg-surface-2 text-ink-2", destructive: "border-err-line" } }, defaultVariants: { variant: "default" },
})
const lineVariants = /*#__PURE__*/ cva("relative -mx-3.5 block px-3.5", {
  variants: { variant: { default: "", added: "bg-code-add", removed: "bg-code-del text-code-del-fg", highlighted: "bg-code-head" } }, defaultVariants: { variant: "default" },
})
export const CodeBlock = ({ className, variant = "default", size = "default", ...props }: ComponentProps<"div"> & VariantProps<typeof blockVariants> & { size?: "default" | "sm" }) => (
  <div data-slot="code-block" data-variant={variant} data-size={size} className={cn(blockVariants({ variant }), className)} {...props} />
)
export const CodeBlockHeader = /*#__PURE__*/ styled("div", "flex min-w-0 shrink-0 items-center gap-2 border-b border-code-line bg-code-head px-3 py-2 text-tiny text-code-muted group-data-[variant=outline]/code-block:border-line-soft group-data-[variant=outline]/code-block:bg-transparent group-data-[variant=outline]/code-block:text-ink-3", { "data-slot": "code-block-header" }, "CodeBlockHeader")
export const CodeBlockTitle = /*#__PURE__*/ styled("div", "min-w-0 truncate font-mono text-tiny text-code-muted", { "data-slot": "code-block-title" }, "CodeBlockTitle")
export const CodeBlockActions = /*#__PURE__*/ styled("div", "ms-auto flex shrink-0 items-center gap-1", { "data-slot": "code-block-actions" }, "CodeBlockActions")

export function CodeBlockCopyButton({ value, className, onClick, ...props }: ComponentProps<typeof Button> & { value: string }) {
  const i18n = useI18nOptional(); const toastCtx = useOptionalToast(); const [copied, setCopied] = useState(false)
  const label = copied ? (i18n?.t("common.copied") ?? "Copied") : (i18n?.t("common.copy") ?? "Copy")
  useEffect(() => { if (!copied) return; const id = window.setTimeout(() => setCopied(false), 2000); return () => window.clearTimeout(id) }, [copied])
  return (
    <>
      <Button data-slot="code-block-copy-button" data-copied={copied || undefined} variant="ghost" size="icon-xs" aria-label={label} title={label} className={cn("text-code-muted hover:bg-code-head hover:text-code-fg group-data-[variant=outline]/code-block:text-ink-3 group-data-[variant=outline]/code-block:hover:bg-surface-3 group-data-[variant=outline]/code-block:hover:text-ink", className)} onClick={(e) => { onClick?.(e); void copyTextToClipboard(value).then((ok) => { if (ok) setCopied(true); else toastCtx?.toast({ message: i18n?.t("common.copyFailed") ?? "Copy failed; please copy manually", tone: "error" }) }) }} {...props}>
        {copied ? <Check className="ic" aria-hidden="true" /> : <Copy className="ic" aria-hidden="true" />}
      </Button>
      <span aria-live="polite" className="sr-only">{copied ? label : ""}</span>
    </>
  )
}
export function CodeBlockContent({ className, children, wrap = false, style, ...props }: ComponentProps<"pre"> & { wrap?: boolean }) {
  const lines = typeof children === "string" ? children.replace(/\n$/, "").split("\n") : null
  return <pre data-slot="code-block-content" data-wrap={wrap || undefined} dir="ltr" tabIndex={0} style={style} className={cn("m-0 min-h-0 min-w-0 overflow-auto px-3.5 py-2.5 font-mono text-[12.5px] leading-[1.65] outline-none data-[wrap=true]:whitespace-pre-wrap data-[wrap=true]:break-words", className)} {...props}><code data-slot="code-block-code" className="block min-w-max [pre[data-wrap=true]_&]:min-w-0">{lines ? lines.map((line, i) => <CodeBlockLine key={i}>{line}</CodeBlockLine>) : children}</code></pre>
}
export const CodeBlockLine = ({ className, variant = "default", children, ...props }: ComponentProps<"span"> & VariantProps<typeof lineVariants>) => (
  <span data-slot="code-block-line" data-variant={variant} className={cn(lineVariants({ variant }), className)} {...props}>{children === undefined || children === null || children === "" ? " " : children}</span>
)
