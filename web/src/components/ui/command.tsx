"use client"
import { createContext, forwardRef, useContext, type ComponentPropsWithoutRef, type ElementRef, type ReactNode } from "react"
import type { DialogProps } from "@radix-ui/react-dialog"
import { Command as Cmd } from "cmdk"
import { Search, X } from "lucide-react"
import { cn } from "@/lib/cn"
import { Dialog, DialogClose, DialogContent, DialogTitle } from "@/components/ui/dialog"
import { OVERLAY_CLOSE_CLS, styled, useCloseLabel } from "./_factory"

export const Command = /*#__PURE__*/ styled(Cmd, "flex h-full w-full flex-col overflow-hidden rounded-[14px] bg-surface text-ink")
export const CommandList = /*#__PURE__*/ styled(Cmd.List, "max-h-[min(420px,55dvh)] overflow-y-auto overflow-x-hidden p-2")
export const CommandEmpty = /*#__PURE__*/ styled(Cmd.Empty, "px-6 py-10 text-center")
export const CommandGroup = /*#__PURE__*/ styled(Cmd.Group, "overflow-hidden text-ink [&_[cmdk-group-heading]]:px-2.5 [&_[cmdk-group-heading]]:pb-1 [&_[cmdk-group-heading]]:pt-2 [&_[cmdk-group-heading]]:text-tiny [&_[cmdk-group-heading]]:text-ink-4")
export const CommandSeparator = /*#__PURE__*/ styled(Cmd.Separator, "my-1.5 h-px bg-line-soft")
export const CommandItem = /*#__PURE__*/ styled(Cmd.Item, "relative flex cursor-pointer select-none items-center gap-2.5 rounded-[10px] px-2.5 py-2 text-body-lg text-ink-2 outline-none data-[selected=true]:bg-surface-3 data-[selected=true]:text-ink data-[disabled=true]:pointer-events-none data-[disabled=true]:opacity-50")
export const CommandShortcut = /*#__PURE__*/ styled("span", "ml-auto hidden max-w-[35%] truncate text-tiny tracking-widest text-ink-4 desk:inline", undefined, "CommandShortcut")

const Ctx = /*#__PURE__*/ createContext(false)
export const CommandDialog = ({ children, title, ...props }: DialogProps & { title: string }) => (
  <Dialog {...props}>
    <DialogContent showClose={false} className="mt-[max(0.5rem,var(--safe-top))] w-full max-w-[620px] self-start gap-0 overflow-hidden rounded-[14px] border-line p-0 shadow-lg desk:mt-0 desk:self-center" data-command="true">
      <DialogTitle className="sr-only">{title}</DialogTitle>
      <Ctx.Provider value={true}><Command shouldFilter={false} loop>{children}</Command></Ctx.Provider>
    </DialogContent>
  </Dialog>
)
export const CommandInput = /*#__PURE__*/ forwardRef<ElementRef<typeof Cmd.Input>, ComponentPropsWithoutRef<typeof Cmd.Input> & { trailing?: ReactNode }>(({ className, trailing, ...props }, ref) => {
  const inDialog = useContext(Ctx)
  const closeLabel = useCloseLabel()
  return (
    <div className="flex items-center gap-2.5 border-b border-line px-4 py-3 desk:px-[18px] desk:py-3.5" cmdk-input-wrapper="">
      <Search className="ic flex-none text-ink-3" aria-hidden="true" />
      <Cmd.Input ref={ref} className={cn("flex h-6 w-full min-w-0 flex-1 rounded-none border-0 bg-transparent p-0 text-[16px] text-ink outline-none placeholder:text-ink-4 focus-visible:shadow-none disabled:cursor-not-allowed disabled:opacity-50 desk:text-[15px]", className)} {...props} />
      {trailing}
      {inDialog ? <><kbd className="hidden desk:inline">Esc</kbd><DialogClose className={cn(OVERLAY_CLOSE_CLS, "flex-none desk:hidden")} aria-label={closeLabel}><X className="ic" aria-hidden="true" /></DialogClose></> : null}
    </div>
  )
})
