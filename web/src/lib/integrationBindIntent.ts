import { readStorage, removeStorage, writeStorage } from "./storage";

export const PENDING_INTEGRATION_BIND_KEY = "podgents.pending_integration_bind";
export const setPendingIntegrationBind = (route: string): void => writeStorage(PENDING_INTEGRATION_BIND_KEY, route, "session");

export function consumePendingIntegrationBind(): string | null {
  const val = readStorage(PENDING_INTEGRATION_BIND_KEY, "session");
  if (val) removeStorage(PENDING_INTEGRATION_BIND_KEY, "session");
  return val;
}
