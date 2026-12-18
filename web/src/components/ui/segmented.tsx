import type { ReactNode } from "react"
import { ToggleGroup, ToggleGroupItem } from "@/components/ui/toggle-group"
import { cn } from "@/lib/cn"

export interface SegmentedOption<T extends string> { value: T; label: ReactNode }
export interface SegmentedProps<T extends string> {
  value: T; options: readonly SegmentedOption<T>[]; onValueChange: (value: T) => void
  size?: "default" | "sm" | "lg"; label?: string; disabled?: boolean; className?: string
}

export function Segmented<T extends string>({ value, options, onValueChange, size = "default", label, disabled, className }: SegmentedProps<T>) {
  return (
    <ToggleGroup type="single" value={value} aria-label={label} disabled={disabled} className={cn("w-fit max-w-full", className)} onValueChange={(next) => { if (next) onValueChange(next as T) }}>
      {options.map((o) => <ToggleGroupItem key={o.value} value={o.value} size={size}>{o.label}</ToggleGroupItem>)}
    </ToggleGroup>
  )
}
