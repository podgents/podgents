import type React from "react";
import { useState, type ReactNode } from "react";
import { BookOpen, CircleCheck, Eye, EyeOff, MessagesSquare, Moon, Rocket, Sun } from "lucide-react";

import { LogoMark } from "@/components/brand/Logo";
import { AgentAvatar } from "@/components/gent/AgentPresence";
import { Gent } from "@/components/gent/Gent";
import { GentFigure } from "@/components/gent/GentFigure";
import type { GentExpression, GentWho } from "@/components/gent/geometry";
import { Button } from "@/components/ui/button";
import { InputGroup, InputGroupAddon, InputGroupButton, InputGroupInput } from "@/components/ui/input-group";
import { Segmented } from "@/components/ui/segmented";
import { useLocalePreference } from "@/hooks/useProfilePreference";
import { cn } from "@/lib/cn";
import { desktopBridge } from "@/lib/desktop";
import { ApiFailure } from "@/lib/errors";
import { useI18n } from "@/lib/i18n";
import { LOCALE_LABEL } from "@/lib/messages";
import type { PresenceState } from "@/lib/presence";
import { navigate } from "@/lib/router";
import { usePreferences, useReducedMotion } from "@/providers/preferences";

const SQUAD_RING: ReadonlyArray<{
  who: GentWho;
  state: PresenceState;
  size: number;
  positionClass: string;
  delay: string;
}> = [
  { who: "atlas", state: "done", size: 42, positionClass: "-left-14 -top-4", delay: "0s" },
  { who: "pixel", state: "thinking", size: 38, positionClass: "left-6 -top-12", delay: "0.7s" },
  { who: "beacon", state: "working", size: 42, positionClass: "-right-14 -top-2", delay: "1.3s" },
  { who: "forge", state: "idle", size: 36, positionClass: "-left-16 bottom-6", delay: "1.9s" },
  { who: "quill", state: "done", size: 36, positionClass: "-right-12 bottom-8", delay: "2.4s" },
];

const GENT_CYCLE: readonly GentExpression[] = ["happy", "wink", "working", "thinking"];

/** Ambient botanical radial glow, subtle dot matrix, and drifting mosaic shards. */
export function AuthBackdrop() {
  const reduced = useReducedMotion();
  return (
    <div aria-hidden="true" className="pointer-events-none fixed inset-0 z-0 overflow-hidden">
      <div
        className="animate-orb-float absolute -left-32 -top-32 size-[560px] rounded-full opacity-75 blur-3xl"
        style={{
          background: "radial-gradient(circle, color-mix(in srgb, var(--jade) 18%, transparent), transparent 68%)",
        }}
      />
      <div
        className="animate-orb-float absolute -bottom-36 -right-28 size-[540px] rounded-full opacity-70 blur-3xl"
        style={{
          animationDelay: "-5s",
          background: "radial-gradient(circle, color-mix(in srgb, var(--terra) 14%, transparent), transparent 68%)",
        }}
      />
      <div
        className="absolute inset-0 opacity-45"
        style={{
          backgroundImage: "radial-gradient(var(--line-2) 1px, transparent 1px)",
          backgroundSize: "32px 32px",
          maskImage: "radial-gradient(ellipse 75% 75% at 50% 45%, black 25%, transparent 100%)",
        }}
      />
      <FloatingShard
        size={34}
        className={cn("left-[7%] top-28 hidden text-brand-400 opacity-20 desk:block", !reduced && "animate-tile-drift")}
        style={{ "--dx": "7px", "--dy": "-10px", "--r": "-10deg" } as React.CSSProperties}
      />
      <FloatingShard
        size={26}
        className={cn("bottom-20 left-[42%] hidden text-terra opacity-25 desk:block", !reduced && "animate-tile-drift")}
        style={{ "--dx": "-8px", "--dy": "8px", "--r": "14deg", animationDelay: "1.5s" } as React.CSSProperties}
      />
      <FloatingShard
        size={28}
        className={cn("right-[6%] top-32 hidden text-jade opacity-20 desk:block", !reduced && "animate-tile-drift")}
        style={{ "--dx": "-6px", "--dy": "-9px", "--r": "-14deg", animationDelay: "0.8s" } as React.CSSProperties}
      />
    </div>
  );
}

