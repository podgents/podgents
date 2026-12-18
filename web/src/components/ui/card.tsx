import { styled } from "./_factory"
export const Card = /*#__PURE__*/ styled("div", "min-w-0 rounded-lg border border-line bg-surface", { "data-slot": "card" }, "Card")
export const CardHeader = /*#__PURE__*/ styled("div", "flex flex-wrap items-center gap-x-2.5 gap-y-2 border-b border-line-soft px-4 py-3.5 desk:px-[18px]", { "data-slot": "card-header" }, "CardHeader")
export const CardTitle = /*#__PURE__*/ styled("h3", "m-0 text-base-lg font-semibold text-ink", { "data-slot": "card-title" }, "CardTitle")
export const CardDescription = /*#__PURE__*/ styled("p", "m-0 text-mini text-ink-3", { "data-slot": "card-description" }, "CardDescription")
export const CardContent = /*#__PURE__*/ styled("div", "px-4 py-3.5 desk:px-[18px] desk:py-4", { "data-slot": "card-content" }, "CardContent")
export const CardFooter = /*#__PURE__*/ styled("div", "flex flex-wrap items-center gap-2 border-t border-line-soft px-4 py-3.5 desk:px-[18px]", { "data-slot": "card-footer" }, "CardFooter")
