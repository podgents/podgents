// Localized strings and DOM references for the Live Stage window.
(function () {
  function createStageCopy(isZh) {
    return isZh
      ? {
          stage: "运行视窗",
          idle: "等待操作",
          expand: "展开",
          mini: "收起全窗",
          collapse: "收起为胶囊",
          restore: "展开小窗",
          hide: "隐藏",
          popOut: "独立小窗",
          dockIn: "切回内嵌",
          takeover: "接管",
          takingOver: "接管中",
          openApp: "切到应用",
          grantScreen: "开启屏幕录制",
          shareWindow: "共享窗口画面",
          connecting: "连接中",
          desktopFallback: "当前桌面",
          switchTo: (app) => `切到 ${app}`,
          allowSwitch: "允许切换",
          denySwitch: "拒绝",
          returnTo: (app) => (app ? `切回 ${app}` : "结束并切回"),
          returnedTo: (app) => (app ? `已切回 ${app}` : "已恢复原窗口"),
          deniedNotice: "已拒绝切换",
          expiredNotice: "请求已超时",
          commands: {
            "focus-window": "切换至前台窗口",
            launch: "打开并显示应用",
            "double-click": "双击目标元素",
            "triple-click": "三击选中内容",
            "right-click": "打开右键菜单",
            hover: "悬停查看",
            drag: "拖拽操作",
            "mouse-move": "移动指针",
            "mouse-click": "前台点击",
            "mouse-down": "按下鼠标",
            "mouse-up": "释放鼠标",
            "mouse-wheel": "滚动画面",
            click: "前台点击",
            type: "前台输入文本",
            press: "发送快捷键",
            batch: "执行连续前台操作",
          },
        }
      : {
          stage: "Live Stage",
          idle: "Standby",
          expand: "Expand",
          mini: "Restore",
          collapse: "Collapse",
          restore: "Restore",
          hide: "Hide",
          popOut: "Pop out",
          dockIn: "Dock",
          takeover: "Take over",
          takingOver: "Controlling",
          openApp: "Open app",
          grantScreen: "Enable Screen Recording",
          shareWindow: "Share window",
          connecting: "Connecting",
          desktopFallback: "Desktop",
          switchTo: (app) => `Switch to ${app}`,
          allowSwitch: "Allow",
          denySwitch: "Deny",
          returnTo: (app) => (app ? `Return to ${app}` : "Stop & return"),
          returnedTo: (app) => (app ? `Returned to ${app}` : "Focus restored"),
          deniedNotice: "Switch declined",
          expiredNotice: "Request timed out",
          commands: {
            "focus-window": "Bring window forward",
            launch: "Open app in foreground",
            "double-click": "Double-click target",
            "triple-click": "Triple-click target",
            "right-click": "Open context menu",
            hover: "Hover target",
            drag: "Drag element",
            "mouse-move": "Move pointer",
            "mouse-click": "Pointer click",
            "mouse-down": "Press pointer",
            "mouse-up": "Release pointer",
            "mouse-wheel": "Scroll viewport",
            click: "Foreground click",
            type: "Type text",
            press: "Send shortcut",
            batch: "Foreground sequence",
          },
        };
  }

  function queryStageElements() {
    return {
      shell: document.getElementById("shell"),
      identity: document.getElementById("identity"),
      pulse: document.getElementById("pulse"),
      tabs: document.getElementById("tabs"),
      miniDots: document.getElementById("miniDots"),
      provenanceBtn: document.getElementById("provenanceBtn"),
      provenanceAgent: document.getElementById("provenanceAgent"),
      provenanceSep: document.getElementById("provenanceSep"),
      provenanceTopic: document.getElementById("provenanceTopic"),
      title: document.getElementById("title"),
      address: document.getElementById("address"),
      addressText: document.getElementById("addressText"),
      takeoverBtn: document.getElementById("takeoverBtn"),
      focusAppBtn: document.getElementById("focusAppBtn"),
      popOutBtn: document.getElementById("popOutBtn"),
      dockInBtn: document.getElementById("dockInBtn"),
      restoreBtn: document.getElementById("restoreBtn"),
      expandBtn: document.getElementById("expandBtn"),
      miniBtn: document.getElementById("miniBtn"),
      collapseBtn: document.getElementById("collapseBtn"),
      closeBtn: document.getElementById("closeBtn"),
      screen: document.getElementById("screen"),
      canvas: document.getElementById("browserCanvas"),
      video: document.getElementById("desktopVideo"),
      cursor: document.getElementById("virtualCursor"),
      cursorPointer: document.getElementById("cursorPointer"),
      ripple: document.getElementById("cursorRipple"),
      fallbackCard: document.getElementById("fallbackCard"),
      fallbackTitle: document.getElementById("fallbackTitle"),
      fallbackActions: document.getElementById("fallbackActions"),
      fallbackCta: document.getElementById("fallbackCta"),
      emptyState: document.getElementById("emptyState"),
      emptyLabel: document.getElementById("emptyLabel"),
      hudChip: document.getElementById("hudChip"),
      hudAction: document.getElementById("hudAction"),
      fgTimer: document.getElementById("fgTimer"),
      fgBackdrop: document.getElementById("fgBackdrop"),
      fgCard: document.getElementById("fgCard"),
      fgRoute: document.getElementById("fgRoute"),
      fgFromChip: document.getElementById("fgFromChip"),
      fgToChip: document.getElementById("fgToChip"),
      fgTitle: document.getElementById("fgTitle"),
      fgReason: document.getElementById("fgReason"),
      fgDenyBtn: document.getElementById("fgDenyBtn"),
      fgAllowBtn: document.getElementById("fgAllowBtn"),
    };
  }

  function applyStaticCopy(els, copy) {
    els.expandBtn.title = copy.expand;
    els.expandBtn.setAttribute("aria-label", copy.expand);
    els.miniBtn.title = copy.mini;
    els.miniBtn.setAttribute("aria-label", copy.mini);
    els.collapseBtn.title = copy.collapse;
    els.collapseBtn.setAttribute("aria-label", copy.collapse);
    els.restoreBtn.title = copy.restore;
    els.restoreBtn.setAttribute("aria-label", copy.restore);
    els.closeBtn.title = copy.hide;
    els.closeBtn.setAttribute("aria-label", copy.hide);
    els.popOutBtn.title = copy.popOut;
    els.popOutBtn.setAttribute("aria-label", copy.popOut);
    els.dockInBtn.title = copy.dockIn;
    els.dockInBtn.setAttribute("aria-label", copy.dockIn);
    els.emptyLabel.textContent = copy.idle;
    els.focusAppBtn.textContent = copy.openApp;
    els.fgDenyBtn.textContent = copy.denySwitch;
    els.fgAllowBtn.textContent = copy.allowSwitch;
  }

  window.__podgentsStage = Object.assign(window.__podgentsStage || {}, {
    createStageCopy,
    queryStageElements,
    applyStaticCopy,
  });
})();