function FloatingShard({
  size,
  className,
  style,
}: {
  size: number;
  className?: string;
  style?: React.CSSProperties;
}) {
  return (
    <svg
      width={size}
      height={size}
      viewBox="0 0 48 48"
      fill="none"
      className={cn("absolute", className)}
      style={style}
    >
      <path d="M6 16A10 10 0 0 1 16 6H42V22A20 20 0 0 0 22 42H6Z" fill="currentColor" />
    </svg>
  );
}

/** Floating header bar with brand home navigation, locale switcher, and theme toggle. */
function AuthTopBar({ showBrand = true }: { showBrand?: boolean }) {
  const { t, locale } = useI18n();
  const { available, setLocale } = useLocalePreference();
  const { resolvedTheme, setTheme } = usePreferences();
  const desktop = desktopBridge();
  const zh = locale === "zh-CN";
  const isMacDesktop = desktop?.platform === "darwin";
  const nextLocale = available.find((value) => value !== locale) ?? (zh ? "en" : "zh-CN");

  return (
    <header
      data-auth-topbar=""
      className={cn(
        "relative z-20 mx-auto flex w-full max-w-[1180px] items-center justify-between gap-2 px-4 pb-2 pt-[calc(1rem+var(--safe-top))] sm:gap-3 sm:px-5 sm:pt-5 desk:px-10",
        isMacDesktop && "pt-9 sm:pt-9",
      )}
    >
      {showBrand ? (
        desktop ? (
          <div className="flex min-w-0 items-center gap-2 text-[16px] font-bold tracking-[-0.02em] text-ink sm:gap-2.5 sm:text-[17px]">
            <LogoMark className="size-6 shrink-0 sm:size-7" />
            <span className="truncate">{t("app.name")}</span>
          </div>
        ) : (
          <div className="flex min-w-0 items-center gap-2">
            <button
              type="button"
              onClick={() => navigate("")}
              className="group flex min-w-0 items-center gap-2 rounded-sm text-[16px] font-bold tracking-[-0.02em] text-ink transition-opacity hover:opacity-85 sm:gap-2.5 sm:text-[17px]"
            >
              <LogoMark className="size-6 shrink-0 transition-transform duration-200 ease-spring group-hover:scale-105 sm:size-7" />
              <span className="truncate">{t("app.name")}</span>
            </button>
            <Button
              variant="ghost"
              size="sm"
              className="hidden rounded-pill text-ink-3 sm:inline-flex"
              onClick={() => navigate("docs")}
            >
              <BookOpen className="ic" aria-hidden="true" />
              {zh ? "文档" : "Docs"}
            </Button>
          </div>
        )
      ) : (
        <span />
      )}

      <div className="flex items-center gap-2">
        <Button
          variant="ghost"
          size="icon"
          className="rounded-pill border border-line-soft bg-surface-2"
          aria-label={
            resolvedTheme === "dark"
              ? zh
                ? "切换浅色模式"
                : "Switch to light mode"
              : zh
                ? "切换深色模式"
                : "Switch to dark mode"
          }
          onClick={() => setTheme(resolvedTheme === "dark" ? "light" : "dark")}
        >
          {resolvedTheme === "dark" ? <Sun className="ic text-amber" /> : <Moon className="ic text-ink-2" />}
        </Button>
        {available.length > 1 ? (
          <Button
            variant="ghost"
            size="sm"
            className="rounded-pill border border-line-soft bg-surface-2 px-2.5 font-mono text-tiny text-ink-2 sm:hidden"
            aria-label={t("settings.language.title")}
            onClick={() => void setLocale(nextLocale)}
          >
            {zh ? "EN" : "中文"}
          </Button>
        ) : null}
        <div className="hidden sm:block">
          <Segmented
            size="sm"
            value={locale}
            options={available.map((value) => ({ value, label: LOCALE_LABEL[value] }))}
            onValueChange={(value) => void setLocale(value)}
            label={t("settings.language.title")}
          />
        </div>
      </div>
    </header>
  );
}

