// Drives the floating foreground shield pill telemetry and stop action.
(function () {
  const ACCENTS = ["#D36B49", "#3A7FC2", "#D9A21E", "#1FA07E", "#8A6BB0"];
  const ui = window.podgentsUi;
  const pill = document.getElementById("pill");
  const agentNameEl = document.getElementById("agentName");
  const appNameEl = document.getElementById("appName");
  const targetChip = document.getElementById("targetChip");
  const liveCueEl = document.getElementById("liveCue");
  const stopBtn = document.getElementById("stopBtn");
  const stopLabelEl = document.getElementById("stopLabel");
  const bridge = window.podgentsShield;

  let lastWidth = 0;
  let lastCueText = "";
  let lastActionKey = "";
  let currentState = null;
  let idlePhraseIndex = 0;
  let hopTimer = null;
  let swapTimer = null;

  const CMD_COPY = {
    zh: {
      "focus-window": "已锁定目标窗口，准备执行操作",
      click: "正在精准点击界面元素",
      "double-click": "正在双击目标控件",
      "triple-click": "正在三击选中文本",
      "right-click": "正在展开右键菜单",
      hover: "正在悬停定位控件",
      drag: "正在执行拖拽交互",
      "mouse-move": "正在操控指针定位",
      "mouse-click": "正在点击屏幕坐标",
      "mouse-down": "正在按住交互区域",
      "mouse-up": "正在释放指针操作",
      "mouse-wheel": "正在滚动浏览内容",
      scroll: "正在滚动页面视图",
      "scroll-to": "正在定位目标区域",
      type: "正在输入文本内容",
      "set-value": "正在填写表单内容",
      clear: "正在清空输入内容",
      press: "正在发送快捷指令",
      "key-down": "正在执行组合按键",
      "key-up": "正在释放按键组合",
      snapshot: "正在感知界面结构",
      screenshot: "正在采集当前画面",
      find: "正在检索界面控件",
      launch: "正在唤起目标应用",
      open: "正在打开目标页面",
      goto: "正在跳转到目标页面",
      navigate: "正在加载目标页面",
      restore: "正在恢复应用窗口",
      maximize: "正在调整窗口视图",
      "open-system-surface": "正在访问系统面板",
      batch: "正在连续执行协同指令",
    },
    en: {
      "focus-window": "Window locked, ready to act",
      click: "Clicking interface element",
      "double-click": "Double-clicking target control",
      "triple-click": "Selecting target text",
      "right-click": "Opening context menu",
      hover: "Hovering over target",
      drag: "Dragging element",
      "mouse-move": "Guiding pointer",
      "mouse-click": "Clicking target position",
      "mouse-down": "Holding pointer",
      "mouse-up": "Releasing pointer",
      "mouse-wheel": "Scrolling view",
      scroll: "Scrolling content",
      "scroll-to": "Locating target region",
      type: "Typing text input",
      "set-value": "Updating field value",
      clear: "Clearing input field",
      press: "Sending keyboard shortcut",
      "key-down": "Holding key combo",
      "key-up": "Releasing key combo",
      snapshot: "Scanning interface tree",
      screenshot: "Capturing live view",
      find: "Locating interface controls",
      launch: "Launching application",
      open: "Opening target page",
      goto: "Navigating to page",
      navigate: "Loading target page",
      restore: "Restoring window",
      maximize: "Expanding window view",
      "open-system-surface": "Opening system surface",
      batch: "Running action sequence",
    },
  };

  const IDLE_COPY = {
    zh: ["智能体正在协助操作 · 随时可停止", "前台协同运行中 · 完成后自动切回"],
    en: ["Autopilot active · Stop anytime", "Operating in foreground · Auto-restores on finish"],
  };

  function reportWidth() {
    if (!bridge || typeof bridge.resize !== "function") return;
    const measured = Math.ceil(pill.getBoundingClientRect().width);
    if (measured > 0 && Math.abs(measured - lastWidth) >= 2) {
      lastWidth = measured;
      void bridge.resize(measured);
    }
  }

  function setCueText(nextText) {
    if (nextText === lastCueText) return;
    if (!lastCueText) {
      lastCueText = nextText;
      liveCueEl.textContent = nextText;
      liveCueEl.title = nextText;
      return;
    }
    lastCueText = nextText;
    liveCueEl.classList.add("swap");
    if (swapTimer) clearTimeout(swapTimer);
    swapTimer = setTimeout(function () {
      liveCueEl.textContent = nextText;
      liveCueEl.title = nextText;
      liveCueEl.classList.remove("swap");
      lastWidth = 0;
      requestAnimationFrame(reportWidth);
    }, 130);
  }

  function triggerBotHop() {
    pill.classList.remove("action-pop");
    void pill.offsetWidth;
    pill.classList.add("action-pop");
    if (hopTimer) clearTimeout(hopTimer);
    hopTimer = setTimeout(function () {
      pill.classList.remove("action-pop");
    }, 460);
  }

  function resolveLiveCue(state, zh) {
    const lang = zh ? "zh" : "en";
    const cmd = (state.command || "").trim().toLowerCase();
    const reason = (state.reason || "").trim();
    const winTitle = (state.windowTitle || "").trim();
    const appName = (state.appName || "").trim();
    const cmdText = cmd ? CMD_COPY[lang][cmd] || "" : "";

    if (cmd && cmd !== "focus-window" && cmdText) {
      if (reason && reason.toLowerCase() !== cmd) {
        return cmdText + " · " + reason;
      }
      return cmdText;
    }
    if (reason) {
      return zh ? "正在处理 · " + reason : "Working on " + reason;
    }
    if (winTitle && winTitle.toLowerCase() !== appName.toLowerCase()) {
      return cmdText ? cmdText + " · " + winTitle : winTitle;
    }
    if (cmdText) {
      return cmdText;
    }
    const phrases = IDLE_COPY[lang];
    return phrases[idlePhraseIndex % phrases.length];
  }

  function applyState(state) {
    if (!state) return;
    currentState = state;
    const zh = ui.isChineseLocale(state.locale);
    document.documentElement.lang = zh ? "zh-CN" : "en";

    const accent = ui.pickAccent(state.agentId || state.agentName || state.appName, ACCENTS);
    document.documentElement.style.setProperty("--bot-accent", accent);

    const agent = (state.agentName || "").trim() || (zh ? "智能体" : "Agent");
    const app = (state.appName || "").trim() || (zh ? "桌面" : "Desktop");
    agentNameEl.textContent = agent;
    agentNameEl.title = agent;
    appNameEl.textContent = app;
    targetChip.title = app;

    const cue = resolveLiveCue(state, zh);
    setCueText(cue);

    const actionKey = [state.command || "", state.actionAt || ""].join("|");
    if (actionKey && actionKey !== lastActionKey) {
      if (lastActionKey !== "") {
        triggerBotHop();
      }
      lastActionKey = actionKey;
    }

    stopLabelEl.textContent = zh ? "停止接管" : "Stop";
    const prev = (state.previousApp || "").trim();
    stopBtn.title = prev
      ? zh
        ? "停止并切回 " + prev
        : "Stop and return to " + prev
      : zh
        ? "停止接管"
        : "Stop";
    stopBtn.disabled = false;
    lastWidth = 0;
    requestAnimationFrame(reportWidth);
  }

  // Rotate fallback autopilot cues when no finer-grained command telemetry is present.
  setInterval(function () {
    if (!currentState) return;
    const hasSpecific = Boolean(
      (currentState.command && currentState.command !== "focus-window") ||
        currentState.reason ||
        (currentState.windowTitle &&
          currentState.windowTitle.toLowerCase() !== (currentState.appName || "").toLowerCase()),
    );
    if (hasSpecific) return;
    idlePhraseIndex += 1;
    setCueText(resolveLiveCue(currentState, ui.isChineseLocale(currentState.locale)));
  }, 4200);

  stopBtn.addEventListener("click", function () {
    if (stopBtn.disabled) return;
    stopBtn.disabled = true;
    const zh = ui.isChineseLocale(currentState ? currentState.locale : document.documentElement.lang);
    stopLabelEl.textContent = zh ? "正在归还…" : "Stopping…";
    if (bridge && typeof bridge.stop === "function") {
      void bridge.stop().catch(function () {
        stopBtn.disabled = false;
        stopLabelEl.textContent = zh ? "停止接管" : "Stop";
      });
    }
  });

  const params = new URLSearchParams(window.location.search);
  applyState({
    appName: params.get("app") || "",
    windowTitle: params.get("title") || "",
    previousApp: params.get("prev") || "",
    agentId: params.get("agentId") || "",
    agentName: params.get("agent") || "",
    command: params.get("cmd") || "",
    reason: params.get("reason") || "",
    locale: params.get("locale") || navigator.language || "zh-CN",
  });

  if (typeof ResizeObserver === "function") {
    new ResizeObserver(reportWidth).observe(pill);
  }

  if (bridge) {
    if (typeof bridge.onState === "function") {
      bridge.onState(applyState);
    }
    if (typeof bridge.getState === "function") {
      void bridge.getState().then(applyState).catch(function () {});
    }
  }
})();
