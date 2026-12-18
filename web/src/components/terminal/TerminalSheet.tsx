import { useEffect, useRef, useState } from "react";
import type { Terminal } from "@xterm/xterm";
import { TerminalSquare, X } from "lucide-react";
import "@xterm/xterm/css/xterm.css";
import { StatusDot } from "@/components/ui/pill";
import { Sheet, SheetClose, SheetContent, SheetTitle } from "@/components/ui/sheet";
import { useI18n } from "@/lib/i18n";
import { useSession } from "@/lib/session";
import { createShellTicket, shellWebSocketUrl } from "@/lib/terminal";

type TerminalStatus = "connecting" | "live" | "ended" | "error";
const CONNECT_TIMEOUT_MS = 15_000;
const TERMINAL_THEME = {
  background: "#0B1714", foreground: "#C8D7CF", cursor: "#9FD9C3", cursorAccent: "#0B1714", selectionBackground: "#2A3F38",
  black: "#0B1714", red: "#F0B4AE", green: "#9FD9C3", yellow: "#E7C66E", blue: "#9FC3E7", magenta: "#D9B8E7", cyan: "#9FD9E7", white: "#C8D7CF",
  brightBlack: "#4F6A60", brightRed: "#F7D0CB", brightGreen: "#C8F0DE", brightYellow: "#F2DCA2", brightBlue: "#C8E0F5", brightMagenta: "#E7D0F0", brightCyan: "#C8E0F5", brightWhite: "#F2F7F4",
} as const;
const STATUS_META: Record<TerminalStatus, ["idle" | "ok" | "warn" | "err", string]> = {
  connecting: ["warn", "terminal.connecting"], live: ["ok", "terminal.live"], ended: ["idle", "terminal.ended"], error: ["err", "terminal.error"],
};
const SHORTCUTS: [string, string][] = [["Esc", "\x1b"], ["Tab", "\t"], ["^C", "\x03"], ["^D", "\x04"], ["↑", "\x1b[A"], ["↓", "\x1b[B"], ["←", "\x1b[D"], ["→", "\x1b[C"]];

/** Interactive terminal rendered inside a slide-over side sheet. */
export function TerminalSheet({ open, onOpenChange, target, label }: { open: boolean; onOpenChange: (open: boolean) => void; target: string; label: string }) {
  const { t } = useI18n();
  const [status, setStatus] = useState<TerminalStatus>("connecting");
  useEffect(() => { if (open) setStatus("connecting"); }, [open]);
  const [tone, statusKey] = STATUS_META[status];
  return (
    <Sheet open={open} onOpenChange={onOpenChange}>
      <SheetContent side="right" showClose={false} className="w-full max-w-none gap-0 p-0 desk:w-[min(960px,94vw)]">
        <div className="flex min-h-12 min-w-0 items-center gap-2 border-b border-line pl-4 pr-2 pt-[var(--safe-top)]">
          <TerminalSquare className="ic flex-none text-ink-3" aria-hidden="true" />
          <SheetTitle className="min-w-0 truncate font-mono text-mini font-medium text-ink">{label}</SheetTitle>
          <span className="ml-auto flex flex-none items-center gap-1.5 pl-2 text-micro text-ink-3"><StatusDot tone={tone} />{t(statusKey)}</span>
          <SheetClose className="grid size-9 flex-none place-items-center rounded-[9px] text-ink-3 transition-colors duration-150 hover:bg-surface-3 hover:text-ink focus-visible:outline-none focus-visible:shadow-ring desk:size-8">
            <X className="ic" aria-hidden="true" /><span className="sr-only">{t("common.close")}</span>
          </SheetClose>
        </div>
        <TerminalView target={target} t={t} onStatus={setStatus} />
      </SheetContent>
    </Sheet>
  );
}

