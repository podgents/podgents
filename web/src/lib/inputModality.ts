export type InputModality = "pointer" | "keyboard";

let current: InputModality | null = null;
let installed = false;

export function trackInputModality() {
  if (installed || typeof document === "undefined") return;
  installed = true;
  document.addEventListener("pointerdown", () => { current = "pointer"; }, true);
  document.addEventListener("keydown", () => { current = "keyboard"; }, true);
}

export const lastInputModality = (): InputModality | null => current;
trackInputModality();
