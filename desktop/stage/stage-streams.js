// Manages browser/virtual WebSocket frame streams and native desktop capture streams.
(function () {
  function createStageStreamController(app) {
    const { els, canvasCtx } = app;
    let activeWs = null;
    let activeWsPort = null;
    let wsReconnectTimer = null;
    let wsFrameMeta = { deviceWidth: 1280, deviceHeight: 720 };
    let wsConnected = false;
    let wsHasFrame = false;
    let liveUrlOverride = "";
    let activeStream = null;
    let activeCaptureSourceId = null;
    let pendingCaptureSourceId = null;
    let waylandStreamActive = false;
    let frameDecoding = false;
    let pendingFrame = null;

    function sendWs(payload) {
      if (!activeWs || activeWs.readyState !== WebSocket.OPEN) return;
      try {
        activeWs.send(JSON.stringify(payload));
      } catch {
        /* Ignore transient socket send failures. */
      }
    }

    function base64ToBlob(base64) {
      const binary = atob(base64);
      const len = binary.length;
      const bytes = new Uint8Array(len);
      for (let i = 0; i < len; i += 1) bytes[i] = binary.charCodeAt(i);
      return new Blob([bytes], { type: "image/jpeg" });
    }

    function releaseCanvas() {
      if (els.canvas.width !== 0 || els.canvas.height !== 0) {
        els.canvas.width = 0;
        els.canvas.height = 0;
      }
    }

    function disconnectBrowserWs() {
      if (wsReconnectTimer) {
        clearTimeout(wsReconnectTimer);
        wsReconnectTimer = null;
      }
      if (activeWs) {
        try {
          activeWs.close();
        } catch {
          /* Already closed. */
        }
        activeWs = null;
      }
      activeWsPort = null;
      wsConnected = false;
      wsHasFrame = false;
      pendingFrame = null;
      liveUrlOverride = "";
      releaseCanvas();
    }

    function scheduleWsReconnect(port) {
      if (wsReconnectTimer || app.isStreamSuspended()) return;
      wsReconnectTimer = setTimeout(() => {
        wsReconnectTimer = null;
        const current = app.selectedSession();
        if (current && app.isStreamSession(current) && current.streamPort === port) {
          connectBrowserWs(port);
        }
      }, 1500);
    }

    function paintFrameSource(source, w, h) {
      if (!canvasCtx) return;
      if (els.canvas.width !== w || els.canvas.height !== h) {
        els.canvas.width = w;
        els.canvas.height = h;
      }
      canvasCtx.drawImage(source, 0, 0, w, h);
      if (!wsHasFrame) {
        wsHasFrame = true;
        els.canvas.dataset.visible = "true";
        els.fallbackCard.dataset.visible = "false";
        app.renderer.renderViewport();
      }
    }

    async function decodeAndPaintFrame(base64Jpeg, seq) {
      try {
        if (typeof createImageBitmap === "function") {
          const bitmap = await createImageBitmap(base64ToBlob(base64Jpeg));
          try {
            if (!app.isStreamSuspended() && activeWs) {
              paintFrameSource(bitmap, bitmap.width, bitmap.height);
            }
          } finally {
            bitmap.close();
          }
        } else {
          await new Promise((resolve) => {
            const img = new Image();
            const done = () => {
              img.onload = null;
              img.onerror = null;
              resolve();
            };
            img.onload = () => {
              if (!app.isStreamSuspended() && activeWs) {
                paintFrameSource(img, img.naturalWidth, img.naturalHeight);
              }
              done();
            };
            img.onerror = done;
            img.src = `data:image/jpeg;base64,${base64Jpeg}`;
          });
        }
      } catch {
        /* Ignore malformed frames and keep ack pacing alive. */
      } finally {
        if (typeof seq === "number") {
          sendWs({ type: "ack", seq });
        }
      }
    }

    function drainPendingFrame() {
      if (frameDecoding || !pendingFrame) return;
      const next = pendingFrame;
      pendingFrame = null;
      frameDecoding = true;
      void decodeAndPaintFrame(next.data, next.seq).finally(() => {
        frameDecoding = false;
        if (pendingFrame) drainPendingFrame();
      });
    }

    function drawFrame(base64Jpeg, seq) {
      if (pendingFrame && typeof pendingFrame.seq === "number") {
        sendWs({ type: "ack", seq: pendingFrame.seq });
      }
      pendingFrame = { data: base64Jpeg, seq };
      drainPendingFrame();
    }

    function connectBrowserWs(port) {
      if (!port || (activeWs && activeWsPort === port && activeWs.readyState <= WebSocket.OPEN)) {
        return;
      }
      disconnectBrowserWs();
      activeWsPort = port;
      const expandedOrControl = app.state.mode === "expanded" || app.takeover;
      const fps = expandedOrControl ? 15 : 8;
      const maxWidth = expandedOrControl ? 1280 : 800;
      const quality = expandedOrControl ? 82 : 72;
      let ws;
      try {
        ws = new WebSocket(
          `ws://127.0.0.1:${port}/?pacing=ack&maxFps=${fps}&maxWidth=${maxWidth}&quality=${quality}`,
        );
      } catch {
        scheduleWsReconnect(port);
        return;
      }
      activeWs = ws;

      ws.addEventListener("open", () => {
        if (activeWs !== ws) return;
        wsConnected = true;
        app.renderer.renderHeader();
      });

      ws.addEventListener("message", (event) => {
        if (activeWs !== ws || typeof event.data !== "string") return;
        let msg;
        try {
          msg = JSON.parse(event.data);
        } catch {
          return;
        }
        if (msg.type === "frame" && typeof msg.data === "string") {
          if (msg.metadata && typeof msg.metadata.deviceWidth === "number") {
            wsFrameMeta = {
              deviceWidth: msg.metadata.deviceWidth || 1280,
              deviceHeight: msg.metadata.deviceHeight || 720,
            };
          }
          drawFrame(msg.data, msg.seq);
        } else if (msg.type === "url" && typeof msg.url === "string") {
          liveUrlOverride = msg.url;
          app.renderer.renderHeader();
          app.renderer.renderViewport();
        }
      });

      ws.addEventListener("close", () => {
        if (activeWs !== ws) return;
        wsConnected = false;
        app.renderer.renderHeader();
        scheduleWsReconnect(port);
      });

      ws.addEventListener("error", () => {
        if (activeWs !== ws) return;
        wsConnected = false;
      });
    }

    async function startDesktopWindowStream(sourceId) {
      if (activeCaptureSourceId === sourceId && activeStream) return;
      if (pendingCaptureSourceId === sourceId) return;
      pendingCaptureSourceId = sourceId;
      try {
        const expanded = app.state.mode === "expanded";
        const stream = await navigator.mediaDevices.getUserMedia({
          audio: false,
          video: {
            mandatory: {
              chromeMediaSource: "desktop",
              chromeMediaSourceId: sourceId,
              maxWidth: expanded ? 1920 : 1280,
              maxHeight: expanded ? 1200 : 800,
              maxFrameRate: expanded ? 20 : 10,
            },
          },
        });
        if (pendingCaptureSourceId !== sourceId || app.isStreamSuspended()) {
          stream.getTracks().forEach((t) => t.stop());
          return;
        }
        if (activeStream) {
          activeStream.getTracks().forEach((t) => t.stop());
        }
        pendingCaptureSourceId = null;
        activeCaptureSourceId = sourceId;
        activeStream = stream;
        els.video.srcObject = stream;
        void els.video.play().catch(() => undefined);
        els.video.dataset.visible = "true";
        els.fallbackCard.dataset.visible = "false";
        const current = app.selectedSession();
        if (
          current?.kind === "desktop" &&
          current.lastCommand &&
          (!app.state.foreground || app.state.foreground.kind === "active")
        ) {
          els.hudChip.textContent = current.lastCommand;
          els.hudChip.dataset.tone = "";
          els.hudChip.hidden = false;
        }
      } catch {
        if (pendingCaptureSourceId === sourceId) {
          pendingCaptureSourceId = null;
        }
        if (!activeStream) {
          activeCaptureSourceId = null;
        }
      }
    }

    async function startWaylandShare() {
      try {
        const stream = await navigator.mediaDevices.getDisplayMedia({
          video: true,
          audio: false,
        });
        stopDesktopStream();
        activeStream = stream;
        waylandStreamActive = true;
        els.video.srcObject = stream;
        els.video.dataset.visible = "true";
        els.fallbackCard.dataset.visible = "false";
        els.hudAction.hidden = true;
        stream.getTracks().forEach((track) => {
          track.addEventListener("ended", () => {
            waylandStreamActive = false;
            stopDesktopStream();
            app.renderer.renderViewport();
          });
        });
      } catch {
        /* User cancelled the Wayland portal picker; keep fallback stage active. */
      }
    }

    function stopDesktopStream() {
      pendingCaptureSourceId = null;
      if (activeStream) {
        activeStream.getTracks().forEach((track) => track.stop());
        activeStream = null;
      }
      activeCaptureSourceId = null;
      waylandStreamActive = false;
      els.video.srcObject = null;
    }

    function resetSessionStreamState() {
      liveUrlOverride = "";
      wsHasFrame = false;
    }

    return {
      isWsConnected: () => wsConnected,
      hasFrame: () => wsHasFrame,
      getLiveUrlOverride: () => liveUrlOverride,
      getFrameMeta: () => wsFrameMeta,
      hasActiveDesktopStream: () => Boolean(activeStream),
      isWaylandStreamActive: () => waylandStreamActive,
      sendWs,
      connectBrowserWs,
      disconnectBrowserWs,
      startDesktopWindowStream,
      startWaylandShare,
      stopDesktopStream,
      resetSessionStreamState,
    };
  }

  window.__podgentsStage = Object.assign(window.__podgentsStage || {}, {
    createStageStreamController,
  });
})();
