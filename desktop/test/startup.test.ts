import fs from "node:fs";
import path from "node:path";
import { describe, expect, it, vi } from "vitest";

import { configureStartupCommandLine, type CommandLineLike } from "../src/main/startup";

function createFakeCommandLine(initialSwitches: string[] = []) {
  const switches = new Set(initialSwitches);
  const appendSwitch = vi.fn((name: string) => {
    switches.add(name);
  });
  const hasSwitch = vi.fn((name: string) => switches.has(name));
  const commandLine: CommandLineLike = { hasSwitch, appendSwitch };
  return { commandLine, appendSwitch, hasSwitch, switches };
}

describe("configureStartupCommandLine", () => {
  it("appends no-sandbox on Windows when not already present", () => {
    const fake = createFakeCommandLine();
    configureStartupCommandLine("win32", fake.commandLine);

    expect(fake.hasSwitch).toHaveBeenCalledWith("no-sandbox");
    expect(fake.appendSwitch).toHaveBeenCalledTimes(1);
    expect(fake.appendSwitch).toHaveBeenCalledWith("no-sandbox");
    expect(fake.switches.has("no-sandbox")).toBe(true);
  });

  it("does not duplicate no-sandbox on Windows when already passed", () => {
    const fake = createFakeCommandLine(["no-sandbox"]);
    configureStartupCommandLine("win32", fake.commandLine);

    expect(fake.hasSwitch).toHaveBeenCalledWith("no-sandbox");
    expect(fake.appendSwitch).not.toHaveBeenCalled();
  });

  it("leaves sandbox switches untouched on macOS and Linux", () => {
    for (const platform of ["darwin", "linux"] as const) {
      const fake = createFakeCommandLine();
      configureStartupCommandLine(platform, fake.commandLine);

      expect(fake.hasSwitch).not.toHaveBeenCalled();
      expect(fake.appendSwitch).not.toHaveBeenCalled();
    }
  });

  it("configures startup command-line switches in main.ts before app.whenReady()", () => {
    const mainSource = fs.readFileSync(path.resolve(__dirname, "../src/main.ts"), "utf8");
    const callIndex = mainSource.indexOf("configureStartupCommandLine(process.platform, app.commandLine)");
    const readyIndex = mainSource.indexOf("app.whenReady()");

    expect(callIndex).toBeGreaterThan(-1);
    expect(readyIndex).toBeGreaterThan(callIndex);
  });
});
