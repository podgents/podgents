export function clipboardFiles(data: DataTransfer | null | undefined): File[] {
  if (!data) return [];
  if (data.files?.length) return Array.from(data.files);
  const files: File[] = [];
  for (const item of Array.from(data.items ?? [])) {
    if (item.kind !== "file") continue;
    const file = item.getAsFile();
    if (file) files.push(file);
  }
  return files;
}

/**
 * Copies plain text to the system clipboard, falling back to `document.execCommand("copy")`
 * for non-HTTPS LAN origins where `navigator.clipboard` is unavailable or blocked.
 */
export async function copyTextToClipboard(text: string): Promise<boolean> {
  if (!text) return false;
  try {
    if (typeof navigator !== "undefined" && typeof navigator.clipboard?.writeText === "function") {
      await navigator.clipboard.writeText(text);
      return true;
    }
  } catch {
    /* Fall through to textarea copy fallback for insecure/restricted contexts. */
  }
  if (typeof document === "undefined" || !document.body) return false;
  const active = document.activeElement instanceof HTMLElement ? document.activeElement : null;
  const mountTarget = active?.closest?.('[role="dialog"], [data-radix-popper-content-wrapper]') ?? document.body;
  const textarea = document.createElement("textarea");
  textarea.value = text;
  textarea.setAttribute("readonly", "");
  textarea.setAttribute("aria-hidden", "true");
  textarea.style.position = "fixed";
  textarea.style.top = "0";
  textarea.style.left = "0";
  textarea.style.width = "1px";
  textarea.style.height = "1px";
  textarea.style.opacity = "0";
  textarea.style.pointerEvents = "none";
  textarea.style.fontSize = "16px";
  mountTarget.appendChild(textarea);
  try {
    textarea.focus({ preventScroll: true });
    textarea.select();
    textarea.setSelectionRange(0, text.length);
    return typeof document.execCommand === "function" && Boolean(document.execCommand("copy"));
  } catch {
    return false;
  } finally {
    textarea.remove();
    active?.focus?.({ preventScroll: true });
  }
}
