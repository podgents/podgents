import { useCallback, useEffect, useRef, useState } from "react";
import { Check, Copy, Play, RotateCcw, Shield, Trophy } from "lucide-react";

import { AgentAvatar } from "@/components/gent/AgentPresence";
import type { GentWho } from "@/components/gent/geometry";
import { Button } from "@/components/ui/button";
import { useReveal } from "@/hooks/useReveal";
import { cn } from "@/lib/cn";
import { useI18n } from "@/lib/i18n";
import { usePreferences, useReducedMotion } from "@/providers/preferences";

const HIGH_SCORE_KEY = "podgents.arcade.highScore";
const CREW_ORDER: { who: GentWho; name: string; accent: string; unlockAt: number }[] = [
  { who: "atlas", name: "Atlas", accent: "#D36B49", unlockAt: 0 },
  { who: "forge", name: "Forge", accent: "#D9A21E", unlockAt: 120 },
  { who: "pixel", name: "Pixel", accent: "#3A7FC2", unlockAt: 280 },
  { who: "beacon", name: "Beacon", accent: "#1FA07E", unlockAt: 480 },
  { who: "quill", name: "Quill", accent: "#8A6BB0", unlockAt: 720 },
];

type GameStatus = "idle" | "playing" | "gameover";
type ObstacleKind = "limit" | "bug" | "drone";
type ItemKind = "stone" | "shield";

interface Obstacle {
  x: number;
  y: number;
  w: number;
  h: number;
  kind: ObstacleKind;
  phase: number;
}

interface Collectible {
  x: number;
  y: number;
  r: number;
  kind: ItemKind;
  bob: number;
  color: string;
}

interface Spark {
  x: number;
  y: number;
  vx: number;
  vy: number;
  size: number;
  color: string;
  life: number;
}

interface FloatingTag {
  x: number;
  y: number;
  text: string;
  color: string;
  life: number;
}

interface EngineState {
  status: GameStatus;
  score: number;
  speed: number;
  distance: number;
  playerY: number;
  playerVy: number;
  jumpsLeft: number;
  shield: boolean;
  invulnTimer: number;
  shakeTimer: number;
  spawnTimer: number;
  itemTimer: number;
  trailY: number[];
  obstacles: Obstacle[];
  items: Collectible[];
  sparks: Spark[];
  tags: FloatingTag[];
}

const GROUND_OFFSET = 42;
const PLAYER_X = 92;
const GRAVITY = 1950;
const JUMP_VY = -610;
const DOUBLE_JUMP_VY = -545;

function readSavedBest(): number {
  try {
    const raw = window.localStorage.getItem(HIGH_SCORE_KEY);
    const parsed = raw ? Number.parseInt(raw, 10) : 0;
    return Number.isFinite(parsed) && parsed > 0 ? parsed : 0;
  } catch {
    return 0;
  }
}

function writeSavedBest(score: number) {
  try {
    window.localStorage.setItem(HIGH_SCORE_KEY, String(score));
  } catch {
    /* Storage may be unavailable in restricted browsing modes */
  }
}

function createInitialEngine(): EngineState {
  return {
    status: "idle",
    score: 0,
    speed: 310,
    distance: 0,
    playerY: 0,
    playerVy: 0,
    jumpsLeft: 2,
    shield: false,
    invulnTimer: 0,
    shakeTimer: 0,
    spawnTimer: 0.9,
    itemTimer: 1.3,
    trailY: new Array(80).fill(0),
    obstacles: [],
    items: [],
    sparks: [],
    tags: [],
  };
}

function unlockedCountForScore(score: number): number {
  let count = 1;
  for (const member of CREW_ORDER) {
    if (score >= member.unlockAt) count = Math.max(count, CREW_ORDER.indexOf(member) + 1);
  }
  return count;
}

