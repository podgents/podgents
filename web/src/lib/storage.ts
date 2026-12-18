type StorageKind = "local" | "session";
const getStore = (k: StorageKind): Storage | null => {
  try { return typeof window === "undefined" ? null : k === "session" ? window.sessionStorage : window.localStorage; } catch { return null; }
};

export function readStorage(key: string, kind: StorageKind = "local"): string | null {
  try { return getStore(kind)?.getItem(key) ?? null; } catch { return null; }
}
export function writeStorage(key: string, value: string | null, kind: StorageKind = "local"): void {
  try { const s = getStore(kind); if (!s) return; if (value === null) s.removeItem(key); else s.setItem(key, value); } catch { /* ignore */ }
}
export const removeStorage = (key: string, kind: StorageKind = "local") => writeStorage(key, null, kind);
export function readJson<T>(key: string, kind: StorageKind = "local"): T | null {
  const raw = readStorage(key, kind);
  if (!raw) return null;
  try { return JSON.parse(raw) as T; } catch { return null; }
}
export function writeJson(key: string, value: unknown, kind: StorageKind = "local"): void {
  try { writeStorage(key, JSON.stringify(value), kind); } catch { /* ignore */ }
}
