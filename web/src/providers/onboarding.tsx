import { createContext, useCallback, useContext, useEffect, useMemo, useRef, useState, type ReactNode } from "react";
import { useToast } from "@/components/ui/toast";
import { useI18n } from "@/lib/i18n";
import { getPageGuide, guideIdForRoute, loadOnboardingState, saveOnboardingState, type GuidePageId, type GuideStep, type OnboardingState } from "@/lib/onboarding";
import { navigate, type Route } from "@/lib/router";

export interface ActiveGuideSession { pageId: GuidePageId; steps: GuideStep[]; stepIndex: number; manual: boolean; }
export interface OnboardingContextValue { enabled: boolean; seenPages: GuidePageId[]; activeGuide: ActiveGuideSession | null; currentPageGuideId: GuidePageId | null; setEnabled: (e: boolean) => void; startGuide: (id: GuidePageId, o?: { navigateToPage?: boolean }) => void; nextStep: () => void; prevStep: () => void; dismissGuide: () => void; completeGuide: () => void; resetAll: () => void; }
export interface OnboardingProviderProps { userId: string | null; route: Route; settleMs?: number; children: ReactNode; }
const Ctx = createContext<OnboardingContextValue | null>(null);

export function findVisibleGuideTarget(selector: string | undefined): HTMLElement | null {
  if (!selector || typeof document === "undefined") return null;
  for (const el of document.querySelectorAll<HTMLElement>(selector)) {
    const s = window.getComputedStyle(el), r = el.getBoundingClientRect();
    if (s.display !== "none" && s.visibility !== "hidden" && s.opacity !== "0" && r.width > 0 && r.height > 0) return el;
  }
  return null;
}

const resolveSteps = (id: GuidePageId): GuideStep[] => { const d = getPageGuide(id); if (!d) return []; const f = d.steps.filter((s) => !s.optional || findVisibleGuideTarget(s.target) !== null); return f.length ? f : d.steps.slice(0, 1); };
const matchesRoute = (id: GuidePageId, name: Route["name"], cur: GuidePageId | null) => (id === "settings" ? name === "settings" : cur === id);

export function OnboardingProvider({ userId, route, settleMs = 380, children }: OnboardingProviderProps) {
  const { t } = useI18n(), { toast } = useToast();
  const [state, setState] = useState<OnboardingState>(() => loadOnboardingState(userId));
  const [activeGuide, setActiveGuide] = useState<ActiveGuideSession | null>(null);
  const [pendingManual, setPendingManual] = useState<GuidePageId | null>(null);
  const rt = useRef({ skipToast: false, loadedUser: userId, active: null as ActiveGuideSession | null });
  rt.current.active = activeGuide;

  useEffect(() => { if (rt.current.loadedUser !== userId) { rt.current.loadedUser = userId; setState(loadOnboardingState(userId)); setActiveGuide(null); setPendingManual(null); } }, [userId]);
  useEffect(() => { if (rt.current.loadedUser === userId) saveOnboardingState(userId, state); }, [userId, state]);

  const currentPageGuideId = useMemo(() => guideIdForRoute(route), [route]);
  const markSeen = useCallback((id: GuidePageId) => setState((c) => (c.seenPages.includes(id) ? c : { ...c, seenPages: [...c.seenPages, id] })), []);
  useEffect(() => { if (activeGuide && !matchesRoute(activeGuide.pageId, route.name, currentPageGuideId)) setActiveGuide(null); }, [activeGuide, currentPageGuideId, route.name]);

  useEffect(() => {
    const manual = Boolean(pendingManual), targetId = manual ? pendingManual : (!activeGuide && state.enabled && currentPageGuideId && !state.seenPages.includes(currentPageGuideId) ? currentPageGuideId : null);
    if (!targetId || !matchesRoute(targetId, route.name, currentPageGuideId)) return;
    const delay = manual ? Math.min(settleMs, 220) : settleMs;
    let timer: number | null = null, attempts = 0;
    const launch = () => {
      if (delay > 0 && typeof document !== "undefined" && document.querySelector('[data-page-loading="true"]') && attempts < 20) { attempts += 1; timer = window.setTimeout(launch, 120); return; }
      if (!manual && typeof document !== "undefined" && document.querySelector('[role="dialog"]:not([data-guide-overlay="true"])')) return;
      const steps = resolveSteps(targetId);
      if (steps.length) setActiveGuide({ pageId: targetId, steps, stepIndex: 0, manual });
      if (manual) setPendingManual(null);
    };
    if (delay <= 0) { launch(); return; }
    timer = window.setTimeout(launch, delay);
    return () => { if (timer !== null) window.clearTimeout(timer); };
  }, [pendingManual, activeGuide, currentPageGuideId, route.name, settleMs, state.enabled, state.seenPages]);

  const setEnabled = useCallback((enabled: boolean) => { setState((c) => ({ ...c, enabled })); if (!enabled) setActiveGuide((c) => (c && !c.manual ? null : c)); }, []);
  const startGuide = useCallback((id: GuidePageId, o?: { navigateToPage?: boolean }) => {
    const def = getPageGuide(id); if (!def) return;
    if (o?.navigateToPage && !matchesRoute(id, route.name, currentPageGuideId)) { setActiveGuide(null); setPendingManual(id); navigate(def.routePath); return; }
    const steps = resolveSteps(id); if (steps.length) { setPendingManual(null); setActiveGuide({ pageId: id, steps, stepIndex: 0, manual: true }); }
  }, [currentPageGuideId, route.name]);
  const finish = useCallback((dismissed: boolean) => {
    const cur = rt.current.active; if (!cur) return;
    setActiveGuide(null); markSeen(cur.pageId);
    if (dismissed && !cur.manual && !rt.current.skipToast) { rt.current.skipToast = true; toast({ message: t("guide.skippedHint") }); }
  }, [markSeen, t, toast]);
  const nextStep = useCallback(() => { const cur = rt.current.active; if (cur) { if (cur.stepIndex + 1 >= cur.steps.length) finish(false); else setActiveGuide({ ...cur, stepIndex: cur.stepIndex + 1 }); } }, [finish]);
  const prevStep = useCallback(() => setActiveGuide((c) => (c && c.stepIndex > 0 ? { ...c, stepIndex: c.stepIndex - 1 } : c)), []);
  const dismissGuide = useCallback(() => finish(true), [finish]), completeGuide = useCallback(() => finish(false), [finish]);
  const resetAll = useCallback(() => setState({ enabled: true, seenPages: [] }), []);

  const value = useMemo<OnboardingContextValue>(() => ({ enabled: state.enabled, seenPages: state.seenPages, activeGuide, currentPageGuideId, setEnabled, startGuide, nextStep, prevStep, dismissGuide, completeGuide, resetAll }), [state.enabled, state.seenPages, activeGuide, currentPageGuideId, setEnabled, startGuide, nextStep, prevStep, dismissGuide, completeGuide, resetAll]);
  return <Ctx.Provider value={value}>{children}</Ctx.Provider>;
}

export function useOnboarding(): OnboardingContextValue { const v = useContext(Ctx); if (!v) throw new Error("useOnboarding must be used inside <OnboardingProvider>"); return v; }
export const useOptionalOnboarding = (): OnboardingContextValue | null => useContext(Ctx);
