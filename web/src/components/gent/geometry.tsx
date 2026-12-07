import type { ReactNode } from "react";

import { parseAvatar } from "@/lib/avatar";

/**
 * SVG geometry for Gent · Xiaohe.
 *
 * Geometry of the mascot: stone paths, face coordinates,
 * antenna and accessories, props.
 * Class names (ts-s0…3 / ts-face / ts-eyes / ts-tip / ts-look / ts-sweat / ts-body…)
 * are unchanged, so the keyframes in `gent.css` apply to these nodes as-is.
 */

const GENT_COLORS = {
  green: "#173F35",
  terra: "#D36B49",
  sage: "#6B8A77",
  face: "#FFFDF8",
  ink: "#173F35",
  dark: "#0F2C25",
  blush: "#D36B49",
  sweat: "#8EC5E8",
} as const;

/** Top-left stone: rounded outer corner, inner corner cut by the central circle (from the logo's inset corner). */
const STONE_PATH = "M12 31A19 19 0 0 1 31 12H57V30.65A29.5 29.5 0 0 0 30.65 57H12Z";

export type GentWho = "gent" | "atlas" | "pixel" | "forge" | "beacon" | "quill" | "ghost";

export type GentAntennaKind =
  | "ball"
  | "bolt"
  | "beacon"
  | "sprout"
  | "star"
  | "heart"
  | "party"
  | "bunny"
  | "bulb"
  | "wifi"
  | "crown";

export type GentAccessoryKind =
  | "none"
  | "glasses"
  | "headset"
  | "square-glasses"
  | "bowtie"
  | "goggles";

export interface GentAppearance {
  accent: string;
  tint: string;
  antenna: GentAntennaKind;
  accessory: GentAccessoryKind;
  defaultExpression: GentExpression;
}

export type GentExpression =
  | "idle"
  | "happy"
  | "wink"
  | "thinking"
  | "working"
  | "calm"
  | "sleepy"
  | "error"
  | "surprised"
  | "worried";

export type GentAnimation = "thinking" | "working" | "done" | "waiting" | "error" | "";

export type GentProp =
  | "bubble"
  | "magnifier"
  | "plug"
  | "box"
  | "lock"
  | "cloud"
  | "wrench"
  | "zzz"
  | "tile"
  | "flag"
  | "laptop"
  | "spark";

export const FAMILY: Record<GentWho, { accent: string; accessory: "ball" | "glasses" | "headset" | "bolt" | "beacon" | "sprout"; name: string }> = {
  gent: { accent: GENT_COLORS.terra, accessory: "ball", name: "Gent" },
  atlas: { accent: "#D36B49", accessory: "glasses", name: "Atlas" },
  pixel: { accent: "#3A7FC2", accessory: "headset", name: "Pixel" },
  forge: { accent: "#D9A21E", accessory: "bolt", name: "Forge" },
  beacon: { accent: "#1FA07E", accessory: "beacon", name: "Beacon" },
  quill: { accent: "#8A6BB0", accessory: "sprout", name: "Quill" },
  ghost: { accent: "#B9C3BD", accessory: "ball", name: "?" },
};

/** Avatar background color (.ava-agent's --tint), matching the prototype's agents table. */
export const AGENT_TINT: Record<GentWho, string> = {
  gent: "#FBE7DE",
  atlas: "#FBE7DE",
  pixel: "#E1ECF8",
  forge: "#FAF0D2",
  beacon: "#DDF2EA",
  quill: "#EEE6F6",
  ghost: "#E3ECE6",
};

const GENT_TONES = {
  terra: { accent: "#D36B49", tint: "#FBE7DE" },
  jade: { accent: "#1FA07E", tint: "#DDF2EA" },
  sky: { accent: "#3A7FC2", tint: "#E1ECF8" },
  plum: { accent: "#8A6BB0", tint: "#EEE6F6" },
  amber: { accent: "#D9A21E", tint: "#FAF0D2" },
  rose: { accent: "#C9566E", tint: "#F8E1E6" },
  teal: { accent: "#2A8C99", tint: "#DCEFF1" },
} as const;

