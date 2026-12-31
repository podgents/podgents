export interface CommandLineLike {
  hasSwitch(switchName: string): boolean;
  appendSwitch(switchName: string, value?: string): void;
}

/**
 * Configures Electron command-line switches before app readiness.
 * Disables Chromium's OS process sandbox on Windows so elevated launches
 * (requireAdministrator) do not fail spawning GPU and renderer child processes.
 */
export function configureStartupCommandLine(
  platform: NodeJS.Platform,
  commandLine: CommandLineLike,
): void {
  if (platform !== "win32") return;
  if (!commandLine.hasSwitch("no-sandbox")) {
    commandLine.appendSwitch("no-sandbox");
  }
}
