import { createContext, useCallback, useContext, useMemo, type ComponentProps, type CSSProperties, type ReactNode } from "react"
import { toast as sonnerToast, Toaster as Sonner } from "sonner"
import { Gent } from "@/components/gent/Gent"
import type { GentExpression } from "@/components/gent/geometry"
import { usePreferences } from "@/providers/preferences"
import { cn } from "@/lib/cn"

export interface ToastOptions { message: string; expression?: GentExpression; tone?: "default" | "error"; duration?: number; action?: { label: string; onClick: () => void } }
const ToastContext = /*#__PURE__*/ createContext<{ toast: (options: ToastOptions | string) => void } | null>(null)

const TOAST_BOTTOM_OFFSET = "max(calc(24px + var(--safe-bottom)), calc(var(--floating-composer-h, 0px) + 12px))"

export function Toaster(props: ComponentProps<typeof Sonner>) {
  const { resolvedTheme } = usePreferences()
  return (
    <Sonner
      theme={resolvedTheme} position="bottom-center"
      offset={{ bottom: TOAST_BOTTOM_OFFSET }}
      mobileOffset={{ bottom: TOAST_BOTTOM_OFFSET, left: "max(16px, var(--safe-left))", right: "max(16px, var(--safe-right))" }}
      gap={8} duration={2600} visibleToasts={3} closeButton={false}
      className="podgents-toaster [@media(max-width:600px)]:!w-auto"
      toastOptions={{ unstyled: false, classNames: { toast: "!bg-transparent !border-0 !shadow-none !p-0 !rounded-none !min-h-0 !text-ink-2 !left-0 !right-0 !w-fit !mx-auto", title: "!text-body", description: "!text-tiny" } }}
      style={{ "--normal-bg": "transparent", "--normal-border": "transparent" } as CSSProperties}
      {...props}
    />
  )
}

export function ToastProvider({ children }: { children: ReactNode }) {
  const toast = useCallback((options: ToastOptions | string) => {
    const v: ToastOptions = typeof options === "string" ? { message: options } : options
    sonnerToast.custom(
      (id) => (
        <div role="status" aria-live="polite" className={cn("flex animate-pop items-center gap-2.5 rounded-[10px] border border-transparent py-2 pl-2 pr-3.5 text-body shadow-lg [animation-duration:350ms]", v.tone === "error" ? "bg-err text-white dark:border-white/20" : "bg-brand-900 text-[#E9F0EC] dark:border-white/15 dark:bg-brand-800 dark:shadow-[0_14px_34px_-10px_rgba(0,0,0,0.75)]")}>
          <span className="w-[26px] flex-none"><Gent expression={v.expression ?? (v.tone === "error" ? "worried" : "happy")} /></span>
          <span>{v.message}</span>
          {v.action ? <button type="button" onClick={() => { sonnerToast.dismiss(id); v.action?.onClick() }} className="ml-1 rounded-md bg-white/15 px-2 py-0.5 text-tiny font-semibold text-white transition-colors duration-150 hover:bg-white/25 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-white/50">{v.action.label}</button> : null}
        </div>
      ),
      { duration: v.duration ?? (v.action ? 4200 : 2600), position: "bottom-center" },
    )
  }, [])
  const value = useMemo(() => ({ toast }), [toast])
  return <ToastContext.Provider value={value}>{children}<Toaster /></ToastContext.Provider>
}

export function useOptionalToast() {
  return useContext(ToastContext)
}

export function useToast() {
  const value = useContext(ToastContext)
  if (!value) throw new Error("useToast must be used inside <ToastProvider>")
  return value
}