/** Draws a miniature PodGents mosaic character at (cx, bottomY) on the 2D canvas. */
function drawMiniGent(
  ctx: CanvasRenderingContext2D,
  cx: number,
  bottomY: number,
  size: number,
  accent: string,
  stridePhase: number,
  airborne: boolean,
  shielded: boolean,
  crashed: boolean,
) {
  const half = size / 2;
  const bodyCenterY = bottomY - 6 - half;

  ctx.save();
  ctx.translate(cx, bodyCenterY);

  if (airborne) {
    ctx.rotate(-0.06);
  }

  if (shielded) {
    ctx.save();
    ctx.strokeStyle = "#1FA07E";
    ctx.lineWidth = 2;
    ctx.globalAlpha = 0.55 + Math.sin(stridePhase * 0.5) * 0.2;
    ctx.beginPath();
    ctx.arc(0, 2, half + 8, 0, Math.PI * 2);
    ctx.stroke();
    ctx.restore();
  }

  // Running legs
  const legLiftA = airborne ? -2 : Math.sin(stridePhase) * 3.5;
  const legLiftB = airborne ? 1.5 : -Math.sin(stridePhase) * 3.5;
  ctx.fillStyle = "#0F2C25";
  ctx.beginPath();
  ctx.roundRect(-size * 0.28, half - 1 + legLiftA, size * 0.22, 6.5, 3);
  ctx.roundRect(size * 0.06, half - 1 + legLiftB, size * 0.22, 6.5, 3);
  ctx.fill();

  // Antenna
  ctx.strokeStyle = "#173F35";
  ctx.lineWidth = 2;
  ctx.beginPath();
  ctx.moveTo(0, -half);
  ctx.lineTo(0, -half - 5);
  ctx.stroke();
  ctx.fillStyle = accent;
  ctx.beginPath();
  ctx.arc(0, -half - 6.5, 2.8, 0, Math.PI * 2);
  ctx.fill();

  // Four mosaic stones
  const q = half - 1;
  const gap = 1.1;
  const stoneColors = ["#173F35", accent, "#173F35", "#6B8A77"];
  const quads: [number, number, [number, number, number, number]][] = [
    [-q, -q, [7, 2, 2, 2]],
    [gap, -q, [2, 7, 2, 2]],
    [gap, gap, [2, 2, 7, 2]],
    [-q, gap, [2, 2, 2, 7]],
  ];
  quads.forEach(([qx, qy, radii], idx) => {
    ctx.fillStyle = stoneColors[idx] ?? "#173F35";
    ctx.beginPath();
    ctx.roundRect(qx, qy, q - gap, q - gap, radii);
    ctx.fill();
  });

  // Inner face circle
  ctx.fillStyle = "#FFFDF8";
  ctx.beginPath();
  ctx.arc(0, 0, size * 0.29, 0, Math.PI * 2);
  ctx.fill();

  // Eyes & mouth
  ctx.strokeStyle = "#173F35";
  ctx.fillStyle = "#173F35";
  ctx.lineWidth = 1.8;
  ctx.lineCap = "round";
  if (crashed) {
    ctx.beginPath();
    ctx.moveTo(-4.5, -2.5);
    ctx.lineTo(-1.5, 0.5);
    ctx.moveTo(-1.5, -2.5);
    ctx.lineTo(-4.5, 0.5);
    ctx.moveTo(1.5, -2.5);
    ctx.lineTo(4.5, 0.5);
    ctx.moveTo(4.5, -2.5);
    ctx.lineTo(1.5, 0.5);
    ctx.stroke();
  } else if (airborne) {
    ctx.beginPath();
    ctx.moveTo(-4.5, -0.5);
    ctx.quadraticCurveTo(-3, -3.4, -1.5, -0.5);
    ctx.moveTo(1.5, -0.5);
    ctx.quadraticCurveTo(3, -3.4, 4.5, -0.5);
    ctx.stroke();
  } else {
    ctx.beginPath();
    ctx.arc(-3.1, -1.2, 1.5, 0, Math.PI * 2);
    ctx.arc(3.1, -1.2, 1.5, 0, Math.PI * 2);
    ctx.fill();
  }

  ctx.beginPath();
  if (crashed) {
    ctx.arc(0, 3.6, 1.6, 0, Math.PI * 2);
    ctx.stroke();
  } else {
    ctx.moveTo(-2.2, 2.8);
    ctx.quadraticCurveTo(0, 4.8, 2.2, 2.8);
    ctx.stroke();
  }

  ctx.restore();
}

/**
 * Interactive 60fps side-scrolling mini-game ("Gent Crew Run") on the official website.
 * Visitors jump over rate-limits and bugs, collect mosaic stones, and assemble all five Gents.
 */
