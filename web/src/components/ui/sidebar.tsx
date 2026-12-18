import { createContext, forwardRef, useCallback, useContext, useEffect, useMemo, useRef, useState, type ComponentProps, type CSSProperties, type ElementRef, type FocusEvent, type ReactNode } from "react"
import { Slot } from "@radix-ui/react-slot"
import { cva, type VariantProps } from "class-variance-authority"
import { PanelLeft } from "lucide-react"
import { useIsMobile } from "@/hooks/use-mobile"
import { cn } from "@/lib/cn"
import { translate, useI18nOptional } from "@/lib/i18n"
import { DEFAULT_LOCALE } from "@/lib/messages"
import { Button } from "@/components/ui/button"
import { Separator } from "@/components/ui/separator"
import { Sheet, SheetContent, SheetDescription, SheetHeader, SheetTitle } from "@/components/ui/sheet"
import { Tooltip, TooltipContent, TooltipProvider, TooltipTrigger } from "@/components/ui/tooltip"
import { styled, styledSlot } from "./_factory"

export const SIDEBAR_WIDTH = "232px"
export const SIDEBAR_WIDTH_ICON = "68px"

function useHoverless() {
  const [hoverless, setHoverless] = useState(() => typeof window !== "undefined" && !!window.matchMedia?.("(hover: none)").matches)
  useEffect(() => {
    const mql = typeof window !== "undefined" ? window.matchMedia?.("(hover: none)") : undefined
    if (!mql) return
    const onChange = () => setHoverless(mql.matches)
    mql.addEventListener("change", onChange); onChange()
    return () => mql.removeEventListener("change", onChange)
  }, [])
  return hoverless
}

type SidebarContextProps = {
  state: "expanded" | "collapsed"; open: boolean; setOpen: (open: boolean) => void
  openMobile: boolean; setOpenMobile: (open: boolean) => void; isMobile: boolean
  toggleSidebar: () => void; pinSidebar: (pinned: boolean) => void; hoverExpand: boolean; fixedExpanded: boolean
  hoverHandlers: { onMouseEnter: () => void; onMouseLeave: () => void; onFocusCapture: (e: FocusEvent<HTMLElement>) => void; onBlurCapture: (e: FocusEvent<HTMLElement>) => void }
}
const SidebarContext = /*#__PURE__*/ createContext<SidebarContextProps | null>(null)
export const useOptionalSidebar = () => useContext(SidebarContext)
export function useSidebar() { const ctx = useContext(SidebarContext); if (!ctx) throw new Error("useSidebar must be used within a SidebarProvider."); return ctx }

export const SidebarProvider = /*#__PURE__*/ forwardRef<HTMLDivElement, ComponentProps<"div"> & { defaultOpen?: boolean; open?: boolean; onOpenChange?: (open: boolean) => void; hoverExpand?: boolean }>(
  ({ defaultOpen = false, open: openProp, onOpenChange: setOpenProp, hoverExpand = false, className, style, children, ...props }, ref) => {
    const isMobile = useIsMobile(); const hoverless = useHoverless()
    const [openMobile, setOpenMobile] = useState(false); const [_open, _setOpen] = useState(defaultOpen)
    const [hovering, setHovering] = useState(false); const [focusWithin, setFocusWithin] = useState(false); const [pinCount, setPinCount] = useState(0)
    const timer = useRef<number | null>(null)
    const fixedExpanded = hoverExpand && hoverless && !isMobile
    const effectiveHover = hoverExpand && !hoverless
    const open = openProp ?? (fixedExpanded ? true : effectiveHover ? hovering || focusWithin || pinCount > 0 : _open)
    const state = open ? "expanded" : "collapsed"
    const clearTimer = useCallback(() => { if (timer.current !== null) { window.clearTimeout(timer.current); timer.current = null } }, [])
    const setOpen = useCallback((v: boolean | ((v: boolean) => boolean)) => (setOpenProp ?? _setOpen)(typeof v === "function" ? v(_open) : v), [setOpenProp, _open])
    const pinSidebar = useCallback((p: boolean) => setPinCount((c) => Math.max(0, c + (p ? 1 : -1))), [])
    const toggleSidebar = useCallback(() => { if (isMobile) setOpenMobile((v) => !v); else if (!fixedExpanded) setHovering((v) => !v) }, [isMobile, fixedExpanded])

    useEffect(() => {
      const onKey = (e: KeyboardEvent) => { if (e.key === "b" && (e.metaKey || e.ctrlKey)) { e.preventDefault(); toggleSidebar() } }
      window.addEventListener("keydown", onKey)
      return () => window.removeEventListener("keydown", onKey)
    }, [toggleSidebar])
    useEffect(() => clearTimer, [clearTimer])

    const hoverHandlers = useMemo(() => ({
      onMouseEnter: () => { if (effectiveHover && !isMobile) { clearTimer(); setHovering(true) } },
      onMouseLeave: () => { if (effectiveHover && !isMobile) { clearTimer(); timer.current = window.setTimeout(() => setHovering(false), 160) } },
      onFocusCapture: (e: FocusEvent<HTMLElement>) => { if (effectiveHover && !isMobile && e.currentTarget.contains(e.target as Node)) { clearTimer(); setFocusWithin((e.target as HTMLElement | null)?.matches?.(":focus-visible") ?? true) } },
      onBlurCapture: (e: FocusEvent<HTMLElement>) => { if (effectiveHover && !isMobile && e.currentTarget.contains(e.target as Node) && (!e.relatedTarget || !e.currentTarget.contains(e.relatedTarget as Node))) setFocusWithin(false) },
    }), [effectiveHover, isMobile, clearTimer])

    const ctx = useMemo<SidebarContextProps>(
      () => ({ state, open, setOpen, isMobile, openMobile, setOpenMobile, toggleSidebar, pinSidebar, hoverExpand: effectiveHover, fixedExpanded, hoverHandlers }),
      [state, open, setOpen, isMobile, openMobile, toggleSidebar, pinSidebar, effectiveHover, fixedExpanded, hoverHandlers],
    )
    return (
      <SidebarContext.Provider value={ctx}>
        <TooltipProvider delayDuration={200}>
          <div ref={ref} style={{ "--sidebar-width": SIDEBAR_WIDTH, "--sidebar-width-icon": SIDEBAR_WIDTH_ICON, ...style } as CSSProperties} className={cn("group/sidebar-wrapper flex h-dvh w-full overflow-hidden", className)} {...props}>{children}</div>
        </TooltipProvider>
      </SidebarContext.Provider>
    )
  },
)

