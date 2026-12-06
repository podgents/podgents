import { useEffect, useState } from "react";
import { Play, Sparkles } from "lucide-react";

import { GentFigure } from "@/components/gent/GentFigure";
import type { GentExpression, GentProp, GentWho } from "@/components/gent/geometry";
import { Button } from "@/components/ui/button";
import { useReveal } from "@/hooks/useReveal";
import { cn } from "@/lib/cn";
import { useI18n } from "@/lib/i18n";
import { useReducedMotion } from "@/providers/preferences";

interface CrewMemberSpec {
  who: GentWho;
  name: string;
  accent: string;
  prop: GentProp;
  roleZh: string;
  roleEn: string;
  quipZh: string;
  quipEn: string;
  relayZh: string;
  relayEn: string;
}

const CREW_MEMBERS: CrewMemberSpec[] = [
  {
    who: "quill",
    name: "Quill",
    accent: "var(--plum)",
    prop: "bubble",
    roleZh: "需求拆解",
    roleEn: "Spec & Scope",
    quipZh: "把模糊想法拆成清晰验收点，少走一半弯路。",
    quipEn: "Turns fuzzy specs into crisp acceptance criteria.",
    relayZh: "梳理需求与验收清单",
    relayEn: "Scoped spec & checks",
  },
  {
    who: "atlas",
    name: "Atlas",
    accent: "var(--terra)",
    prop: "laptop",
    roleZh: "架构与编码",
    roleEn: "Architecture",
    quipZh: "正在读代码库——给我 30 秒，把补丁和测试一并交出来。",
    quipEn: "Reading the repo—patch and unit tests coming right up.",
    relayZh: "完成核心代码与单测",
    relayEn: "Wrote patch & unit tests",
  },
  {
    who: "pixel",
    name: "Pixel",
    accent: "var(--sky)",
    prop: "spark",
    roleZh: "体验与交互",
    roleEn: "UI & Polish",
    quipZh: "删掉多余废话，让布局和动效自己把事情讲明白。",
    quipEn: "Cuts visual clutter so the layout speaks for itself.",
    relayZh: "打磨界面与交互细节",
    relayEn: "Polished UI & states",
  },
  {
    who: "forge",
    name: "Forge",
    accent: "var(--amber)",
    prop: "wrench",
    roleZh: "压测与评审",
    roleEn: "QA & Stress",
    quipZh: "先跑 500 并发压测再谈合入，线上事故拒之门外。",
    quipEn: "500 RPS load test before merge—no surprises in prod.",
    relayZh: "并发回放与安全评审通过",
    relayEn: "Load test & audit green",
  },
  {
    who: "beacon",
    name: "Beacon",
    accent: "var(--jade)",
    prop: "flag",
    roleZh: "发布与值守",
    roleEn: "Deploy & Ops",
    quipZh: "多集群滚动上线完毕，我 24 小时替你盯着 P99。",
    quipEn: "Multi-cluster rollout done—watching P99 around the clock.",
    relayZh: "滚动发布上线并开启巡检",
    relayEn: "Rolled out & watching live",
  },
];

/**
 * Playful, brand-native interactive showcase introducing the five Gent crew personas.
 * Visitors can poke individual Gents or launch a synchronized delivery relay.
 */
