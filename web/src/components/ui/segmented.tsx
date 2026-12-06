import type { ReactNode } from "react"

import { ToggleGroup, ToggleGroupItem } from "@/components/ui/toggle-group"
import { cn } from "@/lib/cn"

/**
 * Single-select toggle for the prototype's `.seg`, built on shadcn ToggleGroup (Radix):
 * arrow-key switching, roving focus and aria-pressed come from Radix;
 * the track uses surface-3 and the selected item is raised to surface (see toggle-group.tsx).
 * The track sizes to its buttons (`w-fit`), so it is not stretched full width in grid or column layouts.
 */
export interface SegmentedOption<T extends string> {
  value: T
  label: ReactNode
}

export interface SegmentedProps<T extends string> {
  value: T
  options: readonly SegmentedOption<T>[]
  onValueChange: (value: T) => void
  size?: "default" | "sm" | "lg"
  label?: string
  disabled?: boolean
  className?: string
}

export function Segmented<T extends string>({
  value,
  options,
  onValueChange,
  size = "default",
  label,
  disabled,
  className,
}: SegmentedProps<T>) {
  return (
    <ToggleGroup
      type="single"
      value={value}
      aria-label={label}
      disabled={disabled}
      className={cn("w-fit max-w-full", className)}
      onValueChange={(next) => {
        if (next) onValueChange(next as T)
      }}
    >
      {options.map((option) => (
        <ToggleGroupItem key={option.value} value={option.value} size={size}>
          {option.label}
        </ToggleGroupItem>
      ))}
    </ToggleGroup>
  )
}
