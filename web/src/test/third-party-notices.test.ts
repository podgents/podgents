import { describe, expect, it } from "vitest";

import { findDoc } from "@/docs/catalog";

describe("third-party notices", () => {
  it("serves the bundled Pi license from the repository notice file", () => {
    const page = findDoc("third-party-notices");
    expect(page.slug).toBe("third-party-notices");
    expect(page.body.en).toContain("Copyright (c) 2026 Earendil Inc. (Pi)");
    expect(page.body.en).toContain("Permission is hereby granted, free of charge");
    expect(page.body.en.startsWith("# ")).toBe(false);
  });
});