type GentTone = keyof typeof GENT_TONES;

function preset(
  tone: GentTone,
  antenna: GentAntennaKind,
  accessory: GentAccessoryKind,
  defaultExpression: GentExpression,
): GentAppearance {
  return { ...GENT_TONES[tone], antenna, accessory, defaultExpression };
}

/** Exact appearance specs for the 32 built-in single-Gent agent presets (`web/public/avatars/agent`). */
export const GENT_PRESETS: Record<string, GentAppearance> = {
  "agent-01-ball-terra": preset("terra", "ball", "none", "idle"),
  "agent-02-ball-jade": preset("jade", "ball", "none", "happy"),
  "agent-03-glasses-sky": preset("sky", "ball", "glasses", "happy"),
  "agent-04-glasses-plum": preset("plum", "ball", "glasses", "wink"),
  "agent-05-headset-amber": preset("amber", "ball", "headset", "wink"),
  "agent-06-headset-rose": preset("rose", "ball", "headset", "calm"),
  "agent-07-bolt-jade": preset("jade", "bolt", "none", "calm"),
  "agent-08-bolt-teal": preset("teal", "bolt", "none", "idle"),
  "agent-09-beacon-plum": preset("plum", "beacon", "none", "idle"),
  "agent-10-beacon-terra": preset("terra", "beacon", "none", "happy"),
  "agent-11-sprout-rose": preset("rose", "sprout", "none", "happy"),
  "agent-12-sprout-terra": preset("terra", "sprout", "none", "wink"),
  "agent-13-star-teal": preset("teal", "star", "none", "wink"),
  "agent-14-star-sky": preset("sky", "star", "none", "calm"),
  "agent-15-heart-terra": preset("terra", "heart", "none", "calm"),
  "agent-16-heart-amber": preset("amber", "heart", "none", "idle"),
  "agent-17-square-glasses-terra": preset("terra", "ball", "square-glasses", "idle"),
  "agent-18-square-glasses-jade": preset("jade", "ball", "square-glasses", "happy"),
  "agent-19-party-sky": preset("sky", "party", "none", "happy"),
  "agent-20-party-plum": preset("plum", "party", "none", "wink"),
  "agent-21-bowtie-amber": preset("amber", "ball", "bowtie", "wink"),
  "agent-22-bowtie-rose": preset("rose", "ball", "bowtie", "calm"),
  "agent-23-goggles-jade": preset("jade", "ball", "goggles", "calm"),
  "agent-24-goggles-teal": preset("teal", "ball", "goggles", "idle"),
  "agent-25-bunny-plum": preset("plum", "bunny", "none", "idle"),
  "agent-26-bunny-terra": preset("terra", "bunny", "none", "happy"),
  "agent-27-bulb-rose": preset("rose", "bulb", "none", "happy"),
  "agent-28-bulb-terra": preset("terra", "bulb", "none", "wink"),
  "agent-29-wifi-teal": preset("teal", "wifi", "none", "wink"),
  "agent-30-wifi-sky": preset("sky", "wifi", "none", "calm"),
  "agent-31-crown-terra": preset("terra", "crown", "none", "calm"),
  "agent-32-crown-amber": preset("amber", "crown", "none", "idle"),
};

export type ResolvedAgentAvatar =
  | { kind: "default" }
  | { kind: "preset"; preset: string; appearance: GentAppearance }
  | { kind: "custom"; value: string };

/** Classifies an agent avatar value as default Gent, animated Gent preset, or static custom avatar. */
export function resolveAgentAvatar(avatar?: string | null): ResolvedAgentAvatar {
  const parsed = parseAvatar(avatar);
  if (parsed.source === "none") return { kind: "default" };
  if (parsed.source === "set" && parsed.preset) {
    const appearance = GENT_PRESETS[parsed.preset];
    if (appearance) return { kind: "preset", preset: parsed.preset, appearance };
  }
  return { kind: "custom", value: (avatar ?? "").trim() };
}

function Highlight({ x, y }: { x: number; y: number }) {
  return <circle cx={x} cy={y} r={1.25} fill="#fff" />;
}

