import type { ComponentProps } from "react"
import { cn } from "@/lib/cn"
import { styled } from "./_factory"

export const Breadcrumb = /*#__PURE__*/ styled("nav", "min-w-0", { "aria-label": "breadcrumb", "data-slot": "breadcrumb" }, "Breadcrumb")
export const BreadcrumbList = /*#__PURE__*/ styled("ol", "flex min-w-0 flex-wrap items-center gap-1.5 text-body text-ink-3", { "data-slot": "breadcrumb-list" }, "BreadcrumbList")
export const BreadcrumbItem = /*#__PURE__*/ styled("li", "flex min-w-0 items-center gap-1.5", { "data-slot": "breadcrumb-item" }, "BreadcrumbItem")
export const BreadcrumbPage = /*#__PURE__*/ styled("span", "truncate font-semibold text-ink", { "data-slot": "breadcrumb-page", role: "link", "aria-disabled": "true", "aria-current": "page" }, "BreadcrumbPage")
export const BreadcrumbSeparator = ({ children, className, ...props }: ComponentProps<"li">) => (
  <li data-slot="breadcrumb-separator" role="presentation" aria-hidden="true" className={cn("text-ink-4", className)} {...props}>{children ?? "/"}</li>
)
