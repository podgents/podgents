import type { ReactNode } from "react"

import { Field, FieldDescription, FieldError, FieldLabel } from "@/components/ui/field"
import { useI18n } from "@/lib/i18n"
import { cn } from "@/lib/cn"

/**
 * One form row: label + control + hint/error.
 * Composes the shadcn Field primitives (Field / FieldLabel / FieldDescription / FieldError);
 * validation state uses `data-invalid` + `aria-invalid`, and errors render below the field
 * while keeping entered values.
 */
export interface FormFieldProps {
  label?: ReactNode
  hint?: ReactNode
  error?: ReactNode
  htmlFor?: string
  /** Required marker; set only when the server or form actually requires this field. */
  required?: boolean
  /** Describe the field with screen-reader/placeholder text only, no visual label (e.g. a primary form item). */
  labelHidden?: boolean
  /** Action to the right of the label (e.g. "Forgot password?"). */
  aside?: ReactNode
  children: ReactNode
  className?: string
}

export function FormField({ label, hint, error, htmlFor, required, labelHidden, aside, children, className }: FormFieldProps) {
  const { t } = useI18n()
  return (
    <Field data-invalid={error ? true : undefined} className={cn("gap-1.5", className)}>
      {label ? (
        // Keep label and aside in normal flow so narrow viewports wrap instead of overlapping.
        // A hidden label keeps `sr-only` alone: mixing it with `relative` cancels its absolute
        // position, leaving a one-pixel strip of text inside the field.
        <div
          className={cn(
            labelHidden ? "sr-only" : "flex min-h-5 flex-wrap items-center justify-between gap-x-2 gap-y-1",
          )}
        >
          <FieldLabel htmlFor={htmlFor} className="min-w-0">
            {label}
            {required ? (
              <span className="ml-0.5 text-err" aria-hidden="true">
                *
              </span>
            ) : null}
            {required ? <span className="sr-only"> {t("common.required")}</span> : null}
          </FieldLabel>
          {aside ? <span className="ml-auto flex shrink-0 items-center">{aside}</span> : null}
        </div>
      ) : null}
      {children}
      {error ? (
        <FieldError>{error}</FieldError>
      ) : hint ? (
        <FieldDescription>{hint}</FieldDescription>
      ) : null}
    </Field>
  )
}

