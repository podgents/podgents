import {
  createContext,
  useCallback,
  useContext,
  useEffect,
  useMemo,
  useRef,
  useState,
  type ReactNode,
} from "react";

import { useToast } from "@/components/ui/toast";
import { useI18n } from "@/lib/i18n";
import {
  getPageGuide,
  guideIdForRoute,
  loadOnboardingState,
  saveOnboardingState,
  type GuidePageId,
  type GuideStep,
  type OnboardingState,
} from "@/lib/onboarding";
import { navigate, type Route } from "@/lib/router";

export interface ActiveGuideSession {
  pageId: GuidePageId;
  steps: GuideStep[];
  stepIndex: number;
  manual: boolean;
}

export interface OnboardingContextValue {
  enabled: boolean;
  seenPages: GuidePageId[];
  welcomedWorkspaces: string[];
  activeGuide: ActiveGuideSession | null;
  currentPageGuideId: GuidePageId | null;
  setEnabled: (enabled: boolean) => void;
  startGuide: (pageId: GuidePageId, options?: { navigateToPage?: boolean }) => void;
  nextStep: () => void;
  prevStep: () => void;
  dismissGuide: () => void;
  completeGuide: () => void;
  resetPage: (pageId: GuidePageId) => void;
  resetAll: () => void;
  markWorkspaceWelcomed: (workspaceId: string) => void;
  isWorkspaceWelcomed: (workspaceId: string) => boolean;
}

const OnboardingContext = createContext<OnboardingContextValue | null>(null);

/** Checks whether a CSS selector resolves to a rendered element in the viewport layout. */
export function findVisibleGuideTarget(selector: string | undefined): HTMLElement | null {
  if (!selector || typeof document === "undefined") return null;
  const candidates = document.querySelectorAll<HTMLElement>(selector);
  for (const element of candidates) {
    const style = window.getComputedStyle(element);
    if (style.display === "none" || style.visibility === "hidden" || style.opacity === "0") continue;
    const rect = element.getBoundingClientRect();
    if (rect.width > 0 && rect.height > 0) return element;
  }
  return null;
}

function resolveSteps(pageId: GuidePageId): GuideStep[] {
  const def = getPageGuide(pageId);
  if (!def) return [];
  const filtered = def.steps.filter((step) => !step.optional || findVisibleGuideTarget(step.target) !== null);
  return filtered.length > 0 ? filtered : def.steps.slice(0, 1);
}

function isPageStillLoading(): boolean {
  if (typeof document === "undefined") return false;
  return Boolean(document.querySelector('[data-page-loading="true"]'));
}

function hasBlockingDialog(): boolean {
  if (typeof document === "undefined") return false;
  return Boolean(document.querySelector('[role="dialog"]:not([data-guide-overlay="true"])'));
}

export interface OnboardingProviderProps {
  userId: string | null;
  route: Route;
  /** Delay before auto-launching a page guide so lazy page chunks finish mounting. */
  settleMs?: number;
  children: ReactNode;
}

/**
 * Manages per-user onboarding preferences, seen page guides, and the active spotlight tour.
 * Automatically triggers a page's guide on first visit when enabled, and supports manual replay from Settings or Command Palette.
 */