function Stones({
  accent,
  mono,
  missing,
}: {
  accent: string;
  mono?: string;
  missing?: number | boolean | null;
}) {
  const colors: string[] = mono
    ? [mono, mono, mono, mono]
    : [GENT_COLORS.green, accent, GENT_COLORS.green, GENT_COLORS.sage];
  const index = typeof missing === "number" ? missing : missing ? 0 : -1;

  return (
    <>
      {[0, 90, 180, 270].map((rotation, i) => {
        const fill = i === index ? "none" : (colors[i] as string);
        return (
          <g key={rotation} className={`ts-s ts-s${i}`}>
            <path
              d={STONE_PATH}
              fill={fill}
              transform={`rotate(${rotation} 60 60)`}
              {...(fill === "none"
                ? { stroke: GENT_COLORS.sage, strokeWidth: 2, strokeDasharray: "4 4", opacity: 0.7 }
                : {})}
            />
          </g>
        );
      })}
    </>
  );
}

function Face({ expression, small }: { expression: GentExpression; small: boolean }) {
  const ink = GENT_COLORS.ink;
  let eyes: ReactNode = null;
  let mouth: ReactNode = null;
  let extra: ReactNode = null;

  switch (expression) {
    case "happy":
      eyes = (
        <g fill="none" stroke={ink} strokeWidth={2.7} strokeLinecap="round">
          <path d="M47.4 58.4Q51 53.2 54.6 58.4" />
          <path d="M65.4 58.4Q69 53.2 72.6 58.4" />
        </g>
      );
      mouth = (
        <>
          <path d="M54.3 64.2H65.7Q65.7 71.4 60 71.4Q54.3 71.4 54.3 64.2Z" fill={ink} />
          <ellipse cx={60} cy={69.4} rx={2.8} ry={1.4} fill={GENT_COLORS.terra} />
        </>
      );
      break;
    case "wink":
      eyes = (
        <>
          <path d="M47.4 58.2Q51 53.4 54.6 58.2" fill="none" stroke={ink} strokeWidth={2.7} strokeLinecap="round" />
          <ellipse cx={69} cy={57} rx={3.2} ry={4.6} fill={ink} />
          {small ? null : <Highlight x={70.1} y={55.3} />}
        </>
      );
      mouth = <path d="M54.8 64.6Q60 70.6 65.2 64.6" fill="none" stroke={ink} strokeWidth={2.5} strokeLinecap="round" />;
      break;
    case "thinking":
      eyes = (
        <g className="ts-look">
          <ellipse cx={53.2} cy={55.2} rx={2.9} ry={4.2} fill={ink} />
          <ellipse cx={71.2} cy={55.2} rx={2.9} ry={4.2} fill={ink} />
          {small ? null : (
            <>
              <Highlight x={54.1} y={53.6} />
              <Highlight x={72.1} y={53.6} />
            </>
          )}
        </g>
      );
      mouth = <path d="M56.6 67Q60 65.2 63.8 67.4" fill="none" stroke={ink} strokeWidth={2.3} strokeLinecap="round" />;
      extra = small ? null : <path d="M66.5 48.6Q70 46.6 74 48.4" fill="none" stroke={ink} strokeWidth={2} strokeLinecap="round" />;
      break;
    case "working":
      eyes = (
        <>
          <rect x={47.4} y={55.2} width={7.2} height={4.4} rx={2.2} fill={ink} />
          <rect x={65.4} y={55.2} width={7.2} height={4.4} rx={2.2} fill={ink} />
        </>
      );
      mouth = <path d="M56.4 66.4H63.6" fill="none" stroke={ink} strokeWidth={2.4} strokeLinecap="round" />;
      extra = small ? null : (
        <>
          <path d="M46.8 51.6L54.6 53" stroke={ink} strokeWidth={2} strokeLinecap="round" />
          <path d="M73.2 51.6L65.4 53" stroke={ink} strokeWidth={2} strokeLinecap="round" />
        </>
      );
      break;
    case "calm":
      eyes = (
        <>
          <circle cx={51} cy={58} r={2.7} fill={ink} />
          <circle cx={69} cy={58} r={2.7} fill={ink} />
        </>
      );
      mouth = <path d="M56 66.6H64" fill="none" stroke={ink} strokeWidth={2.3} strokeLinecap="round" />;
      break;
    case "sleepy":
      eyes = (
        <g fill="none" stroke={ink} strokeWidth={2.5} strokeLinecap="round">
          <path d="M47.6 57Q51 60.4 54.4 57" />
          <path d="M65.6 57Q69 60.4 72.4 57" />
        </g>
      );
      mouth = <ellipse cx={60} cy={66.8} rx={1.9} ry={2.2} fill={ink} />;
      break;
    case "error":
      eyes = (
        <g stroke={ink} strokeWidth={2.6} strokeLinecap="round">
          <path d="M48.2 54.4l5.6 5.6M53.8 54.4l-5.6 5.6" />
          <path d="M66.2 54.4l5.6 5.6M71.8 54.4l-5.6 5.6" />
        </g>
      );
      mouth = (
        <path
          d="M54.2 67.4q1.45-2.2 2.9 0t2.9 0t2.9 0t2.9 0"
          fill="none"
          stroke={ink}
          strokeWidth={2.2}
          strokeLinecap="round"
        />
      );
      extra = small ? null : (
        <path className="ts-sweat" d="M78.5 44.5q3.6 5 0 7.2q-3.6-2.2 0-7.2z" fill={GENT_COLORS.sweat} />
      );
      break;
    case "surprised":
      eyes = (
        <>
          <circle cx={51} cy={57} r={4.3} fill={ink} />
          <circle cx={69} cy={57} r={4.3} fill={ink} />
          {small ? null : (
            <>
              <Highlight x={52.4} y={55.4} />
              <Highlight x={70.4} y={55.4} />
            </>
          )}
        </>
      );
      mouth = <ellipse cx={60} cy={67.6} rx={2.6} ry={3.2} fill={ink} />;
      break;
    case "worried":
      eyes = (
        <>
          <ellipse cx={51} cy={58} rx={3} ry={4.2} fill={ink} />
          <ellipse cx={69} cy={58} rx={3} ry={4.2} fill={ink} />
          {small ? null : (
            <>
              <Highlight x={51.9} y={56.5} />
              <Highlight x={69.9} y={56.5} />
            </>
          )}
        </>
      );
      mouth = <path d="M55.6 68.4Q60 64.8 64.4 68.4" fill="none" stroke={ink} strokeWidth={2.4} strokeLinecap="round" />;
      extra = small ? null : (
        <>
          <path d="M47 51.6L54 49.4" stroke={ink} strokeWidth={2} strokeLinecap="round" />
          <path d="M73 51.6L66 49.4" stroke={ink} strokeWidth={2} strokeLinecap="round" />
        </>
      );
      break;
    default:
      eyes = (
        <>
          <ellipse cx={51} cy={57} rx={3.2} ry={4.6} fill={ink} />
          <ellipse cx={69} cy={57} rx={3.2} ry={4.6} fill={ink} />
          {small ? null : (
            <>
              <Highlight x={52.1} y={55.3} />
              <Highlight x={70.1} y={55.3} />
            </>
          )}
        </>
      );
      mouth = <path d="M55.4 65.2Q60 69.6 64.6 65.2" fill="none" stroke={ink} strokeWidth={2.5} strokeLinecap="round" />;
      break;
  }

  return (
    <g className="ts-face">
      <g transform="translate(60 60) scale(1.08) translate(-60 -60)">
        <circle cx={60} cy={60} r={24} fill={GENT_COLORS.face} />
        {small ? null : (
          <>
            <ellipse cx={44.2} cy={64.2} rx={3.3} ry={2} fill={GENT_COLORS.blush} opacity={0.38} />
            <ellipse cx={75.8} cy={64.2} rx={3.3} ry={2} fill={GENT_COLORS.blush} opacity={0.38} />
          </>
        )}
        <g className="ts-eyes">{eyes}</g>
        {mouth}
        {extra}
      </g>
    </g>
  );
}

