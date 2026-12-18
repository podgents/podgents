import { useMemo, type ComponentProps, type ReactNode } from "react"
import { cva, type VariantProps } from "class-variance-authority"
import { cn } from "@/lib/cn"
import { Label } from "@/components/ui/label"
import { Separator } from "@/components/ui/separator"
import { styled } from "./_factory"

export const FieldSet = /*#__PURE__*/ styled("fieldset", "flex flex-col gap-6 has-[>[data-slot=checkbox-group]]:gap-3 has-[>[data-slot=radio-group]]:gap-3", { "data-slot": "field-set" }, "FieldSet")
export const FieldGroup = /*#__PURE__*/ styled("div", "group/field-group @container/field-group flex w-full flex-col gap-7 data-[slot=checkbox-group]:gap-3 [&>[data-slot=field-group]]:gap-4", { "data-slot": "field-group" }, "FieldGroup")
export const FieldContent = /*#__PURE__*/ styled("div", "group/field-content flex flex-1 flex-col gap-1.5 leading-snug", { "data-slot": "field-content" }, "FieldContent")
export const FieldLabel = /*#__PURE__*/ styled(Label, "group/field-label peer/field-label flex w-fit gap-2 leading-snug group-data-[disabled=true]/field:opacity-50 has-[>[data-slot=field]]:w-full has-[>[data-slot=field]]:flex-col has-[>[data-slot=field]]:rounded-md has-[>[data-slot=field]]:border [&>[data-slot=field]]:p-4 has-data-[state=checked]:bg-primary/5 has-data-[state=checked]:border-primary dark:has-data-[state=checked]:bg-primary/10", { "data-slot": "field-label" }, "FieldLabel")
export const FieldTitle = /*#__PURE__*/ styled("div", "flex w-fit items-center gap-2 text-sm font-medium leading-snug group-data-[disabled=true]/field:opacity-50", { "data-slot": "field-label" }, "FieldTitle")
export const FieldDescription = /*#__PURE__*/ styled("p", "text-ink-3 text-small font-normal leading-normal group-has-[[data-orientation=horizontal]]/field:text-balance nth-last-2:-mt-1 last:mt-0 [[data-variant=legend]+&]:-mt-1.5 [&>a:hover]:text-primary [&>a]:underline [&>a]:underline-offset-4", { "data-slot": "field-description" }, "FieldDescription")

const fieldVariants = /*#__PURE__*/ cva("group/field data-[invalid=true]:text-err flex w-full gap-3", {
  variants: { orientation: {
    vertical: "flex-col [&>*:not([data-slot=toggle-group])]:w-full [&>.sr-only]:w-auto",
    horizontal: "flex-row items-center [&>[data-slot=field-label]]:flex-auto has-[>[data-slot=field-content]]:[&>[role=checkbox],[role=radio]]:mt-px has-[>[data-slot=field-content]]:items-start",
    responsive: "@md/field-group:flex-row @md/field-group:items-center @md/field-group:[&>*]:w-auto flex-col [&>*]:w-full [&>.sr-only]:w-auto @md/field-group:[&>[data-slot=field-label]]:flex-auto @md/field-group:has-[>[data-slot=field-content]]:items-start @md/field-group:has-[>[data-slot=field-content]]:[&>[role=checkbox],[role=radio]]:mt-px",
  } }, defaultVariants: { orientation: "vertical" },
})
export const Field = ({ className, orientation = "vertical", ...props }: ComponentProps<"div"> & VariantProps<typeof fieldVariants>) => (
  <div role="group" data-slot="field" data-orientation={orientation} className={cn(fieldVariants({ orientation }), className)} {...props} />
)
export const FieldLegend = ({ className, variant = "legend", ...props }: ComponentProps<"legend"> & { variant?: "legend" | "label" }) => (
  <legend data-slot="field-legend" data-variant={variant} className={cn("mb-3 font-medium data-[variant=legend]:text-base data-[variant=label]:text-sm", className)} {...props} />
)
export const FieldSeparator = ({ children, className, ...props }: ComponentProps<"div"> & { children?: ReactNode }) => (
  <div data-slot="field-separator" data-content={!!children} className={cn("relative -my-2 h-5 text-sm group-data-[variant=outline]/field-group:-mb-2", className)} {...props}>
    <Separator className="absolute inset-0 top-1/2" />
    {children ? <span className="bg-background text-muted-foreground relative mx-auto block w-fit px-2" data-slot="field-separator-content">{children}</span> : null}
  </div>
)
export function FieldError({ className, children, errors, ...props }: ComponentProps<"div"> & { errors?: Array<{ message?: string } | undefined> }) {
  const content = useMemo(() => (children || !errors ? (children ?? null) : errors.length === 1 && errors[0]?.message ? errors[0].message : <ul className="ml-4 flex list-disc flex-col gap-1">{errors.map((e, i) => e?.message && <li key={i}>{e.message}</li>)}</ul>), [children, errors])
  return content ? <div role="alert" data-slot="field-error" className={cn("text-err text-small font-normal", className)} {...props}>{content}</div> : null
}
