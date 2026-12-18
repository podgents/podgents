// Forwards interactive takeover mouse, wheel, and keyboard input from canvas to WebSocket.
(function () {
  function bindStageCanvasInput(app) {
    const { api, els } = app;

    function mapCanvasPoint(event) {
      const rect = els.canvas.getBoundingClientRect();
      const meta = app.streams.getFrameMeta();
      const cw = els.canvas.width || meta.deviceWidth;
      const ch = els.canvas.height || meta.deviceHeight;
      if (!rect.width || !rect.height || !cw || !ch) return null;
      const scale = Math.min(rect.width / cw, rect.height / ch);
      const drawW = cw * scale;
      const drawH = ch * scale;
      const offsetX = rect.left + (rect.width - drawW) / 2;
      const offsetY = rect.top + (rect.height - drawH) / 2;
      const relX = (event.clientX - offsetX) / drawW;
      const relY = (event.clientY - offsetY) / drawH;
      if (relX < 0 || relX > 1 || relY < 0 || relY > 1) return null;
      return {
        x: Math.round(relX * meta.deviceWidth),
        y: Math.round(relY * meta.deviceHeight),
      };
    }

    function buttonName(button) {
      if (button === 1) return "middle";
      if (button === 2) return "right";
      return "left";
    }

    function keyModifiers(event) {
      let mask = 0;
      if (event.altKey) mask |= 1;
      if (event.ctrlKey) mask |= 2;
      if (event.metaKey) mask |= 4;
      if (event.shiftKey) mask |= 8;
      return mask;
    }

    els.canvas.addEventListener("mousedown", (event) => {
      if (app.state.presentation === "floating" && app.state.mode === "mini") {
        void api?.setMode("expanded");
        return;
      }
      if (!app.takeover || !app.canTakeOverNow()) return;
      els.canvas.focus();
      const pt = mapCanvasPoint(event);
      if (!pt) return;
      app.streams.sendWs({
        type: "input_mouse",
        eventType: "mousePressed",
        x: pt.x,
        y: pt.y,
        button: buttonName(event.button),
        clickCount: event.detail || 1,
        modifiers: keyModifiers(event),
      });
    });

    els.canvas.addEventListener("mouseup", (event) => {
      if (!app.takeover || !app.canTakeOverNow()) return;
      const pt = mapCanvasPoint(event);
      if (!pt) return;
      app.streams.sendWs({
        type: "input_mouse",
        eventType: "mouseReleased",
        x: pt.x,
        y: pt.y,
        button: buttonName(event.button),
        clickCount: event.detail || 1,
        modifiers: keyModifiers(event),
      });
    });

    let lastMoveSent = 0;
    els.canvas.addEventListener("mousemove", (event) => {
      if (!app.takeover || !app.canTakeOverNow()) return;
      const now = performance.now();
      if (now - lastMoveSent < 24) return;
      lastMoveSent = now;
      const pt = mapCanvasPoint(event);
      if (!pt) return;
      app.streams.sendWs({
        type: "input_mouse",
        eventType: "mouseMoved",
        x: pt.x,
        y: pt.y,
        modifiers: keyModifiers(event),
      });
    });

    els.canvas.addEventListener(
      "wheel",
      (event) => {
        if (!app.takeover || !app.canTakeOverNow()) return;
        event.preventDefault();
        const pt = mapCanvasPoint(event);
        if (!pt) return;
        app.streams.sendWs({
          type: "input_mouse",
          eventType: "mouseWheel",
          x: pt.x,
          y: pt.y,
          deltaX: Math.round(event.deltaX),
          deltaY: Math.round(event.deltaY),
          modifiers: keyModifiers(event),
        });
      },
      { passive: false },
    );

    els.canvas.addEventListener("keydown", (event) => {
      if (!app.takeover || !app.canTakeOverNow()) return;
      event.preventDefault();
      app.streams.sendWs({
        type: "input_keyboard",
        eventType: "keyDown",
        key: event.key,
        code: event.code,
        text: event.key.length === 1 ? event.key : "",
        modifiers: keyModifiers(event),
      });
    });

    els.canvas.addEventListener("keyup", (event) => {
      if (!app.takeover || !app.canTakeOverNow()) return;
      event.preventDefault();
      app.streams.sendWs({
        type: "input_keyboard",
        eventType: "keyUp",
        key: event.key,
        code: event.code,
        modifiers: keyModifiers(event),
      });
    });
  }

  window.__podgentsStage = Object.assign(window.__podgentsStage || {}, {
    bindStageCanvasInput,
  });
})();