function Antenna({
  kind,
  accent,
  small,
}: {
  kind: GentAntennaKind;
  accent: string;
  small: boolean;
}) {
  if (small) return null;
  const dark = GENT_COLORS.dark;
  const stem = <path d="M60 36V6" stroke={dark} strokeWidth={2.6} strokeLinecap="round" />;

  switch (kind) {
    case "bolt":
      return (
        <>
          <path d="M60 36V14" stroke={dark} strokeWidth={2.6} strokeLinecap="round" />
          <path
            className="ts-tip"
            d="M62.6 -1.5L54.6 8.6H60L57.6 16L65.6 5.6H60.2Z"
            fill={accent}
            stroke={dark}
            strokeWidth={1.2}
            strokeLinejoin="round"
          />
        </>
      );
    case "beacon":
      return (
        <>
          {stem}
          <g className="ts-tip">
            <path
              d="M51 4.5Q47.5 8 51 11.5M69 4.5Q72.5 8 69 11.5"
              fill="none"
              stroke={accent}
              strokeWidth={2}
              strokeLinecap="round"
              className="ts-wave"
            />
            <rect x={56} y={2.5} width={8} height={10} rx={3} fill={accent} />
            <rect x={56} y={10} width={8} height={3} rx={1} fill={dark} />
          </g>
        </>
      );
    case "sprout":
      return (
        <>
          <path d="M60 36V10" stroke={dark} strokeWidth={2.6} strokeLinecap="round" />
          <g className="ts-tip">
            <path d="M60 10Q50 10 48.5 1.5Q58 1 60 10Z" fill={accent} />
            <path d="M60 10Q69 8 71 0.5Q61.5 0.5 60 10Z" fill={GENT_COLORS.sage} />
          </g>
        </>
      );
    case "star":
      return (
        <>
          <path d="M60 36V10" stroke={dark} strokeWidth={2.6} strokeLinecap="round" />
          <path
            className="ts-tip"
            d="M60.00 -2.30L61.70 2.15L66.47 2.40L62.76 5.40L64.00 10.00L60.00 7.40L56.00 10.00L57.24 5.40L53.53 2.40L58.30 2.15Z"
            fill={accent}
            stroke={dark}
            strokeWidth={1.2}
            strokeLinejoin="round"
          />
        </>
      );
    case "heart":
      return (
        <>
          <path d="M60 36V11" stroke={dark} strokeWidth={2.6} strokeLinecap="round" />
          <path
            className="ts-tip"
            d="M60 12C52.5 6.5 51.5 0 55.5 -1.2C57.6 -1.8 59.3 -0.4 60 1.4C60.7 -0.4 62.4 -1.8 64.5 -1.2C68.5 0 67.5 6.5 60 12Z"
            fill={accent}
            stroke={dark}
            strokeWidth={1.2}
            strokeLinejoin="round"
          />
        </>
      );
    case "party":
      return (
        <g className="ts-tip">
          <path d="M47 15L60 -8L73 15Z" fill={accent} stroke={dark} strokeWidth={1.3} strokeLinejoin="round" />
          <path d="M53.2 4L66.8 4M50.4 9.5L69.6 9.5" stroke={GENT_COLORS.face} strokeWidth={2} opacity={0.85} />
          <circle cx={60} cy={-8.5} r={3.3} fill={GENT_COLORS.face} stroke={dark} strokeWidth={1.2} />
        </g>
      );
    case "bunny":
      return (
        <>
          <path d="M56 34L47 6M64 34L73 6" stroke={dark} strokeWidth={2.6} strokeLinecap="round" />
          <circle className="ts-tip" cx={46.4} cy={4.4} r={4.4} fill={accent} />
          <circle className="ts-tip" cx={73.6} cy={4.4} r={4.4} fill={accent} />
        </>
      );
    case "bulb":
      return (
        <>
          <path d="M60 36V12" stroke={dark} strokeWidth={2.6} strokeLinecap="round" />
          <g className="ts-tip">
            <circle cx={60} cy={2.5} r={6.4} fill={accent} stroke={dark} strokeWidth={1.2} />
            <path d="M58 1.5l2 2.5 2-2.5" fill="none" stroke={GENT_COLORS.face} strokeWidth={1.2} strokeLinecap="round" strokeLinejoin="round" />
            <rect x={56.4} y={8.2} width={7.2} height={4.6} rx={1.4} fill={dark} />
          </g>
        </>
      );
    case "wifi":
      return (
        <>
          <path d="M60 36V8" stroke={dark} strokeWidth={2.6} strokeLinecap="round" />
          <g className="ts-tip">
            <circle cx={60} cy={7} r={3.8} fill={accent} />
            <path d="M53.5 1.5Q60 -3.5 66.5 1.5M49.5 -2.5Q60 -10 70.5 -2.5" fill="none" stroke={accent} strokeWidth={2.2} strokeLinecap="round" />
          </g>
        </>
      );
    case "crown":
      return (
        <>
          <path d="M60 36V12" stroke={dark} strokeWidth={2.6} strokeLinecap="round" />
          <path
            className="ts-tip"
            d="M51.5 11.5V1.5L56 5.5L60 -1.5L64 5.5L68.5 1.5V11.5Z"
            fill={accent}
            stroke={dark}
            strokeWidth={1.3}
            strokeLinejoin="round"
          />
        </>
      );
    default:
      return (
        <>
          {stem}
          <circle className="ts-tip" cx={60} cy={5} r={4.6} fill={accent} />
        </>
      );
  }
}

