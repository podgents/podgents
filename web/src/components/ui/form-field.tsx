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
        // The aside action floats on the label line: a taller button must not push the
        // control down and break alignment with fields that have no action.
        // A hidden label keeps `sr-only` alone: mixing it with `relative` cancels its absolute
        // position, leaving a one-pixel strip of text inside the field.
        <div className={cn(labelHidden ? "sr-only" : "relative flex items-center gap-2")}>
          <FieldLabel htmlFor={htmlFor}>
            {label}
            {required ? (
              <span className="ml-0.5 text-err" aria-hidden="true">
                *
              </span>
            ) : null}
            {required ? <span className="sr-only"> {t("common.required")}</span> : null}
          </FieldLabel>
          {aside ? (
            <span className="absolute right-0 top-1/2 flex -translate-y-1/2 items-center">{aside}</span>
          ) : null}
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