/** Owns the xterm container and WebSocket lifecycle inside the mounted sheet portal. */
function TerminalView({ target, t, onStatus }: { target: string; t: (key: string, params?: Record<string, string | number>) => string; onStatus: (s: TerminalStatus) => void }) {
  const { config: { baseUrl, token, workspaceId } } = useSession();
  const containerRef = useRef<HTMLDivElement | null>(null);
  const sendKeyRef = useRef<(seq: string) => void>(() => {});
  const refs = useRef({ t, onStatus });
  refs.current = { t, onStatus };
  useEffect(() => {
    const container = containerRef.current;
    if (!container) return;
    let disposed = false, finished = false, terminal: Terminal | null = null;
    const cleanups: (() => void)[] = [];
    const finish = (next: TerminalStatus, msg: string, isErr = false) => {
      if (disposed || finished) return;
      finished = true;
      refs.current.onStatus(next);
      terminal?.write(`\r\n\x1b[${isErr ? "31" : "2"}m${msg}\x1b[0m\r\n`);
    };
    const start = async () => {
      try {
        const [{ Terminal: XTerm }, { FitAddon }] = await Promise.all([import("@xterm/xterm"), import("@xterm/addon-fit")]);
        if (disposed) return;
        terminal = new XTerm({ cursorBlink: true, convertEol: false, fontFamily: "ui-monospace, SFMono-Regular, Menlo, monospace", fontSize: window.innerWidth < 640 ? 11 : 13, lineHeight: 1.35, scrollback: 5000, theme: TERMINAL_THEME });
        const fitAddon = new FitAddon();
        terminal.loadAddon(fitAddon);
        terminal.open(container);
        let resizeTimer: number | undefined;
        const fit = () => { try { fitAddon.fit(); } catch { /* sheet not measurable yet */ } };
        const onResize = () => { clearTimeout(resizeTimer); resizeTimer = window.setTimeout(fit, 40); };
        requestAnimationFrame(fit);
        const obs = new ResizeObserver(onResize);
        obs.observe(container);
        window.visualViewport?.addEventListener("resize", onResize);
        cleanups.push(() => { clearTimeout(resizeTimer); obs.disconnect(); window.visualViewport?.removeEventListener("resize", onResize); terminal?.dispose(); });
        await new Promise((r) => setTimeout(r, 40));
        fit();
        if (disposed || !terminal) return;
        const ticketAbort = new AbortController(), cfg = { baseUrl, token, workspaceId };
        let socket: WebSocket | null = null;
        const connectTimer = window.setTimeout(() => { finish("error", refs.current.t("terminal.timeout"), true); ticketAbort.abort(); socket?.close(); }, CONNECT_TIMEOUT_MS);
        cleanups.push(() => { clearTimeout(connectTimer); ticketAbort.abort(); socket?.close(); });
        const ticket = await createShellTicket(cfg, target, terminal.cols, terminal.rows, ticketAbort.signal);
        if (disposed || finished || !terminal) return;
        const ws = (socket = new WebSocket(shellWebSocketUrl(cfg, ticket.websocket_path, ticket.ticket)));
        ws.binaryType = "arraybuffer";
        const encoder = new TextEncoder(), send = (p: string | Uint8Array) => { if (ws.readyState === WebSocket.OPEN) ws.send(p); };
        ws.onopen = () => { clearTimeout(connectTimer); if (!disposed) refs.current.onStatus("live"); terminal?.focus(); };
        ws.onclose = () => finish("ended", refs.current.t("terminal.disconnected"));
        ws.onerror = () => finish("error", refs.current.t("terminal.error"), true);
        ws.onmessage = (e) => {
          if (typeof e.data !== "string") return void terminal?.write((e.data instanceof ArrayBuffer ? new Uint8Array(e.data) : e.data) as Uint8Array);
          try {
            const ctrl = JSON.parse(e.data) as { type?: string; code?: string | number; detail?: string };
            if (ctrl.type === "exit") finish("ended", typeof ctrl.code === "number" ? refs.current.t("terminal.exited", { code: ctrl.code }) : refs.current.t("terminal.ended"));
            else if (ctrl.type === "error") finish("error", ctrl.detail ? `${ctrl.code ?? "error"}: ${ctrl.detail}` : String(ctrl.code ?? "error"), true);
          } catch { /* ignore unknown control frames */ }
        };
        terminal.onData((data) => send(encoder.encode(data)));
        sendKeyRef.current = (seq) => { send(encoder.encode(seq)); terminal?.focus(); };
        terminal.onResize(({ cols, rows }) => send(JSON.stringify({ type: "resize", cols, rows })));
      } catch { finish("error", refs.current.t("terminal.createFailed"), true); }
    };
    void start();
    return () => { disposed = true; sendKeyRef.current = () => {}; cleanups.forEach((fn) => fn()); };
  }, [target, baseUrl, token, workspaceId]);

  return (
    <div className="flex min-h-0 flex-1 flex-col bg-[#0B1714]">
      <div ref={containerRef} className="min-h-0 flex-1 overflow-hidden px-1.5 pb-2 pt-2 desk:px-3 desk:pb-3" />
      <div className="flex flex-none items-center gap-1 overflow-x-auto border-t border-white/10 bg-[#0F1F1B] px-2 py-1.5 pb-[calc(0.375rem+var(--safe-bottom))] strip-scroll desk:hidden">
        {SHORTCUTS.map(([keyLabel, seq]) => <button key={keyLabel} type="button" onPointerDown={(e) => { e.preventDefault(); sendKeyRef.current(seq); }} className="inline-flex h-8 min-w-[38px] shrink-0 items-center justify-center rounded-md border border-white/15 bg-white/5 px-2 font-mono text-micro font-medium text-[#C8D7CF] active:bg-white/15">{keyLabel}</button>)}
      </div>
    </div>
  );
}