export const Sidebar = /*#__PURE__*/ forwardRef<HTMLDivElement, ComponentProps<"div"> & { side?: "left" | "right"; variant?: "sidebar" | "floating" | "inset"; collapsible?: "offcanvas" | "icon" | "none" }>(
  ({ side = "left", variant = "sidebar", collapsible = "icon", className, children, ...props }, ref) => {
    const { isMobile, state, openMobile, setOpenMobile, hoverExpand, fixedExpanded, hoverHandlers } = useSidebar()
    const i18n = useI18nOptional()
    const t = (key: "shell.navigation" | "shell.navigationDescription") => i18n?.t(key) ?? translate(DEFAULT_LOCALE, key)
    if (collapsible === "none") return <div ref={ref} className={cn("flex h-full w-[--sidebar-width] flex-col bg-sidebar text-sidebar-foreground", className)} {...props}>{children}</div>
    if (isMobile) {
      return (
        <Sheet open={openMobile} onOpenChange={setOpenMobile}>
          <SheetContent data-sidebar="sidebar" data-mobile="true" side={side} className="w-[min(84vw,272px)] gap-0 border-r border-line bg-surface-2 p-0">
            <SheetHeader className="sr-only"><SheetTitle>{t("shell.navigation")}</SheetTitle><SheetDescription>{t("shell.navigationDescription")}</SheetDescription></SheetHeader>
            <div className="flex h-full min-h-0 w-full flex-col overflow-hidden pt-[var(--safe-top)] pb-[var(--safe-bottom)] [&>[data-sidebar=header]]:pr-14">{children}</div>
          </SheetContent>
        </Sheet>
      )
    }
    const widthCls = fixedExpanded ? "w-[--sidebar-width]" : hoverExpand ? "w-[--sidebar-width-icon]" : "group-data-[collapsible=icon]:w-[--sidebar-width-icon] group-data-[collapsible=offcanvas]:w-0"
    return (
      <div ref={ref} className="group peer hidden text-sidebar-foreground desk:block" data-state={state} data-collapsible={state === "collapsed" ? collapsible : ""} data-hover-expand={hoverExpand || fixedExpanded ? "true" : undefined} data-touch-expanded={fixedExpanded ? "true" : undefined} data-variant={variant} data-side={side} data-slot="sidebar" {...hoverHandlers}>
        <div data-slot="sidebar-gap" className={cn("relative w-[--sidebar-width] bg-transparent transition-[width] duration-300 ease-ease group-data-[side=right]:rotate-180", widthCls)} />
        <div data-slot="sidebar-panel" className={cn("fixed inset-y-0 z-30 hidden h-dvh w-[--sidebar-width] flex-col overflow-hidden border-r border-line bg-surface-2 transition-[width,box-shadow] duration-300 ease-ease desk:flex", !fixedExpanded && "group-data-[state=expanded]:shadow-lg", side === "left" ? "left-0" : "right-0 border-l border-r-0", widthCls, !fixedExpanded && hoverExpand && "group-data-[state=expanded]:w-[--sidebar-width]", className)} {...props}>
          <div data-sidebar="sidebar" className="flex h-full w-full flex-col overflow-hidden">{children}</div>
        </div>
      </div>
    )
  },
)

