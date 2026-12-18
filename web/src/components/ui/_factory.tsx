import { forwardRef, useRef, type ComponentPropsWithoutRef, type ComponentRef, type ElementType } from "react"
import { Slot } from "@radix-ui/react-slot"
import { X } from "lucide-react"
import { cn } from "@/lib/cn"
import { translate, useI18nOptional } from "@/lib/i18n"
import { DEFAULT_LOCALE } from "@/lib/messages"

type PropsRecord = { className?: string } & Record<string, unknown>

export const FIELD_INPUT_CLS = "flex w-full min-w-0 rounded-[10px] border border-line-2 bg-surface px-3 text-[16px] text-ink outline-none desk:text-base transition-[border-color,box-shadow] duration-150 placeholder:text-ink-4 focus-visible:border-brand-400 focus-visible:shadow-ring aria-invalid:border-err aria-invalid:shadow-[0_0_0_3px_var(--err-bg)] disabled:cursor-not-allowed disabled:opacity-60"
export const OVERLAY_CLOSE_CLS = "grid size-8 place-items-center rounded-[9px] text-ink-3 transition-colors duration-150 hover:bg-surface-3 hover:text-ink focus-visible:outline-none focus-visible:shadow-ring"
export const MENU_PANEL_CLS = "z-50 max-w-[calc(100vw-16px)] overflow-x-hidden rounded-[var(--r)] border border-line bg-surface p-0 text-ink shadow-lg"
export const MENU_ROW_CLS = "relative flex min-h-10 cursor-pointer select-none items-center py-1.5 text-body text-ink-2 outline-none transition-colors duration-150 desk:min-h-8 data-[highlighted]:bg-surface-3 data-[highlighted]:text-ink data-[disabled]:pointer-events-none data-[disabled]:opacity-50"

const nameOf = (Comp: ElementType, name?: string) => name ?? (typeof Comp === "string" ? Comp : (Comp as { displayName?: string }).displayName)

/** Creates a forwardRef styled wrapper preserving ref, props, defaults, and className merging. */
export function styled<C extends ElementType>(Comp: C, baseClass: string, defaults?: Record<string, unknown>, displayName?: string) {
  const Component = forwardRef<ComponentRef<C>, ComponentPropsWithoutRef<C>>((props, ref) => {
    const { className, ...rest } = props as PropsRecord
    const Tag = Comp as ElementType
    return <Tag ref={ref} {...defaults} {...rest} className={cn(baseClass, className)} />
  })
  Component.displayName = nameOf(Comp, displayName)
  return Component
}

/** Creates a forwardRef styled wrapper supporting Radix `asChild` composition. */
export function styledSlot<C extends ElementType>(Comp: C, baseClass: string, defaults?: Record<string, unknown>, displayName?: string) {
  const Component = forwardRef<ComponentRef<C>, ComponentPropsWithoutRef<C> & { asChild?: boolean }>((props, ref) => {
    const { className, asChild = false, ...rest } = props as PropsRecord & { asChild?: boolean }
    const Tag = (asChild ? Slot : Comp) as ElementType
    return <Tag ref={ref} {...defaults} {...rest} className={cn(baseClass, className)} />
  })
  Component.displayName = nameOf(Comp, displayName)
  return Component
}

/** Creates a forwardRef styled wrapper rendered inside a Radix Portal. */
export function styledPortal<C extends ElementType>(Portal: ElementType, Content: C, baseClass: string, defaults?: Record<string, unknown>, displayName?: string) {
  const Component = forwardRef<ComponentRef<C>, ComponentPropsWithoutRef<C>>((props, ref) => {
    const { className, ...rest } = props as PropsRecord
    const P = Portal; const Tag = Content as ElementType
    return <P><Tag ref={ref} {...defaults} {...rest} className={cn(baseClass, className)} /></P>
  })
  Component.displayName = nameOf(Content, displayName)
  return Component
}

export const useCloseLabel = (): string => useI18nOptional()?.t("common.close") ?? translate(DEFAULT_LOCALE, "common.close")
export function OverlayClose({ Close, className }: { Close: ElementType; className?: string }) {
  const closeLabel = useCloseLabel()
  return <Close className={cn(OVERLAY_CLOSE_CLS, className)}><X className="ic" aria-hidden="true" /><span className="sr-only">{closeLabel}</span></Close>
}
export function useRestoreFocus(open: boolean) {
  const opener = useRef<HTMLElement | null>(null)
  const wasOpen = useRef(open)
  if (open && !wasOpen.current) opener.current = document.activeElement instanceof HTMLElement ? document.activeElement : null
  wasOpen.current = open
  return (event: Event) => { event.preventDefault(); opener.current?.focus() }
}