function Accessory({
  kind,
  accent,
  small,
}: {
  kind: GentAccessoryKind;
  accent: string;
  small: boolean;
}) {
  if (small) return null;

  if (kind === "glasses") {
    return (
      <g
        className="ts-acc"
        transform="translate(60 60) scale(1.08) translate(-60 -60)"
        fill="rgba(255,255,255,.18)"
        stroke={GENT_COLORS.dark}
        strokeWidth={2}
      >
        <circle cx={51} cy={57} r={6.6} />
        <circle cx={69} cy={57} r={6.6} />
        <path d="M57.6 57h4.8" fill="none" />
      </g>
    );
  }

  if (kind === "square-glasses") {
    return (
      <g
        className="ts-acc"
        transform="translate(60 60) scale(1.08) translate(-60 -60)"
        fill="rgba(255,255,255,.18)"
        stroke={GENT_COLORS.dark}
        strokeWidth={2}
      >
        <rect x={43.6} y={51.6} width={13.4} height={10.6} rx={3} />
        <rect x={63} y={51.6} width={13.4} height={10.6} rx={3} />
        <path d="M57 56.4h6" fill="none" />
      </g>
    );
  }

  if (kind === "headset") {
    return (
      <g className="ts-acc">
        <path d="M9 66V58A51 51 0 0 1 111 58V66" fill="none" stroke={GENT_COLORS.dark} strokeWidth={5} strokeLinecap="round" />
        <rect x={2} y={54} width={13} height={24} rx={6} fill={accent} />
        <rect x={105} y={54} width={13} height={24} rx={6} fill={accent} />
        <path d="M8.5 77Q10 92 28 94" fill="none" stroke={GENT_COLORS.dark} strokeWidth={2.4} strokeLinecap="round" />
        <circle cx={29} cy={94} r={3.4} fill={GENT_COLORS.dark} />
      </g>
    );
  }

  if (kind === "bowtie") {
    return (
      <g className="ts-acc" stroke={GENT_COLORS.dark} strokeWidth={1.4} strokeLinejoin="round" fill={accent}>
        <path d="M60 101L48.5 94.5V107.5Z" />
        <path d="M60 101L71.5 94.5V107.5Z" />
        <rect x={56.6} y={97.6} width={6.8} height={6.8} rx={2} />
      </g>
    );
  }

  if (kind === "goggles") {
    return (
      <g className="ts-acc" transform="translate(60 60) scale(1.08) translate(-60 -60)">
        <rect x={10.5} y={53} width={33} height={8} rx={2} fill={GENT_COLORS.dark} />
        <rect x={76.5} y={53} width={33} height={8} rx={2} fill={GENT_COLORS.dark} />
        <circle cx={51} cy={57} r={8} fill="rgba(142,197,232,.32)" stroke={GENT_COLORS.dark} strokeWidth={3} />
        <circle cx={69} cy={57} r={8} fill="rgba(142,197,232,.32)" stroke={GENT_COLORS.dark} strokeWidth={3} />
        <path d="M59 57h2" stroke={GENT_COLORS.dark} strokeWidth={3} />
        <path d="M46.5 53.5a5 5 0 0 1 3.5-2" stroke="#fff" strokeWidth={1.4} fill="none" strokeLinecap="round" opacity={0.8} />
      </g>
    );
  }

  return null;
}

