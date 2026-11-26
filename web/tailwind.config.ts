import type { Config } from "tailwindcss";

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
          DEFAULT: "var(--brand)",
          950: "var(--brand-950)",
          900: "var(--brand-900)",
          800: "var(--brand-800)",
          600: "var(--brand-600)",
          500: "var(--brand-500)",
          400: "var(--brand-400)",
          solid: "var(--brand-solid)",
          "solid-hover": "var(--brand-solid-hover)",
          soft: "var(--brand-soft-ink)",
        },
        sage: {
          DEFAULT: "var(--sage)",
          300: "var(--sage-300)",
          200: "var(--sage-200)",
          100: "var(--sage-100)",
          50: "var(--sage-50)",
        },
        terra: {
          DEFAULT: "var(--terra)",
          600: "var(--terra-600)",
          200: "var(--terra-200)",
          100: "var(--terra-100)",
          50: "var(--terra-50)",
          soft: "var(--terra-soft-ink)",
        },
        paper: "var(--paper)",
        jade: "var(--jade)",
        sky: "var(--sky)",
        amber: "var(--amber)",
        plum: "var(--plum)",

        // Surfaces and text
        bg: "var(--bg)",
        surface: {
          DEFAULT: "var(--surface)",
          2: "var(--surface-2)",
          3: "var(--surface-3)",
        },
        sunken: "var(--sunken)",
        line: {
          DEFAULT: "var(--line)",
          2: "var(--line-2)",
          soft: "var(--line-soft)",
        },
        ink: {
          DEFAULT: "var(--ink)",
          2: "var(--ink-2)",
          3: "var(--ink-3)",
          4: "var(--ink-4)",
        },
        "on-brand": "var(--on-brand)",

        // Semantic states
        ok: { DEFAULT: "var(--ok)", bg: "var(--ok-bg)", line: "var(--ok-line)" },
        warn: { DEFAULT: "var(--warn)", bg: "var(--warn-bg)", line: "var(--warn-line)" },
        err: { DEFAULT: "var(--err)", bg: "var(--err-bg)", line: "var(--err-line)" },
        info: { DEFAULT: "var(--info)", bg: "var(--info-bg)", line: "var(--info-line)" },
        run: "var(--run)",

        // Code surfaces (message code blocks, run logs)
        code: {
          DEFAULT: "var(--code-bg)",
          bg: "var(--code-bg)",
          head: "var(--code-head)",
          fg: "var(--code-fg)",
          muted: "var(--code-muted)",
          line: "var(--code-line)",
          add: "var(--code-add)",
          del: "var(--code-del)",
          "del-fg": "var(--code-del-fg)",
        },

        // Charts
        chart: {
          1: "var(--chart-1)",
          2: "var(--chart-2)",
          3: "var(--chart-3)",
        },
        grid: "var(--grid)",
        axis: "var(--axis)",

        // shadcn semantic names (all aliased to PodGents tokens)
        background: "var(--background)",
        foreground: "var(--foreground)",
        card: { DEFAULT: "var(--card)", foreground: "var(--card-foreground)" },
        popover: { DEFAULT: "var(--popover)", foreground: "var(--popover-foreground)" },
        primary: { DEFAULT: "var(--primary)", foreground: "var(--primary-foreground)" },
        secondary: { DEFAULT: "var(--secondary)", foreground: "var(--secondary-foreground)" },
        muted: { DEFAULT: "var(--muted)", foreground: "var(--muted-foreground)" },
        accent: { DEFAULT: "var(--accent)", foreground: "var(--accent-foreground)" },
        destructive: { DEFAULT: "var(--destructive)", foreground: "var(--destructive-foreground)" },
        border: "var(--border)",
        input: "var(--input)",
        // shadcn Sidebar names (also PodGents tokens, see tokens.css)
        sidebar: {
          DEFAULT: "var(--sidebar-background)",
          foreground: "var(--sidebar-foreground)",
          primary: "var(--sidebar-primary)",
          "primary-foreground": "var(--sidebar-primary-foreground)",
          accent: "var(--sidebar-accent)",
          "accent-foreground": "var(--sidebar-accent-foreground)",
          border: "var(--sidebar-border)",
          ring: "var(--sidebar-ring)",
        },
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
