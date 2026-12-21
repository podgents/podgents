import { readStorage, removeStorage, writeStorage } from "./storage";

export const PENDING_INVITATION_KEY = "podgents.pendingInvitation";
export const readPendingInvitation = (): string | null => readStorage(PENDING_INVITATION_KEY, "session");
export const rememberPendingInvitation = (token: string) => writeStorage(PENDING_INVITATION_KEY, token, "session");
export const clearPendingInvitation = () => removeStorage(PENDING_INVITATION_KEY, "session");