export interface GentHeadProps {
  who: GentWho;
  expression: GentExpression;
  small: boolean;
  /** Optional explicit preset appearance overriding `FAMILY[who]`. */
  appearance?: GentAppearance;
  /** Hides antenna and accessory independently of `small` face simplification. */
  hideDecor?: boolean;
  mono?: string;
  missing?: number | boolean | null;
}

/** Head, shared by avatars and full-body illustrations. */
export function GentHead({ who, expression, small, appearance, hideDecor, mono, missing }: GentHeadProps) {
  const family = FAMILY[who];
  const accent = appearance?.accent ?? family.accent;
  const antennaKind: GentAntennaKind =
    appearance?.antenna ?? (family.accessory === "glasses" || family.accessory === "headset" ? "ball" : family.accessory);
  const accessoryKind: GentAccessoryKind =
    appearance?.accessory ?? (family.accessory === "glasses" || family.accessory === "headset" ? family.accessory : "none");
  const omitDecor = hideDecor ?? small;

  return (
    <g className="ts-body">
      <Antenna kind={antennaKind} accent={accent} small={omitDecor} />
      <Stones accent={accent} mono={mono} missing={missing} />
      <Face expression={expression} small={small} />
      <Accessory kind={accessoryKind} accent={accent} small={omitDecor} />
    </g>
  );
}

