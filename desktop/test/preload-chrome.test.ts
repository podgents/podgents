import { afterEach, describe, expect, it, vi } from "vitest";

interface FakeElement {
  tagName: string;
  className: string;
  textContent: string;
  hidden: boolean;
  attributes: Map<string, string>;
  styles: Map<string, string>;
  children: FakeElement[];
  rect: { height: number };
  display: string;
  classList: {
    set: Set<string>;
    add: (...tokens: string[]) => void;
    remove: (...tokens: string[]) => void;
    toggle: (token: string, force?: boolean) => boolean;
    contains: (token: string) => boolean;
  };
  style: {
    setProperty: (name: string, value: string) => void;
    getPropertyValue: (name: string) => string;
  };
  appendChild: (child: FakeElement) => FakeElement;
  getAttribute: (name: string) => string | null;
  setAttribute: (name: string, value: string) => void;
  getBoundingClientRect: () => { height: number };
}

function createFakeElement(tagName: string): FakeElement {
  const classSet = new Set<string>();
  const styles = new Map<string, string>();
  const attributes = new Map<string, string>();
  const el: FakeElement = {
    tagName: tagName.toUpperCase(),
    className: "",
    textContent: "",
    hidden: false,
    attributes,
    styles,
    children: [],
    rect: { height: 0 },
    display: "block",
    classList: {
      set: classSet,
      add: (...tokens) => {
        for (const token of tokens) classSet.add(token);
      },
      remove: (...tokens) => {
        for (const token of tokens) classSet.delete(token);
      },
      toggle: (token, force) => {
        const next = force === undefined ? !classSet.has(token) : Boolean(force);
        if (next) classSet.add(token);
        else classSet.delete(token);
        return next;
      },
      contains: (token) => classSet.has(token),
    },
    style: {
      setProperty: (name, value) => {
        styles.set(name, value);
      },
      getPropertyValue: (name) => styles.get(name) ?? "",
    },
    appendChild: (child) => {
      el.children.push(child);
      return child;
    },
    getAttribute: (name) => attributes.get(name) ?? null,
    setAttribute: (name, value) => {
      attributes.set(name, value);
    },
    getBoundingClientRect: () => el.rect,
  };
  return el;
}

interface MockEnvOptions {
  platform: NodeJS.Platform;
  innerWidth?: number;
  hasSidebar?: boolean;
  headerHeight?: number;
  dark?: boolean;
  wco?: {
    visible: boolean;
    rect: { x: number; y: number; width: number; height: number };
  } | null;
}

