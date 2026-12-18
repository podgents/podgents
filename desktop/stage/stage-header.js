// Renders Live Stage header tabs, provenance chip, takeover controls, and countdown timer.
(function () {
  function createStageHeaderRenderer(app) {
    const { api, copy, els } = app;
    let fgTicker = null;

    function syncForegroundTimer() {
      const fg = app.state.foreground;
      if (!fg || fg.kind !== "pending") {
        els.fgTimer.hidden = true;
        if (fgTicker) {
          clearInterval(fgTicker);
          fgTicker = null;
        }
        return;
      }
      const paint = () => {
        const current = app.state.foreground;
        if (!current || current.kind !== "pending") {
          els.fgTimer.hidden = true;
          return;
        }
        const remaining = Math.max(0, Math.ceil((current.expiresAt - Date.now()) / 1000));
        const suffix = current.queuedCount > 0 ? ` · +${current.queuedCount}` : "";
        els.fgTimer.textContent = `${remaining}s${suffix}`;
        els.fgTimer.hidden = false;
      };
      paint();
      if (!fgTicker) {
        fgTicker = setInterval(paint, 1000);
      }
    }

    function updateTakeoverButton() {
      const session = app.selectedSession();
      const showCanvasTakeover = app.canTakeOverNow();
      els.takeoverBtn.hidden = !showCanvasTakeover;
      els.takeoverBtn.dataset.active = app.takeover ? "true" : "false";
      els.takeoverBtn.textContent = app.takeover ? copy.takingOver : copy.takeover;
      const interactive = showCanvasTakeover && app.takeover;
      els.canvas.dataset.interactive = interactive ? "true" : "false";
      document.body.dataset.controlling = interactive ? "true" : "false";

      const showDesktopFocus =
        (app.state.mode === "expanded" || (app.state.presentation === "embedded" && app.state.mode === "mini")) &&
        session &&
        session.kind === "desktop";
      els.focusAppBtn.hidden = !showDesktopFocus;
    }

    function renderTabs() {
      const sessions = app.state.sessions || [];
      const multi = sessions.length > 1;
      els.identity.dataset.hasTabs = multi ? "true" : "false";
      els.tabs.dataset.multi = multi ? "true" : "false";
      els.miniDots.dataset.multi = multi ? "true" : "false";
      els.tabs.textContent = "";
      els.miniDots.textContent = "";
      if (!multi) return;

      const current = app.selectedSession();
      for (const session of sessions) {
        const selected = Boolean(current && current.id === session.id);
        const dotColor =
          session.kind === "browser" ? "var(--jade)" : session.kind === "virtual" ? "var(--violet)" : "var(--sky)";

        const btn = document.createElement("button");
        btn.type = "button";
        btn.className = "tab";
        btn.setAttribute("role", "tab");
        btn.setAttribute("aria-selected", selected ? "true" : "false");
        const dot = document.createElement("span");
        dot.className = "tab-dot";
        dot.style.color = dotColor;
        dot.style.background = dotColor;
        const label = document.createElement("span");
        const tabText = session.agentName
          ? `${session.agentName} · ${session.topicTitle || session.title}`
          : session.topicTitle || session.title;
        label.textContent = tabText;
        const tooltip = [session.agentName, session.topicTitle, session.title].filter(Boolean).join(" · ");
        if (tooltip) btn.title = tooltip;
        btn.append(dot, label);
        btn.addEventListener("click", () => {
          void api?.selectSession(session.id);
        });
        els.tabs.appendChild(btn);

        const miniDot = document.createElement("button");
        miniDot.type = "button";
        miniDot.className = "mini-dot";
        miniDot.title = tooltip || session.title;
        miniDot.setAttribute("aria-label", tooltip || session.title);
        miniDot.setAttribute("aria-selected", selected ? "true" : "false");
        miniDot.addEventListener("click", (event) => {
          event.stopPropagation();
          void api?.selectSession(session.id);
        });
        els.miniDots.appendChild(miniDot);
      }
    }

    function renderProvenance(session, fg) {
      const fgActive = fg && (fg.kind === "pending" || fg.kind === "active") ? fg : null;
      const agentName = fgActive?.agentName || session?.agentName || "";
      const topicId = fgActive?.topicId || session?.topicId || "";
      const topicTitle = fgActive?.topicTitle || session?.topicTitle || "";
      const hasAny = Boolean(agentName || topicTitle);
      els.provenanceBtn.hidden = !hasAny;
      els.provenanceBtn.dataset.topicId = topicId;
      els.provenanceBtn.dataset.clickable = topicId ? "true" : "false";
      if (!hasAny) {
        els.provenanceBtn.title = "";
        els.title.hidden = false;
        return false;
      }
      els.provenanceAgent.textContent = agentName;
      els.provenanceAgent.hidden = !agentName;
      els.provenanceTopic.textContent = topicTitle;
      els.provenanceTopic.hidden = !topicTitle;
      els.provenanceSep.hidden = !(agentName && topicTitle);
      const full = [agentName, topicTitle].filter(Boolean).join(" · ");
      els.provenanceBtn.title = full;
      els.provenanceBtn.setAttribute("aria-label", full);
      els.title.hidden = true;
      return true;
    }

    function renderHeader() {
      const session = app.selectedSession();
      const fg = app.state.foreground;
      renderTabs();
      syncForegroundTimer();
      const hasProvenance = renderProvenance(session, fg);

      const isPendingFg = Boolean(fg && fg.kind === "pending");
      document.body.dataset.attention = isPendingFg ? "true" : "false";
      els.collapseBtn.hidden = isPendingFg;

      if (isPendingFg) {
        const target = app.displayAppName(fg.appName);
        document.body.dataset.kind = "desktop";
        document.body.dataset.live = "false";
        els.pulse.dataset.state = "attention";
        if (!hasProvenance) {
          els.title.textContent = fg.agentName ? `${fg.agentName} · ${target}` : target;
        }
        els.addressText.textContent =
          fg.windowTitle && fg.windowTitle !== fg.appName ? `${target} · ${fg.windowTitle}` : target;
        els.address.dataset.clickable = "false";
        els.address.dataset.url = "";
        els.screen.dataset.hasSession = "false";
        updateTakeoverButton();
        return;
      }

      if (!session) {
        if (fg && fg.kind === "active") {
          const target = app.displayAppName(fg.appName);
          document.body.dataset.kind = "desktop";
          document.body.dataset.live = "true";
          els.pulse.dataset.state = "live";
          if (!hasProvenance) els.title.textContent = target;
          els.addressText.textContent =
            fg.windowTitle && fg.windowTitle !== fg.appName ? `${target} · ${fg.windowTitle}` : target;
          els.screen.dataset.hasSession = "true";
        } else {
          document.body.dataset.kind = "browser";
          document.body.dataset.live = "false";
          els.pulse.dataset.state = "idle";
          els.title.hidden = false;
          els.title.textContent = copy.stage;
          els.addressText.textContent = "";
          els.screen.dataset.hasSession = "false";
        }
        els.address.dataset.clickable = "false";
        els.address.dataset.url = "";
        updateTakeoverButton();
        return;
      }

      document.body.dataset.kind = session.kind;
      els.screen.dataset.hasSession = "true";
      if (!hasProvenance) els.title.textContent = session.title;

      if (session.kind === "browser") {
        const url = app.streams.getLiveUrlOverride() || session.url || "";
        const browserLive = app.state.mode === "collapsed" ? session.active : app.streams.isWsConnected();
        document.body.dataset.live = browserLive ? "true" : "false";
        els.pulse.dataset.state = browserLive ? "live" : "connecting";
        els.addressText.textContent = url.replace(/^https?:\/\//i, "");
        els.address.dataset.clickable = /^https?:\/\//i.test(url) ? "true" : "false";
        els.address.dataset.url = url;
      } else if (session.kind === "virtual") {
        const virtualLive = app.state.mode === "collapsed" ? session.active : app.streams.isWsConnected();
        document.body.dataset.live = virtualLive ? "true" : "false";
        els.pulse.dataset.state = virtualLive ? "live" : "connecting";
        els.addressText.textContent = session.resolution || "Linux";
        els.address.dataset.clickable = "false";
        els.address.dataset.url = "";
      } else {
        const isLive = session.active && session.status !== "error";
        document.body.dataset.live = isLive ? "true" : "false";
        els.pulse.dataset.state = session.status === "error" ? "error" : session.active ? "live" : "idle";
        const label =
          session.windowTitle && session.windowTitle !== session.appName
            ? `${session.appName} · ${session.windowTitle}`
            : session.appName;
        els.addressText.textContent = label;
        els.address.dataset.clickable = "false";
        els.address.dataset.url = "";
      }
      updateTakeoverButton();
    }

    return {
      updateTakeoverButton,
      renderHeader,
    };
  }

  window.__podgentsStage = Object.assign(window.__podgentsStage || {}, {
    createStageHeaderRenderer,
  });
})();