export function OnboardingProvider({
  userId,
  route,
  settleMs = 380,
  children,
}: OnboardingProviderProps) {
  const { t } = useI18n();
  const { toast } = useToast();
  const [state, setState] = useState<OnboardingState>(() => loadOnboardingState(userId));
  const [activeGuide, setActiveGuide] = useState<ActiveGuideSession | null>(null);
  const [pendingManual, setPendingManual] = useState<GuidePageId | null>(null);
  const skipToastShownRef = useRef(false);

  // Reload state when switching accounts.
  useEffect(() => {
    setState(loadOnboardingState(userId));
    setActiveGuide(null);
    setPendingManual(null);
  }, [userId]);

  const updateState = useCallback(
    (updater: (current: OnboardingState) => OnboardingState) => {
      setState((current) => {
        const next = updater(current);
        saveOnboardingState(userId, next);
        return next;
      });
    },
    [userId],
  );

  const currentPageGuideId = useMemo(() => guideIdForRoute(route), [route]);

  const markSeen = useCallback(
    (pageId: GuidePageId) => {
      updateState((current) => {
        if (current.seenPages.includes(pageId)) return current;
        return { ...current, seenPages: [...current.seenPages, pageId] };
      });
    },
    [updateState],
  );

  // Close an open guide when the user navigates to a different page.
  useEffect(() => {
    if (!activeGuide) return;
    const matchesSettings = activeGuide.pageId === "settings" && route.name === "settings";
    if (!matchesSettings && currentPageGuideId !== activeGuide.pageId) {
      setActiveGuide(null);
    }
  }, [activeGuide, currentPageGuideId, route.name]);

  // Trigger pending manual replay once its target route is active.
  useEffect(() => {
    if (!pendingManual) return;
    const matchesTarget =
      pendingManual === "settings" ? route.name === "settings" : currentPageGuideId === pendingManual;
    if (!matchesTarget) return;

    const delay = Math.min(settleMs, 220);
    let timer: number | null = null;
    let attempts = 0;

    const launch = () => {
      if (delay > 0 && isPageStillLoading() && attempts < 20) {
        attempts += 1;
        timer = window.setTimeout(launch, 120);
        return;
      }
      const steps = resolveSteps(pendingManual);
      if (steps.length > 0) {
        setActiveGuide({ pageId: pendingManual, steps, stepIndex: 0, manual: true });
      }
      setPendingManual(null);
    };

    if (delay <= 0) {
      launch();
      return;
    }
    timer = window.setTimeout(launch, delay);
    return () => {
      if (timer !== null) window.clearTimeout(timer);
    };
  }, [pendingManual, currentPageGuideId, route.name, settleMs]);

  // Auto-launch the page guide on the first visit to an unseen page.
  useEffect(() => {
    if (pendingManual || activeGuide) return;
    if (!state.enabled || !currentPageGuideId) return;
    if (state.seenPages.includes(currentPageGuideId)) return;

    let timer: number | null = null;
    let attempts = 0;

    const launch = () => {
      if (settleMs > 0 && isPageStillLoading() && attempts < 20) {
        attempts += 1;
        timer = window.setTimeout(launch, 120);
        return;
      }
      if (hasBlockingDialog()) return;
      const steps = resolveSteps(currentPageGuideId);
      if (steps.length > 0) {
        setActiveGuide({ pageId: currentPageGuideId, steps, stepIndex: 0, manual: false });
      }
    };

    if (settleMs <= 0) {
      launch();
      return;
    }
    timer = window.setTimeout(launch, settleMs);
    return () => {
      if (timer !== null) window.clearTimeout(timer);
    };
  }, [activeGuide, currentPageGuideId, pendingManual, settleMs, state.enabled, state.seenPages]);

  const setEnabled = useCallback(
    (enabled: boolean) => {
      updateState((current) => ({ ...current, enabled }));
      if (!enabled) {
        setActiveGuide((current) => (current && !current.manual ? null : current));
      }
    },
    [updateState],
  );

  const startGuide = useCallback(
    (pageId: GuidePageId, options?: { navigateToPage?: boolean }) => {
      const def = getPageGuide(pageId);
      if (!def) return;
      const onTargetRoute = pageId === "settings" ? route.name === "settings" : currentPageGuideId === pageId;
      if (options?.navigateToPage && !onTargetRoute) {
        setActiveGuide(null);
        setPendingManual(pageId);
        navigate(def.routePath);
        return;
      }
      const steps = resolveSteps(pageId);
      if (steps.length > 0) {
        setPendingManual(null);
        setActiveGuide({ pageId, steps, stepIndex: 0, manual: true });
      }
    },
    [currentPageGuideId, route.name],
  );

  const nextStep = useCallback(() => {
    setActiveGuide((current) => {
      if (!current) return null;
      if (current.stepIndex + 1 >= current.steps.length) {
        markSeen(current.pageId);
        return null;
      }
      return { ...current, stepIndex: current.stepIndex + 1 };
    });
  }, [markSeen]);

  const prevStep = useCallback(() => {
    setActiveGuide((current) => {
      if (!current || current.stepIndex <= 0) return current;
      return { ...current, stepIndex: current.stepIndex - 1 };
    });
  }, []);

  const dismissGuide = useCallback(() => {
    setActiveGuide((current) => {
      if (!current) return null;
      markSeen(current.pageId);
      if (!current.manual && !skipToastShownRef.current) {
        skipToastShownRef.current = true;
        toast({ message: t("guide.skippedHint") });
      }
      return null;
    });
  }, [markSeen, t, toast]);

  const completeGuide = useCallback(() => {
    setActiveGuide((current) => {
      if (!current) return null;
      markSeen(current.pageId);
      return null;
    });
  }, [markSeen]);

  const resetPage = useCallback(
    (pageId: GuidePageId) => {
      updateState((current) => ({
        ...current,
        seenPages: current.seenPages.filter((item) => item !== pageId),
      }));
    },
    [updateState],
  );

  const resetAll = useCallback(() => {
    updateState((current) => ({
      ...current,
      enabled: true,
      seenPages: [],
    }));
  }, [updateState]);

  const markWorkspaceWelcomed = useCallback(
    (workspaceId: string) => {
      if (!workspaceId) return;
      updateState((current) => {
        if (current.welcomedWorkspaces.includes(workspaceId)) return current;
        return { ...current, welcomedWorkspaces: [...current.welcomedWorkspaces, workspaceId] };
      });
    },
    [updateState],
  );

  const isWorkspaceWelcomed = useCallback(
    (workspaceId: string) => state.welcomedWorkspaces.includes(workspaceId),
    [state.welcomedWorkspaces],
  );

  const value = useMemo<OnboardingContextValue>(
    () => ({
      enabled: state.enabled,
      seenPages: state.seenPages,
      welcomedWorkspaces: state.welcomedWorkspaces,
      activeGuide,
      currentPageGuideId,
      setEnabled,
      startGuide,
      nextStep,
      prevStep,
      dismissGuide,
      completeGuide,
      resetPage,
      resetAll,
      markWorkspaceWelcomed,
      isWorkspaceWelcomed,
    }),
    [
      state.enabled,
      state.seenPages,
      state.welcomedWorkspaces,
      activeGuide,
      currentPageGuideId,
      setEnabled,
      startGuide,
      nextStep,
      prevStep,
      dismissGuide,
      completeGuide,
      resetPage,
      resetAll,
      markWorkspaceWelcomed,
      isWorkspaceWelcomed,
    ],
  );

  return <OnboardingContext.Provider value={value}>{children}</OnboardingContext.Provider>;
}

/** Reads onboarding state inside an authenticated workspace tree. */
export function useOnboarding(): OnboardingContextValue {
  const value = useContext(OnboardingContext);
  if (!value) throw new Error("useOnboarding must be used inside <OnboardingProvider>");
  return value;
}

/** Optional onboarding hook for shared components rendered outside the provider (e.g. isolated tests). */
export function useOptionalOnboarding(): OnboardingContextValue | null {
  return useContext(OnboardingContext);
}