async function mountPreload(options: MockEnvOptions) {
  vi.resetModules();

  const send = vi.fn();
  const exposeInMainWorld = vi.fn();
  vi.doMock("electron", () => ({
    contextBridge: { exposeInMainWorld },
    ipcRenderer: {
      send,
      sendSync: vi.fn((channel: string) =>
        channel === "podgents:info" ? { version: "0.1.0", platform: options.platform } : undefined,
      ),
      invoke: vi.fn(),
      on: vi.fn(),
      removeListener: vi.fn(),
    },
  }));

  let hasSidebar = options.hasSidebar ?? true;
  let headerHeight = options.headerHeight ?? 56;
  let headerDisplay = headerHeight > 0 ? "flex" : "none";
  let dark = options.dark ?? false;
  let innerWidth = options.innerWidth ?? 1280;
  let wcoState = options.wco === undefined ? { visible: true, rect: { x: 0, y: 0, width: 1142, height: 55 } } : options.wco;

  const html = createFakeElement("html");
  html.setAttribute("data-theme", dark ? "dark" : "light");
  const head = createFakeElement("head");
  const body = createFakeElement("body");
  const header = createFakeElement("header");
  header.rect = { height: headerHeight };
  header.display = headerDisplay;

  const observers: Array<{ target: unknown; callback: () => void }> = [];
  const windowListeners = new Map<string, Array<() => void>>();
  const wcoListeners = new Map<string, Array<() => void>>();

  const fakeWindow = {
    get innerWidth() {
      return innerWidth;
    },
    getComputedStyle: (el: FakeElement) => {
      if (el === html) {
        const tokens = dark
          ? { "--bg": "#0c1714", "--surface": "#121f1b", "--ink-2": "#b4c2bb" }
          : { "--bg": "#f6f8f5", "--surface": "#ffffff", "--ink-2": "#4a5650" };
        return {
          display: "block",
          getPropertyValue: (prop: string) => tokens[prop as keyof typeof tokens] ?? "",
        };
      }
      return {
        display: el.display,
        getPropertyValue: () => "",
      };
    },
    requestAnimationFrame: (cb: () => void) => {
      cb();
      return 1;
    },
    addEventListener: (event: string, listener: () => void) => {
      const list = windowListeners.get(event) ?? [];
      list.push(listener);
      windowListeners.set(event, list);
    },
    matchMedia: () => ({
      matches: dark,
      addEventListener: () => undefined,
    }),
  };

  const fakeDocument = {
    readyState: "complete",
    documentElement: html,
    head,
    body,
    createElement: (tag: string) => createFakeElement(tag),
    querySelector: (selector: string) => {
      if (selector === '[data-slot="sidebar"]') return hasSidebar ? createFakeElement("div") : null;
      return null;
    },
    querySelectorAll: (selector: string) => {
      if (selector === '[data-slot="sidebar-inset"] > header') {
        header.rect = { height: headerHeight };
        header.display = headerDisplay;
        return headerHeight > 0 ? [header] : [];
      }
      return [];
    },
    addEventListener: () => undefined,
  };

  const fakeNavigator = wcoState
    ? {
        windowControlsOverlay: {
          get visible() {
            return wcoState!.visible;
          },
          getTitlebarAreaRect: () => wcoState!.rect,
          addEventListener: (event: string, listener: () => void) => {
            const list = wcoListeners.get(event) ?? [];
            list.push(listener);
            wcoListeners.set(event, list);
          },
        },
      }
    : {};

  class FakeMutationObserver {
    constructor(private callback: () => void) {}
    observe(target: unknown) {
      observers.push({ target, callback: this.callback });
    }
    disconnect() {}
  }

  vi.stubGlobal("window", fakeWindow);
  vi.stubGlobal("document", fakeDocument);
  vi.stubGlobal("navigator", fakeNavigator);
  vi.stubGlobal("MutationObserver", FakeMutationObserver);

  await import("../src/preload");

  const triggerDomMutation = () => {
    for (const obs of observers) {
      if (obs.target === body) obs.callback();
    }
  };
  const triggerThemeChange = (nextDark: boolean) => {
    dark = nextDark;
    html.setAttribute("data-theme", dark ? "dark" : "light");
    for (const obs of observers) {
      if (obs.target === html) obs.callback();
    }
  };
  const triggerGeometryChange = (next: { visible: boolean; rect: { x: number; y: number; width: number; height: number } }) => {
    wcoState = next;
    for (const fn of wcoListeners.get("geometrychange") ?? []) fn();
  };

  const triggerResize = () => {
    for (const fn of windowListeners.get("resize") ?? []) fn();
  };

  return {
    html,
    head,
    body,
    send,
    setLayout: (next: { hasSidebar?: boolean; headerHeight?: number; innerWidth?: number }) => {
      if (next.hasSidebar !== undefined) hasSidebar = next.hasSidebar;
      if (next.headerHeight !== undefined) {
        headerHeight = next.headerHeight;
        headerDisplay = headerHeight > 0 ? "flex" : "none";
      }
      if (next.innerWidth !== undefined) innerWidth = next.innerWidth;
      triggerDomMutation();
    },
    triggerResize,
    triggerThemeChange,
    triggerGeometryChange,
  };
}

afterEach(() => {
  vi.unstubAllGlobals();
  vi.doUnmock("electron");
});

