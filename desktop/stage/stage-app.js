// Bootstraps Live Stage state, event bindings, and Electron preload subscription.
(function () {
  const ns = window.__podgentsStage;
  const api = window.podgentsStage;
  const params = new URLSearchParams(window.location.search);
  const initialLocale = (params.get("locale") || navigator.language || "en").toLowerCase();
  const isZh = window.podgentsUi.isChineseLocale(initialLocale);

  const copy = ns.createStageCopy(isZh);
  const els = ns.queryStageElements();
  ns.applyStaticCopy(els, copy);

  const app = {
    api,
    copy,
    els,
    canvasCtx: els.canvas.getContext("2d"),
    state: {
      mode: "mini",
      presentation: "embedded",
      platform: "darwin",
      locale: initialLocale,
      sessions: [],
      selectedSessionId: null,
      capturePlan: null,
      foreground: null,
    },
    takeover: false,
    fgBusy: false,
    streams: null,
    renderer: null,

    displayAppName(raw) {
      const text = typeof raw === "string" ? raw.trim() : "";
      if (!text || text.toLowerCase() === "desktop") return copy.desktopFallback;
      return text;
    },

    formatForegroundReason(fg) {
      if (fg.reason && fg.reason.trim()) return fg.reason.trim();
      if (fg.windowTitle && fg.windowTitle.trim() && fg.windowTitle.trim() !== fg.appName) {
        return fg.windowTitle.trim();
      }
      if (fg.command && copy.commands[fg.command]) return copy.commands[fg.command];
      return "";
    },

    selectedSession() {
      if (!app.state.sessions || app.state.sessions.length === 0) return null;
      return app.state.sessions.find((s) => s.id === app.state.selectedSessionId) || app.state.sessions[0] || null;
    },

    isStreamSession(session) {
      return Boolean(session && (session.kind === "browser" || session.kind === "virtual"));
    },

    isStreamSuspended() {
      return app.state.mode === "hidden" || app.state.mode === "collapsed" || document.hidden;
    },

    canTakeOverNow() {
      const session = app.selectedSession();
      if (!app.isStreamSession(session)) return false;
      if (app.state.mode === "expanded") return true;
      return app.state.presentation === "embedded" && app.state.mode === "mini";
    },
  };

  app.streams = ns.createStageStreamController(app);
  const headerRenderer = ns.createStageHeaderRenderer(app);
  const viewportRenderer = ns.createStageViewportRenderer(app);
  app.renderer = {
    updateTakeoverButton: headerRenderer.updateTakeoverButton,
    renderHeader: headerRenderer.renderHeader,
    renderViewport: viewportRenderer.renderViewport,
  };

  ns.bindStageCanvasInput(app);

  function setModeUi(mode, presentation) {
    document.body.dataset.mode = mode === "hidden" ? "mini" : mode;
    document.body.dataset.presentation = presentation === "floating" ? "floating" : "embedded";
    const suspended = app.isStreamSuspended();
    document.body.dataset.suspended = suspended ? "true" : "false";
    if (!app.canTakeOverNow()) app.takeover = false;
    app.renderer.updateTakeoverButton();
    if (suspended) {
      app.streams.disconnectBrowserWs();
      app.streams.stopDesktopStream();
      return;
    }
    const expandedOrControl = mode === "expanded" || app.takeover;
    app.streams.sendWs({
      type: "config",
      maxFps: expandedOrControl ? 15 : 8,
      maxWidth: expandedOrControl ? 1280 : 800,
      quality: expandedOrControl ? 82 : 72,
    });
  }

  els.screen.addEventListener("click", (event) => {
    if (app.state.foreground?.kind === "pending") return;
    if (
      app.state.presentation === "floating" &&
      app.state.mode === "mini" &&
      event.target !== els.fallbackCta &&
      event.target !== els.hudAction &&
      !els.fgBackdrop.contains(event.target)
    ) {
      if (app.selectedSession() || app.state.foreground?.kind === "active") void api?.setMode("expanded");
    }
  });

  els.provenanceBtn.addEventListener("click", (event) => {
    event.stopPropagation();
    const topicId = els.provenanceBtn.dataset.topicId;
    if (topicId) {
      void api?.openTopic?.(topicId);
    }
  });

  els.identity.addEventListener("dblclick", () => {
    if (app.state.mode === "collapsed") {
      void api?.setMode("mini");
    }
  });

  async function resolveForegroundPrompt(approved) {
    const fg = app.state.foreground;
    if (!fg || fg.kind !== "pending" || app.fgBusy) return;
    app.fgBusy = true;
    els.fgAllowBtn.disabled = true;
    els.fgDenyBtn.disabled = true;
    try {
      if (approved) await api?.approveForeground(fg.id);
      else await api?.denyForeground(fg.id);
    } finally {
      app.fgBusy = false;
      els.fgAllowBtn.disabled = false;
      els.fgDenyBtn.disabled = false;
    }
  }

  els.fgAllowBtn.addEventListener("click", (event) => {
    event.stopPropagation();
    void resolveForegroundPrompt(true);
  });
  els.fgDenyBtn.addEventListener("click", (event) => {
    event.stopPropagation();
    void resolveForegroundPrompt(false);
  });
  document.addEventListener("keydown", (event) => {
    if (app.state.foreground?.kind !== "pending") return;
    if (event.key === "Escape") {
      event.preventDefault();
      void resolveForegroundPrompt(false);
    } else if (event.key === "Enter" && !event.isComposing) {
      event.preventDefault();
      void resolveForegroundPrompt(true);
    }
  });

  els.popOutBtn.addEventListener("click", () => void api?.setPresentation("floating"));
  els.dockInBtn.addEventListener("click", () => void api?.setPresentation("embedded"));
  els.expandBtn.addEventListener("click", () => void api?.setMode("expanded"));
  els.miniBtn.addEventListener("click", () => void api?.setMode("mini"));
  els.collapseBtn.addEventListener("click", () => void api?.setMode("collapsed"));
  els.restoreBtn.addEventListener("click", () => void api?.setMode("mini"));
  els.closeBtn.addEventListener("click", () => void api?.hide());
  els.takeoverBtn.addEventListener("click", () => {
    app.takeover = !app.takeover;
    app.renderer.updateTakeoverButton();
    app.streams.sendWs({ type: "config", maxFps: app.state.mode === "expanded" || app.takeover ? 30 : 15 });
    if (app.takeover) els.canvas.focus();
  });
  els.focusAppBtn.addEventListener("click", () => void api?.focusDesktopApp());
  els.address.addEventListener("click", () => {
    const url = els.address.dataset.url;
    if (url && /^https?:\/\//i.test(url)) void api?.openExternal(url);
  });

  els.shell.addEventListener("mouseenter", () => void api?.setInteracting(true));
  els.shell.addEventListener("mouseleave", () => void api?.setInteracting(false));
  document.addEventListener("visibilitychange", () => {
    if (document.hidden) {
      app.streams.disconnectBrowserWs();
      app.streams.stopDesktopStream();
    } else {
      app.renderer.renderHeader();
      app.renderer.renderViewport();
    }
  });

  function applyState(next) {
    if (!next) return;
    const prevSession = app.selectedSession();
    app.state = next;
    const nextSession = app.selectedSession();
    if (prevSession?.id !== nextSession?.id) {
      app.streams.resetSessionStreamState();
      app.takeover = false;
    }
    setModeUi(next.mode || "mini", next.presentation || "embedded");
    app.renderer.renderHeader();
    app.renderer.renderViewport();
  }

  if (api) {
    api.onState(applyState);
    void api.getState().then(applyState);
  }
})();
