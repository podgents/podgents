import { act, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";

import { MermaidDiagram } from "@/components/topics/blocks/MermaidDiagram";
import { renderMermaidSvg } from "@/components/topics/blocks/mermaid";
import { I18nProvider } from "@/lib/i18n";

const SAMPLES: Record<string, string> = {
  flowchart: `flowchart TD
    subgraph Core [Control Plane]
      A[Client] -->|HTTP| B{Auth?}
      B -.->|No| C([Reject])
      B ==>|Yes| D[(Database)]
      D --> E((Done))
      E --> F[[Audit]]
    end`,
  flowchartLR: `graph LR
    S((Start)) --> P(Process)
    P --> S`,
  sequence: `sequenceDiagram
    autonumber
    actor U as User
    participant API as Gateway
    participant DB as Store
    U->>API: POST /topics
    alt valid token
      API->>DB: insert()
      DB-->>API: ok
      Note over U,API: Session active
    else expired
      API--xU: 401
    end
    loop retry
      API->>API: refresh
    end`,
  state: `stateDiagram-v2
    [*] --> Idle
    state Active {
      Running --> Waiting : pause
      Waiting --> Running : resume
    }
    Idle --> Active : start
    Active --> [*] : stop`,
  classDiagram: `classDiagram
    class Agent {
      <<service>>
      +string id
      +run() void
    }
    class Worker {
      +int concurrency
    }
    Agent <|-- Worker : extends`,
  erDiagram: `erDiagram
    WORKSPACE ||--o{ TOPIC : contains
    WORKSPACE {
      uuid id PK
      string name
    }
    TOPIC {
      uuid id PK
      uuid workspace_id FK
    }`,
  pie: `pie showData title Bundle Breakdown
    "Core" : 45
    "Vendor" : 35
    "Locale" : 20`,
  gantt: `gantt
    title Release Plan
    dateFormat YYYY-MM-DD
    section Build
    Design :done, d1, 2026-01-01, 3d
    Implement :active, after d1, 5d
    Ship :milestone, 2026-01-10, 0d`,
  gitGraph: `gitGraph
    commit id: "init"
    branch feat/slim
    checkout feat/slim
    commit id: "native-svg" tag: "v1.0"
    checkout main
    merge feat/slim`,
  mindmap: `mindmap
    root((PodGents))
      Web
        Mermaid
        Lightbox
      Server
        API`,
  timeline: `timeline
    title Roadmap
    Q1 : Bootstrap : Core API
    Q2 : Native SVG : Precompress`,
};

describe("native SVG Mermaid engine", () => {
  it.each(Object.entries(SAMPLES))("renders %s into valid SVG in both light and dark themes", (_name, src) => {
    const light = renderMermaidSvg(src, { theme: "light", id: "t-light" });
    const dark = renderMermaidSvg(src, { theme: "dark", id: "t-dark" });
    expect(light).not.toBeNull();
    expect(dark).not.toBeNull();
    expect(light).toContain("<svg");
    expect(light).toContain("</svg>");
    expect(dark).toContain("<svg");
    expect(light).not.toBe(dark);
  });

  it("sanitizes HTML tags, escapes XML entities, and returns null for unsupported or empty syntax", () => {
    const svg = renderMermaidSvg(`flowchart TD\nA["<script>alert(1)</script>a & b < c"] --> B`, {
      theme: "light",
      id: "xss",
    });
    expect(svg).not.toBeNull();
    expect(svg).not.toContain("<script>");
    expect(svg).toContain("a &amp; b &lt; c");

    expect(renderMermaidSvg("", { theme: "light", id: "e1" })).toBeNull();
    expect(renderMermaidSvg("notADiagram\nfoo bar", { theme: "light", id: "e2" })).toBeNull();
  });

  it("renders all 11 diagrams well within sub-50ms budget", () => {
    const start = performance.now();
    for (const [name, src] of Object.entries(SAMPLES)) {
      expect(renderMermaidSvg(src, { theme: "light", id: `bench-${name}` })).toContain("<svg");
    }
    const elapsed = performance.now() - start;
    expect(elapsed).toBeLessThan(50);
  });
});

describe("MermaidDiagram component", () => {
  it("renders diagram, toggles source view, copies source, opens expand dialog, and syncs dark theme", async () => {
    const writeText = vi.fn().mockResolvedValue(undefined);
    Object.assign(navigator, { clipboard: { writeText } });
    document.documentElement.setAttribute("data-theme", "light");

    render(
      <I18nProvider available={["zh-CN", "en"]} preferred="en">
        <MermaidDiagram source={SAMPLES.flowchart ?? ""} />
      </I18nProvider>,
    );

    await waitFor(() => {
      expect(document.querySelector('[data-rich-block="mermaid"] svg[role="img"]')).not.toBeNull();
    });

    // Switch to dark theme and confirm live SVG palette update.
    const lightHtml = document.querySelector('[data-rich-block="mermaid"] svg[role="img"]')!.outerHTML;
    expect(lightHtml).toContain("#f7faf8");
    act(() => {
      document.documentElement.setAttribute("data-theme", "dark");
    });
    await waitFor(() => {
      const darkHtml = document.querySelector('[data-rich-block="mermaid"] svg[role="img"]')!.outerHTML;
      expect(darkHtml).toContain("#1d2d28");
    });

    // Copy button.
    fireEvent.click(screen.getByRole("button", { name: "Copy" }));
    expect(writeText).toHaveBeenCalledWith(SAMPLES.flowchart);

    // Expand dialog opens and closes on Escape.
    fireEvent.click(screen.getByRole("button", { name: "Expand" }));
    expect(screen.getByRole("dialog", { name: "mermaid" })).toBeInTheDocument();
    fireEvent.keyDown(window, { key: "Escape" });
    expect(screen.queryByRole("dialog", { name: "mermaid" })).toBeNull();

    // Toggle Source <-> Diagram.
    fireEvent.click(screen.getByRole("button", { name: "Source" }));
    expect(document.querySelector('[data-rich-block="mermaid"] pre')).not.toBeNull();
    fireEvent.click(screen.getByRole("button", { name: "Diagram" }));
    expect(document.querySelector('[data-rich-block="mermaid"] svg[role="img"]')).not.toBeNull();

    document.documentElement.removeAttribute("data-theme");
  });

  it("falls back to CodeBlock when Mermaid syntax cannot be parsed", async () => {
    render(
      <I18nProvider available={["zh-CN", "en"]} preferred="en">
        <MermaidDiagram source="unknownDiagram\nA -> B" />
      </I18nProvider>,
    );

    await waitFor(() => {
      expect(document.querySelector('[data-rich-block="mermaid"]')).toBeNull();
      expect(document.body.textContent).toContain("unknownDiagram");
    });
  });
});
