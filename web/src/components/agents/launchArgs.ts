/**
 * Converts Agent custom launch arguments between text and array form.
 *
 * Users type arguments into one input box, space-separated by command-line convention;
 * values containing spaces are wrapped in quotes. This only tokenizes: no variable
 * expansion, globbing, or any shell syntax. Arguments are passed to the child process
 * item by item, never through a shell. Parsing must succeed before saving so ambiguous
 * text is never silently turned into different arguments.
 */

interface LaunchArgsParse {
  args: string[];
  /** Unclosed quote or trailing lone escape: intent is unclear, so prompt the user to fix it. */
  invalid: boolean;
}

export function parseLaunchArgs(text: string): LaunchArgsParse {
  const args: string[] = [];
  let current = "";
  let started = false;
  let quote: '"' | "'" | null = null;
  let escaped = false;

  for (const char of text) {
    if (escaped) {
      current += char;
      escaped = false;
      started = true;
      continue;
    }
    if (quote === '"') {
      if (char === "\\") {
        escaped = true;
      } else if (char === '"') {
        quote = null;
      } else {
        current += char;
      }
      started = true;
      continue;
    }
    if (quote === "'") {
      if (char === "'") quote = null;
      else current += char;
      started = true;
      continue;
    }
    if (char === "\\") {
      escaped = true;
      started = true;
      continue;
    }
    if (char === '"' || char === "'") {
      quote = char;
      started = true;
      continue;
    }
    if (/\s/.test(char)) {
      if (started) {
        args.push(current);
        current = "";
        started = false;
      }
      continue;
    }
    current += char;
    started = true;
  }

  if (escaped || quote) return { args: [], invalid: true };
  if (started) args.push(current);
  return { args, invalid: false };
}

/** Whether text has unparseable quotes; used to block saving and show an inline prompt. */
export function launchArgsIssue(text: string): boolean {
  return parseLaunchArgs(text).invalid;
}

/** Renders saved arguments back into editable text: values with whitespace or quotes are double-quoted. */
export function formatLaunchArgs(args: string[]): string {
  return args.map(quoteArg).join(" ");
}

function quoteArg(arg: string): string {
  if (arg === "" || /[\s"'\\]/.test(arg)) {
    return `"${arg.replace(/\\/g, "\\\\").replace(/"/g, '\\"')}"`;
  }
  return arg;
}

