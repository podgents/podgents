import type { ReactNode } from "react"
import { Field, FieldDescription, FieldError, FieldLabel } from "@/components/ui/field"
import { useI18n } from "@/lib/i18n"
import { cn } from "@/lib/cn"

export interface FormFieldProps {
  label?: ReactNode; hint?: ReactNode; error?: ReactNode; htmlFor?: string
  required?: boolean; labelHidden?: boolean; aside?: ReactNode; children: ReactNode; className?: string
}

export function FormField({ label, hint, error, htmlFor, required, labelHidden, aside, children, className }: FormFieldProps) {
  const { t } = useI18n()
  return (
    <Field data-invalid={error ? true : undefined} className={cn("gap-1.5", className)}>
      {label ? (
        <div className={cn(labelHidden ? "sr-only" : "flex min-h-5 flex-wrap items-center justify-between gap-x-2 gap-y-1")}>
          <FieldLabel htmlFor={htmlFor} className="min-w-0">
            {label}
            {required ? <><span className="ml-0.5 text-err" aria-hidden="true">*</span><span className="sr-only"> {t("common.required")}</span></> : null}
          </FieldLabel>
          {aside ? <span className="ml-auto flex shrink-0 items-center">{aside}</span> : null}
        </div>
      ) : null}
      {children}
      {error ? <FieldError>{error}</FieldError> : hint ? <FieldDescription>{hint}</FieldDescription> : null}
    </Field>
  )
}
