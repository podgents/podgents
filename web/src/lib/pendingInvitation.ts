/** Opening an invite link while signed out stores the token and returns after sign-in. */
export const PENDING_INVITATION_KEY = "podgents.pendingInvitation";

export function readPendingInvitation(): string | null {
  try {
    return window.sessionStorage.getItem(PENDING_INVITATION_KEY);
  } catch {
    return null;
  }
}

export function rememberPendingInvitation(token: string) {
  try {
    window.sessionStorage.setItem(PENDING_INVITATION_KEY, token);
  } catch {
    /* ignore: the token can still be pasted directly */
  }
}

export function clearPendingInvitation() {
  try {
    window.sessionStorage.removeItem(PENDING_INVITATION_KEY);
  } catch {
    /* ignore */
  }
}
