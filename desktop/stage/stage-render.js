// Renders the Live Stage viewport, virtual cursor, desktop fallback, and foreground overlay.
(function () {
  function createStageViewportRenderer(app) {
    const { api, copy, els } = app;
    let lastCursorTs = 0;

    function renderVirtualCursor(session) {
      if (!session || session.kind !== "desktop" || !session.cursor) {
        els.cursor.dataset.visible = "false";
        return;
      }
      const { x, y, ts } = session.cursor;
      els.cursor.style.left = `${(x * 100).toFixed(2)}%`;
      els.cursor.style.top = `${(y * 100).toFixed(2)}%`;
      els.cursor.dataset.visible = "true";
      if (ts > lastCursorTs) {
        lastCursorTs = ts;
        els.ripple.dataset.pulse = "false";
        els.cursorPointer.dataset.tap = "false";
        void els.ripple.offsetWidth;
        els.ripple.dataset.pulse = "true";
        els.cursorPointer.dataset.tap = "true";
      }
    }

    function renderDesktopFallback(session, plan) {
      els.fallbackCard.dataset.visible = "true";
      els.fallbackTitle.textContent = session.windowTitle || session.appName;
      els.fallbackActions.textContent = "";

      const actions = (session.recentActions || []).slice(-4);
      actions.forEach((entry, index) => {
        const pill = document.createElement("span");
        pill.className = "action-pill";
        if (index === actions.length - 1) pill.dataset.latest = "true";
        pill.textContent = entry.command;
        els.fallbackActions.appendChild(pill);
      });

      if (plan && plan.mode === "permission_required") {
        els.fallbackCta.hidden = false;
        els.fallbackCta.textContent = copy.grantScreen;
        els.fallbackCta.onclick = () => void api?.requestScreenRecording();
      } else if (plan && plan.mode === "wayland_picker") {
        els.fallbackCta.hidden = false;
        els.fallbackCta.textContent = copy.shareWindow;
        els.fallbackCta.onclick = () => void app.streams.startWaylandShare();
      } else {
        els.fallbackCta.hidden = true;
        els.fallbackCta.onclick = null;
      }
    }

    function renderForegroundOverlay() {
      const fg = app.state.foreground;
      els.hudAction.hidden = true;
      els.hudAction.onclick = null;
      els.hudChip.dataset.tone = "";

      if (!fg) {
        els.fgBackdrop.dataset.visible = "false";
        return;
      }

      if (fg.kind === "pending") {
        const target = app.displayAppName(fg.appName);
        const fromApp = fg.previousApp && fg.previousApp.trim() ? fg.previousApp.trim() : "";
        const showRoute = Boolean(fromApp && fromApp.toLowerCase() !== target.toLowerCase());
        els.fgRoute.hidden = !showRoute;
        if (showRoute) {
          els.fgFromChip.textContent = fromApp;
          els.fgToChip.textContent = target;
        }
        els.fgTitle.textContent = copy.switchTo(target);
        const reason = app.formatForegroundReason(fg);
        els.fgReason.textContent = reason;
        els.fgReason.hidden = !reason;
        els.fgAllowBtn.disabled = app.fgBusy;
        els.fgDenyBtn.disabled = app.fgBusy;
        els.fgBackdrop.dataset.visible = "true";
        return;
      }

      els.fgBackdrop.dataset.visible = "false";

      if (fg.kind === "active") {
        const fromApp = fg.previousApp && fg.previousApp.trim() ? fg.previousApp.trim() : "";
        els.hudAction.textContent = copy.returnTo(fromApp);
        els.hudAction.hidden = false;
        els.hudAction.onclick = (event) => {
          event.stopPropagation();
          void api?.reclaimForeground();
        };
        return;
      }

      if (fg.kind === "notice") {
        if (fg.outcome === "restored" || fg.outcome === "reclaimed") {
          els.hudChip.textContent = copy.returnedTo(fg.previousApp);
          els.hudChip.dataset.tone = "ok";
          els.hudChip.hidden = false;
        } else if (fg.outcome === "denied") {
          els.hudChip.textContent = copy.deniedNotice;
          els.hudChip.dataset.tone = "warn";
          els.hudChip.hidden = false;
        } else if (fg.outcome === "expired") {
          els.hudChip.textContent = copy.expiredNotice;
          els.hudChip.dataset.tone = "warn";
          els.hudChip.hidden = false;
        }
      }
    }

    function renderViewport() {
      const session = app.selectedSession();
      const fg = app.state.foreground;
      const hasFgLive = Boolean(fg && (fg.kind === "pending" || fg.kind === "active"));
      els.hudChip.hidden = true;
      els.hudChip.dataset.tone = "";
      els.hudAction.hidden = true;

      if (!session && !hasFgLive) {
        app.streams.disconnectBrowserWs();
        app.streams.stopDesktopStream();
        els.canvas.dataset.visible = "false";
        els.video.dataset.visible = "false";
        els.fallbackCard.dataset.visible = "false";
        els.emptyState.dataset.visible = "true";
        els.cursor.dataset.visible = "false";
        renderForegroundOverlay();
        return;
      }

      els.emptyState.dataset.visible = "false";

      if (app.isStreamSuspended()) {
        app.streams.disconnectBrowserWs();
        app.streams.stopDesktopStream();
        renderForegroundOverlay();
        return;
      }

      if (app.isStreamSession(session) && !hasFgLive) {
        app.streams.stopDesktopStream();
        els.video.dataset.visible = "false";
        els.cursor.dataset.visible = "false";
        app.streams.connectBrowserWs(session.streamPort);
        const hasFrame = app.streams.hasFrame();
        els.canvas.dataset.visible = hasFrame ? "true" : "false";
        els.fallbackCard.dataset.visible = hasFrame ? "false" : "true";
        if (!hasFrame) {
          els.fallbackTitle.textContent = session.title;
          els.fallbackActions.textContent = "";
          const pill = document.createElement("span");
          pill.className = "action-pill";
          pill.dataset.latest = "true";
          pill.textContent = copy.connecting;
          els.fallbackActions.appendChild(pill);
          els.fallbackCta.hidden = true;
        } else if (app.state.mode === "mini" && session.kind === "browser") {
          const url = (app.streams.getLiveUrlOverride() || session.url || "").replace(/^https?:\/\//i, "");
          if (url && url !== "about:blank") {
            els.hudChip.textContent = url;
            els.hudChip.hidden = false;
          }
        }
        renderForegroundOverlay();
        return;
      }

      app.streams.disconnectBrowserWs();
      els.canvas.dataset.visible = "false";
      const desktopSession =
        session && session.kind === "desktop"
          ? session
          : fg && (fg.kind === "pending" || fg.kind === "active")
            ? {
                kind: "desktop",
                appName: app.displayAppName(fg.appName),
                windowTitle: fg.windowTitle,
                lastCommand: fg.command || "",
                recentActions: fg.command ? [{ command: fg.command }] : [],
              }
            : null;
      renderVirtualCursor(desktopSession);

      const plan = app.state.capturePlan;

      if (plan && plan.mode === "live" && plan.sourceId) {
        void app.streams.startDesktopWindowStream(plan.sourceId);
        if (app.streams.hasActiveDesktopStream()) {
          els.video.dataset.visible = "true";
          els.fallbackCard.dataset.visible = "false";
          if (desktopSession?.lastCommand && (!fg || fg.kind !== "pending")) {
            els.hudChip.textContent = desktopSession.lastCommand;
            els.hudChip.hidden = false;
          }
        } else {
          els.video.dataset.visible = "false";
          if (desktopSession && (!fg || fg.kind !== "pending")) {
            renderDesktopFallback(desktopSession, plan);
          } else {
            els.fallbackCard.dataset.visible = "false";
          }
        }
        renderForegroundOverlay();
        return;
      }

      if (plan && plan.mode === "wayland_picker" && app.streams.isWaylandStreamActive() && app.streams.hasActiveDesktopStream()) {
        els.video.dataset.visible = "true";
        els.fallbackCard.dataset.visible = "false";
        if (desktopSession?.lastCommand && (!fg || fg.kind !== "pending")) {
          els.hudChip.textContent = desktopSession.lastCommand;
          els.hudChip.hidden = false;
        }
        renderForegroundOverlay();
        return;
      }

      app.streams.stopDesktopStream();
      els.video.dataset.visible = "false";
      if (desktopSession && (!fg || fg.kind !== "pending")) {
        renderDesktopFallback(desktopSession, plan);
      } else {
        els.fallbackCard.dataset.visible = "false";
      }
      renderForegroundOverlay();
    }

    return {
      renderViewport,
    };
  }

  window.__podgentsStage = Object.assign(window.__podgentsStage || {}, {
    createStageViewportRenderer,
  });
})();