/** Interactive Gent mascot and orbiting agent squad displayed on wide viewports. */
function AuthSquadStage({ mode }: { mode: "login" | "register" }) {
  const { t } = useI18n();
  const reduced = useReducedMotion();
  const [clicks, setClicks] = useState(0);
  const [gaze, setGaze] = useState({ x: 0, y: 0 });

  const expression: GentExpression =
    clicks > 0 ? (GENT_CYCLE[clicks % GENT_CYCLE.length] ?? "happy") : mode === "register" ? "happy" : "wink";

  return (
    <section
      className="relative hidden flex-col justify-center gap-10 py-6 desk:flex"
      onMouseMove={(event) => {
        if (reduced) return;
        const rect = event.currentTarget.getBoundingClientRect();
        const dx = Math.max(-1, Math.min(1, ((event.clientX - rect.left) / Math.max(1, rect.width) - 0.5) * 2));
        const dy = Math.max(-1, Math.min(1, ((event.clientY - rect.top) / Math.max(1, rect.height) - 0.5) * 2));
        setGaze({ x: dx * 5, y: dy * 3.5 });
      }}
      onMouseLeave={() => setGaze({ x: 0, y: 0 })}
    >
      <div className="relative flex items-center justify-center py-8">
        <div
          aria-hidden="true"
          className="absolute size-[300px] rounded-full opacity-75 blur-2xl"
          style={{
            background:
              "radial-gradient(circle, color-mix(in srgb, var(--jade) 14%, transparent) 0%, color-mix(in srgb, var(--terra) 10%, transparent) 52%, transparent 72%)",
          }}
        />
        <div className="relative flex items-center justify-center">
          <button
            type="button"
            onClick={() => setClicks((count) => count + 1)}
            aria-label="Gent"
            className="group relative z-10 cursor-pointer rounded-2xl p-2 transition-transform duration-300 ease-spring hover:scale-105 active:scale-95 focus-visible:outline-none focus-visible:shadow-ring"
          >
            <div
              style={
                reduced
                  ? undefined
                  : {
                      transform: `translate3d(${gaze.x.toFixed(1)}px, ${gaze.y.toFixed(1)}px, 0)`,
                      transition: "transform 180ms cubic-bezier(0.2, 0.8, 0.2, 1)",
                    }
              }
            >
              <GentFigure expression={expression} pose="wave" width={204} />
            </div>
          </button>

          {SQUAD_RING.map((member) => (
            <div
              key={member.who}
              className={cn(
                "absolute z-10 transition-transform duration-200 ease-spring hover:-translate-y-1.5 hover:scale-110",
                !reduced && "animate-float-slow",
                member.positionClass,
              )}
              style={reduced ? undefined : { animationDelay: member.delay }}
            >
              <AgentAvatar who={member.who} size={member.size} state={member.state} still={reduced} className="shadow-sm" />
            </div>
          ))}
        </div>
      </div>

      <div className="flex flex-col items-start gap-5">
        <h1 className="m-0 text-[34px] font-bold leading-[1.2] tracking-[-0.025em] text-ink">
          {t("login.headlineLead")}
          <span className="relative inline-block text-terra">
            {t("login.headlineAccent")}
            <BrushAccent />
          </span>
        </h1>
        <div className="flex flex-wrap items-center gap-2">
          <CapabilityChip icon={<MessagesSquare className="ic text-terra" aria-hidden="true" />} label={t("login.featureTopics")} />
          <CapabilityChip icon={<Rocket className="ic text-jade" aria-hidden="true" />} label={t("login.featureDelivery")} />
          <CapabilityChip icon={<CircleCheck className="ic text-brand-500" aria-hidden="true" />} label={t("login.featureTrace")} />
        </div>
      </div>
    </section>
  );
}

function CapabilityChip({ icon, label }: { icon: ReactNode; label: string }) {
  return (
    <span className="inline-flex items-center gap-1.5 rounded-pill border border-line-soft bg-surface-2 px-3 py-1.5 text-small font-medium text-ink-2">
      {icon}
      {label}
    </span>
  );
}

function BrushAccent() {
  return (
    <svg
      aria-hidden="true"
      viewBox="0 0 280 14"
      fill="none"
      preserveAspectRatio="none"
      className="pointer-events-none absolute -bottom-1.5 left-0 h-2.5 w-full text-terra opacity-60"
    >
      <path
        d="M3 10.5C72 3.5 198 2.5 277 8.5"
        stroke="currentColor"
        strokeWidth="3.5"
        strokeLinecap="round"
      />
    </svg>
  );
}

