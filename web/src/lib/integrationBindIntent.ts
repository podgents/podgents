export const PENDING_INTEGRATION_BIND_KEY = "podgents.pending_integration_bind";

/** Saves a pending integration bind route across the login flow. */
export function setPendingIntegrationBind(route: string): void {
  try {
    sessionStorage.setItem(PENDING_INTEGRATION_BIND_KEY, route);
  } catch {
    /* Ignore storage unavailability. */
  }
}

/** Reads and clears a pending integration bind route after sign-in completes. */
export function consumePendingIntegrationBind(): string | null {
  try {
    const val = sessionStorage.getItem(PENDING_INTEGRATION_BIND_KEY);
    if (val) sessionStorage.removeItem(PENDING_INTEGRATION_BIND_KEY);
    return val;
  } catch {
    return null;
  }
}
