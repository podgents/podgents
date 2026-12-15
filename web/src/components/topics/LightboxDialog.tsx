import { useRef, type ReactNode } from "react";
import * as DialogPrimitive from "@radix-ui/react-dialog";

import { cn } from "@/lib/cn";
import { useI18n } from "@/lib/i18n";

export interface LightboxDialogProps {
  onClose: () => void;
  /** Disable Radix's mount auto-focus when the inner viewer manages its own focus. */
  autoFocus?: boolean;
  className?: string;
  children: ReactNode;
}

/**
 * Full-screen modal shell built on Radix Dialog for the image lightbox and its
 * loading overlays. Hosting the viewer inside Radix's DismissableLayer stack keeps
 * pointer interactions and Escape scoped to the lightbox so underlying sheets or
 * modals stay open when the image preview closes.
 */
export function LightboxDialog({ onClose, autoFocus = true, className, children }: LightboxDialogProps) {
  const { t } = useI18n();
  // Capture the active element on mount so closing restores focus when no DialogTrigger exists.
  const opener = useRef<HTMLElement | null>(
    typeof document !== "undefined" && document.activeElement instanceof HTMLElement
      ? document.activeElement
      : null,
  );

  return (
    <DialogPrimitive.Root
      open
      onOpenChange={(next) => {
        if (!next) onClose();
      }}
    >
      <DialogPrimitive.Portal>
        <DialogPrimitive.Overlay className="fixed inset-0 z-[9998] bg-transparent" />
        <DialogPrimitive.Content
          aria-modal="true"
          aria-describedby={undefined}
          onOpenAutoFocus={autoFocus ? undefined : (event) => event.preventDefault()}
          onCloseAutoFocus={(event) => {
            event.preventDefault();
            opener.current?.focus();
          }}
          className={cn("fixed inset-0 z-[9999] outline-none", className)}
        >
          <DialogPrimitive.Title className="sr-only">{t("chat.viewer.lightbox")}</DialogPrimitive.Title>
          {children}
        </DialogPrimitive.Content>
      </DialogPrimitive.Portal>
    </DialogPrimitive.Root>
  );
}
