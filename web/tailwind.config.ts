import type { Config } from "tailwindcss";

/**
 * Exposes a space-separated RGB CSS variable (defined in src/styles/tokens.css)
 * with Tailwind's `<alpha-value>` placeholder so opacity modifiers such as
 * `bg-brand/10` or `bg-surface-2/60` generate real translucent rules.
 */
const rgbVar = (name: string) => `rgb(var(${name}) / <alpha-value>)`;

/**
 * Tailwind theme equals the PodGents design tokens (see src/styles/tokens.css).
 * No shadcn default theme: colours, radius, shadows, fonts and easing point at PodGents variables,
 * so switching themes only swaps `data-theme` and components need no dark: variants.
 */
const config: Config = {
  darkMode: ["class", '[data-theme="dark"]'],
  content: ["./index.html", "./src/**/*.{ts,tsx}"],
  theme: {
    extend: {
      colors: {
        // Brand
        brand: {
          DEFAULT: rgbVar("--brand-rgb"),
          950: rgbVar("--brand-950-rgb"),
          900: rgbVar("--brand-900-rgb"),
          800: rgbVar("--brand-800-rgb"),
          600: rgbVar("--brand-600-rgb"),
          500: rgbVar("--brand-500-rgb"),
          400: rgbVar("--brand-400-rgb"),
          solid: rgbVar("--brand-solid-rgb"),
          "solid-hover": rgbVar("--brand-solid-hover-rgb"),
          soft: rgbVar("--brand-soft-ink-rgb"),
        },
        sage: {
          DEFAULT: rgbVar("--sage-rgb"),
          300: rgbVar("--sage-300-rgb"),
          200: rgbVar("--sage-200-rgb"),
          100: rgbVar("--sage-100-rgb"),
          50: rgbVar("--sage-50-rgb"),
        },
        terra: {
          DEFAULT: rgbVar("--terra-rgb"),
          600: rgbVar("--terra-600-rgb"),
          solid: rgbVar("--terra-solid-rgb"),
          "solid-hover": rgbVar("--terra-solid-hover-rgb"),
          200: rgbVar("--terra-200-rgb"),
          100: rgbVar("--terra-100-rgb"),
          50: rgbVar("--terra-50-rgb"),
          soft: rgbVar("--terra-soft-ink-rgb"),
        },
        paper: rgbVar("--paper-rgb"),
        jade: rgbVar("--jade-rgb"),
        sky: rgbVar("--sky-rgb"),
        amber: rgbVar("--amber-rgb"),
        plum: rgbVar("--plum-rgb"),

        // Surfaces and text
        bg: rgbVar("--bg-rgb"),
        surface: {
          DEFAULT: rgbVar("--surface-rgb"),
          2: rgbVar("--surface-2-rgb"),
          3: rgbVar("--surface-3-rgb"),
        },
        sunken: rgbVar("--sunken-rgb"),
        line: {
          DEFAULT: rgbVar("--line-rgb"),
          2: rgbVar("--line-2-rgb"),
          soft: rgbVar("--line-soft-rgb"),
        },
        ink: {
          DEFAULT: rgbVar("--ink-rgb"),
          2: rgbVar("--ink-2-rgb"),
          3: rgbVar("--ink-3-rgb"),
          4: rgbVar("--ink-4-rgb"),
        },
        "on-brand": rgbVar("--on-brand-rgb"),

        // Semantic states
        ok: { DEFAULT: rgbVar("--ok-rgb"), bg: rgbVar("--ok-bg-rgb"), line: rgbVar("--ok-line-rgb") },
        warn: { DEFAULT: rgbVar("--warn-rgb"), bg: rgbVar("--warn-bg-rgb"), line: rgbVar("--warn-line-rgb") },
        err: { DEFAULT: rgbVar("--err-rgb"), bg: rgbVar("--err-bg-rgb"), line: rgbVar("--err-line-rgb") },
        info: { DEFAULT: rgbVar("--info-rgb"), bg: rgbVar("--info-bg-rgb"), line: rgbVar("--info-line-rgb") },
        run: rgbVar("--run-rgb"),

        // Code surfaces (message code blocks, run logs)
        code: {
          DEFAULT: rgbVar("--code-bg-rgb"),
          bg: rgbVar("--code-bg-rgb"),
          head: rgbVar("--code-head-rgb"),
          fg: rgbVar("--code-fg-rgb"),
          muted: rgbVar("--code-muted-rgb"),
          line: rgbVar("--code-line-rgb"),
          add: "var(--code-add)",
          del: "var(--code-del)",
          "del-fg": rgbVar("--code-del-fg-rgb"),
        },

        // Charts
        chart: {
          1: rgbVar("--chart-1-rgb"),
          2: rgbVar("--chart-2-rgb"),
          3: rgbVar("--chart-3-rgb"),
        },
        grid: rgbVar("--grid-rgb"),
        axis: rgbVar("--axis-rgb"),

        // shadcn semantic names (all aliased to PodGents tokens)
        background: rgbVar("--background-rgb"),
        foreground: rgbVar("--foreground-rgb"),
        card: { DEFAULT: rgbVar("--card-rgb"), foreground: rgbVar("--card-foreground-rgb") },
        popover: { DEFAULT: rgbVar("--popover-rgb"), foreground: rgbVar("--popover-foreground-rgb") },
        primary: { DEFAULT: rgbVar("--primary-rgb"), foreground: rgbVar("--primary-foreground-rgb") },
        secondary: { DEFAULT: rgbVar("--secondary-rgb"), foreground: rgbVar("--secondary-foreground-rgb") },
        muted: { DEFAULT: rgbVar("--muted-rgb"), foreground: rgbVar("--muted-foreground-rgb") },
        accent: { DEFAULT: rgbVar("--accent-rgb"), foreground: rgbVar("--accent-foreground-rgb") },
        destructive: { DEFAULT: rgbVar("--destructive-rgb"), foreground: rgbVar("--destructive-foreground-rgb") },
        border: rgbVar("--border-rgb"),
        input: rgbVar("--input-rgb"),
        // shadcn Sidebar names (also PodGents tokens, see tokens.css)
        sidebar: {
          DEFAULT: rgbVar("--sidebar-background-rgb"),
          foreground: rgbVar("--sidebar-foreground-rgb"),
          primary: rgbVar("--sidebar-primary-rgb"),
          "primary-foreground": rgbVar("--sidebar-primary-foreground-rgb"),
          accent: rgbVar("--sidebar-accent-rgb"),
          "accent-foreground": rgbVar("--sidebar-accent-foreground-rgb"),
          border: rgbVar("--sidebar-border-rgb"),
          ring: "var(--sidebar-ring)",
        },
      },
      opacity: {
        6: "0.06",
        8: "0.08",
        12: "0.12",
        14: "0.14",
      },
      borderRadius: {
        xs: "var(--r-xs)",
        sm: "var(--r-sm)",
        md: "var(--r-sm)",
        DEFAULT: "var(--r)",
        lg: "var(--r-lg)",
        xl: "var(--r-xl)",
        pill: "9999px",
      },
      boxShadow: {
        xs: "var(--sh-xs)",
        sm: "var(--sh-sm)",
        DEFAULT: "var(--sh)",
        lg: "var(--sh-lg)",
        ring: "var(--ring)",
        "ring-inset": "var(--ring-inset)",
      },
      fontFamily: {
        sans: ["var(--font)"],
        mono: ["var(--mono)"],
      },
      fontSize: {
        micro: ["11px", { lineHeight: "1.5" }],
        tiny: ["11.5px", { lineHeight: "1.5" }],
        small: ["12px", { lineHeight: "1.5" }],
        mini: ["12.5px", { lineHeight: "1.55" }],
        body: ["13px", { lineHeight: "1.55" }],
        "body-lg": ["13.5px", { lineHeight: "1.55" }],
        base: ["14px", { lineHeight: "1.55" }],
        "base-lg": ["14.5px", { lineHeight: "1.7" }],
        lead: ["15.5px", { lineHeight: "1.55" }],
        title: ["16px", { lineHeight: "1.5" }],
        "title-lg": ["17px", { lineHeight: "1.45" }],
        "heading-sm": ["19px", { lineHeight: "1.4" }],
        heading: ["22px", { lineHeight: "1.3" }],
        display: ["26px", { lineHeight: "1.3" }],
      },
      spacing: {
        4.5: "1.125rem",
        5.5: "1.375rem",
        6.5: "1.625rem",
        13: "3.25rem",
        15: "3.75rem",
        18: "4.5rem",
        58: "14.5rem",
      },
      transitionTimingFunction: {
        ease: "var(--ease)",
        spring: "var(--spring)",
      },
      transitionDuration: {
        150: "150ms",
        200: "200ms",
        250: "250ms",
        300: "300ms",
        350: "350ms",
        400: "400ms",
      },
      screens: {
        // One breakpoint: below 760px is narrow (conversation first, details in drawers)
        desk: "761px",
      },
      animation: {
        // Keyframes live in src/styles/gent.css with the same names and parameters
        rise: "rise .24s var(--ease) both",
        "stage-in": "stage-in .32s var(--ease) both",
        pop: "pop .24s var(--spring) both",
        fade: "fade .2s both",
        "pulse-dot": "pulse 1.6s infinite",
        "pulse-soft": "pulse 1.8s infinite",
        "pulse-roll": "pulse 1.2s infinite",
        "tip-in": "tip-in .15s var(--ease) both",
        typing: "typing 1.2s infinite",
        spinner: "spin 1.1s linear infinite",
        shimmer: "shimmer 1.6s linear infinite",
        "grow-w": "grow-w .9s var(--ease) both",
        "tile-drift": "tile-drift 9s ease-in-out infinite",
        "orb-float": "orb-float 12s ease-in-out infinite",
        "caret-blink": "caret-blink 1.1s steps(1) infinite",
        "marquee-left": "marquee-left 36s linear infinite",
        "marquee-right": "marquee-right 40s linear infinite",
        "beam-flow": "beam-flow 1.8s linear infinite",
        "float-slow": "float-slow 5.5s ease-in-out infinite",
        "line-draw": "line-draw 1.4s var(--ease) both",
        "shimmer-sweep": "shimmer-sweep 2.8s ease-in-out infinite",
        "step-reveal": "step-reveal .38s var(--ease) both",
      },
    },
  },
  plugins: [],
};

export default config;