export function CrewStudio({
  onCelebrate,
}: {
  onCelebrate?: (x?: number, y?: number) => void;
}) {
  const { locale } = useI18n();
  const zh = locale === "zh-CN";
  const reduced = useReducedMotion();
  const reveal = useReveal();

  const [selected, setSelected] = useState<GentWho>("atlas");
  const [pokeCounts, setPokeCounts] = useState<Record<string, number>>({});
  const [relayIndex, setRelayIndex] = useState<number | null>(null);

  useEffect(() => {
    if (relayIndex === null) return;
    if (relayIndex >= CREW_MEMBERS.length) {
      const doneTimer = window.setTimeout(() => setRelayIndex(null), 1600);
      return () => window.clearTimeout(doneTimer);
    }
    setSelected(CREW_MEMBERS[relayIndex]!.who);
    const stepTimer = window.setTimeout(() => {
      setRelayIndex((idx) => (idx === null ? null : idx + 1));
    }, reduced ? 240 : 880);
    return () => window.clearTimeout(stepTimer);
  }, [relayIndex, reduced]);

  function handlePoke(member: CrewMemberSpec, event: React.MouseEvent<HTMLButtonElement>) {
    setRelayIndex(null);
    setSelected(member.who);
    setPokeCounts((prev) => ({ ...prev, [member.who]: (prev[member.who] ?? 0) + 1 }));
    onCelebrate?.(event.clientX, event.clientY);
  }

  function handleStartRelay(event: React.MouseEvent<HTMLButtonElement>) {
    setRelayIndex(0);
    onCelebrate?.(event.clientX, event.clientY);
  }

  const activeMember = CREW_MEMBERS.find((m) => m.who === selected) ?? CREW_MEMBERS[1]!;
  const relayRunning = relayIndex !== null && relayIndex < CREW_MEMBERS.length;
  const relayFinished = relayIndex === CREW_MEMBERS.length;

  return (
    <section id="crew" className="scroll-mt-20 border-t border-line py-20 desk:py-24" data-testid="crew-studio">
      <div
        ref={reveal.ref}
        className={cn(
          "mx-auto max-w-[1200px] px-4 transition-[opacity,transform] duration-700 ease-ease desk:px-6",
          reveal.visible ? "translate-y-0 opacity-100" : "translate-y-6 opacity-0",
        )}
      >
        <div className="overflow-hidden rounded-[26px] border border-line bg-surface-2 p-4 sm:p-8 desk:p-10">
          <div className="flex flex-wrap items-center justify-between gap-4">
            <h2 className="m-0 text-[24px] font-bold leading-[1.2] tracking-[-0.025em] text-ink desk:text-[32px]">
              {zh ? "认识你的 Gent 小队" : "Meet the Gent crew"}
            </h2>

            <Button
              variant="primary"
              size="default"
              className="rounded-pill px-4"
              onClick={handleStartRelay}
            >
              {relayRunning ? (
                <>
                  <Sparkles className="size-3.5" aria-hidden="true" />
                  {zh ? "协同接力中…" : "Relaying…"}
                </>
              ) : (
                <>
                  <Play className="size-3.5 fill-current" aria-hidden="true" />
                  {zh ? "发起一次小队接力" : "Run a Crew Relay"}
                </>
              )}
            </Button>
          </div>

          {/* Interactive 5-Gent Stage */}
          <div className="mt-7 grid grid-cols-2 gap-3 sm:grid-cols-3 desk:grid-cols-5">
            {CREW_MEMBERS.map((member, idx) => {
              const isSelected = selected === member.who;
              const isRelayingHere = relayIndex === idx;
              const isRelayPassed = relayIndex !== null && idx < relayIndex;
              const pokes = pokeCounts[member.who] ?? 0;

              let expression: GentExpression = "idle";
              if (isRelayingHere) expression = "working";
              else if (isRelayPassed || relayFinished) expression = "happy";
              else if (isSelected) expression = pokes % 2 === 1 ? "wink" : "happy";

              return (
                <button
                  key={member.who}
                  type="button"
                  onClick={(e) => handlePoke(member, e)}
                  className={cn(
                    "group relative flex flex-col items-center rounded-2xl border px-3 pb-4 pt-5 text-center transition-[border-color,background-color,transform,box-shadow] duration-200 hover:-translate-y-1 focus-visible:outline-none focus-visible:shadow-ring",
                    isRelayingHere || isSelected
                      ? "border-brand-400 bg-surface shadow-sm"
                      : "border-line bg-surface hover:border-line-2",
                  )}
                >
                  {/* Step badge */}
                  <span
                    className={cn(
                      "absolute right-2.5 top-2.5 inline-flex size-5 items-center justify-center rounded-full font-mono text-[10px] font-bold transition-colors",
                      isRelayPassed || relayFinished
                        ? "bg-ok-bg text-ok"
                        : isRelayingHere
                          ? "bg-terra text-white"
                          : "bg-surface-3 text-ink-3",
                    )}
                  >
                    {idx + 1}
                  </span>

                  <div className="flex h-[98px] w-full items-center justify-center overflow-hidden">
                    <GentFigure
                      who={member.who}
                      expression={expression}
                      prop={isSelected || isRelayingHere ? member.prop : ""}
                      pose={isSelected ? "wave" : "idle"}
                      width={isSelected || isRelayingHere ? 116 : 84}
                      className="h-auto max-w-full"
                    />
                  </div>

                  <div className="mt-2 flex items-center gap-1.5">
                    <span className="size-2 rounded-full" style={{ background: member.accent }} />
                    <span className="text-body font-bold text-ink">{member.name}</span>
                  </div>
                  <div className="mt-0.5 text-micro text-ink-3">{zh ? member.roleZh : member.roleEn}</div>
                </button>
              );
            })}
          </div>

          {/* Fixed-height Crew Dialogue Strip — zero vertical shift */}
          <div className="mt-5 flex min-h-[60px] flex-wrap items-center justify-between gap-3 rounded-2xl border border-line bg-surface px-4 py-3 sm:px-5">
            <div className="flex min-w-0 items-center gap-3">
              <span
                className="inline-flex shrink-0 items-center gap-1.5 rounded-pill px-2.5 py-0.5 font-mono text-micro font-semibold text-white"
                style={{ background: activeMember.accent }}
              >
                {activeMember.name}
              </span>
              <p className="m-0 text-body text-ink-2">
                {relayFinished
                  ? zh
                    ? "全员 5 棒接力完成：需求拆解 → 编码 → 打磨 → 压测 → 发布上线！"
                    : "5-step crew relay complete: Spec → Code → Polish → Stress Test → Live Deploy!"
                  : relayRunning
                    ? zh
                      ? activeMember.relayZh
                      : activeMember.relayEn
                    : zh
                      ? activeMember.quipZh
                      : activeMember.quipEn}
              </p>
            </div>

            <span className="hidden font-mono text-micro text-ink-4 desk:inline">
              {zh ? "按 ⌘K 呼出快捷命令面板" : "Press ⌘K for command palette"}
            </span>
          </div>
        </div>
      </div>
    </section>
  );
}
