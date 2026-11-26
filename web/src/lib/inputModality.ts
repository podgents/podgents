/**
 * Last user input modality.
 *
 * Browsers treat focus that moves on its own as keyboard focus: Radix focuses the first control
 * when a dialog, sheet or popover opens, and Radix focuses the selected trigger on mousedown.
 * Comparing against the last real interaction lets components draw a focus ring only when the user
 * is actually driving with the keyboard, instead of on every dialog that opens under the pointer.
 */
export type InputModality = "pointer" | "keyboard";

let current: InputModality | null = null;
let installed = false;

function trackPointer() {
  current = "pointer";
}

function trackKeyboard() {
  current = "keyboard";
}

/** Listens once per page; safe to call from any module that needs the modality. */
export function trackInputModality() {
  if (installed || typeof document === "undefined") return;
  installed = true;
  document.addEventListener("pointerdown", trackPointer, true);
  document.addEventListener("keydown", trackKeyboard, true);
}

/** Modality of the last real interaction, or `null` before the user touches the page. */
export function lastInputModality(): InputModality | null {
  return current;
}

trackInputModality();