export const SidebarTrigger = /*#__PURE__*/ forwardRef<ElementRef<typeof Button>, ComponentProps<typeof Button>>(({ className, onClick, ...props }, ref) => {
  const sidebar = useContext(SidebarContext); const i18n = useI18nOptional()
  if (!sidebar) return null
  return <Button ref={ref} data-sidebar="trigger" variant="ghost" size="icon" className={className} onClick={(e) => { onClick?.(e); sidebar.toggleSidebar() }} {...props}><PanelLeft className="ic" aria-hidden="true" /><span className="sr-only">{i18n?.t("shell.openNavigation") ?? translate(DEFAULT_LOCALE, "shell.openNavigation")}</span></Button>
})

export const SidebarInset = /*#__PURE__*/ styled("main", "relative flex h-dvh min-w-0 flex-1 flex-col overflow-hidden bg-bg", { "data-slot": "sidebar-inset" }, "SidebarInset")
export const SidebarHeader = /*#__PURE__*/ styled("div", "flex flex-col gap-1.5 px-3 py-3.5", { "data-sidebar": "header" }, "SidebarHeader")
export const SidebarFooter = /*#__PURE__*/ styled("div", "mt-auto flex flex-col gap-1 px-3 pb-3.5", { "data-sidebar": "footer" }, "SidebarFooter")
export const SidebarSeparator = /*#__PURE__*/ styled(Separator, "mx-2 w-auto bg-line-soft", { "data-sidebar": "separator" }, "SidebarSeparator")
export const SidebarContent = /*#__PURE__*/ styled("div", "flex min-h-0 flex-1 flex-col gap-1 overflow-y-auto overflow-x-hidden", { "data-sidebar": "content" }, "SidebarContent")
export const SidebarGroup = /*#__PURE__*/ styled("div", "relative flex w-full min-w-0 flex-col px-3", { "data-sidebar": "group" }, "SidebarGroup")
export const SidebarGroupLabel = /*#__PURE__*/ styledSlot("div", "flex h-5 shrink-0 items-center px-2.5 text-micro uppercase tracking-[0.06em] text-ink-4 transition-opacity duration-150 ease-ease group-data-[collapsible=icon]:pointer-events-none group-data-[collapsible=icon]:opacity-0", { "data-sidebar": "group-label" }, "SidebarGroupLabel")
export const SidebarGroupContent = /*#__PURE__*/ styled("div", "w-full", { "data-sidebar": "group-content" }, "SidebarGroupContent")
export const SidebarMenu = /*#__PURE__*/ styled("ul", "flex w-full min-w-0 flex-col gap-1 group-data-[collapsible=icon]:items-center", { "data-sidebar": "menu" }, "SidebarMenu")
export const SidebarMenuItem = /*#__PURE__*/ styled("li", "group/menu-item relative w-full", { "data-sidebar": "menu-item" }, "SidebarMenuItem")
export const SidebarMenuLabel = /*#__PURE__*/ styled("span", "min-w-0 flex-1 truncate transition-opacity duration-150 ease-ease group-data-[collapsible=icon]:pointer-events-none group-data-[collapsible=icon]:opacity-0", { "data-sidebar": "menu-label" }, "SidebarMenuLabel")
export const SidebarMenuBadge = /*#__PURE__*/ styled("div", "pointer-events-none absolute right-2 flex h-5 min-w-5 select-none items-center justify-center rounded-[6px] px-1 font-mono text-micro tabular-nums text-ink-4 peer-data-[active=true]/menu-button:text-ink-3 group-data-[collapsible=icon]:hidden", { "data-sidebar": "menu-badge" }, "SidebarMenuBadge")
export const SidebarMenuSub = /*#__PURE__*/ styled("ul", "mx-3.5 flex min-w-0 flex-col gap-0.5 border-l border-line px-2.5 py-0.5 group-data-[collapsible=icon]:hidden", { "data-sidebar": "menu-sub" }, "SidebarMenuSub")
export const SidebarMenuSubItem = /*#__PURE__*/ styled("li", "", undefined, "SidebarMenuSubItem")