describe("preload desktop chrome integration", () => {
  it("configures Windows right-aligned WCO, syncs dark theme, Console canvas, and fullscreen", async () => {
    const env = await mountPreload({
      platform: "win32",
      innerWidth: 1280,
      hasSidebar: true,
      headerHeight: 56,
      dark: false,
      wco: { visible: true, rect: { x: 0, y: 0, width: 1142, height: 55 } },
    });

    const strip = env.body.children.find((el) => el.className === "podgents-drag-strip");
    expect(strip).toBeDefined();
    expect(strip?.hidden).toBe(true);
    expect(env.html.classList.contains("podgents-desktop-win")).toBe(true);
    expect(env.html.classList.contains("podgents-desktop-wco")).toBe(true);
    expect(env.html.classList.contains("podgents-desktop-wco-right")).toBe(true);
    expect(env.html.classList.contains("podgents-desktop-no-header")).toBe(false);
    expect(env.html.style.getPropertyValue("--podgents-wco-right")).toBe("138px");
    expect(env.html.style.getPropertyValue("--podgents-wco-height")).toBe("55px");
    expect(env.send).toHaveBeenLastCalledWith("podgents:window:chrome", {
      color: "#ffffff",
      symbolColor: "#4a5650",
      height: 55,
      backgroundColor: "#f6f8f5",
    });

    // Theme switch updates title bar overlay immediately.
    env.triggerThemeChange(true);
    expect(env.send).toHaveBeenLastCalledWith("podgents:window:chrome", {
      color: "#121f1b",
      symbolColor: "#b4c2bb",
      height: 55,
      backgroundColor: "#0c1714",
    });

    // Navigating to Console (no desktop header) switches to compact canvas chrome and enables the drag strip.
    env.setLayout({ hasSidebar: true, headerHeight: 0 });
    expect(env.html.classList.contains("podgents-desktop-no-header")).toBe(true);
    expect(strip?.hidden).toBe(false);
    expect(env.send).toHaveBeenLastCalledWith("podgents:window:chrome", {
      color: "#0c1714",
      symbolColor: "#b4c2bb",
      height: 36,
      backgroundColor: "#0c1714",
    });

    // Fullscreen hides WCO and reclaims full layout width.
    env.triggerGeometryChange({ visible: false, rect: { x: 0, y: 0, width: 1280, height: 0 } });
    expect(env.html.classList.contains("podgents-desktop-wco")).toBe(false);
    expect(env.html.style.getPropertyValue("--podgents-wco-right")).toBe("0px");
    expect(strip?.hidden).toBe(true);
  });

  it("supports Linux left-aligned window buttons and tiling WMs without WCO", async () => {
    const leftEnv = await mountPreload({
      platform: "linux",
      innerWidth: 1280,
      hasSidebar: true,
      headerHeight: 56,
      dark: false,
      wco: { visible: true, rect: { x: 108, y: 0, width: 1172, height: 42 } },
    });

    expect(leftEnv.html.classList.contains("podgents-desktop-linux")).toBe(true);
    expect(leftEnv.html.classList.contains("podgents-desktop-wco-left")).toBe(true);
    expect(leftEnv.html.classList.contains("podgents-desktop-wco-right")).toBe(false);
    expect(leftEnv.html.style.getPropertyValue("--podgents-wco-left")).toBe("108px");
    expect(leftEnv.html.style.getPropertyValue("--podgents-wco-right")).toBe("0px");
    expect(leftEnv.html.style.getPropertyValue("--podgents-wco-height")).toBe("42px");

    const tilingEnv = await mountPreload({
      platform: "linux",
      innerWidth: 1280,
      hasSidebar: true,
      headerHeight: 56,
      wco: { visible: false, rect: { x: 0, y: 0, width: 1280, height: 0 } },
    });
    expect(tilingEnv.html.classList.contains("podgents-desktop-wco")).toBe(false);
    expect(tilingEnv.html.style.getPropertyValue("--podgents-wco-right")).toBe("0px");
  });

  it("keeps macOS traffic-light chrome behavior and excludes overlays from drag regions", async () => {
    const macEnv = await mountPreload({
      platform: "darwin",
      hasSidebar: true,
      headerHeight: 56,
      wco: null,
    });
    expect(macEnv.html.classList.contains("podgents-desktop-mac")).toBe(true);
    expect(macEnv.html.classList.contains("podgents-desktop-wco")).toBe(false);
    const strip = macEnv.body.children.find((el) => el.className === "podgents-drag-strip");
    expect(strip?.hidden).toBe(true);

    // Narrow layout without a sidebar still hides the drag strip when a visible workspace header provides dragging.
    macEnv.setLayout({ hasSidebar: false, headerHeight: 48 });
    expect(strip?.hidden).toBe(true);

    // Pages without a sidebar or workspace header enable the drag strip below modal z-index.
    macEnv.setLayout({ hasSidebar: false, headerHeight: 0 });
    expect(strip?.hidden).toBe(false);

    const css = macEnv.head.children.map((el) => el.textContent).join("\n");
    expect(css).toContain('html.podgents-desktop [data-slot="sidebar-inset"] > header { -webkit-app-region: drag; }');
    expect(css).toContain('html.podgents-desktop [data-slot="sheet-overlay"]');
    expect(css).toContain('html.podgents-desktop [data-slot="sheet-content"]');
    expect(css).toContain('html.podgents-desktop [data-slot="dialog-content"]');
    expect(css).toContain('html.podgents-desktop [data-slot="popover-content"]');
    expect(css).toContain('html.podgents-desktop [data-slot="dropdown-menu-content"]');
    expect(css).toContain('html.podgents-desktop [role="dialog"]');
    expect(css).toContain("html.podgents-desktop .yarl__portal");
    expect(css).toContain("[data-bot-dock]");
    expect(css).toContain("z-index: 35;");
    expect(css).not.toContain("2147483647");
  });

  it("excludes floating overlays from Windows and Linux WCO drag regions", async () => {
    const winEnv = await mountPreload({
      platform: "win32",
      hasSidebar: true,
      headerHeight: 56,
      wco: { visible: true, rect: { x: 0, y: 0, width: 1142, height: 55 } },
    });
    const css = winEnv.head.children.map((el) => el.textContent).join("\n");
    expect(css).toContain('html.podgents-desktop-wco [data-slot="sidebar"] [data-sidebar="header"]');
    expect(css).toContain('html.podgents-desktop-wco [data-slot="sheet-overlay"]');
    expect(css).toContain('html.podgents-desktop-wco [data-slot="sheet-content"]');
    expect(css).toContain('html.podgents-desktop-wco [data-slot="dialog-content"]');
    expect(css).toContain('html.podgents-desktop-wco [data-slot="popover-content"]');
    expect(css).toContain('html.podgents-desktop-wco [data-slot="dropdown-menu-content"]');
    expect(css).toContain('html.podgents-desktop-wco [role="dialog"]');
    expect(css).toContain("html.podgents-desktop-wco .yarl__portal");
  });
});