/** Props for empty states, onboarding, and error-page illustrations. */
export function GentPropArt({ prop }: { prop: GentProp }) {
  switch (prop) {
    case "bubble":
      return (
        <g className="ts-prop ts-float">
          <rect x={116} y={-6} width={64} height={40} rx={14} fill="#fff" stroke="#173F35" strokeWidth={2.4} />
          <path d="M128 33l-6 12 15-11" fill="#fff" stroke="#173F35" strokeWidth={2.4} strokeLinejoin="round" />
          <circle cx={135} cy={14} r={3.4} fill="#D36B49" />
          <circle cx={148} cy={14} r={3.4} fill="#6B8A77" />
          <circle cx={161} cy={14} r={3.4} fill="#173F35" />
        </g>
      );
    case "magnifier":
      return (
        <g className="ts-prop ts-swing">
          <circle cx={138} cy={62} r={17} fill="rgba(255,255,255,.7)" stroke="#173F35" strokeWidth={5} />
          <path d="M150 75l14 15" stroke="#173F35" strokeWidth={7} strokeLinecap="round" />
          <path d="M130 55a10 10 0 0 1 9-5" stroke="#fff" strokeWidth={3} fill="none" strokeLinecap="round" />
        </g>
      );
    case "plug":
      return (
        <g className="ts-prop">
          <path
            d="M112 86C130 86 128 108 150 108H176"
            fill="none"
            stroke="#173F35"
            strokeWidth={3.2}
            strokeLinecap="round"
            strokeDasharray="1 0"
          />
          <rect x={100} y={76} width={18} height={20} rx={4} fill="#D36B49" />
          <path d="M118 81h8M118 91h8" stroke="#173F35" strokeWidth={3} strokeLinecap="round" />
          <g className="ts-blink-soft">
            <rect x={170} y={98} width={22} height={20} rx={5} fill="#fff" stroke="#173F35" strokeWidth={2.4} />
            <circle cx={177} cy={108} r={2} fill="#173F35" />
            <circle cx={185} cy={108} r={2} fill="#173F35" />
          </g>
        </g>
      );
    case "box":
      return (
        <g className="ts-prop ts-float">
          <path d="M126 50l26-12 26 12-26 12z" fill="#F3D8CB" stroke="#173F35" strokeWidth={2.4} strokeLinejoin="round" />
          <path d="M126 50v30l26 12V62z" fill="#E9A88F" stroke="#173F35" strokeWidth={2.4} strokeLinejoin="round" />
          <path d="M178 50v30l-26 12V62z" fill="#D36B49" stroke="#173F35" strokeWidth={2.4} strokeLinejoin="round" />
        </g>
      );
    case "lock":
      return (
        <g className="ts-prop">
          <rect x={122} y={58} width={40} height={34} rx={8} fill="#D36B49" stroke="#173F35" strokeWidth={2.4} />
          <path d="M130 58V48a12 12 0 0 1 24 0v10" fill="none" stroke="#173F35" strokeWidth={4} />
          <circle cx={142} cy={72} r={4} fill="#173F35" />
          <path d="M142 75v7" stroke="#173F35" strokeWidth={3} strokeLinecap="round" />
        </g>
      );
    case "cloud":
      return (
        <g className="ts-prop ts-float">
          <path
            d="M126 46a14 14 0 0 1 26-8 11 11 0 0 1 16 10 10 10 0 0 1-2 20h-38a11 11 0 0 1-2-22z"
            fill="#fff"
            stroke="#173F35"
            strokeWidth={2.4}
          />
          <path d="M140 44l-6 10h8l-6 10" fill="none" stroke="#D36B49" strokeWidth={3} strokeLinecap="round" strokeLinejoin="round" />
        </g>
      );
    case "wrench":
      return (
        <g className="ts-prop ts-swing">
          <path d="M128 92l26-26" stroke="#173F35" strokeWidth={7} strokeLinecap="round" />
          <path
            d="M150 52a12 12 0 0 0 15 15l-6-2-3-6 4-4 6 3 2 6a12 12 0 0 0-18-12z"
            fill="#6B8A77"
            stroke="#173F35"
            strokeWidth={2.4}
            strokeLinejoin="round"
          />
        </g>
      );
    case "zzz":
      return (
        <g className="ts-prop ts-zzz" fill="#6B8A77" fontFamily="var(--font)" fontWeight={700}>
          <text x={112} y={20} fontSize={16}>
            z
          </text>
          <text x={126} y={4} fontSize={22}>
            Z
          </text>
          <text x={146} y={-14} fontSize={28}>
            Z
          </text>
        </g>
      );
    case "tile":
      return (
        <>
          <g className="ts-prop ts-swing">
            <path transform="translate(118 30) rotate(18)" d="M0 0h34v26l-12 12H0z" fill="#D36B49" stroke="#173F35" strokeWidth={0} />
          </g>
          <text x={168} y={34} fontSize={30} fontWeight={700} fill="#D36B49" fontFamily="var(--font)" className="ts-float">
            ?
          </text>
        </>
      );
    case "flag":
      return (
        <g className="ts-prop">
          <path d="M128 100V30" stroke="#173F35" strokeWidth={4} strokeLinecap="round" />
          <path className="ts-flag" d="M130 32h34l-8 11 8 11h-34z" fill="#1FA07E" />
        </g>
      );
    case "laptop":
      return (
        <g className="ts-prop">
          <rect x={118} y={56} width={52} height={34} rx={5} fill="#173F35" />
          <rect x={123} y={61} width={42} height={24} rx={2} fill="#1F5546" />
          <path
            d="M128 68h14M128 74h22M128 80h10"
            stroke="#9FD9C3"
            strokeWidth={2.4}
            strokeLinecap="round"
            className="ts-type"
          />
          <path d="M110 92h68l-6 6h-56z" fill="#6B8A77" />
        </g>
      );
    case "spark":
      return (
        <g className="ts-prop ts-twinkle" fill="#D9A21E">
          <path d="M150 10l3 8 8 3-8 3-3 8-3-8-8-3 8-3z" />
          <path d="M174 40l2 5 5 2-5 2-2 5-2-5-5-2 5-2z" />
        </g>
      );
    default:
      return null;
  }
}
