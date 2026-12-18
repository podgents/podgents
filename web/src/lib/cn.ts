import { clsx, type ClassValue } from "clsx";
import { extendTailwindMerge } from "tailwind-merge";

const FONT_SIZES = ["micro", "tiny", "small", "mini", "body", "body-lg", "base", "base-lg", "lead", "title", "title-lg", "heading-sm", "heading", "display"];
const TEXT_COLORS = [
  "ink", "ink-2", "ink-3", "ink-4", "on-brand", "brand", "brand-950", "brand-900", "brand-800", "brand-600", "brand-500", "brand-400",
  "brand-solid", "brand-solid-hover", "brand-soft", "sage", "sage-300", "sage-200", "sage-100", "sage-50",
  "terra", "terra-600", "terra-200", "terra-100", "terra-50", "terra-soft", "paper", "jade", "sky", "amber", "plum",
  "ok", "warn", "err", "info", "run", "surface", "surface-2", "surface-3", "sunken", "muted-foreground", "foreground",
];

const twMerge = extendTailwindMerge({
  extend: { classGroups: { "font-size": [{ text: FONT_SIZES }], "text-color": [{ text: TEXT_COLORS }] } },
});

export function cn(...inputs: ClassValue[]): string {
  return twMerge(clsx(inputs));
}
