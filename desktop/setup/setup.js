// Handles setup dialog localization, window drag geometry, validation, and connection submit.
(function () {
  var zh = window.podgentsUi.isChineseLocale(navigator.language);
  var initial = new URLSearchParams(window.location.search).get("initial");
  var isSwitching = Boolean(initial && initial.trim());

  var copy = zh
    ? {
        brand: "PodGents",
        title: isSwitching ? "切换实例" : "连接实例",
        label: "实例地址",
        placeholder: "https://podgents.example.com",
        clear: "清除",
        submit: "连接",
        connecting: "连接中…",
        cancel: "取消",
        invalid: "请输入有效的实例地址",
        notPodGents: "这个地址不是 PodGents 实例",
        unreachable: "无法连接，请检查地址和网络",
        missing: "桌面端组件未就绪，请重新打开应用",
      }
    : {
        brand: "PodGents",
        title: isSwitching ? "Switch Instance" : "Connect Instance",
        label: "Instance address",
        placeholder: "https://podgents.example.com",
        clear: "Clear",
        submit: "Connect",
        connecting: "Connecting…",
        cancel: "Cancel",
        invalid: "Enter a valid instance address",
        notPodGents: "This address is not a PodGents instance",
        unreachable: "Cannot connect. Check the address and network",
        missing: "Desktop components are unavailable. Reopen the app",
      };

  var main = document.getElementById("main");
  var mouth = document.getElementById("gent-mouth");
  var input = document.getElementById("server");
  var inputWrap = document.getElementById("input-wrap");
  var clearBtn = document.getElementById("clear");
  var form = document.getElementById("form");
  var submit = document.getElementById("submit");
  var error = document.getElementById("error");
  var errorText = document.getElementById("error-text");
  var versionEl = document.getElementById("version");
  var close = document.getElementById("close");

  document.documentElement.lang = zh ? "zh-CN" : "en";
  document.getElementById("brand").textContent = copy.brand;
  document.getElementById("title").textContent = copy.title;
  document.getElementById("label").textContent = copy.label;
  document.getElementById("close").textContent = copy.cancel;
  clearBtn.setAttribute("aria-label", copy.clear);
  input.placeholder = copy.placeholder;
  submit.textContent = copy.submit;

  if (window.podgentsSetup && window.podgentsSetup.version) {
    versionEl.textContent = "v" + window.podgentsSetup.version;
    versionEl.setAttribute("data-visible", "true");
  }
  var platform = window.podgentsSetup && window.podgentsSetup.platform;
  var dragEl = document.getElementById("drag");
  if (platform === "darwin" || platform === "win32" || platform === "linux") {
    dragEl.style.display = "block";
    if (platform === "win32" || platform === "linux") {
      var syncSetupDrag = function () {
        var wco = navigator.windowControlsOverlay;
        if (wco && wco.visible && typeof wco.getTitlebarAreaRect === "function") {
          var rect = wco.getTitlebarAreaRect();
          var left = Math.max(0, Math.round(rect.x));
          var right = Math.max(0, Math.round(window.innerWidth - (rect.x + rect.width)));
          var height = Math.max(32, Math.round(rect.height || 36));
          dragEl.style.left = left + "px";
          dragEl.style.right = right + "px";
          dragEl.style.height = height + "px";
        } else {
          dragEl.style.left = "0px";
          dragEl.style.right = platform === "win32" ? "48px" : "0px";
          dragEl.style.height = "36px";
        }
      };
      syncSetupDrag();
      window.addEventListener("resize", syncSetupDrag);
      if (navigator.windowControlsOverlay && typeof navigator.windowControlsOverlay.addEventListener === "function") {
        navigator.windowControlsOverlay.addEventListener("geometrychange", syncSetupDrag);
      }
    }
  }

  if (initial) {
    input.value = initial;
  }

  function syncClear() {
    clearBtn.setAttribute("data-visible", input.value.length > 0 && !input.disabled ? "true" : "false");
  }

  function setState(state) {
    main.setAttribute("data-state", state);
    if (state === "error") {
      mouth.setAttribute("d", "M54 70Q60 65 66 70");
    } else {
      mouth.setAttribute("d", "M54 67Q60 72 66 67");
    }
  }

  function setError(message) {
    errorText.textContent = message;
    error.setAttribute("data-visible", message ? "true" : "false");
    inputWrap.setAttribute("data-invalid", message ? "true" : "false");
    input.setAttribute("aria-invalid", message ? "true" : "false");
    setState(message ? "error" : "idle");
  }

  function setBusy(busy) {
    submit.disabled = busy;
    input.disabled = busy;
    syncClear();
    submit.setAttribute("aria-busy", busy ? "true" : "false");
    submit.innerHTML = busy
      ? '<span class="mosaic-spin" aria-hidden="true"><i></i><i></i><i></i><i></i></span>' + copy.connecting
      : copy.submit;
    if (busy) setState("busy");
  }

  input.addEventListener("input", function () {
    syncClear();
    if (error.getAttribute("data-visible") === "true") {
      setError("");
    }
  });

  clearBtn.addEventListener("click", function () {
    input.value = "";
    syncClear();
    setError("");
    input.focus();
  });

  form.addEventListener("submit", function (event) {
    event.preventDefault();
    if (submit.disabled) return;
    var value = input.value.trim();
    if (!value) {
      setError(copy.invalid);
      input.focus();
      return;
    }
    if (!window.podgentsSetup) {
      setError(copy.missing);
      return;
    }
    setError("");
    setBusy(true);
    window.podgentsSetup
      .connect(value)
      .then(function (result) {
        if (result && result.ok) return;
        setBusy(false);
        var reason = result && result.error;
        setError(reason === "invalid" ? copy.invalid : reason === "not_podgents" ? copy.notPodGents : copy.unreachable);
        input.focus();
      })
      .catch(function () {
        setBusy(false);
        setError(copy.unreachable);
        input.focus();
      });
  });

  close.addEventListener("click", function () {
    if (window.podgentsSetup) window.podgentsSetup.close();
  });

  window.addEventListener("keydown", function (event) {
    if (event.key === "Escape" && window.podgentsSetup) {
      window.podgentsSetup.close();
    }
  });

  syncClear();
  input.focus();
  input.select();
})();
