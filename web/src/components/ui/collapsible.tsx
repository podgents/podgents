import * as CollapsiblePrimitive from "@radix-ui/react-collapsible"

/**
 * shadcn Collapsible (Radix): Radix handles expanded/collapsed state and aria.
 * Used by run-log tool steps for "expand to view output" instead of manual open state.
 */
const Collapsible = CollapsiblePrimitive.Root
const CollapsibleTrigger = CollapsiblePrimitive.Trigger
const CollapsibleContent = CollapsiblePrimitive.Content

export { Collapsible, CollapsibleTrigger, CollapsibleContent }