export function GentArcade({ onCelebrate }: { onCelebrate?: (x?: number, y?: number) => void }) {
  const { locale } = useI18n();
  const zh = locale === "zh-CN";
  const { resolvedTheme } = usePreferences();
  const reduced = useReducedMotion();
  const reveal = useReveal();

  const stageRef = useRef<HTMLDivElement | null>(null);
  const canvasRef = useRef<HTMLCanvasElement | null>(null);
  const engineRef = useRef<EngineState>(createInitialEngine());

  const [status, setStatus] = useState<GameStatus>("idle");
  const [score, setScore] = useState(0);
  const [best, setBest] = useState<number>(() => (typeof window === "undefined" ? 0 : readSavedBest()));
  const [crewCount, setCrewCount] = useState(1);
  const [hasShield, setHasShield] = useState(false);
  const [isNewBest, setIsNewBest] = useState(false);
  const [copied, setCopied] = useState(false);

  const bestRef = useRef(best);
  bestRef.current = best;

  const emitBurst = useCallback((engine: EngineState, x: number, y: number, color: string, count = 10) => {
    for (let i = 0; i < count; i++) {
      const angle = (Math.PI * 2 * i) / count + (Math.random() - 0.5) * 0.5;
      const speed = 60 + Math.random() * 140;
      engine.sparks.push({
        x,
        y,
        vx: Math.cos(angle) * speed,
        vy: Math.sin(angle) * speed - 40,
        size: 3 + Math.random() * 3.5,
        color,
        life: 1,
      });
    }
  }, []);

  const startOrJump = useCallback(() => {
    const engine = engineRef.current;
    if (engine.status === "idle" || engine.status === "gameover") {
      const fresh = createInitialEngine();
      fresh.status = "playing";
      fresh.playerVy = JUMP_VY * 0.86;
      fresh.jumpsLeft = 1;
      engineRef.current = fresh;
      setStatus("playing");
      setScore(0);
      setCrewCount(1);
      setHasShield(false);
      setIsNewBest(false);
      setCopied(false);
      return;
    }

    if (engine.jumpsLeft > 0) {
      const isFirst = engine.jumpsLeft === 2;
      engine.playerVy = isFirst ? JUMP_VY : DOUBLE_JUMP_VY;
      engine.jumpsLeft -= 1;
      emitBurst(engine, PLAYER_X, 200 + engine.playerY, isFirst ? "#6B8A77" : "#D36B49", isFirst ? 6 : 10);
    }
  }, [emitBurst]);

  const fastDrop = useCallback(() => {
    const engine = engineRef.current;
    if (engine.status === "playing" && engine.playerY < 0) {
      engine.playerVy = Math.max(engine.playerVy, 680);
    }
  }, []);

  // Keyboard controls active when the arcade stage is focused or a run is in progress
  useEffect(() => {
    const onKeyDown = (event: KeyboardEvent) => {
      const target = event.target as HTMLElement | null;
      if (target && (target.tagName === "INPUT" || target.tagName === "TEXTAREA" || target.isContentEditable)) {
        return;
      }
      const stageFocused = stageRef.current?.contains(document.activeElement) ?? false;
      const playing = engineRef.current.status === "playing";
      if (!stageFocused && !playing) return;

      if (event.code === "Space" || event.key === "ArrowUp" || event.key.toLowerCase() === "w") {
        event.preventDefault();
        startOrJump();
      } else if (event.key === "ArrowDown" || event.key.toLowerCase() === "s") {
        event.preventDefault();
        fastDrop();
      } else if (event.key.toLowerCase() === "r" && engineRef.current.status === "gameover") {
        event.preventDefault();
        startOrJump();
      }
    };
    window.addEventListener("keydown", onKeyDown);
    return () => window.removeEventListener("keydown", onKeyDown);
  }, [fastDrop, startOrJump]);

  // Main 60fps simulation and rendering loop
  useEffect(() => {
    if (typeof navigator !== "undefined" && /jsdom/i.test(navigator.userAgent)) return;
    const canvas = canvasRef.current;
    const container = stageRef.current;
    if (!canvas || !container) return;

    let ctx: CanvasRenderingContext2D | null = null;
    try {
      ctx = canvas.getContext("2d");
    } catch {
      return;
    }
    if (!ctx) return;

    let width = Math.max(320, container.clientWidth);
    const height = 252;
    const syncSize = () => {
      if (!container) return;
      width = Math.max(320, container.clientWidth);
      const dpr = Math.min(2, window.devicePixelRatio || 1);
      canvas.width = Math.round(width * dpr);
      canvas.height = Math.round(height * dpr);
    };
    syncSize();

    const resizeObserver =
      typeof ResizeObserver !== "undefined" ? new ResizeObserver(() => syncSize()) : null;
    resizeObserver?.observe(container);

    let rafId = 0;
    let lastTs = performance.now();
    let uiSyncAccum = 0;

    const frame = (now: number) => {
      const dt = Math.min(0.04, Math.max(0.001, (now - lastTs) / 1000));
      lastTs = now;
      const engine = engineRef.current;
      const groundY = height - GROUND_OFFSET;
      const isDark = resolvedTheme === "dark";

      if (engine.status === "playing") {
        engine.speed = Math.min(640, 310 + engine.score * 0.28);
        engine.distance += engine.speed * dt;
        engine.score += dt * (engine.speed * 0.048);

        if (engine.invulnTimer > 0) engine.invulnTimer = Math.max(0, engine.invulnTimer - dt);
        if (engine.shakeTimer > 0) engine.shakeTimer = Math.max(0, engine.shakeTimer - dt);

        // Vertical jump physics
        engine.playerVy += GRAVITY * dt;
        engine.playerY += engine.playerVy * dt;
        if (engine.playerY >= 0) {
          engine.playerY = 0;
          engine.playerVy = 0;
          engine.jumpsLeft = 2;
        }

        // Record vertical history so recruited crew members hop in a wave behind Atlas
        engine.trailY.unshift(engine.playerY);
        if (engine.trailY.length > 84) engine.trailY.pop();

        // Spawn obstacles
        engine.spawnTimer -= dt;
        if (engine.spawnTimer <= 0) {
          const roll = Math.random();
          if (roll < 0.44) {
            const tall = engine.score > 220 && Math.random() > 0.55;
            engine.obstacles.push({
              x: width + 36,
              y: groundY - (tall ? 48 : 34),
              w: tall ? 30 : 28,
              h: tall ? 48 : 34,
              kind: "limit",
              phase: Math.random() * Math.PI * 2,
            });
          } else if (roll < 0.8) {
            engine.obstacles.push({
              x: width + 36,
              y: groundY - 24,
              w: 30,
              h: 24,
              kind: "bug",
              phase: Math.random() * Math.PI * 2,
            });
          } else {
            const highLane = Math.random() > 0.45;
            engine.obstacles.push({
              x: width + 36,
              y: groundY - (highLane ? 76 : 44),
              w: 34,
              h: 22,
              kind: "drone",
              phase: Math.random() * Math.PI * 2,
            });
          }
          const minGap = Math.max(0.68, 1.38 - engine.score * 0.0006);
          engine.spawnTimer = minGap + Math.random() * 0.62;
        }

        // Spawn mosaic stones & failover shields
        engine.itemTimer -= dt;
        if (engine.itemTimer <= 0) {
          const makeShield = !engine.shield && engine.score > 90 && Math.random() < 0.18;
          const colors = ["#1FA07E", "#D36B49", "#D9A21E", "#3A7FC2"];
          engine.items.push({
            x: width + 28,
            y: groundY - (42 + Math.random() * 68),
            r: makeShield ? 11 : 8.5,
            kind: makeShield ? "shield" : "stone",
            bob: Math.random() * Math.PI * 2,
            color: colors[Math.floor(Math.random() * colors.length)] ?? "#1FA07E",
          });
          engine.itemTimer = 0.85 + Math.random() * 0.95;
        }

        const pLeft = PLAYER_X - 13;
        const pRight = PLAYER_X + 13;
        const pBottom = groundY + engine.playerY - 2;
        const pTop = pBottom - 30;

        // Move & collide collectibles
        const nextItems: Collectible[] = [];
        for (const item of engine.items) {
          item.x -= engine.speed * dt;
          item.bob += dt * 5;
          if (item.x < -30) continue;

          const iy = item.y + Math.sin(item.bob) * 4;
          const hit =
            item.x + item.r > pLeft - 4 &&
            item.x - item.r < pRight + 4 &&
            iy + item.r > pTop - 4 &&
            iy - item.r < pBottom + 4;

          if (hit) {
            if (item.kind === "shield") {
              engine.shield = true;
              setHasShield(true);
              emitBurst(engine, item.x, iy, "#1FA07E", 14);
              engine.tags.push({
                x: item.x,
                y: iy - 8,
                text: zh ? "容灾护盾!" : "FAILOVER!",
                color: "#1FA07E",
                life: 1,
              });
            } else {
              engine.score += 25;
              emitBurst(engine, item.x, iy, item.color, 10);
              engine.tags.push({
                x: item.x,
                y: iy - 8,
                text: "+25",
                color: item.color,
                life: 0.9,
              });
            }
            continue;
          }
          nextItems.push(item);
        }
        engine.items = nextItems;

        // Move & collide obstacles
        const nextObstacles: Obstacle[] = [];
        for (const obs of engine.obstacles) {
          const extraVx = obs.kind === "bug" ? 38 : obs.kind === "drone" ? 24 : 0;
          obs.x -= (engine.speed + extraVx) * dt;
          obs.phase += dt * 8;
          if (obs.x + obs.w < -40) continue;

          const hit =
            engine.invulnTimer <= 0 &&
            pRight > obs.x + 4 &&
            pLeft < obs.x + obs.w - 4 &&
            pBottom > obs.y + 4 &&
            pTop < obs.y + obs.h - 3;

          if (hit) {
            if (engine.shield) {
              engine.shield = false;
              engine.invulnTimer = 1.1;
              engine.shakeTimer = 0.22;
              setHasShield(false);
              emitBurst(engine, PLAYER_X, pTop + 12, "#1FA07E", 18);
              engine.tags.push({
                x: PLAYER_X,
                y: pTop - 10,
                text: zh ? "无缝接管 ✓" : "SAVED ✓",
                color: "#1FA07E",
                life: 1.1,
              });
              continue;
            } else {
              engine.status = "gameover";
              engine.shakeTimer = 0.26;
              const finalScore = Math.floor(engine.score);
              setScore(finalScore);
              setStatus("gameover");
              if (finalScore > bestRef.current) {
                bestRef.current = finalScore;
                setBest(finalScore);
                setIsNewBest(true);
                writeSavedBest(finalScore);
                const rect = canvas.getBoundingClientRect();
                onCelebrate?.(rect.left + rect.width / 2, rect.top + rect.height / 2);
              }
            }
          }
          nextObstacles.push(obs);
        }
        engine.obstacles = nextObstacles;

        // Sync React HUD state smoothly at ~15Hz
        uiSyncAccum += dt;
        if (uiSyncAccum >= 0.065) {
          uiSyncAccum = 0;
          const rounded = Math.floor(engine.score);
          setScore(rounded);
          const nextCrew = unlockedCountForScore(rounded);
          setCrewCount((prev) => {
            if (nextCrew > prev) {
              const member = CREW_ORDER[nextCrew - 1];
              if (member) {
                engine.tags.push({
                  x: PLAYER_X - (nextCrew - 1) * 26,
                  y: groundY - 52,
                  text: `+ ${member.name}!`,
                  color: member.accent,
                  life: 1.25,
                });
                emitBurst(engine, PLAYER_X - (nextCrew - 1) * 26, groundY - 24, member.accent, 14);
              }
            }
            return nextCrew;
          });
        }
      } else if (engine.status === "idle" && !reduced) {
        engine.distance += 42 * dt;
      }

      // Update particles & floating tags
      engine.sparks = engine.sparks.filter((s) => {
        s.x += s.vx * dt;
        s.y += s.vy * dt;
        s.vy += 320 * dt;
        s.life -= dt * 2.1;
        return s.life > 0;
      });
      engine.tags = engine.tags.filter((tag) => {
        tag.y -= 34 * dt;
        tag.life -= dt * 1.3;
        return tag.life > 0;
      });

      // Render frame
      const dpr = Math.min(2, window.devicePixelRatio || 1);
      ctx.save();
      ctx.setTransform(dpr, 0, 0, dpr, 0, 0);

      if (engine.shakeTimer > 0 && !reduced) {
        ctx.translate((Math.random() - 0.5) * 6, (Math.random() - 0.5) * 5);
      }

      // Sky & subtle dot matrix
      ctx.fillStyle = isDark ? "#101D19" : "#F7F9F6";
      ctx.fillRect(0, 0, width, height);

      ctx.fillStyle = isDark ? "rgba(159, 217, 195, 0.07)" : "rgba(23, 63, 53, 0.06)";
      const gridOffset = -(engine.distance * 0.25) % 28;
      for (let gx = gridOffset; gx < width; gx += 28) {
        for (let gy = 22; gy < groundY - 12; gy += 28) {
          ctx.fillRect(gx, gy, 1.5, 1.5);
        }
      }

      // Distant rolling botanical silhouettes
      ctx.fillStyle = isDark ? "rgba(31, 85, 70, 0.22)" : "rgba(174, 194, 181, 0.26)";
      ctx.beginPath();
      ctx.moveTo(0, groundY);
      for (let hx = 0; hx <= width + 40; hx += 40) {
        const wave =
          Math.sin((hx + engine.distance * 0.18) * 0.012) * 18 +
          Math.cos((hx + engine.distance * 0.1) * 0.024) * 9;
        ctx.lineTo(hx, groundY - 24 - wave);
      }
      ctx.lineTo(width, groundY);
      ctx.closePath();
      ctx.fill();

      // Track baseline & scrolling dashes
      ctx.strokeStyle = isDark ? "#2A4239" : "#CFDCD3";
      ctx.lineWidth = 2;
      ctx.beginPath();
      ctx.moveTo(0, groundY);
      ctx.lineTo(width, groundY);
      ctx.stroke();

      ctx.fillStyle = isDark ? "#22362F" : "#DCE5DF";
      const dashOffset = -(engine.distance % 36);
      for (let tx = dashOffset; tx < width; tx += 36) {
        ctx.fillRect(tx, groundY + 8, 14, 2.5);
        ctx.fillRect(tx + 18, groundY + 18, 8, 2);
      }

      // Collectibles
      for (const item of engine.items) {
        const iy = item.y + Math.sin(item.bob) * 4;
        ctx.save();
        ctx.translate(item.x, iy);
        if (item.kind === "shield") {
          ctx.fillStyle = isDark ? "#15382F" : "#E2F4EB";
          ctx.strokeStyle = "#1FA07E";
          ctx.lineWidth = 2;
          ctx.beginPath();
          ctx.arc(0, 0, item.r, 0, Math.PI * 2);
          ctx.fill();
          ctx.stroke();
          ctx.fillStyle = "#1FA07E";
          ctx.beginPath();
          ctx.arc(0, 0, 4.2, 0, Math.PI * 2);
          ctx.fill();
        } else {
          ctx.rotate(item.bob * 0.35);
          ctx.fillStyle = item.color;
          ctx.beginPath();
          ctx.roundRect(-item.r, -item.r, item.r * 2, item.r * 2, [6, 2, 2, 2]);
          ctx.fill();
        }
        ctx.restore();
      }

      // Obstacles
      for (const obs of engine.obstacles) {
        ctx.save();
        if (obs.kind === "limit") {
          ctx.fillStyle = isDark ? "#3A1D1B" : "#FBE7E5";
          ctx.strokeStyle = "#D36B49";
          ctx.lineWidth = 2;
          ctx.beginPath();
          ctx.roundRect(obs.x, obs.y, obs.w, obs.h, 7);
          ctx.fill();
          ctx.stroke();

          ctx.fillStyle = "#D36B49";
          ctx.font = "700 9.5px ui-monospace, SFMono-Regular, Menlo, monospace";
          ctx.textAlign = "center";
          ctx.fillText("429", obs.x + obs.w / 2, obs.y + 15);
          ctx.fillRect(obs.x + 5, obs.y + 21, obs.w - 10, 3);
        } else if (obs.kind === "bug") {
          const cx = obs.x + obs.w / 2;
          const cy = obs.y + obs.h / 2 + 2;
          ctx.fillStyle = "#C93E3E";
          ctx.beginPath();
          ctx.arc(cx, cy, 10, Math.PI, 0);
          ctx.closePath();
          ctx.fill();
          ctx.fillStyle = "#14201B";
          ctx.fillRect(cx - 10, cy - 1, 20, 4);
          // Scuttling legs
          ctx.strokeStyle = isDark ? "#F07A72" : "#8E2B2B";
          ctx.lineWidth = 1.8;
          const wiggle = Math.sin(obs.phase * 2) * 2.5;
          for (const lx of [-7, 0, 7]) {
            ctx.beginPath();
            ctx.moveTo(cx + lx, cy + 2);
            ctx.lineTo(cx + lx + wiggle * 0.5, obs.y + obs.h);
            ctx.stroke();
          }
        } else {
          const hoverY = obs.y + Math.sin(obs.phase) * 3;
          ctx.fillStyle = isDark ? "#2C2415" : "#FBF0D9";
          ctx.strokeStyle = "#D9A21E";
          ctx.lineWidth = 1.8;
          ctx.beginPath();
          ctx.roundRect(obs.x, hoverY, obs.w, obs.h, 6);
          ctx.fill();
          ctx.stroke();
          ctx.fillStyle = "#B07A0C";
          ctx.font = "700 8.5px ui-monospace, SFMono-Regular, Menlo, monospace";
          ctx.textAlign = "center";
          ctx.fillText("ERR", obs.x + obs.w / 2, hoverY + 14);
        }
        ctx.restore();
      }

      // Recruited trailing crew (drawn back-to-front so Atlas leads)
      const activeCount = engine.status === "idle" ? 3 : unlockedCountForScore(Math.floor(engine.score));
      const stride = engine.distance * 0.055;
      for (let idx = activeCount - 1; idx >= 0; idx--) {
        const member = CREW_ORDER[idx]!;
        const x = PLAYER_X - idx * 27;
        const trailIdx = Math.min(engine.trailY.length - 1, idx * 6);
        const idleHop =
          engine.status === "idle" && !reduced ? Math.min(0, Math.sin(now * 0.004 + idx * 0.9) * 5) : 0;
        const yOffset = engine.status === "idle" ? idleHop : (engine.trailY[trailIdx] ?? 0);
        const size = idx === 0 ? 28 : 22;
        const flashHide = idx === 0 && engine.invulnTimer > 0 && Math.floor(engine.invulnTimer * 16) % 2 === 0;
        if (!flashHide) {
          drawMiniGent(
            ctx,
            x,
            groundY + yOffset,
            size,
            member.accent,
            stride - idx * 0.7,
            yOffset < -3,
            idx === 0 && engine.shield,
            engine.status === "gameover" && idx === 0,
          );
        }
      }

      // Sparks
      for (const s of engine.sparks) {
        ctx.save();
        ctx.globalAlpha = Math.max(0, s.life);
        ctx.fillStyle = s.color;
        ctx.beginPath();
        ctx.roundRect(s.x - s.size / 2, s.y - s.size / 2, s.size, s.size, 2);
        ctx.fill();
        ctx.restore();
      }

      // Floating score/crew popups
      for (const tag of engine.tags) {
        ctx.save();
        ctx.globalAlpha = Math.max(0, Math.min(1, tag.life));
        ctx.fillStyle = tag.color;
        ctx.font = "700 12px ui-monospace, SFMono-Regular, Menlo, monospace";
        ctx.textAlign = "center";
        ctx.fillText(tag.text, tag.x, tag.y);
        ctx.restore();
      }

      ctx.restore();
      rafId = window.requestAnimationFrame(frame);
    };

    rafId = window.requestAnimationFrame(frame);
    return () => {
      window.cancelAnimationFrame(rafId);
      resizeObserver?.disconnect();
    };
  }, [emitBurst, onCelebrate, reduced, resolvedTheme, zh]);

  const copyShareBadge = async (event: React.MouseEvent) => {
    event.stopPropagation();
    const stones = CREW_ORDER.map((_, i) => (i < crewCount ? "🟩" : "⬜")).join("");
    const text = zh
      ? `${stones} PodGents 小禾组队快跑 · ${score} 分 · 集结 ${crewCount}/5 智能体 — https://podgents.com`
      : `${stones} PodGents Crew Run · ${score} pts · ${crewCount}/5 Gents Assembled — https://podgents.com`;
    try {
      await navigator.clipboard?.writeText(text);
      setCopied(true);
      window.setTimeout(() => setCopied(false), 1800);
    } catch {
      /* Clipboard unavailable */
    }
  };

  return (
    <section id="play" className="scroll-mt-20 py-16 desk:py-24" data-testid="gent-arcade">
      <div
        ref={reveal.ref}
        className={cn(
          "mx-auto max-w-[1200px] px-4 transition-all duration-700 ease-ease desk:px-6",
          reveal.visible ? "translate-y-0 opacity-100" : "translate-y-6 opacity-0",
        )}
      >
        <div className="overflow-hidden rounded-[24px] border border-line-2 bg-surface shadow-lg">
          {/* Compact Arcade HUD */}
          <div className="flex flex-wrap items-center justify-between gap-3 border-b border-line bg-surface-2 px-4 py-3 sm:px-6">
            <div className="flex items-center gap-3">
              <h2 className="m-0 text-title font-bold tracking-[-0.02em] text-ink sm:text-title-lg">
                {zh ? "小禾组队快跑" : "Gent Crew Run"}
              </h2>
              <div className="hidden items-center gap-2 px-1 sm:flex" aria-label={zh ? "已集结小队" : "Assembled crew"}>
                {CREW_ORDER.map((member, idx) => {
                  const unlocked = idx < crewCount;
                  return (
                    <span
                      key={member.who}
                      title={`${member.name}${unlocked ? "" : ` (${member.unlockAt}+)`}`}
                      className={cn(
                        "inline-flex p-0.5 transition-all duration-300 ease-spring",
                        unlocked ? "scale-100 opacity-100" : "scale-90 opacity-25 grayscale",
                      )}
                    >
                      <AgentAvatar who={member.who} size={24} state={unlocked && status === "playing" ? "working" : "idle"} />
                    </span>
                  );
                })}
              </div>
              {hasShield ? (
                <span className="inline-flex items-center gap-1 rounded-pill bg-ok-bg px-2 py-0.5 font-mono text-[11px] font-semibold text-ok animate-pop">
                  <Shield className="size-3" aria-hidden="true" />
                  {zh ? "护盾" : "Shield"}
                </span>
              ) : null}
            </div>

            <div className="flex items-center gap-3 font-mono text-small tabular-nums">
              <span className="inline-flex items-center gap-1.5 text-ink-3">
                <Trophy className="size-3.5 text-amber" aria-hidden="true" />
                HI {String(best).padStart(5, "0")}
              </span>
              <span className="rounded-md bg-surface-3 px-2.5 py-1 font-bold text-ink" data-testid="arcade-score">
                {String(score).padStart(5, "0")}
              </span>
            </div>
          </div>

          {/* Interactive 60fps Canvas Stage */}
          <div
            ref={stageRef}
            tabIndex={0}
            role="application"
            aria-label={zh ? "小禾组队快跑游戏画布，点击或按空格键跳跃" : "Gent Crew Run game stage, click or press Space to jump"}
            onPointerDown={(event) => {
              if ((event.target as HTMLElement).closest("button")) return;
              stageRef.current?.focus({ preventScroll: true });
              startOrJump();
            }}
            className="relative h-[252px] w-full cursor-pointer select-none overflow-hidden outline-none focus-visible:shadow-ring-inset"
          >
            <canvas ref={canvasRef} className="block size-full" />

            {/* Start Attract Pill */}
            {status === "idle" ? (
              <div className="pointer-events-none absolute inset-0 flex items-center justify-center bg-bg/15 backdrop-blur-[1px]">
                <div className="pointer-events-auto flex flex-col items-center gap-2.5 rounded-2xl border border-line-2 bg-surface/95 px-6 py-4 text-center shadow-lg animate-pop">
                  <Button
                    variant="primary"
                    size="lg"
                    className="rounded-pill px-6 shadow"
                    onClick={(event) => {
                      event.stopPropagation();
                      stageRef.current?.focus({ preventScroll: true });
                      startOrJump();
                    }}
                  >
                    <Play className="size-4 fill-current" aria-hidden="true" />
                    {zh ? "点击或按空格开跑" : "Press Space or Tap to Run"}
                  </Button>
                  <span className="font-mono text-micro text-ink-3">
                    {zh ? "二段跳越过 429 限流 · 收集马赛克召唤全员小队" : "Double-jump 429 walls · Collect mosaic stones to recruit all 5 Gents"}
                  </span>
                </div>
              </div>
            ) : null}

            {/* Game Over Summary Card */}
            {status === "gameover" ? (
              <div className="absolute inset-0 flex items-center justify-center bg-bg/35 backdrop-blur-[2px] animate-fade">
                <div
                  className="flex flex-col items-center gap-3 rounded-2xl border border-line-2 bg-surface px-6 py-5 text-center shadow-lg animate-pop"
                  onPointerDown={(e) => e.stopPropagation()}
                >
                  <div className="flex items-center gap-2">
                    <span className="font-mono text-heading font-bold tabular-nums text-ink">
                      {score} {zh ? "分" : "pts"}
                    </span>
                    {isNewBest ? (
                      <span className="rounded-pill bg-terra-100 px-2.5 py-0.5 font-mono text-micro font-bold text-terra">
                        {zh ? "新纪录!" : "NEW BEST!"}
                      </span>
                    ) : null}
                  </div>
                  <div className="flex items-center gap-1.5 text-small text-ink-2">
                    <span>
                      {zh ? `本局集结 ${crewCount} / 5 位智能体` : `Assembled ${crewCount} / 5 Gents`}
                    </span>
                  </div>
                  <div className="mt-1 flex flex-wrap items-center justify-center gap-2">
                    <Button
                      variant="primary"
                      size="default"
                      className="rounded-pill px-5"
                      onClick={() => {
                        stageRef.current?.focus({ preventScroll: true });
                        startOrJump();
                      }}
                    >
                      <RotateCcw className="size-3.5" aria-hidden="true" />
                      {zh ? "再来一局" : "Run Again"}
                    </Button>
                    <Button variant="outline" size="default" className="rounded-pill px-4" onClick={(e) => void copyShareBadge(e)}>
                      {copied ? <Check className="size-3.5 text-ok" aria-hidden="true" /> : <Copy className="size-3.5" aria-hidden="true" />}
                      {copied ? (zh ? "已复制战绩" : "Copied") : zh ? "晒战绩" : "Share Score"}
                    </Button>
                  </div>
                </div>
              </div>
            ) : null}
          </div>
        </div>
      </div>
    </section>
  );
}