const menuBtnVariants = /*#__PURE__*/ cva(
  "peer/menu-button flex w-full items-center gap-2.5 overflow-hidden rounded-sm text-left text-body-lg text-ink-2 outline-none transition-colors duration-150 hover:bg-surface-3 hover:text-ink focus-visible:outline-none focus-visible:shadow-ring disabled:pointer-events-none disabled:opacity-50 aria-disabled:pointer-events-none aria-disabled:opacity-50 data-[active=true]:bg-surface data-[active=true]:font-semibold data-[active=true]:text-ink data-[active=true]:shadow-[inset_0_0_0_1px_var(--line)] [&>svg]:shrink-0 group-data-[collapsible=icon]:w-full",
  { variants: { variant: { default: "", outline: "shadow-[inset_0_0_0_1px_var(--line)]" }, size: { default: "h-10 px-2.5", sm: "h-7 px-2 text-mini", lg: "h-12 px-2.5" } }, defaultVariants: { variant: "default", size: "default" } },
)
export const SidebarMenuButton = /*#__PURE__*/ forwardRef<HTMLButtonElement, ComponentProps<"button"> & { asChild?: boolean; isActive?: boolean; tooltip?: string | ComponentProps<typeof TooltipContent> } & VariantProps<typeof menuBtnVariants>>(
  ({ asChild = false, isActive = false, variant = "default", size = "default", tooltip, className, ...props }, ref) => {
    const Comp = asChild ? Slot : "button"
    const { isMobile, state, hoverExpand } = useSidebar()
    const showTooltip = state === "collapsed" && !isMobile && !hoverExpand
    const [open, setOpen] = useState(false)
    useEffect(() => { if (!showTooltip) setOpen(false) }, [showTooltip])
    const btn = <Comp ref={ref} data-sidebar="menu-button" data-size={size} data-active={isActive} className={cn(menuBtnVariants({ variant, size }), className)} {...props} />
    return !tooltip ? btn : <Tooltip open={showTooltip && open} onOpenChange={(next) => setOpen(showTooltip ? next : false)}><TooltipTrigger asChild>{btn}</TooltipTrigger>{showTooltip ? <TooltipContent side="right" align="center" {...(typeof tooltip === "string" ? { children: tooltip } : tooltip)} /> : null}</Tooltip>
  },
)
export const SidebarIconSlot = ({ className, width = "w-9", children }: { className?: string; width?: string; children: ReactNode }) => (
  <span data-sidebar="icon-slot" aria-hidden="true" className={cn("grid h-full flex-none place-items-center transition-[width] duration-300 ease-ease", width, "group-data-[collapsible=icon]:w-11", className)}>{children}</span>
)
export const SidebarMenuAction = /*#__PURE__*/ forwardRef<HTMLButtonElement, ComponentProps<"button"> & { asChild?: boolean; showOnHover?: boolean }>(
  ({ className, asChild = false, showOnHover = false, ...props }, ref) => { const Comp = asChild ? Slot : "button"; return <Comp ref={ref} data-sidebar="menu-action" className={cn("absolute right-1.5 top-2.5 flex aspect-square w-5 items-center justify-center rounded-[6px] p-0 text-ink-3 outline-none transition-colors duration-150 hover:bg-surface-3 hover:text-ink focus-visible:outline-none focus-visible:shadow-ring [&>svg]:size-3.5 [&>svg]:shrink-0", showOnHover && "group-focus-within/menu-item:opacity-100 group-hover/menu-item:opacity-100 data-[state=open]:opacity-100 desk:opacity-0", className)} {...props} /> },
)
export const SidebarMenuSubButton = /*#__PURE__*/ forwardRef<HTMLAnchorElement, ComponentProps<"a"> & { asChild?: boolean; size?: "sm" | "md"; isActive?: boolean }>(
  ({ asChild = false, size = "md", isActive, className, ...props }, ref) => { const Comp = asChild ? Slot : "a"; return <Comp ref={ref} data-sidebar="menu-sub-button" data-size={size} data-active={isActive} className={cn("flex h-7 min-w-0 items-center gap-2 overflow-hidden rounded-[6px] px-2 text-ink-2 outline-none hover:bg-surface-3 hover:text-ink focus-visible:outline-none focus-visible:shadow-ring data-[active=true]:bg-surface data-[active=true]:text-ink [&>span:last-child]:truncate [&>svg]:size-4 [&>svg]:shrink-0 group-data-[collapsible=icon]:hidden", size === "sm" ? "text-mini" : "text-body", className)} {...props} /> },
)
