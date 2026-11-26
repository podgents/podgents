import { cn } from "@/lib/cn";

/**
 * Brand mark: four stone shards with inward-cut corners frame a shared central space.
 * Path data for the brand mark.
 */
export function LogoMark({ className }: { className?: string }) {
  return (
    <svg viewBox="0 0 128 128" className={cn("block", className)} aria-hidden="true">
      <path d="M24 12H59V39L39 59H12V24C12 17.373 17.373 12 24 12Z" fill="#173F35" />
      <path d="M69 12H104C110.627 12 116 17.373 116 24V59H89L69 39V12Z" fill="#D36B49" />
      <path d="M116 69V104C116 110.627 110.627 116 104 116H69V89L89 69H116Z" fill="#173F35" />
      <path d="M59 116H24C17.373 116 12 110.627 12 104V69H39L59 89V116Z" fill="#6B8A77" />
    </svg>
  );
}
