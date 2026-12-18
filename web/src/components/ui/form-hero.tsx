import type { ReactNode } from "react"
import { styled } from "./_factory"

export interface FormHeroProps { children: ReactNode; className?: string }
export const FormHero = /*#__PURE__*/ styled("div", "min-w-0 rounded-xl bg-surface-2 px-3.5 py-3 desk:px-4 desk:py-3.5 transition-[box-shadow,background-color] duration-200 focus-within:bg-surface focus-within:shadow-ring", undefined, "FormHero")
export const HeroInput = /*#__PURE__*/ styled("input", "w-full min-w-0 border-0 bg-transparent p-0 text-heading-sm font-medium tracking-[-0.01em] text-ink outline-none focus-visible:shadow-none placeholder:font-normal placeholder:text-ink-4 disabled:cursor-not-allowed disabled:opacity-60", undefined, "HeroInput")
