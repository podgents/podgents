import { useEffect, useRef, useState } from "react";
import type { FitAddon } from "@xterm/addon-fit";
import type { Terminal } from "@xterm/xterm";
import { TerminalSquare, X } from "lucide-react";
import "@xterm/xterm/css/xterm.css";

import { Sheet, SheetClose, SheetContent, SheetTitle } from "@/components/ui/sheet";
import { StatusDot } from "@/components/ui/pill";
import { createShellTicket, shellWebSocketUrl } from "@/lib/terminal";
import { useI18n } from "@/lib/i18n";
import { useSession } from "@/lib/session";

type TerminalStatus = "connecting" | "live" | "ended" | "error";

/** How long the socket may stay in CONNECTING before the terminal reports a timeout. */
const CONNECT_TIMEOUT_MS = 15_000;

const TERMINAL_THEME = {
  background: "#0B1714",
  foreground: "#C8D7CF",
  cursor: "#9FD9C3",
  cursorAccent: "#0B1714",
  selectionBackground: "#2A3F38",
  black: "#0B1714",
  red: "#F0B4AE",
  green: "#9FD9C3",
  yellow: "#E7C66E",
  blue: "#9FC3E7",
  magenta: "#D9B8E7",
  cyan: "#9FD9E7",
  white: "#C8D7CF",
  brightBlack: "#4F6A60",
  brightRed: "#F7D0CB",
  brightGreen: "#C8F0DE",
  brightYellow: "#F2DCA2",
  brightBlue: "#C8E0F5",
  brightMagenta: "#E7D0F0",
  brightCyan: "#C8F0F5",
  brightWhite: "#F2F7F4",
} as const;

const STATUS_TONE: Record<TerminalStatus, "idle" | "ok" | "warn" | "err"> = {
  connecting: "warn",
  live: "ok",
  ended: "idle",
  error: "err",
};

const STATUS_KEY: Record<TerminalStatus, string> = {
  connecting: "terminal.connecting",
  live: "terminal.live",
  ended: "terminal.ended",
  error: "terminal.error",
};

/**
 * One interactive shell in a side sheet. The header names the target and carries the connection
 * state and the close control on one row; the grid fills the rest of the sheet.
 */
export function TerminalSheet({
  open,
  onOpenChange,
  target,
  label,
}: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  target: string;
  label: string;
}) {
  const { t } = useI18n();
  const [status, setStatus] = useState<TerminalStatus>("connecting");

  // The sheet content unmounts when closed, so a reopened terminal starts over.
  useEffect(() => {
    if (open) setStatus("connecting");
  }, [open]);

  return (
    <Sheet open={open} onOpenChange={onOpenChange}>
      <SheetContent side="right" showClose={false} className="w-full max-w-none gap-0 p-0 desk:w-[min(960px,94vw)]">
        <div className="flex min-h-12 min-w-0 items-center gap-2 border-b border-line pl-4 pr-2 pt-[var(--safe-top)]">
          <TerminalSquare className="ic flex-none text-ink-3" aria-hidden="true" />
          <SheetTitle className="min-w-0 truncate font-mono text-mini font-medium text-ink">{label}</SheetTitle>
          <span className="ml-auto flex flex-none items-center gap-1.5 pl-2 text-micro text-ink-3">
            <StatusDot tone={STATUS_TONE[status]} />
            {t(STATUS_KEY[status])}
          </span>
          <SheetClose className="grid size-9 flex-none place-items-center rounded-[9px] text-ink-3 transition-colors duration-150 hover:bg-surface-3 hover:text-ink focus-visible:outline-none focus-visible:shadow-ring desk:size-8">
            <X className="ic" aria-hidden="true" />
            <span className="sr-only">{t("common.close")}</span>
          </SheetClose>
        </div>
        <TerminalView target={target} onStatus={setStatus} />
      </SheetContent>
    </Sheet>
  );
}

