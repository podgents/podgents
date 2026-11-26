import { createContext, useCallback, useContext, useMemo, type ReactNode } from "react"
import { toast as sonnerToast } from "sonner"

import { Gent } from "@/components/gent/Gent"
import type { GentExpression } from "@/components/gent/geometry"
import { Toaster } from "@/components/ui/sonner"
import { cn } from "@/lib/cn"

/**
 * Toast: bottom-centered stack, each item slides up, gone after 2.6s.
 * Backed by shadcn's Sonner, which handles queueing, timing, `role=status`
 * announcements, and reduced motion; this layer only supplies PodGents
 * content (Gent expression + one line) and semantic colors.
 */
export interface ToastOptions {
  message: string
  expression?: GentExpression
  tone?: "default" | "error"
  /** Milliseconds; defaults to 2600. */
  duration?: number
}

interface ToastContextValue {
  toast: (options: ToastOptions | string) => void
}

const ToastContext = createContext<ToastContextValue | null>(null)

export function ToastProvider({ children }: { children: ReactNode }) {
  const toast = useCallback((options: ToastOptions | string) => {
    const value: ToastOptions = typeof options === "string" ? { message: options } : options
    const expression = value.expression ?? (value.tone === "error" ? "worried" : "happy")

    sonnerToast.custom(
      () => (
        <div
          role="status"
          aria-live="polite"
          className={cn(
            // Override only the pop duration; keyframes and easing stay unchanged.
            "flex animate-pop items-center gap-2.5 rounded-[10px] py-2 pl-2 pr-3.5 text-body shadow-lg [animation-duration:350ms]",
            value.tone === "error" ? "bg-err text-white" : "bg-brand-900 text-[#E9F0EC]",
          )}
        >
          <span className="w-[26px] flex-none">
            <Gent expression={expression} />
          </span>
          <span>{value.message}</span>
        </div>
      ),
      { duration: value.duration ?? 2600, position: "bottom-center" },
    )
  }, [])

  const value = useMemo<ToastContextValue>(() => ({ toast }), [toast])

  return (
    <ToastContext.Provider value={value}>
      {children}
      <Toaster />
    </ToastContext.Provider>
  )
}

export function useToast(): ToastContextValue {
  const value = useContext(ToastContext)
  if (!value) throw new Error("useToast must be used inside <ToastProvider>")
  return value
}
