import { clsx, type ClassValue } from "clsx";
import { extendTailwindMerge } from "tailwind-merge";

/**
 * Class name merge. The default tailwind-merge does not recognize this repo's
 * custom font-size/color tokens and treats `text-body` (font size) and
 * `text-on-brand` (color) as the same group that overrides each other, causing
 * button text to fall back to the inherited color. Declaring both token groups
 * explicitly keeps "font size + color" combinable.
 */
const twMerge = extendTailwindMerge({
  extend: {
    classGroups: {
      "font-size": [
        {
          text: [
            "micro",
            "tiny",
            "small",
            "mini",
            "body",
            "body-lg",
            "base",
            "base-lg",
            "lead",
            "title",
            "title-lg",
            "heading-sm",
            "heading",
            "display",
          ],
        },
      ],
      "text-color": [
        {
          text: [
            "ink",
            "ink-2",
            "ink-3",
            "ink-4",
            "on-brand",
            "brand",
            "brand-950",
            "brand-900",
            "brand-800",
            "brand-600",
            "brand-500",
            "brand-400",
            "brand-solid",
            "brand-solid-hover",
            "brand-soft",
            "sage",
            "sage-300",
            "sage-200",
            "sage-100",
            "sage-50",
            "terra",
            "terra-600",
            "terra-200",
            "terra-100",
            "terra-50",
            "terra-soft",
            "paper",
            "jade",
            "sky",
            "amber",
            "plum",
            "ok",
            "warn",
            "err",
            "info",
            "run",
            "surface",
            "surface-2",
            "surface-3",
            "sunken",
            "muted-foreground",
            "foreground",
          ],
        },
      ],
    },
  },
});

export function cn(...inputs: ClassValue[]): string {
  return twMerge(clsx(inputs));
}