/** Two-column atmospheric shell shared by sign-in and sign-up pages. */
export function AuthSplitShell({
  mode,
  children,
  footer,
}: {
  mode: "login" | "register";
  children: ReactNode;
  footer?: ReactNode;
}) {
  return (
    <div className="relative flex h-full flex-col overflow-y-auto bg-bg text-ink">
      <AuthBackdrop />
      <AuthTopBar />
      <main className="relative z-10 mx-auto flex w-full max-w-[1180px] flex-1 items-center justify-center px-4 pb-[calc(2.5rem+var(--safe-bottom))] pt-4 sm:px-5 desk:px-10 desk:py-8">
        <div className="grid w-full min-w-0 grid-cols-1 items-center gap-10 desk:grid-cols-[1.05fr_432px] desk:gap-14">
          <AuthSquadStage mode={mode} />
          <div className="mx-auto flex w-full min-w-0 max-w-[432px] flex-col items-center gap-4">
            <div className="w-full min-w-0 animate-rise rounded-[20px] border border-line bg-surface p-5 shadow-lg sm:p-8">
              {children}
            </div>
            {footer}
          </div>
        </div>
      </main>
    </div>
  );
}

/** Centered single-card atmospheric shell for password reset, OAuth, invites, CLI pairing, and workspace creation. */
export function AuthCenteredShell({
  children,
  footer,
  maxWidthClass = "max-w-[432px]",
  plainCard = false,
}: {
  children: ReactNode;
  footer?: ReactNode;
  maxWidthClass?: string;
  /** Allows callers rendering their own Card or StatePanel to skip the outer card chrome. */
  plainCard?: boolean;
}) {
  return (
    <div className="relative flex h-full flex-col overflow-y-auto bg-bg text-ink">
      <AuthBackdrop />
      <AuthTopBar />
      <main className="relative z-10 mx-auto flex w-full flex-1 flex-col items-center justify-center px-4 pb-[calc(2.5rem+var(--safe-bottom))] pt-4 sm:px-5">
        <div className={cn("flex w-full min-w-0 flex-col items-center gap-4", maxWidthClass)}>
          {plainCard ? (
            <div className="w-full min-w-0 animate-rise">{children}</div>
          ) : (
            <div className="w-full min-w-0 animate-rise rounded-[20px] border border-line bg-surface p-5 shadow-lg sm:p-8">
              {children}
            </div>
          )}
          {footer}
        </div>
      </main>
    </div>
  );
}

/** Compact horizontal card header pairing the reactive Gent mark with the page title. */
export function AuthCardHeader({
  title,
  expression = "wink",
  as = "h1",
  badge,
}: {
  title: ReactNode;
  expression?: GentExpression;
  as?: "h1" | "h2";
  badge?: ReactNode;
}) {
  const Heading = as;
  return (
    <div className="flex items-center gap-3.5 text-left">
      <div className="grid size-12 flex-none place-items-center rounded-xl border border-line-soft bg-surface-2 p-1.5">
        <Gent expression={expression} className="size-9" />
      </div>
      <div className="min-w-0 flex-1">
        {badge ? <div className="mb-1">{badge}</div> : null}
        <Heading className="m-0 text-heading font-bold tracking-[-0.015em] text-ink [overflow-wrap:anywhere]">{title}</Heading>
      </div>
    </div>
  );
}

/** Password input with an accessible inline visibility toggle. */
export function PasswordInput({
  id,
  value,
  onChange,
  autoComplete,
  placeholder,
  invalid,
}: {
  id: string;
  value: string;
  onChange: (value: string) => void;
  autoComplete?: string;
  placeholder?: string;
  invalid?: boolean;
}) {
  const { locale } = useI18n();
  const [visible, setVisible] = useState(false);
  const zh = locale === "zh-CN";

  return (
    <InputGroup className="h-11">
      <InputGroupInput
        id={id}
        type={visible ? "text" : "password"}
        autoComplete={autoComplete}
        placeholder={placeholder}
        value={value}
        onChange={(event) => onChange(event.target.value)}
        aria-invalid={invalid}
      />
      <InputGroupAddon align="inline-end">
        <InputGroupButton
          size="icon-sm"
          aria-label={visible ? (zh ? "隐藏密码" : "Hide password") : zh ? "显示密码" : "Show password"}
          aria-pressed={visible}
          onClick={() => setVisible((prev) => !prev)}
          className="text-ink-3 hover:text-ink"
        >
          {visible ? <EyeOff className="ic" aria-hidden="true" /> : <Eye className="ic" aria-hidden="true" />}
        </InputGroupButton>
      </InputGroupAddon>
    </InputGroup>
  );
}

/** Normalizes unknown auth errors into a displayable ApiFailure. */
export function asAuthFailure(error: unknown, code: "internal_error" | "unavailable" = "internal_error"): ApiFailure {
  return error instanceof ApiFailure
    ? error
    : new ApiFailure({
        code,
        message_key: `error.${code}`,
        retryable: true,
        schema_version: "v1",
        details: {},
      });
}
