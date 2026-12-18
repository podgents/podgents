import { render, type RenderOptions } from "@testing-library/react";
import type { ReactElement, ReactNode } from "react";
import { vi } from "vitest";

import { CommandRegistryProvider } from "@/components/shell/CommandPalette";
import { SidebarProvider } from "@/components/ui/sidebar";
import { ToastProvider } from "@/components/ui/toast";
import type { ClientConfig } from "@/lib/api";
import { I18nProvider } from "@/lib/i18n";
import type { Locale } from "@/lib/messages";
import { SessionProvider } from "@/lib/session";
import { NotificationProvider } from "@/providers/notifications";
import { PreferencesProvider } from "@/providers/preferences";
import { TopicDrawerProvider } from "@/providers/topicDrawer";
import { TriageProvider } from "@/providers/triage";
import { UnreadProvider } from "@/providers/unread";
import { TEST_CONFIG } from "./fixtures";

export interface RenderAppOptions extends Omit<RenderOptions, "wrapper"> {
  locale?: Locale;
  withSession?: boolean;
  withSidebar?: boolean;
  withDrawer?: boolean;
  withUnread?: boolean;
  withCommands?: boolean;
  withInbox?: boolean;
  config?: ClientConfig;
  scope?: string;
}

/** Renders a component inside the standard PodGents provider stack. */
export function renderApp(ui: ReactElement, options: RenderAppOptions = {}) {
  const {
    locale = "en",
    withSession = true,
    withSidebar = false,
    withDrawer = false,
    withUnread = false,
    withCommands = false,
    withInbox = false,
    config = TEST_CONFIG,
    scope = "ws-1|u1",
    ...renderOptions
  } = options;

  function Wrapper({ children }: { children: ReactNode }) {
    let tree = children;
    if (withInbox) {
      tree = (
        <NotificationProvider config={config} scope={scope}>
          <TriageProvider config={config} scope={scope}>
            {tree}
          </TriageProvider>
        </NotificationProvider>
      );
    }
    if (withCommands) tree = <CommandRegistryProvider>{tree}</CommandRegistryProvider>;
    if (withDrawer) tree = <TopicDrawerProvider scope={scope}>{tree}</TopicDrawerProvider>;
    if (withUnread) {
      tree = (
        <UnreadProvider config={config} scope={scope} currentTopicId={null} stallTimeoutMs={null} enabled={false}>
          {tree}
        </UnreadProvider>
      );
    }
    if (withSidebar) tree = <SidebarProvider>{tree}</SidebarProvider>;
    tree = <ToastProvider>{tree}</ToastProvider>;
    if (withSession) tree = <SessionProvider>{tree}</SessionProvider>;
    return (
      <PreferencesProvider>
        <I18nProvider available={["zh-CN", "en"]} preferred={locale}>
          {tree}
        </I18nProvider>
      </PreferencesProvider>
    );
  }

  return render(ui, { wrapper: Wrapper, ...renderOptions });
}

export interface RecordedCall {
  method: string;
  url: string;
  headers: Record<string, string>;
  body: unknown;
  rawBody: BodyInit | null | undefined;
}

export type FetchHandler = (call: RecordedCall, init: RequestInit) => Response | Promise<Response>;

/** Creates a JSON HTTP Response with optional status and extra headers. */
export function jsonResponse(body: unknown, status = 200, headers: Record<string, string> = {}): Response {
  if (status === 204) return new Response(null, { status, headers });
  return new Response(JSON.stringify(body), {
    status,
    headers: { "Content-Type": "application/json", ...headers },
  });
}

/** Creates a contract-compliant ApiFailure JSON Response. */
export function apiErrorResponse(
  code: string,
  messageKey: string,
  status = 400,
  details: Record<string, unknown> = {},
  retryable = false,
): Response {
  return jsonResponse(
    { error: { code, message_key: messageKey, schema_version: "v1", retryable, details } },
    status,
  );
}

export type FetchResponder = FetchHandler | Response | Record<string, unknown> | (object & { apply?: never }) | string | number | boolean | null;

/** Installs a declarative fetch router recording all requests; returns calls and cleanup handle. */
export function installFetchMock(
  routes: Array<[string | RegExp, FetchResponder]>,
  fallback: FetchHandler = () => jsonResponse([]),
) {
  const calls: RecordedCall[] = [];
  const fetchMock = vi.fn(async (input: RequestInfo | URL, init: RequestInit = {}) => {
    const url = String(input);
    const method = (init.method ?? "GET").toUpperCase();
    const headers: Record<string, string> = {};
    if (init.headers instanceof Headers) {
      init.headers.forEach((v, k) => {
        headers[k] = v;
      });
    } else if (init.headers && !Array.isArray(init.headers)) {
      Object.assign(headers, init.headers);
    }
    let body: unknown = undefined;
    if (typeof init.body === "string" && init.body) {
      try {
        body = JSON.parse(init.body);
      } catch {
        body = init.body;
      }
    }
    const call: RecordedCall = { method, url, headers, body, rawBody: init.body };
    calls.push(call);

    const key = `${method} ${url}`;
    for (const [matcher, responder] of routes) {
      const matched = typeof matcher === "string" ? key.includes(matcher) || url.includes(matcher) : matcher.test(key) || matcher.test(url);
      if (!matched) continue;
      if (typeof responder === "function") return (responder as FetchHandler)(call, init);
      if (responder instanceof Response) return responder.clone();
      return jsonResponse(responder);
    }
    return fallback(call, init);
  });

  vi.stubGlobal("fetch", fetchMock);
  return {
    calls,
    mock: fetchMock,
    restore: () => vi.unstubAllGlobals(),
  };
}

/** Mocks clipboard writeText and returns the spy. */
export function mockClipboard() {
  const writeText = vi.fn().mockResolvedValue(undefined);
  Object.assign(navigator, { clipboard: { writeText } });
  return writeText;
}

/** Mocks URL.createObjectURL / revokeObjectURL for blob preview tests. */
export function mockObjectUrl(prefix = "blob:test-") {
  let seq = 0;
  const createObjectURL = vi.fn(() => `${prefix}${++seq}`);
  const revokeObjectURL = vi.fn();
  Object.assign(URL, { createObjectURL, revokeObjectURL });
  return { createObjectURL, revokeObjectURL };
}
