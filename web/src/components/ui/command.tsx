"use client"

import * as React from "react"
import { type DialogProps } from "@radix-ui/react-dialog"
import { Command as CommandPrimitive } from "cmdk"
import { Search, X } from "lucide-react"

import { cn } from "@/lib/cn"
import { Dialog, DialogClose, DialogContent, DialogTitle } from "@/components/ui/dialog"
import { translate, useI18nOptional } from "@/lib/i18n"
import { DEFAULT_LOCALE } from "@/lib/messages"

/**
 * shadcn Command (cmdk): filtering, arrow keys, Enter execution, and combobox
 * semantics are handled by cmdk. Styling follows prototype `.cmdk`: 620px panel,
 * top search row, group headings, 10px rounded items.
 */
const Command = React.forwardRef<
  React.ElementRef<typeof CommandPrimitive>,
  React.ComponentPropsWithoutRef<typeof CommandPrimitive>
>(({ className, ...props }, ref) => (
  <CommandPrimitive
    ref={ref}
    className={cn("flex h-full w-full flex-col overflow-hidden rounded-[14px] bg-surface text-ink", className)}
    {...props}
  />
))
Command.displayName = CommandPrimitive.displayName

const CommandDialogContext = React.createContext(false)

const CommandDialog = ({ children, title, ...props }: DialogProps & { title: string }) => {
  return (
    <Dialog {...props}>
      <DialogContent
        showClose={false}
        className="w-full max-w-[620px] self-start mt-[max(0.5rem,var(--safe-top))] gap-0 overflow-hidden rounded-[14px] border-line p-0 shadow-lg desk:mt-0 desk:self-center"
        data-command="true"
      >
        <DialogTitle className="sr-only">{title}</DialogTitle>
        <CommandDialogContext.Provider value={true}>
          <Command shouldFilter={false} loop>
            {children}
          </Command>
        </CommandDialogContext.Provider>
      </DialogContent>
    </Dialog>
  )
}

const CommandInput = React.forwardRef<
  React.ElementRef<typeof CommandPrimitive.Input>,
  React.ComponentPropsWithoutRef<typeof CommandPrimitive.Input> & { trailing?: React.ReactNode }
>(({ className, trailing, ...props }, ref) => {
  const inDialog = React.useContext(CommandDialogContext)
  const i18n = useI18nOptional()
  const closeLabel = i18n?.t("common.close") ?? translate(DEFAULT_LOCALE, "common.close")
  return (
    <div className="flex items-center gap-2.5 border-b border-line px-4 py-3 desk:px-[18px] desk:py-3.5" cmdk-input-wrapper="">
      <Search className="ic flex-none text-ink-3" aria-hidden="true" />
      <CommandPrimitive.Input
        ref={ref}
        className={cn(
          "flex h-6 w-full min-w-0 flex-1 rounded-none border-0 bg-transparent p-0 text-[16px] text-ink outline-none desk:text-[15px]",
          "placeholder:text-ink-4 focus-visible:shadow-none disabled:cursor-not-allowed disabled:opacity-50",
          className,
        )}
        {...props}
      />
      {trailing}
      {inDialog ? (
        <>
          {/* Touch screens have no Esc key, so show a close button on narrow viewports. */}
          <kbd className="hidden desk:inline">Esc</kbd>
          <DialogClose
            className="grid size-8 flex-none place-items-center rounded-[9px] text-ink-3 transition-colors duration-150 hover:bg-surface-3 hover:text-ink focus-visible:outline-none focus-visible:shadow-ring desk:hidden"
            aria-label={closeLabel}
          >
            <X className="ic" aria-hidden="true" />
          </DialogClose>
        </>
      ) : null}
    </div>
  )
})
CommandInput.displayName = CommandPrimitive.Input.displayName

const CommandList = React.forwardRef<
  React.ElementRef<typeof CommandPrimitive.List>,
  React.ComponentPropsWithoutRef<typeof CommandPrimitive.List>
>(({ className, ...props }, ref) => (
  <CommandPrimitive.List
    ref={ref}
    className={cn("max-h-[min(420px,55dvh)] overflow-y-auto overflow-x-hidden p-2", className)}
    {...props}
  />
))
CommandList.displayName = CommandPrimitive.List.displayName

const CommandEmpty = React.forwardRef<
  React.ElementRef<typeof CommandPrimitive.Empty>,
  React.ComponentPropsWithoutRef<typeof CommandPrimitive.Empty>
>(({ className, ...props }, ref) => (
  <CommandPrimitive.Empty ref={ref} className={cn("px-6 py-10 text-center", className)} {...props} />
))
CommandEmpty.displayName = CommandPrimitive.Empty.displayName

const CommandGroup = React.forwardRef<
  React.ElementRef<typeof CommandPrimitive.Group>,
  React.ComponentPropsWithoutRef<typeof CommandPrimitive.Group>
>(({ className, ...props }, ref) => (
  <CommandPrimitive.Group
    ref={ref}
    className={cn(
      "overflow-hidden text-ink",
      "[&_[cmdk-group-heading]]:px-2.5 [&_[cmdk-group-heading]]:pb-1 [&_[cmdk-group-heading]]:pt-2 [&_[cmdk-group-heading]]:text-tiny [&_[cmdk-group-heading]]:text-ink-4",
      className,
    )}
    {...props}
  />
))
CommandGroup.displayName = CommandPrimitive.Group.displayName

const CommandSeparator = React.forwardRef<
  React.ElementRef<typeof CommandPrimitive.Separator>,
  React.ComponentPropsWithoutRef<typeof CommandPrimitive.Separator>
>(({ className, ...props }, ref) => (
  <CommandPrimitive.Separator ref={ref} className={cn("my-1.5 h-px bg-line-soft", className)} {...props} />
))
CommandSeparator.displayName = CommandPrimitive.Separator.displayName

const CommandItem = React.forwardRef<
  React.ElementRef<typeof CommandPrimitive.Item>,
  React.ComponentPropsWithoutRef<typeof CommandPrimitive.Item>
>(({ className, ...props }, ref) => (
  <CommandPrimitive.Item
    ref={ref}
    className={cn(
      "relative flex cursor-pointer select-none items-center gap-2.5 rounded-[10px] px-2.5 py-2 text-body-lg text-ink-2 outline-none",
      "data-[selected=true]:bg-surface-3 data-[selected=true]:text-ink",
      "data-[disabled=true]:pointer-events-none data-[disabled=true]:opacity-50",
      className,
    )}
    {...props}
  />
))
CommandItem.displayName = CommandPrimitive.Item.displayName

const CommandShortcut = ({ className, ...props }: React.HTMLAttributes<HTMLSpanElement>) => (
  <span className={cn("ml-auto hidden max-w-[35%] truncate text-tiny tracking-widest text-ink-4 desk:inline", className)} {...props} />
)
CommandShortcut.displayName = "CommandShortcut"

export {
  Command,
  CommandDialog,
  CommandInput,
  CommandList,
  CommandEmpty,
  CommandGroup,
  CommandItem,
  CommandShortcut,
  CommandSeparator,
}