/**
 * The xterm grid and its transport. It owns its container node so the terminal is created from
 * the same component that renders it: a sheet opened through a portal mounts its content one
 * commit later, and a ref read by the caller's effect would still be empty at that point.
 */
function TerminalView({ target, onStatus }: { target: string; onStatus: (status: TerminalStatus) => void }) {
  const { t } = useI18n();
  const session = useSession();
  const containerRef = useRef<HTMLDivElement | null>(null);
  const sendKeyRef = useRef<(seq: string) => void>(() => {});
  const translateRef = useRef(t);
  translateRef.current = t;
  const statusRef = useRef(onStatus);
  statusRef.current = onStatus;
  const { baseUrl, token, workspaceId } = session.config;

  useEffect(() => {
    const container = containerRef.current;
    if (!container) return;
    let disposed = false;
    let terminal: Terminal | null = null;
    let fitAddon: FitAddon | null = null;
    let socket: WebSocket | null = null;
    let observer: ResizeObserver | null = null;
    let removeViewportListener: (() => void) | null = null;
    let resizeTimer: number | undefined;
    let connectTimer: number | undefined;
    let finished = false;
    const translate = () => translateRef.current;
    const setStatusSafe = (next: TerminalStatus) => {
      if (!disposed) statusRef.current(next);
    };
    const writeDim = (text: string) => terminal?.write(`\r\n\x1b[2m${text}\x1b[0m\r\n`);
    const writeError = (text: string) => terminal?.write(`\r\n\x1b[31m${text}\x1b[0m\r\n`);

    const start = async () => {
      try {
        const [{ Terminal: XTerm }, { FitAddon: XFitAddon }] = await Promise.all([
          import("@xterm/xterm"),
          import("@xterm/addon-fit"),
        ]);
        if (disposed) return;
        const compactViewport = window.innerWidth < 640;
        terminal = new XTerm({
          cursorBlink: true,
          convertEol: false,
          fontFamily: "ui-monospace, SFMono-Regular, Menlo, monospace",
          fontSize: compactViewport ? 11 : 13,
          lineHeight: 1.35,
          scrollback: 5000,
          theme: TERMINAL_THEME,
        });
        fitAddon = new XFitAddon();
        terminal.loadAddon(fitAddon);
        terminal.open(container);
        const fit = () => {
          try {
            fitAddon?.fit();
          } catch {
            // A hidden or zero-size sheet cannot be measured yet; the observer retries.
          }
        };
        const scheduleFit = () => {
          window.clearTimeout(resizeTimer);
          resizeTimer = window.setTimeout(fit, 40);
        };
        requestAnimationFrame(fit);
        observer = new ResizeObserver(scheduleFit);
        observer.observe(container);
        const vv = window.visualViewport;
        if (vv) {
          vv.addEventListener("resize", scheduleFit);
          removeViewportListener = () => vv.removeEventListener("resize", scheduleFit);
        }
        await new Promise((resolve) => window.setTimeout(resolve, 40));
        fit();
        if (disposed || !terminal) return;

        const ticketAbort = new AbortController();
        // One deadline for the whole connect phase: a proxy can stall the ticket request as easily
        // as the upgrade, and either way the sheet has to stop saying "connecting".
        connectTimer = window.setTimeout(() => {
          if (finished || disposed) return;
          finished = true;
          setStatusSafe("error");
          writeError(translate()("terminal.timeout"));
          ticketAbort.abort();
          socket?.close();
        }, CONNECT_TIMEOUT_MS);
        const ticket = await createShellTicket(
          { baseUrl, token, workspaceId },
          target,
          terminal.cols,
          terminal.rows,
          ticketAbort.signal,
        );
        if (disposed || finished || !terminal) return;
        const current = new WebSocket(
          shellWebSocketUrl({ baseUrl, token, workspaceId }, ticket.websocket_path, ticket.ticket),
        );
        socket = current;
        current.binaryType = "arraybuffer";
        const encoder = new TextEncoder();
        current.onopen = () => {
          window.clearTimeout(connectTimer);
          setStatusSafe("live");
          terminal?.focus();
        };
        current.onmessage = (event) => {
          if (typeof event.data === "string") {
            try {
              const control = JSON.parse(event.data) as { type?: string; code?: string | number; detail?: string };
              if (control.type === "exit") {
                finished = true;
                setStatusSafe("ended");
                writeDim(
                  typeof control.code === "number"
                    ? translate()("terminal.exited", { code: control.code })
                    : translate()("terminal.ended"),
                );
              } else if (control.type === "error") {
                finished = true;
                setStatusSafe("error");
                const code = control.code === undefined ? "error" : String(control.code);
                writeError(control.detail ? `${code}: ${control.detail}` : code);
              }
            } catch {
              // Ignore unknown control frames.
            }
            return;
          }
          const data = event.data instanceof ArrayBuffer ? new Uint8Array(event.data) : event.data;
          terminal?.write(data as Uint8Array);
        };
        current.onclose = () => {
          if (finished || disposed) return;
          finished = true;
          setStatusSafe("ended");
          writeDim(translate()("terminal.disconnected"));
        };
        current.onerror = () => {
          if (finished || disposed) return;
          finished = true;
          setStatusSafe("error");
          writeError(translate()("terminal.error"));
        };
        terminal.onData((data) => {
          if (current.readyState === WebSocket.OPEN) current.send(encoder.encode(data));
        });
        sendKeyRef.current = (seq: string) => {
          if (current.readyState === WebSocket.OPEN) {
            current.send(encoder.encode(seq));
          }
          terminal?.focus();
        };
        terminal.onResize(({ cols, rows }) => {
          if (current.readyState === WebSocket.OPEN) {
            current.send(JSON.stringify({ type: "resize", cols, rows }));
          }
        });
      } catch {
        // Loading the terminal, minting the ticket and opening the socket all fail the same way
        // for the reader: the state must leave "connecting" and say so.
        if (disposed || finished) return;
        finished = true;
        setStatusSafe("error");
        writeError(translate()("terminal.createFailed"));
      }
    };
    void start();
    return () => {
      disposed = true;
      sendKeyRef.current = () => {};
      window.clearTimeout(resizeTimer);
      window.clearTimeout(connectTimer);
      removeViewportListener?.();
      observer?.disconnect();
      socket?.close();
      terminal?.dispose();
    };
  }, [target, baseUrl, token, workspaceId]);

  const sendShortcut = (seq: string) => {
    sendKeyRef.current(seq);
  };

  return (
    <div className="flex min-h-0 flex-1 flex-col bg-[#0B1714]">
      <div
        ref={containerRef}
        className="min-h-0 flex-1 overflow-hidden px-1.5 pb-2 pt-2 desk:px-3 desk:pb-3"
      />
      <div className="flex flex-none items-center gap-1 overflow-x-auto border-t border-white/10 bg-[#0F1F1B] px-2 py-1.5 pb-[calc(0.375rem+var(--safe-bottom))] strip-scroll desk:hidden">
        {[
          { label: "Esc", seq: "\x1b" },
          { label: "Tab", seq: "\t" },
          { label: "^C", seq: "\x03" },
          { label: "^D", seq: "\x04" },
          { label: "↑", seq: "\x1b[A" },
          { label: "↓", seq: "\x1b[B" },
          { label: "←", seq: "\x1b[D" },
          { label: "→", seq: "\x1b[C" },
        ].map((key) => (
          <button
            key={key.label}
            type="button"
            onPointerDown={(e) => {
              e.preventDefault();
              sendShortcut(key.seq);
            }}
            className="inline-flex h-8 min-w-[38px] shrink-0 items-center justify-center rounded-md border border-white/15 bg-white/5 px-2 font-mono text-micro font-medium text-[#C8D7CF] active:bg-white/15"
          >
            {key.label}
          </button>
        ))}
      </div>
    </div>
  );
}
